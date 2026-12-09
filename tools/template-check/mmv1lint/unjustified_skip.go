package mmv1lint

import (
	"fmt"
	"io/fs"
	"regexp"
	"strings"
)

const unjustifiedSkipRuleName = "unjustified-skip"

var (
	yamlSkipFlagRe = regexp.MustCompile(`^[ \t]*(skip_vcr|exclude_test)[ \t]*:[ \t]*['"]?true['"]?(?:[ \t]*(?:#.*)?)$`)

	goUnexplainedSkipRe = regexp.MustCompile(
		`\b(t\.SkipNow)\s*\(` +
			`|\b(t\.Skip)\s*\(\s*(?:(?:"\s*"|` + "`" + `\s*` + "`" + `)\s*)?\)` +
			`|\b(t\.Skipf)\s*\(\s*(?:\)|(?:"\s*"|` + "`" + `\s*` + "`" + `)\s*(?:,|\)))` +
			`|\b(acctest\.SkipIfVcr)\s*\(`,
	)
)

var unjustifiedSkipRule = Rule{
	Name: unjustifiedSkipRuleName,
	Pathspecs: []string{
		"mmv1/products/*.yaml",
		"mmv1/products/*.yml",
		"mmv1/third_party/terraform/*_test.go",
		"mmv1/third_party/terraform/*_test.go.tmpl",
	},
	Check: checkUnjustifiedSkip,
}

func checkUnjustifiedSkip(files []FileDiff, repoFS fs.FS) []Finding {
	var findings []Finding
	for _, f := range files {
		switch {
		case isProductYAMLFile(f.Path):
			findings = append(findings, checkYAMLUnjustifiedSkip(f, repoFS)...)
		case isTerraformGoTestFile(f.Path):
			findings = append(findings, checkGoUnjustifiedSkip(f, repoFS)...)
		}
	}
	return findings
}

func checkYAMLUnjustifiedSkip(f FileDiff, repoFS fs.FS) []Finding {
	fileLines, hasFile := readFileLines(repoFS, f.Path)
	var findings []Finding

	for _, h := range f.Hunks {
		var hunkLines []string
		for i, dl := range h.Lines {
			if !dl.Added {
				continue
			}
			trimmed := strings.TrimSpace(dl.Text)
			if strings.HasPrefix(trimmed, "#") {
				continue
			}
			m := yamlSkipFlagRe.FindStringSubmatch(dl.Text)
			if m == nil {
				continue
			}

			lines := fileLines
			idx := dl.Number - 1
			if !hasFile || idx < 0 || idx >= len(fileLines) {
				if hunkLines == nil {
					hunkLines = hunkLineTexts(h)
				}
				lines = hunkLines
				idx = i
			}

			if !hasYAMLSkipJustification(lines, idx) {
				findings = append(findings, Finding{
					Rule:    unjustifiedSkipRuleName,
					File:    f.Path,
					LineNum: dl.Number,
					Line:    dl.Text,
					Message: fmt.Sprintf("`%s: true` requires an adjacent `#` comment justifying the API/test constraint", m[1]),
				})
			}
		}
	}

	return findings
}

// hasYAMLSkipJustification reports whether lines[idx] has a non-empty `#` comment:
// (a) inline on the skip line,
// (b) immediately above the skip line at the same indentation, or
// (c) immediately above the enclosing sample's `- ` list item header (at that header's indentation).
func hasYAMLSkipJustification(lines []string, idx int) bool {
	if idx < 0 || idx >= len(lines) {
		return false
	}

	// (a) Inline comment on the skip line.
	if c := strings.Index(lines[idx], "#"); c != -1 && strings.TrimSpace(lines[idx][c+1:]) != "" {
		return true
	}

	skipIndent := leadingIndent(lines[idx])

	// (b) Comment block immediately above the skip line at the same indentation.
	if hasYAMLCommentAbove(lines, idx, skipIndent) {
		return true
	}

	// (c) Walk up within the same sample block to find its `- ` list item header,
	// stopping at any parent block or lower indentation so comments from prior
	// samples or enclosing sections never leak in.
	for i := idx - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := leadingIndent(lines[i])
		if indent < skipIndent {
			if strings.HasPrefix(trimmed, "- ") || trimmed == "-" {
				return hasYAMLCommentAbove(lines, i, indent)
			}
			return false
		}
	}
	return false
}

