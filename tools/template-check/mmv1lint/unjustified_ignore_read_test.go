package mmv1lint

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestUnjustifiedIgnoreRead(t *testing.T) {
	tests := []struct {
		name         string
		files        []ChangedFile
		wantFindings []Finding
	}{
		{
			name: "flags unjustified ignore_read and ignore_read_extra",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/Bar.yaml",
					After: []byte(`name: Bar
properties:
  - name: secret
    type: String
    ignore_read: true
  - name: other
    type: String
    ignore_read: "True"
samples:
  - name: bar_basic
    ignore_read_extra:
      - secret
      - deletion_protection
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "unjustified-ignore-read",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 5,
					Line:    "    ignore_read: true",
					Message: "`ignore_read: true` requires an adjacent `#` comment justifying the API behavior that requires ignoring reads",
				},
				{
					Rule:    "unjustified-ignore-read",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 8,
					Line:    `    ignore_read: "True"`,
					Message: "`ignore_read: true` requires an adjacent `#` comment justifying the API behavior that requires ignoring reads",
				},
				{
					Rule:    "unjustified-ignore-read",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 12,
					Line:    "      - secret",
					Message: "`ignore_read_extra` entry \"secret\" requires an adjacent `#` comment justifying the API behavior that requires ignoring reads",
				},
				{
					Rule:    "unjustified-ignore-read",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 13,
					Line:    "      - deletion_protection",
					Message: "`ignore_read_extra` entry \"deletion_protection\" requires an adjacent `#` comment justifying the API behavior that requires ignoring reads",
				},
			},
		},
		{
			name: "allows commented ignore_read, commented ignore_read_extra, and standard label/annotation fields",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/Bar.yml",
					After: []byte(`name: Bar
properties:
  - name: a
    type: String
    ignore_read: true # API does not return write-only field
  - name: b
    type: String
    # API omits field from GET response
    ignore_read: true
  # Write-only token field
  - name: c
    type: String
    ignore_read: true
  - name: d
    type: String
    ignore_read: false
samples:
  - name: bar_labels
    ignore_read_extra:
      - labels
      - terraform_labels
      - effective_labels
      - annotations
      - terraform_annotations
      - effective_annotations
      - root_labels
      - metadata.0.labels
      - metadata.0.terraform_labels
      - metadata.0.effective_labels
      - metadata.0.annotations
      - metadata.0.effective_annotations
  - name: bar_item_comments
    ignore_read_extra:
      # API does not return secret
      - secret
      - token # write-only
  - name: bar_key_comment
    # Client-side only fields
    ignore_read_extra:
      - force_destroy
      - deletion_protection
  - name: bar_flow_comment
    ignore_read_extra: ['foo'] # API omits foo on read
  # API omits password on read
  - name: bar_sample_comment
    steps:
      - name: bar_sample_step
        ignore_read_extra:
          - password
`),
				},
			},
		},
		{
			name: "comment on prior field, ancestor field, or empty hash does not justify",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/Bar.yaml",
					After: []byte(`name: Bar
# general resource comment
properties:
  # comment on first field
  - name: first
    type: String
  - name: second
    type: String
    ignore_read: true
  # comment on outer field
  - name: outer
    type: NestedObject
    properties:
      - name: inner
        type: String
        #
        ignore_read: true #
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "unjustified-ignore-read",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 9,
					Line:    "    ignore_read: true",
					Message: "`ignore_read: true` requires an adjacent `#` comment justifying the API behavior that requires ignoring reads",
				},
				{
					Rule:    "unjustified-ignore-read",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 17,
					Line:    "        ignore_read: true #",
					Message: "`ignore_read: true` requires an adjacent `#` comment justifying the API behavior that requires ignoring reads",
				},
			},
		},
		{
			name: "diff-scoped ignores pre-existing entries and examples->samples migration",
			files: []ChangedFile{
				{
					Path: "mmv1/products/foo/Bar.yaml",
					Before: []byte(`name: Bar
properties:
  - name: legacy
    type: String
    ignore_read: true
examples:
  - name: bar_basic
    ignore_read_extra:
      - legacy_extra
`),
					After: []byte(`name: Bar
properties:
  - name: legacy
    type: String
    ignore_read: true
samples:
  - name: bar_basic
    ignore_read_extra:
      - legacy_extra
      - new_extra
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "unjustified-ignore-read",
					File:    "mmv1/products/foo/Bar.yaml",
					LineNum: 10,
					Line:    "      - new_extra",
					Message: "`ignore_read_extra` entry \"new_extra\" requires an adjacent `#` comment justifying the API behavior that requires ignoring reads",
				},
			},
		},
		{
			name: "supports multi-document YAML and ignores non-product YAML",
			files: []ChangedFile{
				{
					Path: "docs/other.yaml",
					After: []byte(`properties:
  - name: secret
    ignore_read: true
`),
				},
				{
					Path: "mmv1/products/foo/Multi.yaml",
					After: []byte(`---
name: First
---
name: Second
properties:
  - name: secret
    ignore_read: true
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "unjustified-ignore-read",
					File:    "mmv1/products/foo/Multi.yaml",
					LineNum: 7,
					Line:    "    ignore_read: true",
					Message: "`ignore_read: true` requires an adjacent `#` comment justifying the API behavior that requires ignoring reads",
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := unjustifiedIgnoreReadRule.Check(tc.files)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.wantFindings, got); diff != "" {
				t.Errorf("findings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
