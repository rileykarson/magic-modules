package mmv1lint

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

const redundantBetaMinVersionRuleName = "redundant-beta-min-version"

var redundantBetaMinVersionRule = Rule{
	Name: redundantBetaMinVersionRuleName,
	Pathspecs: []string{
		"mmv1/products/*.yaml",
		"mmv1/products/*.yml",
	},
	Check: checkRedundantBetaMinVersion,
}

type redundantBetaMinVersionEntry struct {
	path string
	line int
}

func checkRedundantBetaMinVersion(files []ChangedFile) ([]Finding, error) {
	var findings []Finding
	for _, f := range files {
		if !isProductYAMLPath(f.Path) || isProductMetadataYAML(f.Path) {
			continue
		}
		if len(bytes.TrimSpace(f.After)) == 0 {
			continue
		}

		afterEntries, err := parseRedundantBetaMinVersion(f.After)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f.Path, err)
		}
		if len(afterEntries) == 0 {
			continue
		}

		var beforeEntries []redundantBetaMinVersionEntry
		if len(bytes.TrimSpace(f.Before)) > 0 {
			beforeEntries, err = parseRedundantBetaMinVersion(f.Before)
			if err != nil {
				return nil, fmt.Errorf("parse %s (before): %w", f.Path, err)
			}
		}

		for _, e := range filterAddedItems(beforeEntries, afterEntries, f.Before, f.After,
			func(e redundantBetaMinVersionEntry) string { return e.path },
			func(e redundantBetaMinVersionEntry) int { return e.line },
		) {
			findings = append(findings, Finding{
				Rule:    redundantBetaMinVersionRuleName,
				File:    f.Path,
				LineNum: e.line,
				Line:    lineAt(f.After, e.line),
				Message: "redundant `min_version: beta` — enclosing resource or ancestor field is already beta-only",
			})
		}
	}
	return findings, nil
}

func isProductMetadataYAML(p string) bool {
	base := path.Base(p)
	return base == "product.yaml" || base == "go_product.yaml"
}

func productYAMLSeqItemPath(parentPath string, item *yaml.Node, idx int) string {
	if name, ok := mappingScalarField(item, "name"); ok {
		return fmt.Sprintf("%s[%s]", parentPath, name)
	}
	return fmt.Sprintf("%s[%d]", parentPath, idx)
}

func parseRedundantBetaMinVersion(data []byte) ([]redundantBetaMinVersionEntry, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var entries []redundantBetaMinVersionEntry
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		walkRedundantBetaMinVersion(&doc, "", false, false, &entries)
	}
	return entries, nil
}

func walkRedundantBetaMinVersion(node *yaml.Node, nodePath string, inField, betaAncestor bool, out *[]redundantBetaMinVersionEntry) {
	node = unwrapAlias(node)
	if node == nil {
		return
	}

	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			walkRedundantBetaMinVersion(child, nodePath, false, false, out)
		}
	case yaml.MappingNode:
		// Inspect min_version before descending so field order does not matter.
		childBeta := betaAncestor
		for i := 0; i+1 < len(node.Content); i += 2 {
			k := node.Content[i]
			v := node.Content[i+1]
			if k.Value != "min_version" {
				continue
			}
			val := unwrapAlias(v)
			if val != nil && val.Kind == yaml.ScalarNode && strings.EqualFold(strings.TrimSpace(val.Value), "beta") {
				if inField && betaAncestor {
					*out = append(*out, redundantBetaMinVersionEntry{
						path: nodePath + ".min_version",
						line: v.Line,
					})
				}
				childBeta = true
			}
		}

		for i := 0; i+1 < len(node.Content); i += 2 {
			k := node.Content[i]
			v := node.Content[i+1]
			childPath := k.Value
			if nodePath != "" {
				childPath = nodePath + "." + k.Value
			}
			switch k.Value {
			case "parameters", "properties", "virtual_fields":
				if nodePath == "" || inField {
					walkRedundantBetaMinVersion(v, childPath, true, childBeta, out)
				}
			case "item_type", "value_type":
				if inField {
					walkRedundantBetaMinVersion(v, childPath, true, childBeta, out)
				}
			}
		}
	case yaml.SequenceNode:
		if !inField {
			return
		}
		for idx, item := range node.Content {
			walkRedundantBetaMinVersion(item, productYAMLSeqItemPath(nodePath, item, idx), true, betaAncestor, out)
		}
	}
}
