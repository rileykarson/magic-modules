package mmv1lint

import (
	"bytes"
	"regexp"
	"strings"
)

const samplePrimaryResourceIDRuleName = "sample-primary-resource-id"

var unqualifiedPrimaryResourceIDRe = regexp.MustCompile(`\{\{-?\s*\.PrimaryResourceId\s*-?\}\}`)

var samplePrimaryResourceIDRule = Rule{
	Name: samplePrimaryResourceIDRuleName,
	Pathspecs: []string{
		"mmv1/templates/terraform/samples/services/*.tf.tmpl",
	},
	Check: checkSamplePrimaryResourceID,
}

type samplePrimaryResourceIDEntry struct {
	line int
}

func checkSamplePrimaryResourceID(files []ChangedFile) ([]Finding, error) {
	var findings []Finding
	for _, f := range files {
		if !strings.HasPrefix(f.Path, "mmv1/templates/terraform/samples/services/") || !strings.HasSuffix(f.Path, ".tf.tmpl") {
			continue
		}
		if len(bytes.TrimSpace(f.After)) == 0 {
			continue
		}

		afterHits := findUnqualifiedPrimaryResourceIDs(f.After)
		if len(afterHits) == 0 {
			continue
		}

		var beforeHits []samplePrimaryResourceIDEntry
		if len(bytes.TrimSpace(f.Before)) > 0 {
			beforeHits = findUnqualifiedPrimaryResourceIDs(f.Before)
		}

		for _, hit := range filterAddedItems(beforeHits, afterHits, f.Before, f.After,
			func(samplePrimaryResourceIDEntry) string { return "PrimaryResourceId" },
			func(e samplePrimaryResourceIDEntry) int { return e.line },
		) {
			findings = append(findings, Finding{
				Rule:    samplePrimaryResourceIDRuleName,
				File:    f.Path,
				LineNum: hit.line,
				Line:    lineAt(f.After, hit.line),
				Message: "use {{$.PrimaryResourceId}} instead of {{.PrimaryResourceId}} in sample templates",
			})
		}
	}
	return findings, nil
}

func findUnqualifiedPrimaryResourceIDs(src []byte) []samplePrimaryResourceIDEntry {
	var hits []samplePrimaryResourceIDEntry
	lines := strings.Split(string(src), "\n")
	for i, line := range lines {
		if unqualifiedPrimaryResourceIDRe.MatchString(line) {
			hits = append(hits, samplePrimaryResourceIDEntry{line: i + 1})
		}
	}
	return hits
}
