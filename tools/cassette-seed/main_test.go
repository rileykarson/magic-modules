package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const sampleSeed = "3891025555225342598"

const sampleCassetteYAML = `---
version: 1
interactions:
- request:
    body: |
      {"name":"foo","enabled":true}
    form: {}
    headers:
      Content-Type:
      - application/json
    url: https://example.googleapis.com/v1/projects/p/items?alt=json
    method: POST
  response:
    body: |
      {"name":"projects/p/operations/op-1","done":true}
    headers:
      Content-Type:
      - application/json; charset=UTF-8
      X-Xss-Protection:
      - "0"
    status: 200 OK
    code: 200
    duration: ""
- request:
    body: ""
    form: {}
    headers:
      Content-Type:
      - application/json
      X-Goog-Api-Version:
      - "2024-01"
    url: https://example.googleapis.com/v1/projects/p/items/foo?alt=json
    method: GET
  response:
    body: |
      {"name":"foo","state":"ACTIVE","etag":"abc\u003d","count":1}
    headers:
      Content-Type:
      - application/json; charset=UTF-8
    status: 200 OK
    code: 200
    duration: ""
- request:
    body: |
      {"name":"foo","count":2}
    form: {}
    headers:
      Content-Type:
      - application/json
    url: https://example.googleapis.com/v1/projects/p/items/foo?alt=json&updateMask=count
    method: PATCH
  response:
    body: |
      {"name":"projects/p/operations/op-2","done":true}
    headers:
      Content-Type:
      - application/json
    status: 200 OK
    code: 200
    duration: ""
- request:
    body: ""
    form: {}
    headers:
      Content-Type:
      - application/json
    url: https://example.googleapis.com/v1/projects/p/items/foo?alt=json
    method: GET
  response:
    body: |
      {"name":"foo","state":"ACTIVE","count":2}
    headers:
      Content-Type:
      - application/json
    status: 200 OK
    code: 200
    duration: ""
- request:
    body: ""
    form: {}
    headers: {}
    url: https://example.googleapis.com/v1/projects/p/items/foo?alt=json
    method: DELETE
  response:
    body: "{}"
    headers: {}
    status: 200 OK
    code: 200
    duration: ""
- request:
    body: ""
    form: {}
    headers: {}
    url: https://example.googleapis.com/v1/projects/p/items/foo?alt=json
    method: GET
  response:
    body: |
      {"error":{"code":404,"message":"not found"}}
    headers: {}
    status: 404 Not Found
    code: 404
    duration: ""
`

