package mmv1lint

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"strconv"
	"strings"
)

const inlinePEMInTestRuleName = "inline-pem-in-test"

var inlinePEMHeaderRe = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9 ]*(?:PRIVATE KEY|PUBLIC KEY|CERTIFICATE))-----`)

var inlinePEMInTestRule = Rule{
	Name: inlinePEMInTestRuleName,
	Pathspecs: []string{
		"mmv1/third_party/terraform/services/*_test.go",
		"mmv1/third_party/terraform/services/*_test.go.tmpl",
		"mmv1/templates/terraform/samples/*.tf.tmpl",
	},
	Check: checkInlinePEMInTest,
}

type inlinePEMEntry struct {
	enclosing string
	header    string
	line      int
}

type inlinePEMKey struct {
	enclosing string
	header    string
}

func checkInlinePEMInTest(files []ChangedFile) ([]Finding, error) {
	var findings []Finding
	for _, f := range files {
		if isTestFixturePath(f.Path) {
			continue
		}
		isGoTest := isServiceGoTestFile(f.Path)
		isSample := isSampleTfTmpl(f.Path)
		if !isGoTest && !isSample {
			continue
		}
		if len(bytes.TrimSpace(f.After)) == 0 {
			continue
		}

		findFn := findInlinePEMInGoTest
		if isSample {
			findFn = findInlinePEMInSample
		}

		afterHits, err := findFn(f.Path, f.After)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f.Path, err)
		}
		if len(afterHits) == 0 {
			continue
		}

		var beforeHits []inlinePEMEntry
		if len(bytes.TrimSpace(f.Before)) > 0 {
			beforeHits, err = findFn(f.Path, f.Before)
			if err != nil {
				return nil, fmt.Errorf("parse %s (before): %w", f.Path, err)
			}
		}

		for _, hit := range filterAddedItems(beforeHits, afterHits, f.Before, f.After,
			func(e inlinePEMEntry) inlinePEMKey {
				return inlinePEMKey{enclosing: e.enclosing, header: e.header}
			},
			func(e inlinePEMEntry) int { return e.line },
		) {
			findings = append(findings, Finding{
				Rule:    inlinePEMInTestRuleName,
				File:    f.Path,
				LineNum: hit.line,
				Line:    lineAt(f.After, hit.line),
				Message: "reuse committed PEM/key fixtures under test-fixtures/ via file() or filebase64() instead of inline or split PEM literals",
			})
		}
	}
	return findings, nil
}

func isTestFixturePath(p string) bool {
	return strings.Contains(p, "/test-fixtures/") || strings.HasPrefix(p, "test-fixtures/")
}

func findInlinePEMInSample(_ string, src []byte) ([]inlinePEMEntry, error) {
	var hits []inlinePEMEntry
	lines := strings.Split(string(src), "\n")
	for i, line := range lines {
		if m := inlinePEMHeaderRe.FindString(line); m != "" {
			hits = append(hits, inlinePEMEntry{
				header: m,
				line:   i + 1,
			})
		}
	}
	return hits, nil
}

func findInlinePEMInGoTest(path string, src []byte) ([]inlinePEMEntry, error) {
	parsed, err := parseGoFiles(path, src, 0)
	if err != nil {
		return nil, err
	}

	seenLine := make(map[int]bool)
	var hits []inlinePEMEntry

	for _, p := range parsed {
		for _, decl := range p.file.Decls {
			enclosing := ""
			if fn, ok := decl.(*ast.FuncDecl); ok {
				enclosing = fn.Name.Name
			}

			var snippets [][]numberedLine
			consumed := make(map[ast.Node]bool)
			var inspectNode func(n ast.Node) bool
			inspectNode = func(n ast.Node) bool {
				if n == nil || consumed[n] {
					return false
				}
				switch x := n.(type) {
				case *ast.BinaryExpr:
					if x.Op == token.ADD {
						if lines := collectConcatStringLines(p.fset, x, consumed); len(lines) > 0 {
							snippets = append(snippets, lines)
							visitAddNonStringLeaves(x, consumed, inspectNode)
							return false
						}
					}
				case *ast.BasicLit:
					if x.Kind == token.STRING {
						if val, err := strconv.Unquote(x.Value); err == nil {
							baseLine := p.fset.Position(x.Pos()).Line
							isRaw := strings.HasPrefix(x.Value, "`")
							snippets = append(snippets, splitNumberedLines(val, baseLine, isRaw))
						}
						return false
					}
				}
				return true
			}
			ast.Inspect(decl, inspectNode)

			for _, snip := range snippets {
				for _, nl := range snip {
					if m := inlinePEMHeaderRe.FindString(nl.text); m != "" {
						if !seenLine[nl.lineNum] {
							seenLine[nl.lineNum] = true
							hits = append(hits, inlinePEMEntry{
								enclosing: enclosing,
								header:    m,
								line:      nl.lineNum,
							})
						}
					}
				}
			}
		}
	}
	return hits, nil
}

func visitAddNonStringLeaves(e ast.Expr, consumed map[ast.Node]bool, fn func(ast.Node) bool) {
	if bin, ok := e.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
		visitAddNonStringLeaves(bin.X, consumed, fn)
		visitAddNonStringLeaves(bin.Y, consumed, fn)
		return
	}
	if !consumed[e] {
		ast.Inspect(e, fn)
	}
}
