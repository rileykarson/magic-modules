package mmv1lint

import (
	"regexp"
	"strings"
)

const sampleProviderVersionRuleName = "sample-provider-version"

var sampleProviderVersionRule = Rule{
	Name: sampleProviderVersionRuleName,
	Pathspecs: []string{
		"mmv1/templates/terraform/samples/*.tf.tmpl",
		"mmv1/templates/terraform/examples/*.tf.tmpl",
	},
	Check: checkSampleProviderVersion,
}

var (
	// Matches manual `provider = google-beta` (or nightly/private/internal, quoted or aliased).
	sampleProviderAttrRe = regexp.MustCompile(`^[ \t]*provider[ \t]*=[ \t]*"?google-(?:beta|nightly|private|internal)(?:\.[a-zA-Z0-9_-]+)?"?[ \t]*(?:#.*)?$`)
	// Matches manual `provider "google-beta" {` (or nightly/private/internal) blocks.
	sampleProviderBlockRe = regexp.MustCompile(`^[ \t]*provider[ \t]+"google-(?:beta|nightly|private|internal)"`)
)

type sampleProviderHit struct {
	lineNum int
	line    string
	isBlock bool
}

type sampleProviderKey struct {
	trimmed string
}

func checkSampleProviderVersion(files []ChangedFile) ([]Finding, error) {
	var findings []Finding
	for _, f := range files {
		if !isSampleTemplatePath(f.Path) {
			continue
		}
		afterHits := findSampleProviderHits(f.After)
		if len(afterHits) == 0 {
			continue
		}
		beforeHits := findSampleProviderHits(f.Before)

		for _, hit := range filterAddedItems(beforeHits, afterHits, f.Before, f.After,
			func(h sampleProviderHit) sampleProviderKey {
				return sampleProviderKey{trimmed: strings.TrimSpace(h.line)}
			},
			func(h sampleProviderHit) int { return h.lineNum },
		) {
			msg := "omit manual `provider = google-<version>` in sample templates; MMv1 infers provider versions from resource/field schemas and injects `provider = google-<version>` into generated docs/OiCS automatically"
			if hit.isBlock {
				msg = "do not declare `provider \"google-<version>\"` blocks in sample templates; use `provider \"google\"` if provider configuration is needed (MMv1 rewrites it for non-GA docs automatically)"
			}
			findings = append(findings, Finding{
				Rule:    sampleProviderVersionRuleName,
				File:    f.Path,
				LineNum: hit.lineNum,
				Line:    hit.line,
				Message: msg,
			})
		}
	}
	return findings, nil
}

func isSampleTemplatePath(p string) bool {
	if !strings.HasSuffix(p, ".tf.tmpl") {
		return false
	}
	return strings.HasPrefix(p, "mmv1/templates/terraform/samples/") ||
		strings.HasPrefix(p, "mmv1/templates/terraform/examples/")
}

func findSampleProviderHits(src []byte) []sampleProviderHit {
	if len(src) == 0 {
		return nil
	}
	lines := strings.Split(string(src), "\n")
	var hits []sampleProviderHit
	for i, line := range lines {
		switch {
		case sampleProviderAttrRe.MatchString(line):
			hits = append(hits, sampleProviderHit{lineNum: i + 1, line: line, isBlock: false})
		case sampleProviderBlockRe.MatchString(line):
			hits = append(hits, sampleProviderHit{lineNum: i + 1, line: line, isBlock: true})
		}
	}
	return hits
}
