package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/GoogleCloudPlatform/magic-modules/tools/template-check/mmv1lint/internal/diff"
)

var (
	importStateVerifyIgnoreRe = regexp.MustCompile(`\bImportStateVerifyIgnore\s*:\s*\[\]string\s*\{`)
	testStepResourceNameRe    = regexp.MustCompile(`\bResourceName\s*:\s*"(google_[a-z0-9_]+)\.[^"]*"`)
	bareQuotedSliceElemRe     = regexp.MustCompile(`^\s*"([^"]+)"\s*,?\s*(?://.*)?$`)
)

// routineImportIgnoreLeafFields are standard Terraform/TPG metadata or
// label/annotation fields that routinely appear in ImportStateVerifyIgnore
// (at top-level or nested) without needing a per-test comment.
var routineImportIgnoreLeafFields = map[string]bool{
	"labels":                true,
	"terraform_labels":      true,
	"effective_labels":      true,
	"resource_labels":       true,
	"annotations":           true,
	"effective_annotations": true,
	"tags":                  true,
	"etag":                  true,
	"update_time":           true,
	"create_time":           true,
	"delete_time":           true,
	"reconciling":           true,
	"state":                 true,
	"status":                true,
	"conditions":            true,
	"uid":                   true,
	"generation":            true,
	"observed_generation":   true,
	"satisfies_pzs":         true,
	"satisfies_pzi":         true,
}

// routineImportIgnoreTopFields are standard top-level URL/parent identifiers
// and Terraform lifecycle virtual fields routinely ignored on import.
var routineImportIgnoreTopFields = map[string]bool{
	"project":                    true,
	"region":                     true,
	"zone":                       true,
	"location":                   true,
	"parent":                     true,
	"organization":               true,
	"org_id":                     true,
	"folder":                     true,
	"folder_id":                  true,
	"billing_account":            true,
	"name":                       true,
	"deletion_policy":            true,
	"deletion_protection":        true,
	"force_destroy":              true,
	"force_delete":               true,
	"remove_instance_on_destroy": true,
	"skip_delete":                true,
	"skip_destroy":               true,
	"validate_only":              true,
	"request_id":                 true,
	"allow_missing":              true,
}

type importIgnoreItem struct {
	field     string
	lineIdx   int
	lineText  string
	added     bool
	commented bool
}

type importIgnoreBlock struct {
	startIdx         int
	startLineText    string
	startAdded       bool
	startCommented   bool
	funcDocJustified bool
	stepResourceType string
	items            []importIgnoreItem
}

