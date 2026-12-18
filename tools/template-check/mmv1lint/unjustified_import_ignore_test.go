package mmv1lint

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestUnjustifiedImportIgnore(t *testing.T) {
	tests := []struct {
		name         string
		files        []ChangedFile
		wantFindings []Finding
	}{
		{
			name: "flags unjustified string literals including multiple on one line",
			files: []ChangedFile{
				{
					Path: "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					After: []byte(`package foo_test

func TestAccFoo() {
	_ = step{
		ImportStateVerifyIgnore: []string{"secret", "labels", "password"},
	}
}
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "unjustified-import-ignore",
					File:    "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					LineNum: 5,
					Line:    `		ImportStateVerifyIgnore: []string{"secret", "labels", "password"},`,
					Message: "`ImportStateVerifyIgnore` entry \"secret\" requires an adjacent `//` comment justifying the API behavior that prevents import verification",
				},
				{
					Rule:    "unjustified-import-ignore",
					File:    "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					LineNum: 5,
					Line:    `		ImportStateVerifyIgnore: []string{"secret", "labels", "password"},`,
					Message: "`ImportStateVerifyIgnore` entry \"password\" requires an adjacent `//` comment justifying the API behavior that prevents import verification",
				},
			},
		},
		{
			name: "allows commented key, commented elements, non-literals, and standard label/annotation fields",
			files: []ChangedFile{
				{
					Path: "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					After: []byte(`package foo_test

func TestAccFoo() {
	_ = step{
		ImportStateVerifyIgnore: []string{
			"labels",
			"terraform_labels",
			"effective_labels",
			"annotations",
			"terraform_annotations",
			"effective_annotations",
			"root_labels",
			"metadata.0.labels",
			"metadata.0.terraform_labels",
			"metadata.0.effective_labels",
			"metadata.0.annotations",
			"metadata.0.effective_annotations",
			dynamicField,
		},
	}
	_ = step{
		// Write-only API fields are omitted on GET
		ImportStateVerifyIgnore: []string{
			"secret",
			"token",
		},
	}
	_ = step{
		ImportStateVerifyIgnore: []string{"secret"}, // inline on key line
	}
	_ = step{
		ImportStateVerifyIgnore: []string{
			// omitted from read response
			"password",
			"api_key", // inline on element
		},
	}
}
`),
				},
			},
		},
		{
			name: "distant comment does not justify and template file deduplicates across beta/ga",
			files: []ChangedFile{
				{
					Path: "mmv1/third_party/terraform/services/foo/resource_foo_test.go.tmpl",
					After: []byte(`package foo_test

{{- if eq $.TargetVersionName "ga" }}
func TestAccFoo() {
{{- else }}
func TestAccFoo() {
{{- end }}
	// unrelated distant comment
	a := 1
	b := 2
	_ = a + b
	_ = step{
		ImportStateVerify: true,
		ImportStateVerifyIgnore: []string{
			"secret",
		},
	}
}
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "unjustified-import-ignore",
					File:    "mmv1/third_party/terraform/services/foo/resource_foo_test.go.tmpl",
					LineNum: 15,
					Line:    `			"secret",`,
					Message: "`ImportStateVerifyIgnore` entry \"secret\" requires an adjacent `//` comment justifying the API behavior that prevents import verification",
				},
			},
		},
		{
			name: "diff-scoped ignores pre-existing entries and flags newly added one",
			files: []ChangedFile{
				{
					Path: "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					Before: []byte(`package foo_test

func TestAccFoo() {
	_ = step{
		ImportStateVerifyIgnore: []string{
			"legacy",
		},
	}
}
`),
					After: []byte(`package foo_test

func TestAccFoo() {
	_ = step{
		ImportStateVerifyIgnore: []string{
			"legacy",
			"added",
		},
	}
}
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "unjustified-import-ignore",
					File:    "mmv1/third_party/terraform/services/foo/resource_foo_test.go",
					LineNum: 7,
					Line:    `			"added",`,
					Message: "`ImportStateVerifyIgnore` entry \"added\" requires an adjacent `//` comment justifying the API behavior that prevents import verification",
				},
			},
		},
		{
			name: "ignores non-test files",
			files: []ChangedFile{
				{
					Path: "mmv1/third_party/terraform/services/foo/resource_foo.go",
					After: []byte(`package foo

var s = step{ImportStateVerifyIgnore: []string{"secret"}}
`),
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := unjustifiedImportIgnoreRule.Check(tc.files)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.wantFindings, got); diff != "" {
				t.Errorf("findings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
