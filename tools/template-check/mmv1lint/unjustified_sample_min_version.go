package mmv1lint

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

const unjustifiedSampleMinVersionRuleName = "unjustified-sample-min-version"

var unjustifiedSampleMinVersionRule = Rule{
	Name: unjustifiedSampleMinVersionRuleName,
	Pathspecs: []string{
		"mmv1/products/*.yaml",
		"mmv1/products/*.yml",
	},
	Check: checkUnjustifiedSampleMinVersion,
}

type sampleMinVersionEntry struct {
	path      string
	value     string
	line      int
	justified bool
}

type sampleMinVersionKey struct {
	path  string
	value string
}

func checkUnjustifiedSampleMinVersion(files []ChangedFile) ([]Finding, error) {
	var findings []Finding
	for _, f := range files {
		if !isProductYAMLPath(f.Path) {
			continue
		}
		if len(bytes.TrimSpace(f.After)) == 0 {
			continue
		}

		afterEntries, err := parseSampleMinVersionEntries(f.After)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f.Path, err)
		}
		if len(afterEntries) == 0 {
			continue
		}

		var beforeEntries []sampleMinVersionEntry
		if len(bytes.TrimSpace(f.Before)) > 0 {
			beforeEntries, err = parseSampleMinVersionEntries(f.Before)
			if err != nil {
				return nil, fmt.Errorf("parse %s (before): %w", f.Path, err)
			}
		}

		afterLines := strings.Split(string(f.After), "\n")
		for _, e := range filterAddedItems(beforeEntries, afterEntries, f.Before, f.After,
			func(e sampleMinVersionEntry) sampleMinVersionKey {
				return sampleMinVersionKey{path: e.path, value: e.value}
			},
			func(e sampleMinVersionEntry) int { return e.line },
		) {
			if e.justified {
				continue
			}
			lineText := ""
			if e.line > 0 && e.line <= len(afterLines) {
				lineText = afterLines[e.line-1]
			}
			findings = append(findings, Finding{
				Rule:    unjustifiedSampleMinVersionRuleName,
				File:    f.Path,
				LineNum: e.line,
				Line:    lineText,
				Message: "explicit `min_version` on a sample or step is inferred automatically from schemas; omit it unless required for non-schema API behavior, in which case add an adjacent `#` comment explaining why",
			})
		}
	}
	return findings, nil
}

func parseSampleMinVersionEntries(data []byte) ([]sampleMinVersionEntry, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var entries []sampleMinVersionEntry
	if len(doc.Content) == 0 {
		return nil, nil
	}
	root := unwrapAlias(doc.Content[0])
	if root == nil || root.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k := root.Content[i]
		v := unwrapAlias(root.Content[i+1])
		if k.Value != "samples" && k.Value != "examples" {
			continue
		}
		if v == nil || v.Kind != yaml.SequenceNode {
			continue
		}
		for idx, item := range v.Content {
			samplePath := fmt.Sprintf("samples[%d]", idx)
			if name, ok := mappingScalarField(item, "name"); ok {
				samplePath = fmt.Sprintf("samples[%s]", name)
			}
			collectSampleMinVersion(item, samplePath, item, &entries)
		}
	}
	return entries, nil
}

func collectSampleMinVersion(node *yaml.Node, path string, sampleNode *yaml.Node, out *[]sampleMinVersionEntry) {
	m := unwrapAlias(node)
	if m == nil || m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		v := unwrapAlias(m.Content[i+1])
		if k.Value == "min_version" {
			if v != nil && v.Kind == yaml.ScalarNode && strings.TrimSpace(v.Value) != "" {
				*out = append(*out, sampleMinVersionEntry{
					path:      path,
					value:     strings.TrimSpace(v.Value),
					line:      v.Line,
					justified: isYAMLSkipJustified(k, v, sampleNode),
				})
			}
			continue
		}
		if k.Value == "steps" && v != nil && v.Kind == yaml.SequenceNode {
			for sIdx, st := range v.Content {
				stepPath := fmt.Sprintf("%s.steps[%d]", path, sIdx)
				if name, ok := mappingScalarField(st, "name"); ok {
					stepPath = fmt.Sprintf("%s.steps[%s]", path, name)
				}
				collectSampleMinVersion(st, stepPath, st, out)
			}
		}
	}
}
