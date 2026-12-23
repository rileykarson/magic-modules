package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// TraceFile is written by the local VCR identity-import trace hook on passing tests.
type TraceFile struct {
	TestName       string `json:"test_name"`
	CloneIndices   []int  `json:"clone_indices"`
	TotalExtraGETs int    `json:"total_extra_gets"`
}

// AuditReport summarizes verification of an augmented cassette pair against its baseline.
type AuditReport struct {
	OldTest             string `json:"old_test"`
	NewTest             string `json:"new_test"`
	SeedSHA256          string `json:"seed_sha256"`
	OldYAMLSHA256       string `json:"old_yaml_sha256"`
	NewYAMLSHA256       string `json:"new_yaml_sha256"`
	OldInteractionCount int    `json:"old_interaction_count"`
	NewInteractionCount int    `json:"new_interaction_count"`
	ClonedGETCount      int    `json:"cloned_get_count"`
	ClonedIndices       []int  `json:"cloned_indices"`
	NonGETDiffs         int    `json:"non_get_diffs"`
	BodyMutations       int    `json:"body_mutations"`
	Non200Clones        int    `json:"non_200_clones"`
	Verified            bool   `json:"verified"`
	Error               string `json:"error,omitempty"`
}

func runAugment(args []string) error {
	fs := flag.NewFlagSet("augment", flag.ContinueOnError)
	oldSeed := fs.String("old-seed", "", "Path to original .seed file (required)")
	oldYAML := fs.String("old-yaml", "", "Path to original .yaml cassette (required)")
	tracePath := fs.String("trace", "", "Path to .trace.json file (required unless --strict)")
	outSeed := fs.String("out-seed", "", "Path to output .seed file (required)")
	outYAML := fs.String("out-yaml", "", "Path to output .yaml cassette (required)")
	auditOut := fs.String("audit-out", "", "Optional path to write audit JSON")
	strict := fs.Bool("strict", false, "Strict 1:1 copy mode (--trace is optional; 0 clones)")
	oldTest := fs.String("old-test", "", "Optional original test name for audit metadata")
	newTest := fs.String("new-test", "", "Optional new test name for audit metadata")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("augment: unexpected positional args: %v", fs.Args())
	}
	if *oldSeed == "" || *oldYAML == "" || *outSeed == "" || *outYAML == "" {
		return fmt.Errorf("augment: --old-seed, --old-yaml, --out-seed, and --out-yaml are required")
	}
	if !*strict && *tracePath == "" {
		return fmt.Errorf("augment: --trace is required unless --strict is set")
	}
	if samePath(*oldSeed, *outSeed) {
		return fmt.Errorf("augment: --out-seed must not equal --old-seed (%s)", *oldSeed)
	}
	if samePath(*oldYAML, *outYAML) {
		return fmt.Errorf("augment: --out-yaml must not equal --old-yaml (%s)", *oldYAML)
	}

	var cloneIndices []int
	traceTestName := ""
	if *tracePath != "" {
		tf, err := readTraceFile(*tracePath)
		if err != nil {
			return err
		}
		if *strict && len(tf.CloneIndices) > 0 {
			return fmt.Errorf("augment: --strict specified, but trace %s contains %d clone_indices", *tracePath, len(tf.CloneIndices))
		}
		cloneIndices = tf.CloneIndices
		traceTestName = tf.TestName
	}

	resolvedOldTest := *oldTest
	if resolvedOldTest == "" {
		resolvedOldTest = strings.TrimSuffix(filepath.Base(*oldYAML), ".yaml")
	}
	resolvedNewTest := *newTest
	if resolvedNewTest == "" {
		if traceTestName != "" {
			resolvedNewTest = traceTestName
		} else {
			resolvedNewTest = strings.TrimSuffix(filepath.Base(*outYAML), ".yaml")
		}
	}

	report, err := augmentCassette(
		*oldSeed, *oldYAML, cloneIndices,
		*outSeed, *outYAML,
		resolvedOldTest, resolvedNewTest,
	)
	if *auditOut != "" && report != nil {
		if writeErr := writeAuditJSON(*auditOut, report); writeErr != nil {
			if err == nil {
				return writeErr
			}
			return fmt.Errorf("%v (also failed writing audit JSON: %w)", err, writeErr)
		}
	}
	if err != nil {
		return err
	}

	fmt.Printf("OK augment %s -> %s (interactions: %d -> %d, cloned_gets: %d, seed_sha256: %s)\n",
		report.OldTest, report.NewTest,
		report.OldInteractionCount, report.NewInteractionCount,
		report.ClonedGETCount, report.SeedSHA256[:12])
	return nil
}

