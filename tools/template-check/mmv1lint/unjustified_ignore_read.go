package mmv1lint

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

const unjustifiedIgnoreReadRuleName = "unjustified-ignore-read"

// standardLabelAnnotationIgnoreFields lists provider-managed label and
// annotation fields exempted from requiring an explanatory comment in
// ignore_read_extra and ImportStateVerifyIgnore.
var standardLabelAnnotationIgnoreFields = map[string]bool{
	"labels":                           true,
	"terraform_labels":                 true,
	"effective_labels":                 true,
	"annotations":                      true,
	"terraform_annotations":            true,
	"effective_annotations":            true,
	"root_labels":                      true,
	"metadata.0.labels":                true,
	"metadata.0.terraform_labels":      true,
	"metadata.0.effective_labels":      true,
	"metadata.0.annotations":           true,
	"metadata.0.effective_annotations": true,
}

var unjustifiedIgnoreReadRule = Rule{
	Name: unjustifiedIgnoreReadRuleName,
	Pathspecs: []string{
		"mmv1/products/*.yaml",
		"mmv1/products/*.yml",
	},
	Check: checkUnjustifiedIgnoreRead,
}

type ignoreReadEntry struct {
	path      string
	kind      string // "ignore_read" or "ignore_read_extra"
	value     string
	line      int
	justified bool
}

type ignoreReadKey struct {
	path  string
	kind  string
	value string
}

func checkUnjustifiedIgnoreRead(files []ChangedFile) ([]Finding, error) {
	var findings []Finding
	for _, f := range files {
		if !isProductYAMLPath(f.Path) {
			continue
		}
		if len(bytes.TrimSpace(f.After)) == 0 {
			continue
		}

		afterEntries, err := parseIgnoreReadEntries(f.After)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f.Path, err)
		}
		if len(afterEntries) == 0 {
			continue
		}

		var beforeEntries []ignoreReadEntry
		if len(bytes.TrimSpace(f.Before)) > 0 {
			beforeEntries, err = parseIgnoreReadEntries(f.Before)
			if err != nil {
				return nil, fmt.Errorf("parse %s (before): %w", f.Path, err)
			}
		}

		for _, e := range filterAddedItems(beforeEntries, afterEntries, f.Before, f.After,
			func(e ignoreReadEntry) ignoreReadKey {
				return ignoreReadKey{path: e.path, kind: e.kind, value: e.value}
			},
			func(e ignoreReadEntry) int { return e.line },
		) {
			if e.justified {
				continue
			}
			var msg string
			if e.kind == "ignore_read" {
				msg = "`ignore_read: true` requires an adjacent `#` comment justifying the API behavior that requires ignoring reads"
			} else {
				msg = fmt.Sprintf("`ignore_read_extra` entry %q requires an adjacent `#` comment justifying the API behavior that requires ignoring reads", e.value)
			}
			findings = append(findings, Finding{
				Rule:    unjustifiedIgnoreReadRuleName,
				File:    f.Path,
				LineNum: e.line,
				Line:    lineAt(f.After, e.line),
				Message: msg,
			})
		}
	}
	return findings, nil
}

func parseIgnoreReadEntries(data []byte) ([]ignoreReadEntry, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var entries []ignoreReadEntry
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		walkIgnoreRead(&doc, "", nil, nil, &entries)
	}
	return entries, nil
}

func walkIgnoreRead(node *yaml.Node, path string, fieldNode, sampleNode *yaml.Node, out *[]ignoreReadEntry) {
	node = unwrapAlias(node)
	if node == nil {
		return
	}

	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			walkIgnoreRead(child, path, nil, nil, out)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			k := node.Content[i]
			v := node.Content[i+1]

			keyName := k.Value
			if path == "" && keyName == "examples" {
				// Normalize legacy top-level examples: to samples: so migrations do not re-flag.
				keyName = "samples"
			}
			childPath := keyName
			if path != "" {
				childPath = path + "." + keyName
			}

			switch k.Value {
			case "ignore_read":
				val := unwrapAlias(v)
				if val != nil && val.Kind == yaml.ScalarNode && strings.EqualFold(strings.TrimSpace(val.Value), "true") {
					*out = append(*out, ignoreReadEntry{
						path:      childPath,
						kind:      "ignore_read",
						value:     "true",
						line:      v.Line,
						justified: isYAMLSkipJustified(k, v, fieldNode),
					})
				}
				continue
			case "ignore_read_extra":
				seq := unwrapAlias(v)
				if seq != nil && seq.Kind == yaml.SequenceNode {
					containerJustified := isYAMLSkipJustified(k, v, sampleNode)
					for _, item := range seq.Content {
						scalar := unwrapAlias(item)
						if scalar == nil || scalar.Kind != yaml.ScalarNode || scalar.ShortTag() == "!!null" {
							continue
						}
						val := strings.TrimSpace(scalar.Value)
						if val == "" || standardLabelAnnotationIgnoreFields[val] {
							continue
						}
						justified := containerJustified || isYAMLSkipJustified(item, item, nil)
						*out = append(*out, ignoreReadEntry{
							path:      childPath,
							kind:      "ignore_read_extra",
							value:     val,
							line:      item.Line,
							justified: justified,
						})
					}
				}
				continue
			}

			if path == "" && keyName == "samples" {
				seq := unwrapAlias(v)
				if seq != nil && seq.Kind == yaml.SequenceNode {
					for idx, item := range seq.Content {
						walkIgnoreRead(item, ignoreReadSeqItemPath("samples", item, idx), nil, item, out)
					}
				}
				continue
			}

			if (path == "" || fieldNode != nil) && (k.Value == "properties" || k.Value == "parameters" || k.Value == "virtual_fields") {
				seq := unwrapAlias(v)
				if seq != nil && seq.Kind == yaml.SequenceNode {
					for idx, item := range seq.Content {
						walkIgnoreRead(item, ignoreReadSeqItemPath(childPath, item, idx), item, nil, out)
					}
				}
				continue
			}

			if fieldNode != nil && (k.Value == "item_type" || k.Value == "value_type") {
				walkIgnoreRead(v, childPath, v, nil, out)
				continue
			}

			walkIgnoreRead(v, childPath, nil, sampleNode, out)
		}
	case yaml.SequenceNode:
		for idx, item := range node.Content {
			walkIgnoreRead(item, ignoreReadSeqItemPath(path, item, idx), nil, sampleNode, out)
		}
	}
}

func ignoreReadSeqItemPath(parentPath string, item *yaml.Node, idx int) string {
	if name, ok := mappingScalarField(item, "name"); ok {
		return fmt.Sprintf("%s[%s]", parentPath, name)
	}
	return fmt.Sprintf("%s[%d]", parentPath, idx)
}
