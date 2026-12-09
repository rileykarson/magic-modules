package mmv1lint

import (
	"fmt"
	"io/fs"
	"regexp"
	"strings"
)

const duplicateConstantFuncRuleName = "duplicate-constant-func"

var (
	goTopLevelFuncDeclRe = regexp.MustCompile(`^func\s+([A-Za-z_]\w*)\s*\(`)
	goPackageNameRe      = regexp.MustCompile(`^\s*package\s+([A-Za-z_]\w*)\b`)
)

var duplicateConstantFuncRule = Rule{
	Name: duplicateConstantFuncRuleName,
	Pathspecs: []string{
		"mmv1/templates/terraform/constants/*.tmpl",
		"mmv1/templates/terraform/custom_code/*.tmpl",
		"mmv1/third_party/terraform/*_test.go",
		"mmv1/third_party/terraform/*_test.go.tmpl",
	},
	Check: checkDuplicateConstantFunc,
}

func checkDuplicateConstantFunc(files []FileDiff, repoFS fs.FS) []Finding {
	addedConstantFuncs := make(map[string]string)
	type helperFunc struct {
		file    string
		pkg     string
		name    string
		lineNum int
		line    string
	}
	var addedTestHelpers []helperFunc

	for _, f := range files {
		isConst := isConstantOrCustomCodeTmpl(f.Path)
		isGoTest := isTerraformGoTestFile(f.Path)
		if !isConst && !isGoTest {
			continue
		}

		codeView := newGoCodeView(f, repoFS)
		pkgResolved := false
		pkgName := ""

		for _, h := range f.Hunks {
			codeLines := codeView.hunkCodeLines(h)
			for i, dl := range h.Lines {
				if !dl.Added {
					continue
				}

				m := goTopLevelFuncDeclRe.FindStringSubmatch(codeLines[i])
				if m == nil || m[1] == "init" {
					continue
				}

				if isConst {
					if _, exists := addedConstantFuncs[m[1]]; !exists {
						addedConstantFuncs[m[1]] = f.Path
					}
				}

				if isGoTest && !strings.HasPrefix(m[1], "Test") && !strings.HasPrefix(m[1], "testAcc") {
					if !pkgResolved {
						pkgName = testFilePackageName(f, codeView)
						pkgResolved = true
					}
					addedTestHelpers = append(addedTestHelpers, helperFunc{
						file:    f.Path,
						pkg:     pkgName,
						name:    m[1],
						lineNum: dl.Number,
						line:    dl.Text,
					})
				}
			}
		}
	}

	var findings []Finding
	for _, hf := range addedTestHelpers {
		tmplFile, dup := addedConstantFuncs[hf.name]
		if !dup {
			continue
		}
		var msg string
		switch {
		case strings.HasSuffix(hf.pkg, "_test"):
			msg = fmt.Sprintf("function %q duplicates the helper declared in %s inside external test package %q; export and call the shared helper or move the test into the internal package instead of duplicating it", hf.name, tmplFile, hf.pkg)
		case hf.pkg != "":
			msg = fmt.Sprintf("function %q is already declared in %s and will fail downstream compilation in package %q with a redeclaration error; remove the duplicate from the test file", hf.name, tmplFile, hf.pkg)
		default:
			msg = fmt.Sprintf("function %q is already declared in %s (redeclaration compile error in internal test packages, or duplicate helper copy in external *_test packages); remove the duplicate from the test file", hf.name, tmplFile)
		}
		findings = append(findings, Finding{
			Rule:    duplicateConstantFuncRuleName,
			File:    hf.file,
			LineNum: hf.lineNum,
			Line:    hf.line,
			Message: msg,
		})
	}

	return findings
}

func isConstantOrCustomCodeTmpl(path string) bool {
	if !strings.HasSuffix(path, ".tmpl") {
		return false
	}
	return strings.HasPrefix(path, "mmv1/templates/terraform/constants/") ||
		strings.HasPrefix(path, "mmv1/templates/terraform/custom_code/")
}

func testFilePackageName(f FileDiff, codeView goCodeView) string {
	if codeView.hasFile {
		if pkg := findPackageName(codeView.fileCode); pkg != "" {
			return pkg
		}
	}
	for _, h := range f.Hunks {
		if pkg := findPackageName(codeView.hunkCodeLines(h)); pkg != "" {
			return pkg
		}
	}
	return ""
}

func findPackageName(codeLines []string) string {
	for _, line := range codeLines {
		if m := goPackageNameRe.FindStringSubmatch(line); m != nil {
			return m[1]
		}
	}
	return ""
}