func runVerifyAudit(args []string) error {
	fs := flag.NewFlagSet("verify-audit", flag.ContinueOnError)
	oldSeed := fs.String("old-seed", "", "Path to original .seed file (required)")
	oldYAML := fs.String("old-yaml", "", "Path to original .yaml cassette (required)")
	newSeed := fs.String("new-seed", "", "Path to new .seed file (required)")
	newYAML := fs.String("new-yaml", "", "Path to new .yaml cassette (required)")
	auditOut := fs.String("audit-out", "", "Optional path to write audit JSON")
	asJSON := fs.Bool("json", false, "Print full audit JSON to stdout")
	oldTest := fs.String("old-test", "", "Optional original test name for audit metadata")
	newTest := fs.String("new-test", "", "Optional new test name for audit metadata")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("verify-audit: unexpected positional args: %v", fs.Args())
	}
	if *oldSeed == "" || *oldYAML == "" || *newSeed == "" || *newYAML == "" {
		return fmt.Errorf("verify-audit: --old-seed, --old-yaml, --new-seed, and --new-yaml are required")
	}

	resolvedOldTest := *oldTest
	if resolvedOldTest == "" {
		resolvedOldTest = strings.TrimSuffix(filepath.Base(*oldYAML), ".yaml")
	}
	resolvedNewTest := *newTest
	if resolvedNewTest == "" {
		resolvedNewTest = strings.TrimSuffix(filepath.Base(*newYAML), ".yaml")
	}

	oldSeedBytes, err := os.ReadFile(*oldSeed)
	if err != nil {
		return fmt.Errorf("read old-seed: %w", err)
	}
	newSeedBytes, err := os.ReadFile(*newSeed)
	if err != nil {
		return fmt.Errorf("read new-seed: %w", err)
	}
	oldYAMLBytes, err := os.ReadFile(*oldYAML)
	if err != nil {
		return fmt.Errorf("read old-yaml: %w", err)
	}
	newYAMLBytes, err := os.ReadFile(*newYAML)
	if err != nil {
		return fmt.Errorf("read new-yaml: %w", err)
	}

	report, err := verifyCassetteBytes(oldSeedBytes, oldYAMLBytes, newSeedBytes, newYAMLBytes, resolvedOldTest, resolvedNewTest)
	if *auditOut != "" && report != nil {
		if writeErr := writeAuditJSON(*auditOut, report); writeErr != nil {
			if err == nil {
				return writeErr
			}
			return fmt.Errorf("%v (also failed writing audit JSON: %w)", err, writeErr)
		}
	}
	if *asJSON && report != nil {
		enc, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(enc))
	}
	if err != nil {
		return err
	}
	if !*asJSON {
		fmt.Printf("OK verify-audit %s -> %s (interactions: %d -> %d, cloned_gets: %d, verified: true)\n",
			report.OldTest, report.NewTest,
			report.OldInteractionCount, report.NewInteractionCount,
			report.ClonedGETCount)
	}
	return nil
}

func readTraceFile(path string) (*TraceFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read trace %s: %w", path, err)
	}
	var tf TraceFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&tf); err != nil {
		return nil, fmt.Errorf("parse trace %s: %w", path, err)
	}
	if tf.TotalExtraGETs != 0 && tf.TotalExtraGETs != len(tf.CloneIndices) {
		return nil, fmt.Errorf("trace %s inconsistent: total_extra_gets=%d, len(clone_indices)=%d", path, tf.TotalExtraGETs, len(tf.CloneIndices))
	}
	if tf.CloneIndices == nil {
		tf.CloneIndices = []int{}
	}
	return &tf, nil
}

