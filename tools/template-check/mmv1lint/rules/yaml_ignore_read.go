package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/GoogleCloudPlatform/magic-modules/tools/template-check/mmv1lint/internal/diff"
)

var (
	yamlIgnoreReadRe = regexp.MustCompile(`^\s*ignore_read\s*:\s*true\b`)
	ignoreReadDescRe = regexp.MustCompile(`(?i)\b(input[- ]only|write[- ]only|not returned|never returned|cannot be read|only used (?:on|during|for) creat|not persisted|not stored)\b`)
)

// routineIgnoreReadFields are standard input-only, volatile, or client-side
// fields where `ignore_read: true` is self-explanatory without an extra comment.
var routineIgnoreReadFields = map[string]bool{
	"tags":                true,
	"etag":                true,
	"deletion_policy":     true,
	"deletion_protection": true,
	"force_destroy":       true,
	"force_delete":        true,
	"validate_only":       true,
	"request_id":          true,
}

type parsedYAMLFile struct {
	lines        []string
	byIgnoreLine map[int]*yamlPropNode
}

func checkIgnoreRead(f diff.FileDiff, repoDir string, cache map[string]*parsedYAMLFile) []Finding {
	var findings []Finding
	for _, h := range f.Hunks {
		var hunkTree map[int]*yamlPropNode
		var hunkTexts []string

		for i, dl := range h.Lines {
			if !dl.Added {
				continue
			}
			trimmed := strings.TrimSpace(dl.Text)
			if strings.HasPrefix(trimmed, "#") {
				continue
			}
			if !yamlIgnoreReadRe.MatchString(dl.Text) {
				continue
			}
			if hasYAMLComment(h.Lines, i) {
				continue
			}

			var node *yamlPropNode
			if pf := loadParsedYAMLFile(repoDir, f.Path, cache); pf != nil && dl.LineNum > 0 && dl.LineNum <= len(pf.lines) && pf.lines[dl.LineNum-1] == dl.Text {
				if hasYAMLCommentInStrings(pf.lines, dl.LineNum-1) {
					continue
				}
				node = pf.byIgnoreLine[dl.LineNum]
			} else {
				if hunkTexts == nil {
					hunkTexts = make([]string, len(h.Lines))
					for j, l := range h.Lines {
						hunkTexts[j] = l.Text
					}
					_, hunkTree = parseYAMLPropTree(hunkTexts)
				}
				node = hunkTree[i+1]
			}

			if isExemptIgnoreRead(node, hunkTexts, i) {
				continue
			}

			msg := "`ignore_read: true` requires an adjacent `#` comment justifying why the API does not return this field"
			if node != nil && node.name != "" {
				msg = fmt.Sprintf("`ignore_read: true` on `%s` requires an adjacent `#` comment justifying why the API does not return this field", node.name)
			}
			findings = append(findings, Finding{
				Rule:    "unjustified-ignore-read",
				File:    f.Path,
				Line:    dl.Text,
				Message: msg,
			})
		}
	}
	return findings
}

func loadParsedYAMLFile(repoDir, relPath string, cache map[string]*parsedYAMLFile) *parsedYAMLFile {
	if repoDir == "" {
		return nil
	}
	if pf, ok := cache[relPath]; ok {
		return pf
	}
	raw, err := os.ReadFile(filepath.Join(repoDir, relPath))
	if err != nil {
		cache[relPath] = nil
		return nil
	}
	lines := strings.Split(string(raw), "\n")
	_, byIgnore := parseYAMLPropTree(lines)
	pf := &parsedYAMLFile{
		lines:        lines,
		byIgnoreLine: byIgnore,
	}
	cache[relPath] = pf
	return pf
}

func isExemptIgnoreRead(node *yamlPropNode, hunkTexts []string, hunkIdx int) bool {
	if node != nil {
		if node.urlParamOnly || node.sensitive || node.writeOnly || node.inParams || node.inVirtual {
			return true
		}
		if isRoutineIgnoreReadName(node.name) {
			return true
		}
		if ignoreReadDescRe.MatchString(node.description.String()) {
			return true
		}
		for p := node.parent; p != nil; p = p.parent {
			if p.ignoreRead || p.sensitive || p.writeOnly {
				return true
			}
		}
		return false
	}

	// Fallback for partial diff hunks without repoDir where `- name:` is above the hunk.
	if len(hunkTexts) == 0 || hunkIdx < 0 || hunkIdx >= len(hunkTexts) {
		return false
	}
	targetIndent := countLeadingSpaces(hunkTexts[hunkIdx])
	checkLine := func(line string) bool {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			return false
		}
		if countLeadingSpaces(line) != targetIndent {
			return false
		}
		k, v, ok := splitYAMLKeyVal(t)
		if !ok {
			return false
		}
		val := unquoteYAMLScalar(stripYAMLComment(v))
		switch k {
		case "url_param_only", "sensitive", "write_only":
			return val == "true"
		case "name":
			return isRoutineIgnoreReadName(toSnakeCase(val))
		case "description":
			return ignoreReadDescRe.MatchString(val)
		}
		return false
	}
	for j := hunkIdx - 1; j >= 0; j-- {
		t := strings.TrimSpace(hunkTexts[j])
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		ind := countLeadingSpaces(hunkTexts[j])
		if ind < targetIndent {
			break
		}
		if checkLine(hunkTexts[j]) {
			return true
		}
	}
	for j := hunkIdx + 1; j < len(hunkTexts); j++ {
		t := strings.TrimSpace(hunkTexts[j])
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		ind := countLeadingSpaces(hunkTexts[j])
		if ind < targetIndent {
			break
		}
		if checkLine(hunkTexts[j]) {
			return true
		}
	}
	return false
}

func isRoutineIgnoreReadName(name string) bool {
	if name == "" {
		return false
	}
	if routineIgnoreReadFields[name] {
		return true
	}
	return strings.HasSuffix(name, "_wo") || strings.HasSuffix(name, "_wo_version")
}

func hasYAMLCommentInStrings(lines []string, idx int) bool {
	if idx < 0 || idx >= len(lines) {
		return false
	}
	line := lines[idx]
	if c := strings.Index(line, "#"); c != -1 && strings.TrimSpace(line[c+1:]) != "" {
		return true
	}
	checked := 0
	for i := idx - 1; i >= 0 && checked < 2; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		checked++
		if strings.HasPrefix(t, "#") && strings.TrimSpace(strings.TrimPrefix(t, "#")) != "" {
			return true
		}
	}
	return false
}
