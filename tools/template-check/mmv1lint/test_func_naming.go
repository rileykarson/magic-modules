package mmv1lint

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"regexp"
	"strings"
)

const testFuncNamingRuleName = "test-func-naming"

var (
	goTestFuncDeclRe   = regexp.MustCompile(`^func\s+(Test\w+)\s*\([ \t]*(?:[A-Za-z_][A-Za-z0-9_]*[ \t]*)?\*[ \t]*testing\.T[ \t]*\)[ \t]*\{`)
	goAccTestNameRe    = regexp.MustCompile(`^TestAcc([A-Z0-9_]|$)`)
	goAccTestCallRe    = regexp.MustCompile(`\b(acctest\.VcrTest|resource\.Test|resource\.ParallelTest)\s*\(`)
	goAccTestRelatedRe = regexp.MustCompile(`\b(acctest\.|resource\.|TestCase|testAcc|t\.Run|run\w+Test|AccTestPreCheck|TestEnvVar|ExecuteSweepers)`)
)

var testFuncNamingRule = Rule{
	Name: testFuncNamingRuleName,
	Pathspecs: []string{
		"mmv1/third_party/terraform/*_test.go",
		"mmv1/third_party/terraform/*_test.go.tmpl",
	},
	Check: checkTestFuncNaming,
}

func checkTestFuncNaming(files []FileDiff, repoFS fs.FS) []Finding {
	var findings []Finding

	for _, f := range files {
		if !isTerraformGoTestFile(f.Path) {
			continue
		}
		isTmpl := strings.HasSuffix(f.Path, ".tmpl")

		var rawFile []byte
		var fileLines []string
		var astBodies map[int]string
		hasFile := false
		if repoFS != nil {
			if raw, err := fs.ReadFile(repoFS, f.Path); err == nil {
				rawFile = raw
				hasFile = true
				fileLines = strings.Split(string(raw), "\n")
				if !isTmpl {
					astBodies = extractGoFuncBodiesAST(rawFile)
				}
			}
		}

		for _, h := range f.Hunks {
			var hunkLines []string
			for i, dl := range h.Lines {
				if !dl.Added {
					continue
				}
				m := goTestFuncDeclRe.FindStringSubmatch(dl.Text)
				if m == nil {
					continue
				}
				funcName := m[1]

				var body string
				var complete bool
				if astBodies != nil && dl.Number > 0 {
					if b, ok := astBodies[dl.Number]; ok {
						body = b
						complete = true
					}
				}
				if body == "" && hasFile && dl.Number > 0 && dl.Number <= len(fileLines) {
					body, complete = scanGoFuncBody(fileLines, dl.Number-1, isTmpl)
				}
				if body == "" {
					if hunkLines == nil {
						hunkLines = hunkLineTexts(h)
					}
					body, complete = scanGoFuncBody(hunkLines, i, isTmpl)
				}
				if body == "" {
					continue
				}

				codeBody := stripGoComments(body)
				isAccName := goAccTestNameRe.MatchString(funcName)
				if !isAccName && goAccTestCallRe.MatchString(codeBody) {
					findings = append(findings, Finding{
						Rule:    testFuncNamingRuleName,
						File:    f.Path,
						LineNum: dl.Number,
						Line:    dl.Text,
						Message: fmt.Sprintf("handwritten acceptance test %q invokes VcrTest/resource.Test and must be named `TestAcc...`", funcName),
					})
				} else if isAccName && complete && !goAccTestCallRe.MatchString(codeBody) && !goAccTestRelatedRe.MatchString(codeBody) {
					findings = append(findings, Finding{
						Rule:    testFuncNamingRuleName,
						File:    f.Path,
						LineNum: dl.Number,
						Line:    dl.Text,
						Message: fmt.Sprintf("handwritten unit test %q must not use the `TestAcc` prefix (reserved for acceptance tests)", funcName),
					})
				}
			}
		}
	}

	return findings
}

func extractGoFuncBodiesAST(src []byte) map[int]string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, 0)
	if err != nil {
		return nil
	}
	bodies := make(map[int]string)
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil {
			continue
		}
		startLine := fset.Position(fn.Pos()).Line
		startOff := fset.Position(fn.Body.Pos()).Offset
		endOff := fset.Position(fn.Body.End()).Offset
		if startOff >= 0 && endOff <= len(src) && startOff <= endOff {
			bodies[startLine] = string(src[startOff:endOff])
		}
	}
	return bodies
}

// scanGoFuncBody scans lines starting at startIdx for a Go function body, tracking
// brace depth while respecting string/raw-string literals, comments, and (for .tmpl
// files) Go text/template actions and if/else/end branches.
func scanGoFuncBody(lines []string, startIdx int, isTemplate bool) (string, bool) {
	if startIdx < 0 || startIdx >= len(lines) {
		return "", false
	}

	var b strings.Builder
	depth := 0
	opened := false
	inBlockComment := false
	inBacktick := false
	inTmplComment := false
	var branchEntryDepth []int

	for li := startIdx; li < len(lines); li++ {
		line := lines[li]
		if li > startIdx {
			b.WriteByte('\n')
		}
		b.WriteString(line)

		inDouble := false
		inSingle := false
		for i := 0; i < len(line); i++ {
			c := line[i]

			if inTmplComment {
				if strings.HasPrefix(line[i:], "*/}}") {
					inTmplComment = false
					i += 3
				} else if strings.HasPrefix(line[i:], "*/-}}") {
					inTmplComment = false
					i += 4
				}
				continue
			}

			if inBlockComment {
				if c == '*' && i+1 < len(line) && line[i+1] == '/' {
					inBlockComment = false
					i++
				}
				continue
			}

			if inBacktick {
				if c == '`' {
					inBacktick = false
				}
				continue
			}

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

			if isTemplate && c == '{' && i+1 < len(line) && line[i+1] == '{' {
				rest := line[i+2:]
				trimmedRest := strings.TrimPrefix(rest, "-")
				if strings.HasPrefix(trimmedRest, "/*") {
					if end := strings.Index(trimmedRest[2:], "*/"); end != -1 {
						afterEnd := trimmedRest[2+end+2:]
						if strings.HasPrefix(afterEnd, "}}") {
							i = len(line) - len(afterEnd) + 1
							continue
						}
						if strings.HasPrefix(afterEnd, "-}}") {
							i = len(line) - len(afterEnd) + 2
							continue
						}
					}
					inTmplComment = true
					break
				}
				if end := strings.Index(rest, "}}"); end != -1 {
					action := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(rest[:end], "-"), "-"))
					kw := action
					if sp := strings.IndexAny(action, " \t("); sp != -1 {
						kw = action[:sp]
					}
					switch kw {
					case "if", "range", "with", "block", "define":
						branchEntryDepth = append(branchEntryDepth, depth)
					case "else":
						if len(branchEntryDepth) > 0 {
							depth = branchEntryDepth[len(branchEntryDepth)-1]
						} else {
							// The func declaration started inside an outer {{ if }} branch;
							// reset depth for the alternate {{ else }} header sharing this body.
							depth = 0
							opened = false
						}
					case "end":
						if len(branchEntryDepth) > 0 {
							branchEntryDepth = branchEntryDepth[:len(branchEntryDepth)-1]
						}
					}
					i += 2 + end + 1
					continue
				}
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
						i = len(line)
					} else if line[i+1] == '*' {
						inBlockComment = true
						i++
					}
				}
			case '{':
				depth++
				opened = true
			case '}':
				if depth > 0 {
					depth--
					if opened && depth == 0 {
						return b.String(), true
					}
				}
			}
		}
	}

	return b.String(), false
}
