package rules

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	acronymBoundaryRe = regexp.MustCompile(`([A-Z]+)([A-Z][a-z])`)
	wordBoundaryRe    = regexp.MustCompile(`([a-z\d])([A-Z])`)
)

// toSnakeCase converts camelCase/PascalCase MMv1 YAML field names to Terraform
// snake_case names, matching mmv1/google.Underscore.
func toSnakeCase(source string) string {
	tmp := acronymBoundaryRe.ReplaceAllString(source, "${1}_${2}")
	tmp = wordBoundaryRe.ReplaceAllString(tmp, "${1}_${2}")
	tmp = strings.ReplaceAll(tmp, "-", "_")
	tmp = strings.ReplaceAll(tmp, ".", "_")
	return strings.ToLower(tmp)
}

type yamlPropNode struct {
	keyCol       int
	name         string
	flatten      bool
	ignoreRead   bool
	urlParamOnly bool
	sensitive    bool
	writeOnly    bool
	inParams     bool
	inVirtual    bool
	description  strings.Builder
	ignoreLines  []int // 1-based line numbers where ignore_read: true appears on this node
	parent       *yamlPropNode
	children     []*yamlPropNode
}

func (n *yamlPropNode) isExemptOnImport() bool {
	return n.ignoreRead || n.urlParamOnly || n.sensitive || n.writeOnly || n.inParams || n.inVirtual
}

// parseYAMLPropTree builds a lightweight property tree from an MMv1 product YAML
// (full file or diff hunk lines), ignoring block scalar contents and non-schema
// top-level sections such as samples and custom_code.
func parseYAMLPropTree(lines []string) (roots []*yamlPropNode, byIgnoreLine map[int]*yamlPropNode) {
	byIgnoreLine = make(map[int]*yamlPropNode)

	// Default to "properties" so partial hunks without a top-level header still parse.
	topSection := "properties"
	var stack []*yamlPropNode

	inBlockScalar := false
	blockScalarIndent := -1
	var descTarget *yamlPropNode

	for idx, raw := range lines {
		lineNum := idx + 1
		trimmed := strings.TrimSpace(raw)

		if inBlockScalar {
			if trimmed == "" {
				if descTarget != nil {
					descTarget.description.WriteByte('\n')
				}
				continue
			}
			indent := countLeadingSpaces(raw)
			if indent > blockScalarIndent {
				if descTarget != nil {
					descTarget.description.WriteString(trimmed)
					descTarget.description.WriteByte(' ')
				}
				continue
			}
			inBlockScalar = false
			blockScalarIndent = -1
			descTarget = nil
		}

		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		indent := countLeadingSpaces(raw)

		// Track top-level sections at column 0.
		if indent == 0 && !strings.HasPrefix(trimmed, "-") {
			if k, v, ok := splitYAMLKeyVal(trimmed); ok {
				topSection = k
				stack = nil
				if isYAMLBlockScalarStart(v) {
					inBlockScalar = true
					blockScalarIndent = 0
				}
				continue
			}
		}

		if topSection != "properties" && topSection != "parameters" && topSection != "virtual_fields" {
			continue
		}

		isItem := strings.HasPrefix(trimmed, "- ") || trimmed == "-"
		var keyCol int
		var kv string
		if isItem {
			afterDash := strings.TrimPrefix(trimmed, "-")
			extraSpaces := countLeadingSpaces(afterDash)
			keyCol = indent + 1 + extraSpaces
			kv = strings.TrimSpace(afterDash)

			for len(stack) > 0 && stack[len(stack)-1].keyCol >= keyCol {
				stack = stack[:len(stack)-1]
			}
			node := &yamlPropNode{
				keyCol:    keyCol,
				inParams:  topSection == "parameters",
				inVirtual: topSection == "virtual_fields",
			}
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				node.parent = parent
				parent.children = append(parent.children, node)
			} else {
				roots = append(roots, node)
			}
			stack = append(stack, node)
		} else {
			keyCol = indent
			kv = trimmed
			for len(stack) > 0 && stack[len(stack)-1].keyCol > keyCol {
				stack = stack[:len(stack)-1]
			}
		}

		k, v, ok := splitYAMLKeyVal(kv)
		if !ok {
			continue
		}

		var cur *yamlPropNode
		if len(stack) > 0 && stack[len(stack)-1].keyCol == keyCol {
			cur = stack[len(stack)-1]
		}

		if isYAMLBlockScalarStart(v) {
			inBlockScalar = true
			blockScalarIndent = keyCol
			if k == "description" && cur != nil {
				descTarget = cur
			}
			continue
		}

		if cur == nil {
			continue
		}

		val := unquoteYAMLScalar(stripYAMLComment(v))
		switch k {
		case "name":
			if cur.name == "" && val != "" {
				cur.name = toSnakeCase(val)
			}
		case "flatten_object":
			if val == "true" {
				cur.flatten = true
			}
		case "ignore_read":
			if val == "true" {
				cur.ignoreRead = true
				cur.ignoreLines = append(cur.ignoreLines, lineNum)
				byIgnoreLine[lineNum] = cur
			}
		case "url_param_only":
			if val == "true" {
				cur.urlParamOnly = true
			}
		case "sensitive":
			if val == "true" {
				cur.sensitive = true
			}
		case "write_only":
			if val == "true" {
				cur.writeOnly = true
			}
		case "description":
			if val != "" {
				cur.description.WriteString(val)
				cur.description.WriteByte(' ')
			}
		}
	}

	return roots, byIgnoreLine
}

