package gopatcher

import (
	"bytes"
	"cmp"
	"fmt"
	"go/format"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FormatGoStringLiteral formats s as a deterministic, lossless Go string literal.
// If s contains no backticks (`), no carriage returns (\r), valid UTF-8, and no control
// characters other than \n and \t, a raw string literal (`...`) is emitted; otherwise
// strconv.Quote(s) ("...") is emitted so backticks and control characters survive verbatim.
func FormatGoStringLiteral(s string) string {
	if canUseRawStringLiteral(s) {
		return "`" + s + "`"
	}
	return strconv.Quote(s)
}

func canUseRawStringLiteral(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r == '`' || r == '\r' {
			return false
		}
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return false
		}
	}
	return true
}

func formatLiteralForFile(s string, isTmpl bool) string {
	lit := FormatGoStringLiteral(s)
	if isTmpl {
		return escapeLiteralForGoTemplate(lit)
	}
	return lit
}

type spanEdit struct {
	start       int
	end         int
	replacement []byte
}

type pendingTargetPatch struct {
	targetKey string
	filePath  string
	newDesc   string
	meta      compositePatchMeta
	hasDesc   bool
}

// ApplyPatches applies non-overlapping surgical byte-span edits to .go and .go.tmpl files.
// Idempotent patches (where CurrentDescription already equals NewDescription) and non-literal
// targets produce no edits. Pure .go files with applied edits are formatted with gofmt
// (go/format.Source) and verified to parse cleanly.
func ApplyPatches(patches []PatchRequest, resPatches []ResourceDescPatch) ([]FileDiff, error) {
	seenTargets := make(map[string]string)
	var validPatches []pendingTargetPatch

	addPatch := func(key, fp, newDesc string, hasDesc bool, curDesc string, meta compositePatchMeta) error {
		if hasDesc && curDesc == newDesc {
			return nil
		}
		if prevDesc, exists := seenTargets[key]; exists {
			if prevDesc != newDesc {
				return fmt.Errorf("conflicting patch descriptions for target %s", key)
			}
			return nil
		}
		seenTargets[key] = newDesc
		validPatches = append(validPatches, pendingTargetPatch{
			targetKey: key,
			filePath:  fp,
			newDesc:   newDesc,
			meta:      meta,
			hasDesc:   hasDesc,
		})
		return nil
	}

	for _, req := range patches {
		ft := req.Target
		if ft == nil || !ft.IsLiteralOrMissing {
			continue
		}
		key := cmp.Or(ft.TargetID, fmt.Sprintf("%s:%d", ft.FilePath, ft.patchMeta.compStart))
		if err := addPatch(key, ft.FilePath, req.NewDescription, ft.HasDescription, ft.CurrentDescription, ft.patchMeta); err != nil {
			return nil, err
		}
	}

	for _, rp := range resPatches {
		rt := rp.Resource
		if rt == nil || !rt.CanPatchResDesc {
			continue
		}
		fp := rt.ResDescFilePath()
		key := fmt.Sprintf("res:%s:%d", fp, rt.resPatchMeta.compStart)
		if err := addPatch(key, fp, rp.NewDescription, rt.HasResDescription, rt.CurrentResDesc, rt.resPatchMeta); err != nil {
			return nil, err
		}
	}

	if len(validPatches) == 0 {
		return nil, nil
	}

	patchesByFile := make(map[string][]pendingTargetPatch)
	for _, p := range validPatches {
		patchesByFile[p.filePath] = append(patchesByFile[p.filePath], p)
	}

	filePaths := slices.Sorted(maps.Keys(patchesByFile))

	results := make([]FileDiff, len(filePaths))
	oks := make([]bool, len(filePaths))
	errs := make([]error, len(filePaths))

	runParallel(len(filePaths), func(i int) {
		fp := filePaths[i]
		results[i], oks[i], errs[i] = patchSingleFile(fp, patchesByFile[fp])
	})

	diffs := make([]FileDiff, 0, len(filePaths))
	for i := range filePaths {
		if errs[i] != nil {
			return nil, errs[i]
		}
		if oks[i] {
			diffs = append(diffs, results[i])
		}
	}
	return diffs, nil
}

func patchSingleFile(fp string, filePatches []pendingTargetPatch) (FileDiff, bool, error) {
	origBytes := filePatches[0].meta.origBytes
	if origBytes == nil {
		var err error
		origBytes, err = os.ReadFile(fp)
		if err != nil {
			return FileDiff{}, false, fmt.Errorf("reading %s for patching: %w", fp, err)
		}
	}
	isTmpl := strings.HasSuffix(fp, ".go.tmpl")

	edits := make([]spanEdit, 0, len(filePatches))
	appliedCount := 0
	for _, p := range filePatches {
		lit := formatLiteralForFile(p.newDesc, isTmpl)
		if p.hasDesc {
			if len(p.meta.descSpans) == 0 {
				return FileDiff{}, false, fmt.Errorf("missing description byte span metadata for %s", p.targetKey)
			}
			for _, sp := range p.meta.descSpans {
				if sp.start < 0 || sp.end > len(origBytes) || sp.start > sp.end {
					return FileDiff{}, false, fmt.Errorf("out-of-bounds byte span [%d,%d) in %s (len=%d)", sp.start, sp.end, fp, len(origBytes))
				}
				edits = append(edits, spanEdit{start: sp.start, end: sp.end, replacement: []byte(lit)})
			}
			appliedCount++
		} else {
			insOff := p.meta.insertOffset
			if insOff < 0 || insOff > len(origBytes) {
				return FileDiff{}, false, fmt.Errorf("out-of-bounds insert offset %d in %s (len=%d)", insOff, fp, len(origBytes))
			}
			repl := p.meta.insertPrefix + lit + p.meta.insertSuffix
			edits = append(edits, spanEdit{start: insOff, end: insOff, replacement: []byte(repl)})
			appliedCount++
		}
	}

	if appliedCount == 0 || len(edits) == 0 {
		return FileDiff{}, false, nil
	}

	slices.SortFunc(edits, func(a, b spanEdit) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.end, b.end))
	})

	delta := 0
	for i, ed := range edits {
		if i > 0 {
			prev := edits[i-1]
			if prev.end > ed.start || (prev.start == ed.start && prev.end == ed.end) {
				return FileDiff{}, false, fmt.Errorf("overlapping byte edits in %s: [%d,%d) vs [%d,%d)", fp, prev.start, prev.end, ed.start, ed.end)
			}
		}
		delta += len(ed.replacement) - (ed.end - ed.start)
	}

	var buf bytes.Buffer
	buf.Grow(len(origBytes) + delta)
	cursor := 0
	for _, ed := range edits {
		buf.Write(origBytes[cursor:ed.start])
		buf.Write(ed.replacement)
		cursor = ed.end
	}
	buf.Write(origBytes[cursor:])
	updated := buf.Bytes()

	if !isTmpl {
		formatted, err := format.Source(updated)
		if err != nil {
			return FileDiff{}, false, fmt.Errorf("gofmt failed after patching %s: %w", fp, err)
		}
		updated = formatted
	}

	if bytes.Equal(origBytes, updated) {
		return FileDiff{}, false, nil
	}

	return FileDiff{
		FilePath:     fp,
		UpdatedBytes: updated,
		AppliedCount: appliedCount,
	}, true, nil
}
