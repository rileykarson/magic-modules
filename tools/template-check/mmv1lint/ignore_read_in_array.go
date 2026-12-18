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

const ignoreReadInArrayRuleName = "ignore-read-in-array"

var ignoreReadInArrayRule = Rule{
	Name: ignoreReadInArrayRuleName,
	Pathspecs: []string{
		"mmv1/products/*.yaml",
		"mmv1/products/*.yml",
	},
	Check: checkIgnoreReadInArray,
}

type ignoreReadInArrayEntry struct {
	path string
	line int
}

func checkIgnoreReadInArray(files []ChangedFile) ([]Finding, error) {
	var findings []Finding
	for _, f := range files {
		if !isProductYAMLPath(f.Path) || isProductMetadataYAML(f.Path) {
			continue
		}
		if len(bytes.TrimSpace(f.After)) == 0 {
			continue
		}

		afterEntries, err := parseIgnoreReadInArray(f.After)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f.Path, err)
		}
		if len(afterEntries) == 0 {
			continue
		}

		var beforeEntries []ignoreReadInArrayEntry
		if len(bytes.TrimSpace(f.Before)) > 0 {
			beforeEntries, err = parseIgnoreReadInArray(f.Before)
			if err != nil {
				return nil, fmt.Errorf("parse %s (before): %w", f.Path, err)
			}
		}

		for _, e := range filterAddedItems(beforeEntries, afterEntries, f.Before, f.After,
			func(e ignoreReadInArrayEntry) string { return e.path },
			func(e ignoreReadInArrayEntry) int { return e.line },
		) {
			findings = append(findings, Finding{
				Rule:    ignoreReadInArrayRuleName,
				File:    f.Path,
				LineNum: e.line,
				Line:    lineAt(f.After, e.line),
				Message: "`ignore_read: true` is not supported inside an Array of NestedObject (tpg#23630)",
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

func parseIgnoreReadInArray(data []byte) ([]ignoreReadInArrayEntry, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var entries []ignoreReadInArrayEntry
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		walkIgnoreReadInArray(&doc, "", false, false, &entries)
	}
	return entries, nil
}

func walkIgnoreReadInArray(node *yaml.Node, nodePath string, inField, inArrayOfObject bool, out *[]ignoreReadInArrayEntry) {
	node = unwrapAlias(node)
	if node == nil {
		return
	}

	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			walkIgnoreReadInArray(child, nodePath, false, false, out)
		}
	case yaml.MappingNode:
		fieldType, _ := mappingScalarField(node, "type")
		for i := 0; i+1 < len(node.Content); i += 2 {
			k := node.Content[i]
			v := node.Content[i+1]
			childPath := k.Value
			if nodePath != "" {
				childPath = nodePath + "." + k.Value
			}
			switch k.Value {
			case "ignore_read":
				if !inArrayOfObject {
					continue
				}
				val := unwrapAlias(v)
				if val != nil && val.Kind == yaml.ScalarNode && strings.EqualFold(strings.TrimSpace(val.Value), "true") {
					*out = append(*out, ignoreReadInArrayEntry{
						path: childPath,
						line: v.Line,
					})
				}
			case "parameters", "properties", "virtual_fields":
				if nodePath == "" || inField {
					walkIgnoreReadInArray(v, childPath, true, inArrayOfObject, out)
				}
			case "item_type":
				if !inField {
					continue
				}
				itemType, _ := mappingScalarField(v, "type")
				nextInArrayOfObject := inArrayOfObject || (fieldType == "Array" && itemType == "NestedObject")
				walkIgnoreReadInArray(v, childPath, true, nextInArrayOfObject, out)
			case "value_type":
				if inField {
					walkIgnoreReadInArray(v, childPath, true, inArrayOfObject, out)
				}
			}
		}
	case yaml.SequenceNode:
		if !inField {
			return
		}
		for idx, item := range node.Content {
			walkIgnoreReadInArray(item, productYAMLSeqItemPath(nodePath, item, idx), true, inArrayOfObject, out)
		}
	}
}
