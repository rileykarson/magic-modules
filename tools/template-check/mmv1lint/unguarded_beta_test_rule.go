package mmv1lint

import (
	"io/fs"
	"regexp"
	"strings"
)

const unguardedBetaTestRuleName = "unguarded-beta-test"

var betaTestRefRe = regexp.MustCompile(`\bprovider\s*=\s*(?:"google-beta"|google-beta\b)|\bprovider\s+"google-beta"|\bProtoV5ProviderBetaFactories\b`)

var unguardedBetaTestRule = Rule{
	Name: unguardedBetaTestRuleName,
	Pathspecs: []string{
		"mmv1/third_party/terraform/services/*_test.go",
	},
	Check: checkUnguardedBetaTest,
}

func checkUnguardedBetaTest(files []FileDiff, repoFS fs.FS) []Finding {
	var findings []Finding
	for _, f := range files {
		if !isTerraformPlainServiceGoTestFile(f.Path) {
			continue
		}

		codeView := newGoCodeView(f, repoFS)
		for _, h := range f.Hunks {
			codeLines := codeView.hunkCodeLines(h)
			for i, dl := range h.Lines {
				if !dl.Added {
					continue
				}
				cleaned := stripHCLComments(codeLines[i])
				if betaTestRefRe.MatchString(cleaned) {
					findings = append(findings, Finding{
						Rule:    unguardedBetaTestRuleName,
						File:    f.Path,
						LineNum: dl.Number,
						Line:    dl.Text,
						Message: "non-template `*_test.go` references `google-beta`; rename to `*_test.go.tmpl` and guard with `{{ if ne $.TargetVersionName \"ga\" }}`",
					})
				}
			}
		}
	}
	return findings
}

func isTerraformPlainServiceGoTestFile(path string) bool {
	return strings.HasPrefix(path, "mmv1/third_party/terraform/services/") && strings.HasSuffix(path, "_test.go")
}

// stripHCLComments strips HCL `# ...` and `// ...` comments outside quotes on a single line
// (needed because Go raw backtick strings preserve embedded HCL verbatim during Go comment stripping).
func stripHCLComments(line string) string {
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
		case '#':
			return line[:i]
		case '/':
			if i+1 < len(line) && line[i+1] == '/' {
				return line[:i]
			}
		}
	}
	return line
}