// collectYAMLExemptPaths walks a parsed property tree and records every
// normalized Terraform dotted field path (e.g. "region", "oidc.client_secret")
// that is exempt on import (ignore_read, url_param_only, write_only, sensitive,
// parameters, or virtual_fields).
func collectYAMLExemptPaths(roots []*yamlPropNode, out map[string]bool) {
	var walk func(node *yamlPropNode, prefix []string, inheritedExempt bool)
	walk = func(node *yamlPropNode, prefix []string, inheritedExempt bool) {
		exempt := inheritedExempt || node.isExemptOnImport()
		nextPrefix := prefix
		if !node.flatten && node.name != "" {
			nextPrefix = append(append([]string(nil), prefix...), node.name)
		}
		if exempt && len(nextPrefix) > 0 {
			out[strings.Join(nextPrefix, ".")] = true
		}
		for _, child := range node.children {
			walk(child, nextPrefix, exempt)
		}
	}
	for _, r := range roots {
		walk(r, nil, false)
	}
}

func collectYAMLExemptPathsFromFile(path string, out map[string]bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	roots, _ := parseYAMLPropTree(strings.Split(string(raw), "\n"))
	collectYAMLExemptPaths(roots, out)
}

func findProductDir(repoDir, service string, serviceToDir map[string]string) string {
	if repoDir == "" || service == "" {
		return ""
	}
	direct := filepath.Join(repoDir, "mmv1", "products", service)
	if info, err := os.Stat(direct); err == nil && info.IsDir() {
		return direct
	}
	svcNorm := strings.ToLower(strings.ReplaceAll(service, "_", ""))
	if dir, ok := serviceToDir[svcNorm]; ok {
		return dir
	}

	// Lazily index mmv1/products/*/product.yaml once per run for services whose
	// Go directory name differs from their MMv1 product directory (e.g.
	// services/saasruntime -> products/saasservicemgmt).
	if len(serviceToDir) == 0 {
		productsRoot := filepath.Join(repoDir, "mmv1", "products")
		entries, err := os.ReadDir(productsRoot)
		if err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				pdir := filepath.Join(productsRoot, e.Name())
				raw, err := os.ReadFile(filepath.Join(pdir, "product.yaml"))
				if err != nil {
					continue
				}
				for _, line := range strings.Split(string(raw), "\n") {
					if countLeadingSpaces(line) != 0 {
						continue
					}
					k, v, ok := splitYAMLKeyVal(strings.TrimSpace(line))
					if ok && k == "name" {
						name := strings.ToLower(strings.ReplaceAll(unquoteYAMLScalar(stripYAMLComment(v)), "_", ""))
						if name != "" {
							serviceToDir[name] = pdir
						}
						break
					}
				}
			}
		}
	}
	return serviceToDir[svcNorm]
}