func writeAuditJSON(path string, report *AuditReport) error {
	if report.ClonedIndices == nil {
		report.ClonedIndices = []int{}
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal audit JSON: %w", err)
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data, 0o644)
}

func augmentCassette(
	oldSeedPath, oldYAMLPath string,
	cloneIndices []int,
	outSeedPath, outYAMLPath string,
	oldTest, newTest string,
) (*AuditReport, error) {
	oldSeedBytes, err := os.ReadFile(oldSeedPath)
	if err != nil {
		return nil, fmt.Errorf("read old-seed: %w", err)
	}
	if len(oldSeedBytes) == 0 {
		return nil, fmt.Errorf("old-seed %s is empty", oldSeedPath)
	}
	oldYAMLBytes, err := os.ReadFile(oldYAMLPath)
	if err != nil {
		return nil, fmt.Errorf("read old-yaml: %w", err)
	}
	if len(oldYAMLBytes) == 0 {
		return nil, fmt.Errorf("old-yaml %s is empty", oldYAMLPath)
	}

	doc, root, interSeq, err := parseCassetteYAML(oldYAMLBytes)
	if err != nil {
		return nil, fmt.Errorf("parse old-yaml %s: %w", oldYAMLPath, err)
	}

	// Validate every requested clone index before touching the AST.
	for _, idx := range cloneIndices {
		if idx < 0 || idx >= len(interSeq.Content) {
			return nil, fmt.Errorf("clone index %d out of range [0, %d)", idx, len(interSeq.Content))
		}
		if err := validateCloneable200GET(interSeq.Content[idx], idx); err != nil {
			return nil, err
		}
		if hasYAMLAnchorOrAlias(interSeq.Content[idx]) {
			return nil, fmt.Errorf("interaction %d contains a YAML anchor or alias; refusing to clone", idx)
		}
	}

	var outYAMLBytes []byte
	if len(cloneIndices) == 0 {
		// Byte-for-byte verbatim copy when no clones are needed.
		outYAMLBytes = oldYAMLBytes
	} else if spliced, ok := tryByteSpliceClones(oldYAMLBytes, root, interSeq, cloneIndices); ok {
		// Preserve every existing byte (indentation, quoting, line wrapping) verbatim;
		// verified immediately below via independent yaml.v3 yaml.Node two-pointer audit.
		outYAMLBytes = spliced
	} else {
		// Fallback for non-standard YAML (e.g. flow style, comments, multi-line '- \n  request:'):
		// insert deep-copied yaml.Node clones in descending index order so earlier indices never shift.
		desc := slices.Clone(cloneIndices)
		sort.Slice(desc, func(i, j int) bool { return desc[i] > desc[j] })
		for _, idx := range desc {
			cloned := deepCopyNode(interSeq.Content[idx])
			interSeq.Content = slices.Insert(interSeq.Content, idx+1, cloned)
		}

		encoded, err := encodeCassetteYAML(doc, oldYAMLBytes)
		if err != nil {
			return nil, fmt.Errorf("encode augmented YAML: %w", err)
		}
		outYAMLBytes = encoded
	}

	// Independently verify the generated bytes against the original BEFORE writing to disk.
	report, err := verifyCassetteBytes(oldSeedBytes, oldYAMLBytes, oldSeedBytes, outYAMLBytes, oldTest, newTest)
	if err != nil {
		return report, fmt.Errorf("post-augment verify-audit failed: %w", err)
	}

	// Cross-check that the exact requested clones match the verified clones
	// (allowing identical adjacent 200 OK GETs to shift within their equal run under greedy alignment).
	expectedAsc := slices.Clone(cloneIndices)
	sort.Ints(expectedAsc)
	if len(report.ClonedIndices) != len(expectedAsc) {
		report.Verified = false
		report.Error = fmt.Sprintf("cloned count mismatch: expected %d, verified %d", len(expectedAsc), len(report.ClonedIndices))
		return report, errors.New(report.Error)
	}
	_, _, origInterSeq, err := parseCassetteYAML(oldYAMLBytes)
	if err != nil {
		report.Verified = false
		report.Error = err.Error()
		return report, err
	}
	for k := range expectedAsc {
		expIdx := expectedAsc[k]
		gotIdx := report.ClonedIndices[k]
		if gotIdx != expIdx && (gotIdx < expIdx || !nodesEqual(origInterSeq.Content[expIdx], origInterSeq.Content[gotIdx])) {
			report.Verified = false
			report.Error = fmt.Sprintf("cloned index mismatch at position %d: expected %d, verified %d", k, expIdx, gotIdx)
			return report, errors.New(report.Error)
		}
	}

	if err := writeFileAtomic(outSeedPath, oldSeedBytes, 0o644); err != nil {
		return nil, fmt.Errorf("write out-seed: %w", err)
	}
	if err := writeFileAtomic(outYAMLPath, outYAMLBytes, 0o644); err != nil {
		return nil, fmt.Errorf("write out-yaml: %w", err)
	}

	// Re-read written files to guarantee on-disk bytes match SHA-256.
	diskSeed, err := os.ReadFile(outSeedPath)
	if err != nil {
		return nil, fmt.Errorf("re-read out-seed: %w", err)
	}
	if sha256Hex(diskSeed) != report.SeedSHA256 {
		return nil, fmt.Errorf("out-seed SHA-256 mismatch after write")
	}
	diskYAML, err := os.ReadFile(outYAMLPath)
	if err != nil {
		return nil, fmt.Errorf("re-read out-yaml: %w", err)
	}
	if sha256Hex(diskYAML) != report.NewYAMLSHA256 {
		return nil, fmt.Errorf("out-yaml SHA-256 mismatch after write")
	}

	return report, nil
}

