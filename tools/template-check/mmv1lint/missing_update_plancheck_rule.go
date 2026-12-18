package mmv1lint

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
)

const missingUpdatePlancheckRuleName = "missing-update-plancheck"

var missingUpdatePlancheckRule = Rule{
	Name: missingUpdatePlancheckRuleName,
	Pathspecs: []string{
		"mmv1/third_party/terraform/services/*_test.go",
		"mmv1/third_party/terraform/services/*_test.go.tmpl",
	},
	Check: checkMissingUpdatePlancheck,
}

type missingPlancheckEntry struct {
	enclosing string
	line      int
}

func checkMissingUpdatePlancheck(files []ChangedFile) ([]Finding, error) {
	var findings []Finding
	for _, f := range files {
		if !isServiceGoTestFile(f.Path) {
			continue
		}
		if len(bytes.TrimSpace(f.After)) == 0 {
			continue
		}

		afterEntries, err := findMissingUpdatePlanchecks(f.Path, f.After)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f.Path, err)
		}
		if len(afterEntries) == 0 {
			continue
		}

		var beforeEntries []missingPlancheckEntry
		if len(bytes.TrimSpace(f.Before)) > 0 {
			beforeEntries, err = findMissingUpdatePlanchecks(f.Path, f.Before)
			if err != nil {
				return nil, fmt.Errorf("parse %s (before): %w", f.Path, err)
			}
		}

		for _, e := range filterAddedItems(beforeEntries, afterEntries, f.Before, f.After,
			func(e missingPlancheckEntry) string { return e.enclosing },
			func(e missingPlancheckEntry) int { return e.line },
		) {
			findings = append(findings, Finding{
				Rule:    missingUpdatePlancheckRuleName,
				File:    f.Path,
				LineNum: e.line,
				Line:    lineAt(f.After, e.line),
				Message: "non-initial `Config` step in `[]resource.TestStep` should set `ConfigPlanChecks` (e.g., `plancheck.ExpectResourceAction(..., plancheck.ResourceActionUpdate)`) to verify the planned action",
			})
		}
	}
	return findings, nil
}

func findMissingUpdatePlanchecks(path string, src []byte) ([]missingPlancheckEntry, error) {
	parsed, err := parseGoFiles(path, src, 0)
	if err != nil {
		return nil, err
	}

	type seenKey struct {
		enclosing string
		line      int
	}
	seen := make(map[seenKey]bool)
	var entries []missingPlancheckEntry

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
				if !ok || keyIdent.Name != "Steps" {
					return true
				}
				stepsLit, ok := kv.Value.(*ast.CompositeLit)
				if !ok || !isTestStepSliceType(stepsLit.Type) {
					return true
				}

				seenAppliedConfig := false
				for _, elt := range stepsLit.Elts {
					stepLit, ok := elt.(*ast.CompositeLit)
					if !ok {
						continue
					}
					var configKV *ast.KeyValueExpr
					hasPlanChecks := false
					skipStep := false
					for _, stepElt := range stepLit.Elts {
						skv, ok := stepElt.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						sk, ok := skv.Key.(*ast.Ident)
						if !ok {
							continue
						}
						switch sk.Name {
						case "Config":
							configKV = skv
						case "ConfigPlanChecks":
							hasPlanChecks = true
						case "ImportState", "RefreshState", "PlanOnly", "Destroy", "ExpectNonEmptyPlan":
							if !isIdentName(skv.Value, "false") {
								skipStep = true
							}
						case "ExpectError", "SkipFunc":
							if !isIdentName(skv.Value, "nil") {
								skipStep = true
							}
						}
					}
					if configKV == nil || skipStep {
						continue
					}
					if !seenAppliedConfig {
						seenAppliedConfig = true
						continue
					}
					if hasPlanChecks {
						continue
					}
					line := posLine(p.fset, configKV.Pos())
					sk := seenKey{enclosing: enclosing, line: line}
					if seen[sk] {
						continue
					}
					seen[sk] = true
					entries = append(entries, missingPlancheckEntry{
						enclosing: enclosing,
						line:      line,
					})
				}
				return true
			})
		}
	}
	return entries, nil
}

func isTestStepSliceType(expr ast.Expr) bool {
	arr, ok := expr.(*ast.ArrayType)
	if !ok {
		return false
	}
	sel, ok := arr.Elt.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	return isIdentName(sel.X, "resource") && sel.Sel.Name == "TestStep"
}

func isIdentName(expr ast.Expr, name string) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == name
}

func posLine(fset *token.FileSet, pos token.Pos) int {
	return fset.Position(pos).Line
}
