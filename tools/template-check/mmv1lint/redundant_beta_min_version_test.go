package mmv1lint

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestRedundantBetaMinVersion(t *testing.T) {
	wantMsg := "redundant `min_version: beta` — enclosing resource or ancestor field is already beta-only"
	tests := []struct {
		name         string
		files        []ChangedFile
		wantFindings []Finding
	}{
		{
			name: "flags redundant min_version beta under beta resource regardless of key order",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/Bar.yaml",
					After: []byte(`name: Bar
parameters:
  - name: region
    type: String
    min_version: beta
properties:
  - name: items
    type: Array
    item_type:
      type: NestedObject
      min_version: beta
      properties:
        - name: child
          type: String
          min_version: "Beta"
  - name: mapping
    type: Map
    value_type:
      type: String
      min_version: beta
virtual_fields:
  - name: flag
    type: Boolean
    min_version: beta
min_version: beta
samples:
  - name: bar_basic
    min_version: beta
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "redundant-beta-min-version",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 5,
					Line:    "    min_version: beta",
					Message: wantMsg,
				},
				{
					Rule:    "redundant-beta-min-version",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 11,
					Line:    "      min_version: beta",
					Message: wantMsg,
				},
				{
					Rule:    "redundant-beta-min-version",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 15,
					Line:    `          min_version: "Beta"`,
					Message: wantMsg,
				},
				{
					Rule:    "redundant-beta-min-version",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 20,
					Line:    "      min_version: beta",
					Message: wantMsg,
				},
				{
					Rule:    "redundant-beta-min-version",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 24,
					Line:    "    min_version: beta",
					Message: wantMsg,
				},
			},
		},
		{
			name: "flags nested beta field under beta ancestor on GA resource but allows siblings",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/Bar.yml",
					After: []byte(`name: Bar
properties:
  - name: beta_parent
    type: NestedObject
    min_version: beta
    properties:
      - name: nested_child
        type: String
        min_version: beta
  - name: beta_sibling
    type: String
    min_version: beta
  - name: ga_parent
    type: NestedObject
    properties:
      - name: beta_leaf
        type: String
        min_version: beta
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "redundant-beta-min-version",
					File:    "mmv1/products/foo/Bar.yml",
					LineNum: 9,
					Line:    "        min_version: beta",
					Message: wantMsg,
				},
			},
		},
		{
			name: "diff-scoped ignores pre-existing redundant min_version beta",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/Bar.yaml",
					Before: []byte(`name: Bar
min_version: beta
properties:
  - name: legacy
    type: String
    min_version: beta
`),
					After: []byte(`name: Bar
min_version: beta
properties:
  - name: legacy
    type: String
    min_version: beta
  - name: added
    type: String
    min_version: beta
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "redundant-beta-min-version",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 9,
					Line:    "    min_version: beta",
					Message: wantMsg,
				},
			},
		},
		{
			name: "skips product.yaml, go_product.yaml, and non-product files",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/product.yaml",
					After: []byte(`name: Foo
min_version: beta
properties:
  - name: x
    min_version: beta
`),
				},
				{
					Path: "mmv1/products/foo/go_product.yaml",
					After: []byte(`name: Foo
min_version: beta
properties:
  - name: x
    min_version: beta
`),
				},
				{
					Path: "docs/other.yaml",
					After: []byte(`name: Foo
min_version: beta
properties:
  - name: x
    min_version: beta
`),
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := redundantBetaMinVersionRule.Check(tc.files)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.wantFindings, got); diff != "" {
				t.Errorf("findings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
