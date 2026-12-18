package mmv1lint

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

const immutableUpdateTimeoutRuleName = "immutable-update-timeout"

var immutableUpdateTimeoutRule = Rule{
	Name: immutableUpdateTimeoutRuleName,
	Pathspecs: []string{
		"mmv1/products/*.yaml",
		"mmv1/products/*.yml",
	},
	Check: checkImmutableUpdateTimeout,
}

type immutableUpdateTimeoutEntry struct {
	key       string
	fieldPath string
	line      int
}

func checkImmutableUpdateTimeout(files []ChangedFile) ([]Finding, error) {
	var findings []Finding
	for _, f := range files {
		if !isProductYAMLPath(f.Path) || isProductMetadataYAML(f.Path) {
			continue
		}
		if len(bytes.TrimSpace(f.After)) == 0 {
			continue
		}

		afterEntries, err := parseImmutableUpdateTimeouts(f.After)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f.Path, err)
		}
		if len(afterEntries) == 0 {
			continue
		}

		var beforeEntries []immutableUpdateTimeoutEntry
		if len(bytes.TrimSpace(f.Before)) > 0 {
			beforeEntries, err = parseImmutableUpdateTimeouts(f.Before)
			if err != nil {
				return nil, fmt.Errorf("parse %s (before): %w", f.Path, err)
			}
		}

		for _, e := range filterAddedItems(beforeEntries, afterEntries, f.Before, f.After,
			func(e immutableUpdateTimeoutEntry) string { return e.key },
			func(e immutableUpdateTimeoutEntry) int { return e.line },
		) {
			findings = append(findings, Finding{
				Rule:    immutableUpdateTimeoutRuleName,
				File:    f.Path,
				LineNum: e.line,
				Line:    lineAt(f.After, e.line),
				Message: fmt.Sprintf("`%s` has no effect on an `immutable: true` resource without `update_url`, top-level `KeyValueLabels`, or `virtual_fields`; remove it", e.fieldPath),
			})
		}
	}
	return findings, nil
}

func parseImmutableUpdateTimeouts(data []byte) ([]immutableUpdateTimeoutEntry, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var entries []immutableUpdateTimeoutEntry
	for docIdx := 0; ; docIdx++ {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
			continue
		}
		root := unwrapAlias(doc.Content[0])
		if root == nil || root.Kind != yaml.MappingNode {
			continue
		}
		if isYAMLTrue(root, "exclude") || !isYAMLTrue(root, "immutable") {
			continue
		}
		if immutableResourceHasUpdate(root) {
			continue
		}

		docID, ok := mappingScalarField(root, "name")
		if !ok || docID == "" {
			docID = fmt.Sprintf("doc[%d]", docIdx)
		}

		if timeouts := mappingValue(root, "timeouts"); timeouts != nil {
			if um := mappingValue(timeouts, "update_minutes"); um != nil && !isYAMLNull(um) {
				entries = append(entries, immutableUpdateTimeoutEntry{
					key:       docID + ".timeouts.update_minutes",
					fieldPath: "timeouts.update_minutes",
					line:      um.Line,
				})
			}
		}
		if async := mappingValue(root, "async"); async != nil {
			if op := mappingValue(async, "operation"); op != nil {
				if timeouts := mappingValue(op, "timeouts"); timeouts != nil {
					if um := mappingValue(timeouts, "update_minutes"); um != nil && !isYAMLNull(um) {
						entries = append(entries, immutableUpdateTimeoutEntry{
							key:       docID + ".async.operation.timeouts.update_minutes",
							fieldPath: "async.operation.timeouts.update_minutes",
							line:      um.Line,
						})
					}
				}
			}
		}
	}
	return entries, nil
}

// immutableResourceHasUpdate mirrors Resource.Validate's hasUpdate check
// (r.Updatable() || r.RootLabels() || len(r.VirtualFields) > 0) for resources
// with immutable: true.
func immutableResourceHasUpdate(root *yaml.Node) bool {
	if vf := unwrapAlias(mappingValue(root, "virtual_fields")); vf != nil && vf.Kind == yaml.SequenceNode && len(vf.Content) > 0 {
		return true
	}
	for _, section := range []string{"properties", "parameters"} {
		seq := unwrapAlias(mappingValue(root, section))
		if seq == nil || seq.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range seq.Content {
			m := unwrapAlias(item)
			if m == nil || m.Kind != yaml.MappingNode {
				continue
			}
			if t, ok := mappingScalarField(m, "type"); ok && t == "KeyValueLabels" {
				return true
			}
			if hasNestedUpdateURL(m) {
				return true
			}
		}
	}
	return false
}

func hasNestedUpdateURL(node *yaml.Node) bool {
	node = unwrapAlias(node)
	if node == nil {
		return false
	}
	switch node.Kind {
	case yaml.MappingNode:
		if u, ok := mappingScalarField(node, "update_url"); ok && strings.TrimSpace(u) != "" {
			return true
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			switch node.Content[i].Value {
			case "properties", "parameters", "virtual_fields", "item_type", "value_type":
				if hasNestedUpdateURL(node.Content[i+1]) {
					return true
				}
			}
		}
	case yaml.SequenceNode:
		for _, item := range node.Content {
			if hasNestedUpdateURL(item) {
				return true
			}
		}
	}
	return false
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	node = unwrapAlias(node)
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func isYAMLTrue(node *yaml.Node, key string) bool {
	v, ok := mappingScalarField(node, key)
	return ok && strings.EqualFold(strings.TrimSpace(v), "true")
}

func isYAMLNull(node *yaml.Node) bool {
	node = unwrapAlias(node)
	if node == nil {
		return true
	}
	return node.Kind == yaml.ScalarNode && node.Tag == "!!null"
}