func parseCassetteYAML(data []byte) (*yaml.Node, *yaml.Node, *yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, nil, fmt.Errorf("yaml decode: %w", err)
	}
	// Reject multi-document YAML streams.
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, nil, nil, fmt.Errorf("unexpected second YAML document in cassette")
		}
		return nil, nil, nil, fmt.Errorf("trailing YAML decode error: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, nil, nil, fmt.Errorf("expected single YAML document node, got kind=%d len=%d", doc.Kind, len(doc.Content))
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, nil, nil, fmt.Errorf("expected root YAML mapping, got kind=%d", root.Kind)
	}
	if err := checkNoDuplicateMapKeys(root, "root"); err != nil {
		return nil, nil, nil, err
	}
	interNode := mappingLookup(root, "interactions")
	if interNode == nil {
		return nil, nil, nil, fmt.Errorf("missing required top-level key 'interactions'")
	}
	if interNode.Kind != yaml.SequenceNode {
		return nil, nil, nil, fmt.Errorf("top-level 'interactions' must be a YAML sequence, got kind=%d", interNode.Kind)
	}
	return &doc, root, interNode, nil
}

func encodeCassetteYAML(doc *yaml.Node, origBytes []byte) ([]byte, error) {
	var buf bytes.Buffer
	if bytes.HasPrefix(origBytes, []byte("---\n")) {
		buf.WriteString("---\n")
	} else if bytes.HasPrefix(origBytes, []byte("---\r\n")) {
		buf.WriteString("---\n")
	}
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// tryByteSpliceClones uses yaml.v3 yaml.Node line coordinates to duplicate the exact
// raw byte ranges of standard block-style interaction entries (as written by go-vcr's yaml.v2),
// keeping every untouched line byte-for-byte identical. Returns (nil, false) on any
// non-standard layout so callers fall back to yaml.Node deep-copy encoding.
func tryByteSpliceClones(orig []byte, root, interSeq *yaml.Node, cloneIndices []int) ([]byte, bool) {
	n := len(interSeq.Content)
	if n == 0 || interSeq.Style != 0 || root.Style != 0 {
		return nil, false
	}
	// Require LF-terminated standard file without trailing YAML document-end marker.
	if bytes.ContainsRune(orig, '\r') || !bytes.HasSuffix(orig, []byte("\n")) {
		return nil, false
	}

	// Build 0-based byte offset for the start of each line.
	lineStarts := make([]int, 1, bytes.Count(orig, []byte("\n"))+1)
	lineStarts[0] = 0
	for i, b := range orig {
		if b == '\n' {
			lineStarts = append(lineStarts, i+1)
		}
	}
	numLines := len(lineStarts) - 1 // last entry equals len(orig)

	// Determine the line immediately after the interactions sequence.
	seqEndLine := numLines
	foundInter := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		if v == interSeq {
			foundInter = true
			if i+2 < len(root.Content) {
				nextKey := root.Content[i+2]
				if nextKey.HeadComment != "" || nextKey.Line <= 1 || nextKey.Line-1 > numLines {
					return nil, false
				}
				seqEndLine = nextKey.Line - 1
			}
			_ = k
			break
		}
	}
	if !foundInter {
		return nil, false
	}
	if seqEndLine == numLines {
		// Reject trailing document-end marker "..." or comments attached after the sequence.
		lastLine := orig[lineStarts[numLines-1]:lineStarts[numLines]]
		if bytes.HasPrefix(lastLine, []byte("...")) || interSeq.FootComment != "" || root.FootComment != "" {
			return nil, false
		}
	}

	// Locate exact start line of each "- ..." interaction entry and ensure consistent indentation.
	starts := make([]int, n)
	var dashPrefix []byte
	for i, item := range interSeq.Content {
		if item.Style != 0 || item.HeadComment != "" || item.FootComment != "" {
			return nil, false
		}
		if item.Line < 1 || item.Line > seqEndLine {
			return nil, false
		}
		lineIdx := item.Line - 1
		if i > 0 && lineIdx <= starts[i-1] {
			return nil, false
		}
		line := orig[lineStarts[lineIdx]:lineStarts[lineIdx+1]]
		if i == 0 {
			trimmed := bytes.TrimLeft(line, " ")
			if !bytes.HasPrefix(trimmed, []byte("- ")) {
				return nil, false
			}
			indentLen := len(line) - len(trimmed)
			dashPrefix = append([]byte(nil), line[:indentLen+2]...)
		} else if !bytes.HasPrefix(line, dashPrefix) {
			return nil, false
		}
		starts[i] = lineIdx
	}

	counts := make(map[int]int, len(cloneIndices))
	for _, idx := range cloneIndices {
		counts[idx]++
	}

	var out bytes.Buffer
	out.Grow(len(orig) + len(orig)/2)
	out.Write(orig[:lineStarts[starts[0]]])
	for i := 0; i < n; i++ {
		endLine := seqEndLine
		if i+1 < n {
			endLine = starts[i+1]
		}
		chunk := orig[lineStarts[starts[i]]:lineStarts[endLine]]
		out.Write(chunk)
		for c := 0; c < counts[i]; c++ {
			out.Write(chunk)
		}
	}
	out.Write(orig[lineStarts[seqEndLine]:])
	return out.Bytes(), true
}

