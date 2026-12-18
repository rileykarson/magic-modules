package mmv1lint

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

const unjustifiedImportIgnoreRuleName = "unjustified-import-ignore"

var unjustifiedImportIgnoreRule = Rule{
	Name: unjustifiedImportIgnoreRuleName,
	Pathspecs: []string{
		"mmv1/third_party/terraform/*_test.go",
		"mmv1/third_party/terraform/*_test.go.tmpl",
	},
	Check: checkUnjustifiedImportIgnore,
}

type importIgnoreEntry struct {
	enclosing string
	value     string
	line      int
	justified bool
}

type importIgnoreKey struct {
	enclosing string
	value     string
}

func checkUnjustifiedImportIgnore(files []ChangedFile) ([]Finding, error) {
	var findings []Finding
	for _, f := range files {
		if !isGoTestFilePath(f.Path) {
			continue
		}
		if len(bytes.TrimSpace(f.After)) == 0 {
			continue
		}

		afterEntries, err := findImportIgnoreEntries(f.Path, f.After)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f.Path, err)
		}
		if len(afterEntries) == 0 {
			continue
		}

		var beforeEntries []importIgnoreEntry
		if len(bytes.TrimSpace(f.Before)) > 0 {
			beforeEntries, err = findImportIgnoreEntries(f.Path, f.Before)
			if err != nil {
				return nil, fmt.Errorf("parse %s (before): %w", f.Path, err)
			}
		}

		for _, e := range filterAddedItems(beforeEntries, afterEntries, f.Before, f.After,
			func(e importIgnoreEntry) importIgnoreKey {
				return importIgnoreKey{enclosing: e.enclosing, value: e.value}
			},
			func(e importIgnoreEntry) int { return e.line },
		) {
			if e.justified {
				continue
			}
			findings = append(findings, Finding{
				Rule:    unjustifiedImportIgnoreRuleName,
				File:    f.Path,
				LineNum: e.line,
				Line:    lineAt(f.After, e.line),
				Message: fmt.Sprintf("`ImportStateVerifyIgnore` entry %q requires an adjacent `//` comment justifying the API behavior that prevents import verification", e.value),
			})
		}
	}
	return findings, nil
}

func findImportIgnoreEntries(path string, src []byte) ([]importIgnoreEntry, error) {
	parsed, err := parseGoFiles(path, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}

	srcLines := strings.Split(string(src), "\n")
	type seenKey struct {
		line  int
		value string
	}
	seen := make(map[seenKey]bool)
	var entries []importIgnoreEntry

	for _, p := range parsed {
		for _, decl := range p.file.Decls {
			enclosing := ""
			if fn, ok := decl.(*ast.FuncDecl); ok {
				enclosing = fn.Name.Name
			}

			ast.Inspect(decl, func(n ast.Node) bool {
				kv, ok := n.(*ast.KeyValueExpr)
				if !ok {
					return true
				}
				keyIdent, ok := kv.Key.(*ast.Ident)
				if !ok || keyIdent.Name != "ImportStateVerifyIgnore" {
					return true
				}
				comp, ok := kv.Value.(*ast.CompositeLit)
				if !ok {
					return true
				}

				keyLine := p.fset.Position(keyIdent.Pos()).Line
				keyJustified := hasAdjacentGoComment(p.fset, p.file.Comments, srcLines, keyLine)

				for _, elt := range comp.Elts {
					lit, ok := elt.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					val, err := strconv.Unquote(lit.Value)
					if err != nil || standardLabelAnnotationIgnoreFields[val] {
						continue
					}
					elemLine := p.fset.Position(lit.Pos()).Line
					sk := seenKey{line: elemLine, value: val}
					if seen[sk] {
						continue
					}
					seen[sk] = true
					justified := keyJustified || hasAdjacentGoComment(p.fset, p.file.Comments, srcLines, elemLine)
					entries = append(entries, importIgnoreEntry{
						enclosing: enclosing,
						value:     val,
						line:      elemLine,
						justified: justified,
					})
				}
				return true
			})
		}
	}
	return entries, nil
}