func writeFixture(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAugmentAndVerifyHappyPath(t *testing.T) {
	dir := t.TempDir()
	oldSeed := writeFixture(t, dir, "old/TestAccOld.seed", sampleSeed)
	oldYAML := writeFixture(t, dir, "old/TestAccOld.yaml", sampleCassetteYAML)
	// Unsorted and with repeated index 1 (two clones of idx 1, one clone of idx 3).
	trace := writeFixture(t, dir, "trace/TestAccNew.trace.json", `{"test_name":"TestAccNew","clone_indices":[3,1,1],"total_extra_gets":3}`)
	outSeed := filepath.Join(dir, "out/TestAccNew.seed")
	outYAML := filepath.Join(dir, "out/TestAccNew.yaml")
	auditOut := filepath.Join(dir, "audit/TestAccNew.audit.json")

	if err := run([]string{
		"augment",
		"--old-seed", oldSeed,
		"--old-yaml", oldYAML,
		"--trace", trace,
		"--out-seed", outSeed,
		"--out-yaml", outYAML,
		"--audit-out", auditOut,
	}); err != nil {
		t.Fatalf("augment failed: %v", err)
	}

	// Seed must be byte-for-byte identical.
	gotSeed, err := os.ReadFile(outSeed)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotSeed) != sampleSeed {
		t.Fatalf("seed mismatch: got %q want %q", gotSeed, sampleSeed)
	}

	// YAML must keep --- header and have 6 + 3 = 9 interactions in exact positions.
	gotYAML, err := os.ReadFile(outYAML)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(gotYAML, []byte("---\n")) {
		t.Fatalf("expected --- document marker preserved; got prefix %q", gotYAML[:min(len(gotYAML), 20)])
	}
	_, _, seq, err := parseCassetteYAML(gotYAML)
	if err != nil {
		t.Fatal(err)
	}
	if len(seq.Content) != 9 {
		t.Fatalf("expected 9 interactions, got %d", len(seq.Content))
	}
	// Expected order: [0, 1, 1, 1, 2, 3, 3, 4, 5]
	_, _, origSeq, _ := parseCassetteYAML([]byte(sampleCassetteYAML))
	wantOrder := []int{0, 1, 1, 1, 2, 3, 3, 4, 5}
	for pos, origIdx := range wantOrder {
		if !nodesEqual(seq.Content[pos], origSeq.Content[origIdx]) {
			t.Fatalf("interaction[%d] does not equal orig[%d]", pos, origIdx)
		}
	}

	// Check audit JSON fields.
	auditBytes, err := os.ReadFile(auditOut)
	if err != nil {
		t.Fatal(err)
	}
	var report AuditReport
	if err := json.Unmarshal(auditBytes, &report); err != nil {
		t.Fatal(err)
	}
	if !report.Verified || report.OldTest != "TestAccOld" || report.NewTest != "TestAccNew" {
		t.Fatalf("unexpected audit report: %+v", report)
	}
	if report.SeedSHA256 != sha256Hex([]byte(sampleSeed)) {
		t.Fatalf("unexpected seed sha: %s", report.SeedSHA256)
	}
	if report.OldInteractionCount != 6 || report.NewInteractionCount != 9 || report.ClonedGETCount != 3 {
		t.Fatalf("unexpected counts: %+v", report)
	}
	if !slices.Equal(report.ClonedIndices, []int{1, 1, 3}) {
		t.Fatalf("unexpected cloned_indices: %v", report.ClonedIndices)
	}
	if report.NonGETDiffs != 0 || report.BodyMutations != 0 || report.Non200Clones != 0 {
		t.Fatalf("unexpected non-zero diff counters: %+v", report)
	}

	// Independent verify-audit must pass.
	if err := run([]string{
		"verify-audit",
		"--old-seed", oldSeed,
		"--old-yaml", oldYAML,
		"--new-seed", outSeed,
		"--new-yaml", outYAML,
	}); err != nil {
		t.Fatalf("verify-audit failed: %v", err)
	}
}

func TestAugmentByteExactSpliceAndFallback(t *testing.T) {
	dir := t.TempDir()
	oldSeed := writeFixture(t, dir, "old.seed", sampleSeed)
	oldYAML := writeFixture(t, dir, "old.yaml", sampleCassetteYAML)
	trace := writeFixture(t, dir, "t.json", `{"test_name":"T","clone_indices":[1],"total_extra_gets":1}`)
	outSeed := filepath.Join(dir, "new.seed")
	outYAML := filepath.Join(dir, "new.yaml")

	if err := run([]string{"augment", "--old-seed", oldSeed, "--old-yaml", oldYAML, "--trace", trace, "--out-seed", outSeed, "--out-yaml", outYAML}); err != nil {
		t.Fatalf("augment failed: %v", err)
	}
	got, _ := os.ReadFile(outYAML)
	// Confirm go-vcr's zero-indent "- request:" format is preserved verbatim (no yaml.v3 re-indentation).
	if !bytes.Contains(got, []byte("interactions:\n- request:\n")) {
		t.Fatalf("expected verbatim go-vcr indentation preserved")
	}
	if bytes.Count(got, []byte("etag")) != 2 || bytes.Count(got, []byte("updateMask=count")) != 1 {
		t.Fatalf("expected exactly 1 clone of idx 1 and untouched PATCH")
	}

	// Fallback path: flow-style interactions sequence + trailing comment still works via yaml.Node encoder.
	flowYAML := "---\nversion: 1\ninteractions: [{request: {method: GET, url: https://example.com/a}, response: {body: ok, code: 200, status: 200 OK}}]\n"
	fOld := writeFixture(t, dir, "flow.yaml", flowYAML)
	fTrace := writeFixture(t, dir, "ft.json", `{"test_name":"F","clone_indices":[0],"total_extra_gets":1}`)
	fOut := filepath.Join(dir, "flow_new.yaml")
	if err := run([]string{"augment", "--old-seed", oldSeed, "--old-yaml", fOld, "--trace", fTrace, "--out-seed", filepath.Join(dir, "flow_new.seed"), "--out-yaml", fOut}); err != nil {
		t.Fatalf("flow fallback augment failed: %v", err)
	}
	if err := run([]string{"verify-audit", "--old-seed", oldSeed, "--old-yaml", fOld, "--new-seed", filepath.Join(dir, "flow_new.seed"), "--new-yaml", fOut}); err != nil {
		t.Fatalf("flow fallback verify-audit failed: %v", err)
	}
}