func checkImportStateVerifyIgnore(files []diff.FileDiff, repoDir string) []Finding {
	var findings []Finding
	yamlFileCache := make(map[string]map[string]bool)
	serviceToDir := make(map[string]string)
	diffYAMLExemptByService := collectDiffYAMLExemptByService(files)

	for _, f := range files {
		if !isTerraformGoTestFile(f.Path) {
			continue
		}

		// Quick pre-check: only inspect files whose diff mentions ImportStateVerifyIgnore
		// or adds quoted strings inside a hunk that could be inside an ImportStateVerifyIgnore block.
		hasCandidateAdded := false
		for _, h := range f.Hunks {
			for _, dl := range h.Lines {
				if dl.Added && (strings.Contains(dl.Text, "ImportStateVerifyIgnore") || strings.Contains(dl.Text, `"`)) {
					hasCandidateAdded = true
					break
				}
			}
			if hasCandidateAdded {
				break
			}
		}
		if !hasCandidateAdded {
			continue
		}

		var blocks []importIgnoreBlock
		usedDisk := false

		if repoDir != "" {
			if raw, err := os.ReadFile(filepath.Join(repoDir, f.Path)); err == nil {
				fileLines := strings.Split(string(raw), "\n")
				addedMap := buildAddedLineMap(f.Hunks, fileLines)
				if len(addedMap) > 0 {
					blocks = parseImportIgnoreBlocks(fileLines, addedMap)
					usedDisk = true
				}
			}
		}
		if !usedDisk {
			for _, h := range f.Hunks {
				hunkLines := make([]string, len(h.Lines))
				addedMap := make(map[int]bool)
				for i, dl := range h.Lines {
					hunkLines[i] = dl.Text
					if dl.Added {
						addedMap[i] = true
					}
				}
				blocks = append(blocks, parseImportIgnoreBlocks(hunkLines, addedMap)...)
			}
		}

		if len(blocks) == 0 {
			continue
		}

		// Collect fields already ignored on unmodified lines of this test file
		// or on removed ('-') lines in the diff (e.g. when adding `labels` to
		// an existing ImportStateVerifyIgnore or reformatting it across lines).
		preExisting := make(map[string]bool)
		for _, b := range blocks {
			for _, item := range b.items {
				if !item.added {
					preExisting[item.field] = true
				}
			}
		}
		for _, h := range f.Hunks {
			if len(h.RemovedLines) == 0 {
				continue
			}
			for _, rb := range parseImportIgnoreBlocks(h.RemovedLines, nil) {
				for _, item := range rb.items {
					preExisting[item.field] = true
				}
			}
			// Also handle reordering/reformatting individual element lines inside
			// an existing multi-line ImportStateVerifyIgnore slice.
			for _, rl := range h.RemovedLines {
				if m := bareQuotedSliceElemRe.FindStringSubmatch(rl); m != nil {
					preExisting[m[1]] = true
				}
			}
		}

		svc := serviceFromTestPath(f.Path)
		yamlExemptByRes := make(map[string]map[string]bool)
		loadYAMLExempt := func(resourceType string) map[string]bool {
			if cached, ok := yamlExemptByRes[resourceType]; ok {
				return cached
			}
			exempt := make(map[string]bool)
			yamlExemptByRes[resourceType] = exempt
			if svc == "" {
				return exempt
			}
			for k := range diffYAMLExemptByService[svc] {
				exempt[k] = true
			}
			for _, yp := range findMatchingResourceYAMLs(repoDir, svc, f.Path, resourceType, serviceToDir) {
				cached, ok := yamlFileCache[yp]
				if !ok {
					cached = make(map[string]bool)
					collectYAMLExemptPathsFromFile(yp, cached)
					yamlFileCache[yp] = cached
				}
				for k := range cached {
					exempt[k] = true
				}
			}
			return exempt
		}

		for _, b := range blocks {
			// If the ImportStateVerifyIgnore line itself was added and has a comment,
			// or the enclosing test function's doc comment explicitly justifies
			// ImportStateVerifyIgnore, the block is justified.
			if (b.startAdded && b.startCommented) || b.funcDocJustified {
				continue
			}

			var unexplained []string
			seen := make(map[string]bool)
			firstAddedLine := b.startLineText
			if !b.startAdded {
				firstAddedLine = ""
			}

			for _, item := range b.items {
				if !item.added {
					continue
				}
				if item.commented {
					continue
				}
				if preExisting[item.field] {
					continue
				}
				if isRoutineImportIgnoreField(item.field) {
					continue
				}
				if isYAMLExemptField(item.field, loadYAMLExempt(b.stepResourceType)) {
					continue
				}
				if firstAddedLine == "" {
					firstAddedLine = item.lineText
				}
				if !seen[item.field] {
					seen[item.field] = true
					unexplained = append(unexplained, item.field)
				}
			}

			if len(unexplained) > 0 {
				sort.Strings(unexplained)
				quoted := make([]string, len(unexplained))
				for i, u := range unexplained {
					quoted[i] = fmt.Sprintf("`%s`", u)
				}
				noun := "these fields"
				if len(unexplained) == 1 {
					noun = "this field"
				}
				findings = append(findings, Finding{
					Rule:    "unjustified-import-ignore",
					File:    f.Path,
					Line:    firstAddedLine,
					Message: fmt.Sprintf("`ImportStateVerifyIgnore` for %s requires an adjacent `//` comment justifying why %s cannot be verified on import", strings.Join(quoted, ", "), noun),
				})
			}
		}
	}

	return findings
}