// hasYAMLCommentAbove reports whether there is a non-empty `#` comment at targetIndent
// immediately above lines[idx] (skipping blank lines and empty `#` lines in a comment block).
func hasYAMLCommentAbove(lines []string, idx, targetIndent int) bool {
	for i := idx - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, "#") || leadingIndent(lines[i]) != targetIndent {
			return false
		}
		if strings.TrimSpace(strings.TrimPrefix(trimmed, "#")) != "" {
			return true
		}
	}
	return false
}

func leadingIndent(line string) int {
	n := 0
	for n < len(line) && (line[n] == ' ' || line[n] == '\t') {
		n++
	}
	return n
}

func checkGoUnjustifiedSkip(f FileDiff, repoFS fs.FS) []Finding {
	fileLines, hasFile := readFileLines(repoFS, f.Path)
	codeView := newGoCodeViewFromLines(fileLines, hasFile)

	var findings []Finding
	for _, h := range f.Hunks {
		codeLines := codeView.hunkCodeLines(h)
		var hunkLines []string

		for i, dl := range h.Lines {
			if !dl.Added {
				continue
			}

			callee := matchGoUnexplainedSkip(codeLines[i])
			if callee == "" {
				continue
			}

			lines := fileLines
			idx := dl.Number - 1
			if !hasFile || idx < 0 || idx >= len(fileLines) {
				if hunkLines == nil {
					hunkLines = hunkLineTexts(h)
				}
				lines = hunkLines
				idx = i
			}

			if !hasGoSkipJustification(lines, idx) {
				findings = append(findings, Finding{
					Rule:    unjustifiedSkipRuleName,
					File:    f.Path,
					LineNum: dl.Number,
					Line:    dl.Text,
					Message: fmt.Sprintf("`%s` requires an adjacent `//` comment justifying the API/test constraint", callee),
				})
			}
		}
	}

	return findings
}

func matchGoUnexplainedSkip(code string) string {
	m := goUnexplainedSkipRe.FindStringSubmatch(code)
	if m == nil {
		return ""
	}
	for _, g := range m[1:] {
		if g != "" {
			return g
		}
	}
	return ""
}

// hasGoSkipJustification reports whether lines[idx] has a non-empty inline `//`
// or `/* ... */` comment, or a non-empty Go comment in the 2 preceding non-blank lines.
func hasGoSkipJustification(lines []string, idx int) bool {
	if idx < 0 || idx >= len(lines) {
		return false
	}
	if hasGoInlineComment(lines[idx]) {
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
		if strings.HasPrefix(t, "/*") {
			inner := strings.TrimPrefix(t, "/*")
			if end := strings.Index(inner, "*/"); end != -1 {
				inner = inner[:end]
			}
			if strings.TrimSpace(strings.Trim(inner, "*")) != "" {
				return true
			}
		}
		if strings.HasSuffix(t, "*/") {
			if hasNonEmptyBlockCommentEndingAt(lines, i) {
				return true
			}
		}
	}
	return false
}

// hasGoInlineComment reports whether line contains a non-empty `// ...` or
// `/* ... */` comment outside Go string/char/raw literals.
func hasGoInlineComment(line string) bool {
	inDouble := false
	inSingle := false
	inBacktick := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inDouble {
			if c == '\\' {
				i++
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if c == '\\' {
				i++
				continue
			}
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inBacktick {
			if c == '`' {
				inBacktick = false
			}
			continue
		}
		switch c {
		case '"':
			inDouble = true
		case '\'':
			inSingle = true
		case '`':
			inBacktick = true
		case '/':
			if i+1 < len(line) {
				if line[i+1] == '/' {
					return strings.TrimSpace(line[i+2:]) != ""
				}
				if line[i+1] == '*' {
					rest := line[i+2:]
					end := strings.Index(rest, "*/")
					if end == -1 {
						return strings.TrimSpace(strings.Trim(rest, "*")) != ""
					}
					if strings.TrimSpace(strings.Trim(rest[:end], "*")) != "" {
						return true
					}
					i = i + 2 + end + 1
				}
			}
		}
	}
	return false
}

func hasNonEmptyBlockCommentEndingAt(lines []string, endIdx int) bool {
	for i := endIdx; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		text := t
		done := false
		if i == endIdx {
			if pos := strings.LastIndex(text, "*/"); pos != -1 {
				text = text[:pos]
			}
		}
		if start := strings.Index(text, "/*"); start != -1 {
			text = text[start+2:]
			done = true
		}
		if strings.TrimSpace(strings.Trim(text, "*")) != "" {
			return true
		}
		if done {
			return false
		}
	}
	return false
}
