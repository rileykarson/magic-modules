package mmv1lint

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestIgnoreReadInArray(t *testing.T) {
	wantMsg := "`ignore_read: true` is not supported inside an Array of NestedObject (tpg#23630)"
	tests := []struct {
		name         string
		files        []ChangedFile
		wantFindings []Finding
	}{
		{
			name: "flags ignore_read inside Array of NestedObject even with comment or deeper nesting",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/Bar.yaml",
					After: []byte(`name: Bar
properties:
  - name: items
    type: Array
    item_type:
      type: NestedObject
      properties:
        - name: secret
          type: String
          # API does not return secret
          ignore_read: true
        - name: nested
          type: NestedObject
          properties:
            - name: deep_secret
              type: String
              ignore_read: true
        - name: ok
          type: String
          ignore_read: false
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "ignore-read-in-array",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 11,
					Line:    "          ignore_read: true",
					Message: wantMsg,
				},
				{
					Rule:    "ignore-read-in-array",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 17,
					Line:    "              ignore_read: true",
					Message: wantMsg,
				},
			},
		},
		{
			name: "allows ignore_read on Array itself, Array of String, and standalone NestedObject",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/Bar.yml",
					After: []byte(`name: Bar
properties:
  - name: whole_array
    type: Array
    ignore_read: true
    item_type:
      type: NestedObject
      properties:
        - name: id
          type: String
  - name: tags
    type: Array
    item_type:
      type: String
      ignore_read: true
  - name: obj
    type: NestedObject
    properties:
      - name: secret
        type: String
        ignore_read: true
`),
				},
			},
		},
		{
			name: "diff-scoped ignores pre-existing ignore_read in Array of NestedObject",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/Bar.yaml",
					Before: []byte(`name: Bar
properties:
  - name: items
    type: Array
    item_type:
      type: NestedObject
      properties:
        - name: legacy
          type: String
          ignore_read: true
`),
					After: []byte(`name: Bar
properties:
  - name: items
    type: Array
    item_type:
      type: NestedObject
      properties:
        - name: legacy
          type: String
          ignore_read: true
        - name: added
          type: String
          ignore_read: true
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "ignore-read-in-array",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 13,
					Line:    "          ignore_read: true",
					Message: wantMsg,
				},
			},
		},
		{
			name: "handles item_type before type in YAML mapping",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/Bar.yaml",
					After: []byte(`name: Bar
properties:
  - name: items
    item_type:
      properties:
        - name: secret
          type: String
          ignore_read: true
      type: NestedObject
    type: Array
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "ignore-read-in-array",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 8,
					Line:    "          ignore_read: true",
					Message: wantMsg,
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ignoreReadInArrayRule.Check(tc.files)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.wantFindings, got); diff != "" {
				t.Errorf("findings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
