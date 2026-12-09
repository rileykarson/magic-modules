package mmv1lint

import (
	"io"
	"io/fs"
	"strings"
)

// Finding represents a single lint violation on an added line.
type Finding struct {
	Rule    string
	File    string
	LineNum int // 1-based line number in the post-change file (0 if unknown)
	Line    string
	Message string
}

// Rule defines an independent lint check and the git pathspecs it inspects.
type Rule struct {
	Name      string
	Pathspecs []string
	Check     func(files []FileDiff, repoFS fs.FS) []Finding
}

// allRules lists every enabled mmv1-lint rule.
var allRules = []Rule{
	unjustifiedSkipRule,
	unspecifiedEnumRule,
	unguardedBetaTestRule,
	timeSleepInTestRule,
	testFuncNamingRule,
	fragmentPackageDeclRule,
	duplicateConstantFuncRule,
}

// Pathspecs returns the deduplicated git pathspecs required by all registered rules.
func Pathspecs() []string {
	return collectPathspecs(allRules)
}

func collectPathspecs(rules []Rule) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, r := range rules {
		for _, p := range r.Pathspecs {
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	return out
}

// CheckDiff parses a unified diff stream (recommended -U3) and runs all registered rules.
// If repoFS is non-nil, rules may read post-change repository files for full-file context.
func CheckDiff(r io.Reader, repoFS fs.FS) ([]Finding, error) {
	files, err := ParseUnifiedDiff(r)
	if err != nil {
		return nil, err
	}
	return CheckParsedDiff(files, repoFS), nil
}

// CheckParsedDiff runs all registered rules against pre-parsed file diffs.
func CheckParsedDiff(files []FileDiff, repoFS fs.FS) []Finding {
	return runRules(allRules, files, repoFS)
}

func runRules(rules []Rule, files []FileDiff, repoFS fs.FS) []Finding {
	var findings []Finding
	for _, rule := range rules {
		findings = append(findings, rule.Check(files, repoFS)...)
	}
	return findings
}

func isProductYAMLFile(path string) bool {
	return strings.HasPrefix(path, "mmv1/products/") && (strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml"))
}

func isTerraformGoTestFile(path string) bool {
	return strings.HasPrefix(path, "mmv1/third_party/terraform/") && (strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_test.go.tmpl"))
}

func readFileLines(repoFS fs.FS, path string) ([]string, bool) {
	if repoFS == nil || path == "" {
		return nil, false
	}
	raw, err := fs.ReadFile(repoFS, path)
	if err != nil {
		return nil, false
	}
	return strings.Split(string(raw), "\n"), true
}

func hunkLineTexts(h Hunk) []string {
	out := make([]string, len(h.Lines))
	for i, l := range h.Lines {
		out[i] = l.Text
	}
	return out
}

// goCodeView provides 1-for-1 comment-stripped lines for a Go or Go-template file,
// using full-file context from repoFS when available and falling back to hunk lines.
type goCodeView struct {
	fileCode []string
	hasFile  bool
}

func newGoCodeView(f FileDiff, repoFS fs.FS) goCodeView {
	fileLines, hasFile := readFileLines(repoFS, f.Path)
	return newGoCodeViewFromLines(fileLines, hasFile)
}

func newGoCodeViewFromLines(fileLines []string, hasFile bool) goCodeView {
	if !hasFile {
		return goCodeView{}
	}
	return goCodeView{
		fileCode: strings.Split(stripGoComments(strings.Join(fileLines, "\n")), "\n"),
		hasFile:  true,
	}
}

func (v goCodeView) hunkCodeLines(h Hunk) []string {
	if v.hasFile {
		out := make([]string, len(h.Lines))
		allInRange := true
		for i, dl := range h.Lines {
			if dl.Number <= 0 || dl.Number > len(v.fileCode) {
				allInRange = false
				break
			}
			out[i] = v.fileCode[dl.Number-1]
		}
		if allInRange {
			return out
		}
	}
	return strings.Split(stripGoComments(strings.Join(hunkLineTexts(h), "\n")), "\n")
}

// stripGoComments removes Go `//` and `/* ... */` comments (including Go template
// `{{/* ... */}}` comments) outside string/char/raw literals while preserving `\n`
// so output line numbers stay aligned 1-to-1 with src.
func stripGoComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	inDouble := false
	inSingle := false
	inBacktick := false
	inLine := false
	inBlock := false

	for i := 0; i < len(src); i++ {
		c := src[i]
		if inLine {
			if c == '\n' {
				inLine = false
				b.WriteByte('\n')
			}
			continue
		}
		if inBlock {
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				inBlock = false
				b.WriteByte(' ')
				i++
			} else if c == '\n' {
				b.WriteByte('\n')
			}
			continue
		}
		if inBacktick {
			b.WriteByte(c)
			if c == '`' {
				inBacktick = false
			}
			continue
		}
		if inDouble {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				b.WriteByte(src[i])
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				b.WriteByte(src[i])
				continue
			}
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		switch c {
		case '"':
			inDouble = true
			b.WriteByte(c)
		case '\'':
			inSingle = true
			b.WriteByte(c)
		case '`':
			inBacktick = true
			b.WriteByte(c)
		case '/':
			if i+1 < len(src) {
				if src[i+1] == '/' {
					inLine = true
					i++
					continue
				}
				if src[i+1] == '*' {
					inBlock = true
					i++
					continue
				}
			}
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
