package mmv1lint

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestSamplePrimaryResourceID(t *testing.T) {
	wantMsg := "use {{$.PrimaryResourceId}} instead of {{.PrimaryResourceId}} in sample templates"
	tests := []struct {
		name         string
		files        []ChangedFile
		wantFindings []Finding
	}{
		{
			name: "flags unqualified PrimaryResourceId variants and allows root-qualified",
			files: []ChangedFile{
				{
					Path: "mmv1/templates/terraform/samples/services/foo/foo_basic.tf.tmpl",
					After: []byte(`resource "google_foo" "{{.PrimaryResourceId}}" {
  name = "a"
}
resource "google_foo" "{{ .PrimaryResourceId }}" {
  name = "b"
}
resource "google_foo" "{{- .PrimaryResourceId -}}" {
  name = "c"
}
resource "google_foo" "{{$.PrimaryResourceId}}" {
  name = "d"
}
resource "google_foo" "{{ $.PrimaryResourceId }}" {
  name = "e"
}
resource "google_foo" "{{.PrimaryResourceIdOther}}" {
  name = "f"
}
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "sample-primary-resource-id",
					File:    "mmv1/templates/terraform/samples/services/foo/foo_basic.tf.tmpl",
					LineNum: 1,
					Line:    `resource "google_foo" "{{.PrimaryResourceId}}" {`,
					Message: wantMsg,
				},
				{
					Rule:    "sample-primary-resource-id",
					File:    "mmv1/templates/terraform/samples/services/foo/foo_basic.tf.tmpl",
					LineNum: 4,
					Line:    `resource "google_foo" "{{ .PrimaryResourceId }}" {`,
					Message: wantMsg,
				},
				{
					Rule:    "sample-primary-resource-id",
					File:    "mmv1/templates/terraform/samples/services/foo/foo_basic.tf.tmpl",
					LineNum: 7,
					Line:    `resource "google_foo" "{{- .PrimaryResourceId -}}" {`,
					Message: wantMsg,
				},
			},
		},
		{
			name: "diff-scoped flags only newly added line above pre-existing one",
			files: []ChangedFile{
				{
					Path: "mmv1/templates/terraform/samples/services/foo/foo_basic.tf.tmpl",
					Before: []byte(`resource "google_foo" "{{.PrimaryResourceId}}" {
}
`),
					After: []byte(`resource "google_bar" "{{.PrimaryResourceId}}" {
}
resource "google_foo" "{{.PrimaryResourceId}}" {
}
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "sample-primary-resource-id",
					File:    "mmv1/templates/terraform/samples/services/foo/foo_basic.tf.tmpl",
					LineNum: 1,
					Line:    `resource "google_bar" "{{.PrimaryResourceId}}" {`,
					Message: wantMsg,
				},
			},
		},
		{
			name: "ignores base_configs and non-tf-tmpl files",
			files: []ChangedFile{
				{
					Path:  "mmv1/templates/terraform/samples/base_configs/example_backing_file.tf.tmpl",
					After: []byte(`{{.PrimaryResourceId}}`),
				},
				{
					Path:  "mmv1/templates/terraform/samples/services/foo/foo.tf",
					After: []byte(`{{.PrimaryResourceId}}`),
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := samplePrimaryResourceIDRule.Check(tc.files)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.wantFindings, got); diff != "" {
				t.Errorf("findings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
