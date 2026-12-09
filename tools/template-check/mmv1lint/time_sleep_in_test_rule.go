package mmv1lint

import (
	"io/fs"
	"regexp"
	"strings"
)

const timeSleepInTestRuleName = "time-sleep-in-test"

var goTimeSleepRe = regexp.MustCompile(`\btime\.Sleep\s*\(`)

var timeSleepInTestRule = Rule{
	Name: timeSleepInTestRuleName,
	Pathspecs: []string{
		"mmv1/third_party/terraform/services/*_test.go",
		"mmv1/third_party/terraform/services/*_test.go.tmpl",
		"mmv1/templates/terraform/custom_check_destroy/*.tmpl",
		"mmv1/templates/terraform/test_check_destroy/*.tmpl",
		"mmv1/templates/terraform/test_constants/*.tmpl",
	},
	Check: checkTimeSleepInTest,
}

func checkTimeSleepInTest(files []FileDiff, repoFS fs.FS) []Finding {
	var findings []Finding
	for _, f := range files {
		if !isTimeSleepCheckedFile(f.Path) {
			continue
		}

		codeView := newGoCodeView(f, repoFS)
		for _, h := range f.Hunks {
			codeLines := codeView.hunkCodeLines(h)
			for i, dl := range h.Lines {
				if !dl.Added {
					continue
				}
				if goTimeSleepRe.MatchString(codeLines[i]) {
					findings = append(findings, Finding{
						Rule:    timeSleepInTestRuleName,
						File:    f.Path,
						LineNum: dl.Number,
						Line:    dl.Text,
						Message: "use `acctest.Sleep` or `acctest.SleepTestCheckFunc` instead of `time.Sleep` so tests remain VCR-safe",
					})
				}
			}
		}
	}
	return findings
}

func isTimeSleepCheckedFile(path string) bool {
	if strings.HasPrefix(path, "mmv1/third_party/terraform/services/") &&
		(strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_test.go.tmpl")) {
		return true
	}
	if !strings.HasSuffix(path, ".tmpl") {
		return false
	}
	return strings.HasPrefix(path, "mmv1/templates/terraform/custom_check_destroy/") ||
		strings.HasPrefix(path, "mmv1/templates/terraform/test_check_destroy/") ||
		strings.HasPrefix(path, "mmv1/templates/terraform/test_constants/")
}