func buildAddedLineMap(hunks []diff.Hunk, fileLines []string) map[int]bool {
	added := make(map[int]bool)
	for _, h := range hunks {
		for _, dl := range h.Lines {
			if !dl.Added || dl.LineNum <= 0 || dl.LineNum > len(fileLines) {
				continue
			}
			if fileLines[dl.LineNum-1] == dl.Text {
				added[dl.LineNum-1] = true
			}
		}
	}
	return added
}

func parseImportIgnoreBlocks(lines []string, added map[int]bool) []importIgnoreBlock {
	var blocks []importIgnoreBlock

	for i := 0; i < len(lines); i++ {
		loc := importStateVerifyIgnoreRe.FindStringIndex(lines[i])
		if loc == nil {
			continue
		}
		// Skip if ImportStateVerifyIgnore appears inside a line comment.
		if c := strings.Index(lines[i], "//"); c != -1 && c < loc[0] {
			continue
		}

		block := importIgnoreBlock{
			startIdx:         i,
			startLineText:    lines[i],
			startAdded:       added[i],
			startCommented:   hasGoCommentInStrings(lines, i),
			funcDocJustified: hasEnclosingTestFuncIgnoreDoc(lines, i),
			stepResourceType: findStepResourceType(lines, i),
		}

		// Scan from right after the opening '{' until matching '}'.
		braceDepth := 1
		pos := loc[1]
		for j := i; j < len(lines) && braceDepth > 0; j++ {
			line := lines[j]
			start := 0
			if j == i {
				start = pos
			}
			inStr := false
			escaped := false
			strStart := -1
			var literals []string

			for k := start; k < len(line); k++ {
				ch := line[k]
				if inStr {
					if escaped {
						escaped = false
						continue
					}
					if ch == '\\' {
						escaped = true
						continue
					}
					if ch == '"' {
						literals = append(literals, line[strStart:k])
						inStr = false
					}
					continue
				}
				if ch == '/' && k+1 < len(line) && line[k+1] == '/' {
					break
				}
				if ch == '"' {
					inStr = true
					strStart = k + 1
					continue
				}
				if ch == '{' {
					braceDepth++
				} else if ch == '}' {
					braceDepth--
					if braceDepth == 0 {
						break
					}
				}
			}

			lineCommented := hasGoCommentInStrings(lines, j)
			for _, lit := range literals {
				if lit == "" {
					continue
				}
				block.items = append(block.items, importIgnoreItem{
					field:     lit,
					lineIdx:   j,
					lineText:  line,
					added:     added[j],
					commented: lineCommented,
				})
			}

			if braceDepth == 0 {
				i = j
				break
			}
		}

		blocks = append(blocks, block)
	}

	return blocks
}

// findStepResourceType looks upward within the enclosing resource.TestStep for
// `ResourceName: "google_<type>.<name>"` and returns `"google_<type>"`.
func findStepResourceType(lines []string, idx int) string {
	limit := idx - 12
	if limit < 0 {
		limit = 0
	}
	for i := idx - 1; i >= limit; i-- {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "func ") || t == "}," || strings.Contains(t, "ImportStateVerifyIgnore") {
			break
		}
		if m := testStepResourceNameRe.FindStringSubmatch(lines[i]); m != nil {
			return m[1]
		}
	}
	return ""
}

// hasEnclosingTestFuncIgnoreDoc reports whether the enclosing `func Test...`
// has a leading doc comment explicitly explaining ImportStateVerifyIgnore.
func hasEnclosingTestFuncIgnoreDoc(lines []string, idx int) bool {
	funcIdx := -1
	for i := idx - 1; i >= 0; i-- {
		if goTestFuncDeclRe.MatchString(lines[i]) {
			funcIdx = i
			break
		}
		if strings.HasPrefix(lines[i], "func ") {
			return false
		}
	}
	if funcIdx <= 0 {
		return false
	}
	for i := funcIdx - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "//") {
			if strings.Contains(t, "ImportStateVerifyIgnore") {
				return true
			}
			continue
		}
		break
	}
	return false
}

