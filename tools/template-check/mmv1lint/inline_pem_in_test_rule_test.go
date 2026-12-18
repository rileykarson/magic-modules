package mmv1lint

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestInlinePEMInTest(t *testing.T) {
	privHeader := "-----BEGIN " + "PRIVATE KEY-----"
	rsaPrivHeader := "-----BEGIN " + "RSA PRIVATE KEY-----"
	pubHeader := "-----BEGIN " + "PUBLIC KEY-----"
	certHeader := "-----BEGIN " + "CERTIFICATE-----"
	wantMsg := "reuse committed PEM/key fixtures under test-fixtures/ via file() or filebase64() instead of inline or split PEM literals"

	tests := []struct {
		name         string
		files        []ChangedFile
		wantFindings []Finding
	}{
		{
			name: "flags inline, raw, split, and nested-call PEM headers in Go tests",
			files: []ChangedFile{
				{
					Path: "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					After: []byte("package foo_test\n" +
						"func TestAccFoo() {\n" +
						"\t_ = \"" + rsaPrivHeader + "\\nbody\\n\"\n" +
						"\t_ = \"-----BEGIN \" + \"PRIVATE KEY-----\"\n" +
						"\t_ = \"-----BEGIN \" +\n" +
						"\t\t\"PUBLIC \" +\n" +
						"\t\t\"KEY-----\"\n" +
						"\t_ = `line1\n" + certHeader + "\nline3`\n" +
						"\t_ = \"prefix \" + wrap(\"" + privHeader + "\")\n" +
						"\t// " + pubHeader + " in comment is ignored\n" +
						"\t_ = `file(\"test-fixtures/cert.pem\")`\n" +
						"}\n"),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "inline-pem-in-test",
					File:    "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					LineNum: 3,
					Line:    "\t_ = \"" + rsaPrivHeader + "\\nbody\\n\"",
					Message: wantMsg,
				},
				{
					Rule:    "inline-pem-in-test",
					File:    "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					LineNum: 4,
					Line:    "\t_ = \"-----BEGIN \" + \"PRIVATE KEY-----\"",
					Message: wantMsg,
				},
				{
					Rule:    "inline-pem-in-test",
					File:    "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					LineNum: 5,
					Line:    "\t_ = \"-----BEGIN \" +",
					Message: wantMsg,
				},
				{
					Rule:    "inline-pem-in-test",
					File:    "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					LineNum: 9,
					Line:    certHeader,
					Message: wantMsg,
				},
				{
					Rule:    "inline-pem-in-test",
					File:    "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					LineNum: 11,
					Line:    "\t_ = \"prefix \" + wrap(\"" + privHeader + "\")",
					Message: wantMsg,
				},
			},
		},
		{
			name: "flags inline PEM in sample .tf.tmpl and skips test-fixtures",
			files: []ChangedFile{
				{
					Path: "mmv1/templates/terraform/samples/services/foo/foo_basic.tf.tmpl",
					After: []byte("resource \"google_foo\" \"default\" {\n" +
						"  cert = <<EOF\n" +
						certHeader + "\n" +
						"EOF\n" +
						"}\n"),
				},
				{
					Path:  "mmv1/third_party/terraform/services/foo/test-fixtures/cert_test.go",
					After: []byte("package foo\nvar x = \"" + certHeader + "\"\n"),
				},
				{
					Path:  "mmv1/templates/terraform/samples/services/foo/test-fixtures/cert.tf.tmpl",
					After: []byte(certHeader + "\n"),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "inline-pem-in-test",
					File:    "mmv1/templates/terraform/samples/services/foo/foo_basic.tf.tmpl",
					LineNum: 3,
					Line:    certHeader,
					Message: wantMsg,
				},
			},
		},
		{
			name: "diff-scoped ignores pre-existing PEM headers and deduplicates .go.tmpl",
			files: []ChangedFile{
				{
					Path:   "mmv1/third_party/terraform/services/foo/resource_foo_test.go.tmpl",
					Before: []byte("package foo_test\nfunc TestAccOld() { _ = \"" + certHeader + "\" }\n"),
					After: []byte("package foo_test\n" +
						"func TestAccOld() { _ = \"" + certHeader + "\" }\n" +
						"{{- if eq $.TargetVersionName \"ga\" }}\n" +
						"func TestAccNew() {\n" +
						"{{- else }}\n" +
						"func TestAccNew() {\n" +
						"{{- end }}\n" +
						"\t_ = \"" + pubHeader + "\"\n" +
						"}\n"),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "inline-pem-in-test",
					File:    "mmv1/third_party/terraform/services/foo/resource_foo_test.go.tmpl",
					LineNum: 8,
					Line:    "\t_ = \"" + pubHeader + "\"",
					Message: wantMsg,
				},
			},
		},
		{
			name: "ignores non-PEM markers and unrelated paths",
			files: []ChangedFile{
				{
					Path: "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					After: []byte(`package foo_test
func TestAccFoo() {
	_ = "-----BEGIN PGP MESSAGE-----"
	_ = file("test-fixtures/key.pem")
}
`),
				},
				{
					Path:  "mmv1/third_party/terraform/acctest/helper_test.go",
					After: []byte("package acctest\nvar x = \"" + certHeader + "\"\n"),
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := inlinePEMInTestRule.Check(tc.files)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.wantFindings, got); diff != "" {
				t.Errorf("findings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