func TestAugmentStrictAndZeroCloneVerbatim(t *testing.T) {
	dir := t.TempDir()
	// Include quirky formatting to prove 0-clone mode copies bytes verbatim.
	rawYAML := "---\nversion: 1\ninteractions:\n- request:\n    body: \"\"\n    method: GET\n    url: https://example.com/a\n  response:\n    body: 'hello'\n    code: 200\n    status: 200 OK\n"
	oldSeed := writeFixture(t, dir, "old.seed", sampleSeed)
	oldYAML := writeFixture(t, dir, "old.yaml", rawYAML)

	// 1. --strict with no trace.
	outSeed1 := filepath.Join(dir, "s1.seed")
	outYAML1 := filepath.Join(dir, "s1.yaml")
	if err := run([]string{"augment", "--strict", "--old-seed", oldSeed, "--old-yaml", oldYAML, "--out-seed", outSeed1, "--out-yaml", outYAML1}); err != nil {
		t.Fatalf("strict augment failed: %v", err)
	}
	got1, _ := os.ReadFile(outYAML1)
	if string(got1) != rawYAML {
		t.Fatalf("strict mode did not copy YAML verbatim")
	}

	// 2. Empty trace without --strict also copies verbatim.
	emptyTrace := writeFixture(t, dir, "empty.trace.json", `{"test_name":"T","clone_indices":[],"total_extra_gets":0}`)
	outSeed2 := filepath.Join(dir, "s2.seed")
	outYAML2 := filepath.Join(dir, "s2.yaml")
	if err := run([]string{"augment", "--old-seed", oldSeed, "--old-yaml", oldYAML, "--trace", emptyTrace, "--out-seed", outSeed2, "--out-yaml", outYAML2}); err != nil {
		t.Fatalf("zero-clone augment failed: %v", err)
	}
	got2, _ := os.ReadFile(outYAML2)
	if string(got2) != rawYAML {
		t.Fatalf("zero-clone mode did not copy YAML verbatim")
	}

	// 3. --strict with non-empty trace must fail.
	nonEmptyTrace := writeFixture(t, dir, "ne.trace.json", `{"test_name":"T","clone_indices":[0],"total_extra_gets":1}`)
	if err := run([]string{"augment", "--strict", "--old-seed", oldSeed, "--old-yaml", oldYAML, "--trace", nonEmptyTrace, "--out-seed", filepath.Join(dir, "s3.seed"), "--out-yaml", filepath.Join(dir, "s3.yaml")}); err == nil {
		t.Fatalf("expected error for --strict with non-empty trace")
	}
}

func TestAugmentAdjacentIdenticalGETs(t *testing.T) {
	dir := t.TempDir()
	y := `---
version: 1
interactions:
- request:
    method: GET
    url: https://example.com/a
  response:
    body: ok
    code: 200
    status: 200 OK
- request:
    method: GET
    url: https://example.com/a
  response:
    body: ok
    code: 200
    status: 200 OK
`
	oldSeed := writeFixture(t, dir, "old.seed", sampleSeed)
	oldYAML := writeFixture(t, dir, "old.yaml", y)
	trace := writeFixture(t, dir, "t.json", `{"test_name":"T","clone_indices":[0],"total_extra_gets":1}`)
	if err := run([]string{"augment", "--old-seed", oldSeed, "--old-yaml", oldYAML, "--trace", trace, "--out-seed", filepath.Join(dir, "new.seed"), "--out-yaml", filepath.Join(dir, "new.yaml")}); err != nil {
		t.Fatalf("augment with adjacent identical GETs failed: %v", err)
	}
}