func mappingLookup(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		if k.Kind == yaml.ScalarNode && k.Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func checkNoDuplicateMapKeys(m *yaml.Node, path string) error {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	seen := make(map[string]struct{}, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		if k.Kind == yaml.ScalarNode {
			if _, dup := seen[k.Value]; dup {
				return fmt.Errorf("duplicate mapping key %q at %s", k.Value, path)
			}
			seen[k.Value] = struct{}{}
		}
	}
	return nil
}

func interactionSummary(n *yaml.Node) (method string, urlStr string, codeTag string, codeVal string, status string) {
	req := mappingLookup(n, "request")
	if req != nil {
		if m := mappingLookup(req, "method"); m != nil && m.Kind == yaml.ScalarNode {
			method = m.Value
		}
		if u := mappingLookup(req, "url"); u != nil && u.Kind == yaml.ScalarNode {
			urlStr = u.Value
		}
	}
	resp := mappingLookup(n, "response")
	if resp != nil {
		if c := mappingLookup(resp, "code"); c != nil && c.Kind == yaml.ScalarNode {
			codeTag = c.Tag
			codeVal = c.Value
		}
		if s := mappingLookup(resp, "status"); s != nil && s.Kind == yaml.ScalarNode {
			status = s.Value
		}
	}
	return method, urlStr, codeTag, codeVal, status
}

func validateCloneable200GET(n *yaml.Node, idx int) error {
	if n == nil || n.Kind != yaml.MappingNode {
		return fmt.Errorf("interaction %d is not a YAML mapping", idx)
	}
	if err := checkNoDuplicateMapKeys(n, fmt.Sprintf("interactions[%d]", idx)); err != nil {
		return err
	}
	req := mappingLookup(n, "request")
	if req == nil || req.Kind != yaml.MappingNode {
		return fmt.Errorf("interaction %d missing 'request' mapping", idx)
	}
	if err := checkNoDuplicateMapKeys(req, fmt.Sprintf("interactions[%d].request", idx)); err != nil {
		return err
	}
	resp := mappingLookup(n, "response")
	if resp == nil || resp.Kind != yaml.MappingNode {
		return fmt.Errorf("interaction %d missing 'response' mapping", idx)
	}
	if err := checkNoDuplicateMapKeys(resp, fmt.Sprintf("interactions[%d].response", idx)); err != nil {
		return err
	}
	method, urlStr, codeTag, codeVal, status := interactionSummary(n)
	if method != "GET" {
		return fmt.Errorf("refusing to clone interaction %d: method is %q (must be GET) for %s", idx, method, urlStr)
	}
	if codeTag != "!!int" || codeVal != "200" {
		return fmt.Errorf("refusing to clone interaction %d: response.code is %q (%s), must be integer 200 (status=%q) for %s", idx, codeVal, codeTag, status, urlStr)
	}
	if status != "" && status != "200" && !strings.HasPrefix(status, "200 ") {
		return fmt.Errorf("refusing to clone interaction %d: response.status is %q (must start with 200) for %s", idx, status, urlStr)
	}
	return nil
}

func hasYAMLAnchorOrAlias(n *yaml.Node) bool {
	if n == nil {
		return false
	}
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return true
	}
	for _, c := range n.Content {
		if hasYAMLAnchorOrAlias(c) {
			return true
		}
	}
	return false
}

