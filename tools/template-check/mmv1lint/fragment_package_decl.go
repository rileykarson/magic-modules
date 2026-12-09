package mmv1lint

import (
	"io/fs"
	"regexp"
	"strings"
)

const (
	fragmentPackageDeclRuleName = "fragment-package-decl"
	terraformTemplatesPrefix    = "mmv1/templates/terraform/"
)

var goPackageDeclRe = regexp.MustCompile(`^\s*package\s+[A-Za-z_]\w*\b`)

var fragmentPackageDeclRule = Rule{
	Name: fragmentPackageDeclRuleName,
	Pathspecs: []string{
		"mmv1/templates/terraform/*.tmpl",
	},
	Check: checkFragmentPackageDecl,
}

func checkFragmentPackageDecl(files []FileDiff, repoFS fs.FS) []Finding {
	var findings []Finding
	for _, f := range files {
		if !isInjectedGoFragmentTmpl(f.Path) {
			continue
		}

		codeView := newGoCodeView(f, repoFS)
		for _, h := range f.Hunks {
			codeLines := codeView.hunkCodeLines(h)
			for i, dl := range h.Lines {
				if !dl.Added {
					continue
				}
				if goPackageDeclRe.MatchString(codeLines[i]) {
					findings = append(findings, Finding{
						Rule:    fragmentPackageDeclRuleName,
						File:    f.Path,
						LineNum: dl.Number,
						Line:    dl.Text,
						Message: "injected Go template fragments are embedded inside generated resource files and must not contain a `package` declaration",
					})
				}
			}
		}
	}
	return findings
}

func isInjectedGoFragmentTmpl(path string) bool {
	if !strings.HasPrefix(path, terraformTemplatesPrefix) || !strings.HasSuffix(path, ".tmpl") {
		return false
	}
	rel := strings.TrimPrefix(path, terraformTemplatesPrefix)
	if !strings.Contains(rel, "/") {
		return false
	}
	if strings.HasPrefix(rel, "examples/") ||
		strings.HasPrefix(rel, "samples/") ||
		strings.HasPrefix(rel, "iam/example_config_body/") {
		return false
	}
	return true
}
