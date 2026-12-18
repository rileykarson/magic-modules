package mmv1lint

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestBundledCIInfra(t *testing.T) {
	wantMsg := "do not bundle .ci/infra/terraform/main.tf edits with mmv1/ changes; open a separate .ci PR after enabling the API on live CI projects (see .ci/infra/terraform/README.md)"
	tests := []struct {
		name         string
		files        []ChangedFile
		wantFindings []Finding
	}{
		{
			name: "flags single finding when main.tf and mmv1 files are both modified",
			files: []ChangedFile{
				{
					Path:   ".ci/infra/terraform/main.tf",
					Before: []byte("module \"project-services\" {\n}\n"),
					After:  []byte("module \"project-services\" {\n  activate_apis = [\"foo.googleapis.com\"]\n}\n"),
				},
				{
					Path:  "mmv1/products/foo/Bar.yaml",
					After: []byte("name: Bar\n"),
				},
				{
					Path:  "mmv1/templates/terraform/samples/services/foo/bar.tf.tmpl",
					After: []byte("resource \"google_foo_bar\" \"default\" {}\n"),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "bundled-ci-infra",
					File:    ".ci/infra/terraform/main.tf",
					LineNum: 1,
					Line:    `module "project-services" {`,
					Message: wantMsg,
				},
			},
		},
		{
			name: "allows standalone main.tf edit",
			files: []ChangedFile{
				{
					Path:   ".ci/infra/terraform/main.tf",
					Before: []byte("a\n"),
					After:  []byte("b\n"),
				},
				{
					Path:   ".ci/infra/terraform/README.md",
					Before: []byte("old\n"),
					After:  []byte("new\n"),
				},
			},
		},
		{
			name: "allows standalone mmv1 edit or unchanged main.tf or unchanged mmv1",
			files: []ChangedFile{
				{
					Path:   ".ci/infra/terraform/main.tf",
					Before: []byte("same\n"),
					After:  []byte("same\n"),
				},
				{
					Path:  "mmv1/products/foo/Bar.yaml",
					After: []byte("name: Bar\n"),
				},
			},
		},
		{
			name: "ignores deleted main.tf and unchanged mmv1",
			files: []ChangedFile{
				{
					Path:   ".ci/infra/terraform/main.tf",
					Before: []byte("old\n"),
					After:  nil,
				},
				{
					Path:  "mmv1/products/foo/Bar.yaml",
					After: []byte("name: Bar\n"),
				},
			},
		},
		{
			name: "ignores unchanged mmv1 when main.tf is modified",
			files: []ChangedFile{
				{
					Path:   ".ci/infra/terraform/main.tf",
					Before: []byte("old\n"),
					After:  []byte("new\n"),
				},
				{
					Path:   "mmv1/products/foo/Bar.yaml",
					Before: []byte("same\n"),
					After:  []byte("same\n"),
				},
				{
					Path:  "mmv1_extra/file.yaml",
					After: []byte("name: X\n"),
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := bundledCIInfraRule.Check(tc.files)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.wantFindings, got); diff != "" {
				t.Errorf("findings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