func deepCopyNode(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	cp := *n
	if n.Content != nil {
		cp.Content = make([]*yaml.Node, len(n.Content))
		for i, c := range n.Content {
			cp.Content[i] = deepCopyNode(c)
		}
	}
	return &cp
}

func nodesEqual(a, b *yaml.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Kind != b.Kind || a.Tag != b.Tag || a.Value != b.Value || a.Anchor != b.Anchor {
		return false
	}
	if a.Kind == yaml.AliasNode {
		return nodesEqual(a.Alias, b.Alias)
	}
	if len(a.Content) != len(b.Content) {
		return false
	}
	for i := range a.Content {
		if !nodesEqual(a.Content[i], b.Content[i]) {
			return false
		}
	}
	return true
}

func verifyRootMetadataEqual(oldRoot, newRoot *yaml.Node) error {
	if len(oldRoot.Content) != len(newRoot.Content) {
		return fmt.Errorf("top-level key count changed: old=%d, new=%d", len(oldRoot.Content)/2, len(newRoot.Content)/2)
	}
	for i := 0; i+1 < len(oldRoot.Content); i += 2 {
		ok, ov := oldRoot.Content[i], oldRoot.Content[i+1]
		nk, nv := newRoot.Content[i], newRoot.Content[i+1]
		if !nodesEqual(ok, nk) {
			return fmt.Errorf("top-level key mismatch at position %d: old=%q, new=%q", i/2, ok.Value, nk.Value)
		}
		if ok.Kind == yaml.ScalarNode && ok.Value == "interactions" {
			continue
		}
		if !nodesEqual(ov, nv) {
			return fmt.Errorf("top-level key %q modified: old=%q, new=%q", ok.Value, ov.Value, nv.Value)
		}
	}
	return nil
}