func isRoutineImportIgnoreField(field string) bool {
	norm := normalizeImportIgnorePath(field)
	if norm == "" {
		return true
	}
	parts := strings.Split(norm, ".")
	if len(parts) == 1 && routineImportIgnoreTopFields[parts[0]] {
		return true
	}
	leaf := parts[len(parts)-1]
	if routineImportIgnoreLeafFields[leaf] {
		return true
	}
	for _, p := range parts {
		if strings.HasSuffix(p, "_wo") || strings.HasSuffix(p, "_wo_version") {
			return true
		}
	}
	return false
}

func isYAMLExemptField(field string, yamlExempt map[string]bool) bool {
	if len(yamlExempt) == 0 {
		return false
	}
	norm := normalizeImportIgnorePath(field)
	if norm == "" {
		return false
	}
	if yamlExempt[norm] {
		return true
	}
	// Check parent prefixes (e.g., if `oidc.client_secret` is sensitive or
	// ignore_read, then `oidc.0.client_secret.0.plain_text` is also exempt).
	parts := strings.Split(norm, ".")
	for i := 1; i < len(parts); i++ {
		if yamlExempt[strings.Join(parts[:i], ".")] {
			return true
		}
	}
	return false
}

// normalizeImportIgnorePath removes Terraform list/map index segments (digits,
// "#", "%", "*") from a dotted attribute path.
func normalizeImportIgnorePath(field string) string {
	rawParts := strings.Split(strings.TrimSpace(field), ".")
	var kept []string
	for _, p := range rawParts {
		if p == "" || p == "#" || p == "%" || p == "*" || isAllDigits(p) {
			continue
		}
		kept = append(kept, p)
	}
	return strings.Join(kept, ".")
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func serviceFromTestPath(path string) string {
	const prefix = "mmv1/third_party/terraform/services/"
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(path, prefix)
	if idx := strings.IndexByte(rest, '/'); idx > 0 {
		return rest[:idx]
	}
	return ""
}

func serviceFromProductYAMLPath(path string) string {
	const prefix = "mmv1/products/"
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(path, prefix)
	if idx := strings.IndexByte(rest, '/'); idx > 0 {
		return rest[:idx]
	}
	return ""
}

func collectDiffYAMLExemptByService(files []diff.FileDiff) map[string]map[string]bool {
	out := make(map[string]map[string]bool)
	for _, f := range files {
		if !isProductYAMLFile(f.Path) {
			continue
		}
		svc := serviceFromProductYAMLPath(f.Path)
		if svc == "" {
			continue
		}
		if out[svc] == nil {
			out[svc] = make(map[string]bool)
		}
		for _, h := range f.Hunks {
			lines := make([]string, len(h.Lines))
			for i, l := range h.Lines {
				lines[i] = l.Text
			}
			roots, _ := parseYAMLPropTree(lines)
			collectYAMLExemptPaths(roots, out[svc])
		}
	}
	return out
}

func hasGoCommentInStrings(lines []string, idx int) bool {
	if idx < 0 || idx >= len(lines) {
		return false
	}
	line := lines[idx]
	if c := findUnquotedGoComment(line); c != -1 && strings.TrimSpace(line[c+2:]) != "" {
		return true
	}
	checked := 0
	for i := idx - 1; i >= 0 && checked < 2; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		checked++
		if strings.HasPrefix(t, "//") && strings.TrimSpace(strings.TrimPrefix(t, "//")) != "" {
			return true
		}
		if strings.HasPrefix(t, "/*") || strings.HasSuffix(t, "*/") {
			return true
		}
	}
	return false
}

func findUnquotedGoComment(line string) int {
	inStr := false
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inStr = false
			}
			continue
		}
		if ch == '"' {
			inStr = true
			continue
		}
		if ch == '/' && i+1 < len(line) && line[i+1] == '/' {
			return i
		}
	}
	return -1
}