func TestAugmentRejectsInvalidClones(t *testing.T) {
	dir := t.TempDir()
	oldSeed := writeFixture(t, dir, "old.seed", sampleSeed)
	oldYAML := writeFixture(t, dir, "old.yaml", sampleCassetteYAML)

	cases := []struct {
		name  string
		trace string
	}{
		{"negative index", `{"clone_indices":[-1],"total_extra_gets":1}`},
		{"oob index", `{"clone_indices":[6],"total_extra_gets":1}`},
		{"clone POST", `{"clone_indices":[0],"total_extra_gets":1}`},
		{"clone PATCH", `{"clone_indices":[2],"total_extra_gets":1}`},
		{"clone DELETE", `{"clone_indices":[4],"total_extra_gets":1}`},
		{"clone 404 GET", `{"clone_indices":[5],"total_extra_gets":1}`},
		{"inconsistent total", `{"clone_indices":[1],"total_extra_gets":2}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tp := writeFixture(t, dir, tc.name+".json", tc.trace)
			outSeed := filepath.Join(dir, tc.name+".seed")
			outYAML := filepath.Join(dir, tc.name+".yaml")
			if err := run([]string{"augment", "--old-seed", oldSeed, "--old-yaml", oldYAML, "--trace", tp, "--out-seed", outSeed, "--out-yaml", outYAML}); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			// Must not leave output files behind on failure.
			if _, err := os.Stat(outYAML); !os.IsNotExist(err) {
				t.Fatalf("output YAML should not exist after failed augment for %s", tc.name)
			}
		})
	}
}

func TestAugmentRejectsNon200AndOtherMethodsAndInPlace(t *testing.T) {
	dir := t.TempDir()
	oldSeed := writeFixture(t, dir, "old.seed", sampleSeed)
	oldYAML := writeFixture(t, dir, "old.yaml", sampleCassetteYAML)

	// In-place guard.
	trace := writeFixture(t, dir, "t.json", `{"clone_indices":[1],"total_extra_gets":1}`)
	if err := run([]string{"augment", "--old-seed", oldSeed, "--old-yaml", oldYAML, "--trace", trace, "--out-seed", oldSeed, "--out-yaml", filepath.Join(dir, "n.yaml")}); err == nil {
		t.Fatalf("expected error for identical old-seed and out-seed")
	}
	if err := run([]string{"augment", "--old-seed", oldSeed, "--old-yaml", oldYAML, "--trace", trace, "--out-seed", filepath.Join(dir, "n.seed"), "--out-yaml", oldYAML}); err == nil {
		t.Fatalf("expected error for identical old-yaml and out-yaml")
	}

	// Non-GET methods and non-200 status codes.
	for _, spec := range []struct {
		method string
		code   string
		status string
	}{
		{"PUT", "200", "200 OK"},
		{"HEAD", "200", "200 OK"},
		{"OPTIONS", "200", "200 OK"},
		{"GET", "201", "201 Created"},
		{"GET", "204", "204 No Content"},
		{"GET", "304", "304 Not Modified"},
		{"GET", "500", "500 Internal Server Error"},
		{"GET", `"200"`, "200 OK"},
		{"GET", "200", "404 Not Found"},
	} {
		y := fmt.Sprintf("---\nversion: 1\ninteractions:\n- request:\n    method: %s\n    url: https://example.com/x\n  response:\n    body: \"\"\n    code: %s\n    status: %s\n", spec.method, spec.code, spec.status)
		yp := writeFixture(t, dir, "bad.yaml", y)
		tp := writeFixture(t, dir, "bad.json", `{"clone_indices":[0],"total_extra_gets":1}`)
		if err := run([]string{"augment", "--old-seed", oldSeed, "--old-yaml", yp, "--trace", tp, "--out-seed", filepath.Join(dir, "o.seed"), "--out-yaml", filepath.Join(dir, "o.yaml")}); err == nil {
			t.Fatalf("expected augment to reject %+v", spec)
		}
	}
}

func makeYAMLWithOrder(t *testing.T, indices []int) []byte {
	t.Helper()
	doc, _, seq, err := parseCassetteYAML([]byte(sampleCassetteYAML))
	if err != nil {
		t.Fatal(err)
	}
	orig := seq.Content
	seq.Content = nil
	for _, idx := range indices {
		seq.Content = append(seq.Content, deepCopyNode(orig[idx]))
	}
	out, err := encodeCassetteYAML(doc, []byte(sampleCassetteYAML))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestVerifyAuditNegativeCases(t *testing.T) {
	baseSeed := []byte(sampleSeed)
	baseYAML := []byte(sampleCassetteYAML)

	// Valid augmented YAML: [0, 1, 1, 2, 3, 4, 5]
	validAug := makeYAMLWithOrder(t, []int{0, 1, 1, 2, 3, 4, 5})
	if rep, err := verifyCassetteBytes(baseSeed, baseYAML, baseSeed, validAug, "old", "new"); err != nil || !rep.Verified {
		t.Fatalf("expected validAug to pass, got err=%v rep=%+v", err, rep)
	}

	mutatedBody := bytes.Replace(baseYAML, []byte(`"state":"ACTIVE","count":2`), []byte(`"state":"MUTATED","count":2`), 1)
	mutatedClone := bytes.Replace(validAug, []byte(`"count":1`), []byte(`"count":9`), 1)
	mutatedHeader := bytes.Replace(baseYAML, []byte(`"2024-01"`), []byte(`"2024-02"`), 1)
	mutatedURL := bytes.Replace(baseYAML, []byte(`updateMask=count`), []byte(`updateMask=name`), 1)
	mutatedVersion := bytes.Replace(baseYAML, []byte(`version: 1`), []byte(`version: 2`), 1)
	extraTopKey := bytes.Replace(baseYAML, []byte("version: 1\n"), []byte("version: 1\nextra: true\n"), 1)
	stringCode := bytes.Replace(baseYAML, []byte("code: 200\n"), []byte("code: \"200\"\n"), 1)

	cases := []struct {
		name    string
		newSeed []byte
		newYAML []byte
		wantErr string
	}{
		{"mismatched seed", []byte(sampleSeed + "1"), baseYAML, "seed SHA-256 mismatch"},
		{"seed trailing newline", []byte(sampleSeed + "\n"), baseYAML, "seed SHA-256 mismatch"},
		{"mutated body", baseSeed, mutatedBody, "interaction modified"},
		{"mutated clone", baseSeed, mutatedClone, "interaction modified"},
		{"mutated header", baseSeed, mutatedHeader, "interaction modified"},
		{"mutated url", baseSeed, mutatedURL, "interaction mismatch"},
		{"cloned POST", baseSeed, makeYAMLWithOrder(t, []int{0, 0, 1, 2, 3, 4, 5}), "illegal clone"},
		{"cloned PATCH", baseSeed, makeYAMLWithOrder(t, []int{0, 1, 2, 2, 3, 4, 5}), "illegal clone"},
		{"cloned DELETE", baseSeed, makeYAMLWithOrder(t, []int{0, 1, 2, 3, 4, 4, 5}), "illegal clone"},
		{"cloned 404 GET", baseSeed, makeYAMLWithOrder(t, []int{0, 1, 2, 3, 4, 5, 5}), "illegal clone"},
		{"deleted start", baseSeed, makeYAMLWithOrder(t, []int{1, 2, 3, 4, 5}), "interaction mismatch"},
		{"deleted middle", baseSeed, makeYAMLWithOrder(t, []int{0, 1, 3, 4, 5}), "interaction mismatch"},
		{"deleted end", baseSeed, makeYAMLWithOrder(t, []int{0, 1, 2, 3, 4}), "deleted/missing trailing"},
		{"out-of-order insertion of GET after PATCH", baseSeed, makeYAMLWithOrder(t, []int{0, 1, 2, 1, 3, 4, 5}), "interaction modified at old[3] / new[3]"},
		{"out-of-order insertion of GET after 404", baseSeed, makeYAMLWithOrder(t, []int{0, 1, 2, 3, 4, 5, 1}), "unexpected extra interaction at new[6]"},
		{"inserted GET at index 0", baseSeed, makeYAMLWithOrder(t, []int{1, 0, 1, 2, 3, 4, 5}), "interaction mismatch"},
		{"reordered interactions", baseSeed, makeYAMLWithOrder(t, []int{0, 3, 2, 1, 4, 5}), "interaction modified"},
		{"changed version", baseSeed, mutatedVersion, "top-level key"},
		{"extra top-level key", baseSeed, extraTopKey, "top-level key count changed"},
		{"string code mutation", baseSeed, stringCode, "interaction modified"},
		{"invalid yaml", baseSeed, []byte(":::not yaml::: ["), "parse new YAML"},
		{"second yaml document", baseSeed, append(slices.Clone(baseYAML), []byte("\n---\nversion: 1\n")...), "second YAML document"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep, err := verifyCassetteBytes(baseSeed, baseYAML, tc.newSeed, tc.newYAML, "old", "new")
			if err == nil {
				t.Fatalf("expected error containing %q, got nil (rep=%+v)", tc.wantErr, rep)
			}
			if rep != nil && rep.Verified {
				t.Fatalf("report.Verified must be false on failure")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
			}
		})
	}
}

func TestTracePatchApplyIdempotentRevert(t *testing.T) {
	dir := t.TempDir()
	acctestDir := filepath.Join(dir, "google-beta", "acctest")
	if err := os.MkdirAll(acctestDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Use the real upstream vcr_utils.go if available; otherwise skip-free minimal fixture.
	realVcrUtils := filepath.Join("..", "..", "mmv1", "third_party", "terraform", "acctest", "vcr_utils.go")
	content, err := os.ReadFile(realVcrUtils)
	if err != nil {
		content = []byte("package acctest\nfunc VcrTest() {\n\tc.Steps = steps\n\n\tresource.Test(t, c)\n}\nfunc HandleVCRConfiguration() {\n\t// Defines how VCR will match requests to responses.\n\trec.SetMatcher(NewVcrMatcherFunc(ctx))\n\n\treturn pollInterval, sleepUnit, rec, diags\n}\n")
	}
	vcrPath := filepath.Join(acctestDir, "vcr_utils.go")
	if err := os.WriteFile(vcrPath, content, 0o644); err != nil {
		t.Fatal(err)
	}

	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "Test")
	git("add", ".")
	git("commit", "-q", "-m", "init")

	// Apply.
	if err := run([]string{"trace-patch", "--provider-dir", dir}); err != nil {
		t.Fatalf("trace-patch apply failed: %v", err)
	}
	helperPath := filepath.Join(acctestDir, traceHelperFileName)
	if _, err := os.Stat(helperPath); err != nil {
		t.Fatalf("expected helper file created: %v", err)
	}
	patched, _ := os.ReadFile(vcrPath)
	if !strings.Contains(string(patched), "wrapVcrTestForIdentityTrace") || !strings.Contains(string(patched), "wrapRoundTripperForIdentityTrace") {
		t.Fatalf("expected both hooks injected into vcr_utils.go")
	}

	// Idempotent second apply.
	if err := run([]string{"trace-patch", "--provider-dir", dir}); err != nil {
		t.Fatalf("second trace-patch apply failed: %v", err)
	}
	patched2, _ := os.ReadFile(vcrPath)
	if string(patched2) != string(patched) {
		t.Fatalf("second apply altered vcr_utils.go")
	}

	// Revert.
	if err := run([]string{"trace-patch", "--provider-dir", dir, "--revert"}); err != nil {
		t.Fatalf("trace-patch revert failed: %v", err)
	}
	if _, err := os.Stat(helperPath); !os.IsNotExist(err) {
		t.Fatalf("expected helper file removed after revert")
	}
	if st := strings.TrimSpace(git("status", "--porcelain")); st != "" {
		t.Fatalf("expected clean git status after revert, got:\n%s", st)
	}
	reverted, _ := os.ReadFile(vcrPath)
	if !bytes.Equal(reverted, content) {
		t.Fatalf("reverted vcr_utils.go differs from original")
	}
}

func TestUploadDryRunAndValidation(t *testing.T) {
	dir := t.TempDir()
	cassDir := filepath.Join(dir, "cassettes")
	seed1 := writeFixture(t, cassDir, "TestAccA_one.seed", "111")
	yaml1 := writeFixture(t, cassDir, "TestAccA_one.yaml", sampleCassetteYAML)
	writeFixture(t, cassDir, "TestAccB_sub.seed", "222")
	writeFixture(t, cassDir, "TestAccB_sub.yaml", sampleCassetteYAML)
	// Stray unverified file that must NOT be included in the upload plan.
	writeFixture(t, cassDir, "TestAccStray.seed", "999")
	writeFixture(t, cassDir, "TestAccStray.yaml", sampleCassetteYAML)

	seed1SHA, _, _ := sha256File(seed1)
	yaml1SHA, _, _ := sha256File(yaml1)

	// 1. Flat array manifest with SHA-256 and subtest slash mapping.
	mArray := writeFixture(t, dir, "m_array.json", fmt.Sprintf(`[
  {"old":"TestAccOldA","new":"TestAccA_one","seed_sha256":"%s","new_yaml_sha256":"%s"},
  {"old":"TestAccOldB","new":"TestAccB/sub"}
]`, seed1SHA, yaml1SHA))
	if err := run([]string{"upload", "--pr", "12345", "--cassettes-dir", cassDir, "--manifest", mArray, "--dry-run", "--skip-auth-check"}); err != nil {
		t.Fatalf("upload dry-run (array) failed: %v", err)
	}
	entries, err := parseManifest(mArray)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := buildUploadDestination("ci-vcr-cassettes", "beta", 12345)
	if err != nil || dest != "gs://ci-vcr-cassettes/beta/refs/heads/auto-pr-12345/fixtures/" {
		t.Fatalf("unexpected dest: %q err=%v", dest, err)
	}
	gaDest, err := buildUploadDestination("ci-vcr-cassettes", "ga", 12345)
	if err != nil || gaDest != "gs://ci-vcr-cassettes/refs/heads/auto-pr-12345/fixtures/" {
		t.Fatalf("unexpected ga dest: %q err=%v", gaDest, err)
	}
	plan, err := buildUploadPlan(cassDir, entries, dest)
	if err != nil {
		t.Fatal(err)
	}
	if plan.TestCount != 2 || len(plan.Files) != 4 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	for _, f := range plan.Files {
		if strings.Contains(f, "Stray") {
			t.Fatalf("stray file leaked into upload plan: %s", f)
		}
	}

	// 2. Combined manifest (Wave 1 shape: resources[].tests[]).
	mCombined := writeFixture(t, dir, "m_combined.json", `{"resources":[{"product":"p","tests":[{"new":"TestAccA_one"}]}]}`)
	if err := run([]string{"upload", "--pr", "12345", "--cassettes-dir", cassDir, "--manifest", mCombined, "--dry-run", "--skip-auth-check"}); err != nil {
		t.Fatalf("upload dry-run (combined) failed: %v", err)
	}

	// 3. Object manifest ({"tests": [...]}).
	mObj := writeFixture(t, dir, "m_obj.json", `{"tests":[{"new":"TestAccB/sub"}]}`)
	if err := run([]string{"upload", "--pr", "12345", "--cassettes-dir", cassDir, "--manifest", mObj, "--dry-run", "--skip-auth-check"}); err != nil {
		t.Fatalf("upload dry-run (obj) failed: %v", err)
	}

	// Negative cases.
	writeFixture(t, cassDir, "TestAccEmpty.seed", "")
	writeFixture(t, cassDir, "TestAccEmpty.yaml", sampleCassetteYAML)

	badManifests := []struct {
		name    string
		content string
		pr      string
		wantErr string
	}{
		{"invalid pr", `[{"new":"TestAccA_one"}]`, "0", "--pr must be a positive integer"},
		{"empty manifest", `[]`, "1", "contains 0 tests"},
		{"missing yaml", `[{"new":"TestAccMissing"}]`, "1", "missing TestAccMissing.seed"},
		{"empty seed", `[{"new":"TestAccEmpty"}]`, "1", "empty file: TestAccEmpty.seed"},
		{"sha mismatch", `[{"new":"TestAccA_one","seed_sha256":"deadbeef"}]`, "1", "SHA-256 mismatch"},
		{"collision slash vs underscore", `[{"new":"TestAccB/sub"},{"new":"TestAccB_sub"}]`, "1", "collision"},
		{"path traversal", `[{"new":"../evil"}]`, "1", "path traversal"},
	}
	for _, tc := range badManifests {
		t.Run(tc.name, func(t *testing.T) {
			mp := writeFixture(t, dir, tc.name+".json", tc.content)
			err := run([]string{"upload", "--pr", tc.pr, "--cassettes-dir", cassDir, "--manifest", mp, "--dry-run", "--skip-auth-check"})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}