func findMatchingResourceYAMLs(repoDir, service, testFilePath, resourceType string, serviceToDir map[string]string) []string {
	prodDir := findProductDir(repoDir, service, serviceToDir)
	if prodDir == "" {
		return nil
	}
	entries, err := os.ReadDir(prodDir)
	if err != nil {
		return nil
	}

	var allYAMLs []string
	type yamlEntry struct {
		path string
		norm string
	}
	var candidates []yamlEntry
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml") {
			continue
		}
		if name == "product.yaml" || name == "product.yml" {
			continue
		}
		full := filepath.Join(prodDir, name)
		allYAMLs = append(allYAMLs, full)
		stem := strings.TrimSuffix(strings.TrimSuffix(name, ".yaml"), ".yml")
		candidates = append(candidates, yamlEntry{
			path: full,
			norm: strings.ToLower(strings.ReplaceAll(stem, "_", "")),
		})
	}

	svcNorm := strings.ToLower(strings.ReplaceAll(service, "_", ""))
	prodNorm := strings.ToLower(strings.ReplaceAll(filepath.Base(prodDir), "_", ""))

	matchStem := func(rawStem string) []string {
		if rawStem == "" {
			return nil
		}
		norm := strings.ToLower(strings.ReplaceAll(rawStem, "_", ""))
		resNorm := strings.TrimPrefix(norm, svcNorm)
		if resNorm == norm && prodNorm != "" {
			resNorm = strings.TrimPrefix(norm, prodNorm)
		}
		if resNorm == "" {
			return nil
		}
		for _, c := range candidates {
			if c.norm == resNorm {
				return []string{c.path}
			}
		}
		bestPath := ""
		bestLen := 0
		for _, c := range candidates {
			if c.norm != "" && strings.HasPrefix(resNorm, c.norm) && len(c.norm) > bestLen {
				bestPath = c.path
				bestLen = len(c.norm)
			}
		}
		if bestPath != "" {
			return []string{bestPath}
		}
		return nil
	}

	// Prefer the explicit ResourceName from the TestStep (e.g.
	// "google_ces_app_version" -> AppVersion.yaml), since a single test file
	// often tests related sub-resources.
	if resourceType != "" {
		resStem := strings.TrimPrefix(resourceType, "google_")
		if matched := matchStem(resStem); len(matched) > 0 {
			return matched
		}
	}

	// Fall back to matching from the test file name:
	// e.g. resource_vertex_ai_endpoint_test.go -> service "vertexai", stem "endpoint" -> Endpoint.yaml.
	base := filepath.Base(testFilePath)
	base = strings.TrimSuffix(base, ".tmpl")
	base = strings.TrimSuffix(base, "_test.go")
	base = strings.TrimPrefix(base, "resource_")
	base = strings.TrimPrefix(base, "data_source_")
	if matched := matchStem(base); len(matched) > 0 {
		return matched
	}

	return allYAMLs
}

func countLeadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func splitYAMLKeyVal(s string) (key, val string, ok bool) {
	idx := strings.IndexByte(s, ':')
	if idx <= 0 {
		return "", "", false
	}
	// Ensure ':' is followed by end-of-line or whitespace (not a URL like https://).
	if idx+1 < len(s) && s[idx+1] != ' ' && s[idx+1] != '\t' {
		return "", "", false
	}
	key = strings.TrimSpace(s[:idx])
	if key == "" || strings.ContainsAny(key, " \t'\"") {
		return "", "", false
	}
	val = strings.TrimSpace(s[idx+1:])
	return key, val, true
}

func isYAMLBlockScalarStart(val string) bool {
	if val == "" {
		return false
	}
	c := val[0]
	if c != '|' && c != '>' {
		return false
	}
	rest := strings.TrimSpace(stripYAMLComment(val[1:]))
	for _, r := range rest {
		if r != '-' && r != '+' && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func stripYAMLComment(val string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(val); i++ {
		switch val[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble && (i == 0 || val[i-1] == ' ' || val[i-1] == '\t') {
				return strings.TrimSpace(val[:i])
			}
		}
	}
	return strings.TrimSpace(val)
}

func unquoteYAMLScalar(val string) string {
	val = strings.TrimSpace(val)
	if len(val) >= 2 {
		if (val[0] == '\'' && val[len(val)-1] == '\'') || (val[0] == '"' && val[len(val)-1] == '"') {
			return val[1 : len(val)-1]
		}
	}
	return val
}