func verifyCassetteBytes(
	oldSeedBytes, oldYAMLBytes []byte,
	newSeedBytes, newYAMLBytes []byte,
	oldTest, newTest string,
) (*AuditReport, error) {
	oldSeedSHA := sha256Hex(oldSeedBytes)
	newSeedSHA := sha256Hex(newSeedBytes)
	oldYAMLSHA := sha256Hex(oldYAMLBytes)
	newYAMLSHA := sha256Hex(newYAMLBytes)

	report := &AuditReport{
		OldTest:       oldTest,
		NewTest:       newTest,
		SeedSHA256:    oldSeedSHA,
		OldYAMLSHA256: oldYAMLSHA,
		NewYAMLSHA256: newYAMLSHA,
		ClonedIndices: []int{},
		Verified:      false,
	}

	fail := func(format string, args ...any) (*AuditReport, error) {
		msg := fmt.Sprintf(format, args...)
		report.Error = msg
		report.Verified = false
		return report, errors.New(msg)
	}

	if oldSeedSHA != newSeedSHA {
		return fail("seed SHA-256 mismatch: old=%s new=%s", oldSeedSHA, newSeedSHA)
	}

	_, oldRoot, oldInterSeq, err := parseCassetteYAML(oldYAMLBytes)
	if err != nil {
		return fail("parse old YAML: %v", err)
	}
	_, newRoot, newInterSeq, err := parseCassetteYAML(newYAMLBytes)
	if err != nil {
		return fail("parse new YAML: %v", err)
	}

	oldItems := oldInterSeq.Content
	newItems := newInterSeq.Content
	report.OldInteractionCount = len(oldItems)
	report.NewInteractionCount = len(newItems)

	if err := verifyRootMetadataEqual(oldRoot, newRoot); err != nil {
		return fail("%v", err)
	}

	// Two-pointer sequence alignment:
	// Greedily match old[i] with new[j]. If they differ, new[j] is valid ONLY if
	// it is an exact verbatim duplicate of old[i-1] AND old[i-1] is a 200 OK GET.
	i, j := 0, 0
	for j < len(newItems) {
		if i < len(oldItems) && nodesEqual(oldItems[i], newItems[j]) {
			i++
			j++
			continue
		}
		if i > 0 && nodesEqual(oldItems[i-1], newItems[j]) {
			prevIdx := i - 1
			if err := validateCloneable200GET(oldItems[prevIdx], prevIdx); err != nil {
				method, _, _, _, _ := interactionSummary(oldItems[prevIdx])
				if method != "GET" {
					report.NonGETDiffs++
				} else {
					report.Non200Clones++
				}
				return fail("illegal clone at new[%d] copying old[%d]: %v", j, prevIdx, err)
			}
			report.ClonedIndices = append(report.ClonedIndices, prevIdx)
			j++
			continue
		}

		// Record diagnostic counters for the discrepancy.
		newMethod, newURL, _, newCode, _ := interactionSummary(newItems[j])
		if newMethod != "GET" {
			report.NonGETDiffs++
		}
		if i < len(oldItems) {
			oldMethod, oldURL, _, oldCode, _ := interactionSummary(oldItems[i])
			if oldMethod != "GET" && newMethod == "GET" {
				report.NonGETDiffs++
			}
			if oldMethod == newMethod && oldURL == newURL {
				report.BodyMutations++
				return fail("interaction modified at old[%d] / new[%d]: %s %s (old code=%s, new code=%s)",
					i, j, oldMethod, oldURL, oldCode, newCode)
			}
			return fail("interaction mismatch at old[%d] (%s %s code=%s) vs new[%d] (%s %s code=%s): not an immediate duplicate of previous interaction",
				i, oldMethod, oldURL, oldCode, j, newMethod, newURL, newCode)
		}
		return fail("unexpected extra interaction at new[%d] (%s %s code=%s) after end of old interactions (len=%d)",
			j, newMethod, newURL, newCode, len(oldItems))
	}

	if i != len(oldItems) {
		oldMethod, oldURL, _, oldCode, _ := interactionSummary(oldItems[i])
		if oldMethod != "GET" {
			report.NonGETDiffs++
		}
		return fail("deleted/missing trailing interaction(s): matched %d of %d (first missing: old[%d] %s %s code=%s)",
			i, len(oldItems), i, oldMethod, oldURL, oldCode)
	}

	report.ClonedGETCount = len(report.ClonedIndices)
	if report.NonGETDiffs != 0 || report.BodyMutations != 0 || report.Non200Clones != 0 {
		return fail("non-zero error counters: non_get_diffs=%d body_mutations=%d non_200_clones=%d",
			report.NonGETDiffs, report.BodyMutations, report.Non200Clones)
	}
	report.Verified = true
	return report, nil
}
