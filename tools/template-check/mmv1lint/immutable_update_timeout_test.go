package mmv1lint

import "testing"

func TestImmutableUpdateTimeoutRule(t *testing.T) {
	const yamlPath = "mmv1/products/translate/AdaptiveMtDataset.yaml"

	tests := []struct {
		name      string
		path      string
		before    string
		after     string
		wantCount int
		wantLines []int
	}{
		{
			name: "flags timeouts and async.operation.timeouts update_minutes on immutable resource",
			path: yamlPath,
			after: `---
name: AdaptiveMtDataset
immutable: true
timeouts:
  insert_minutes: 20
  update_minutes: 20
  delete_minutes: 20
async:
  operation:
    timeouts:
      update_minutes: 30
properties:
  - name: displayName
    type: String
`,
			wantCount: 2,
			wantLines: []int{6, 11},
		},
		{
			name: "allows mutable resource",
			path: yamlPath,
			after: `---
name: AdaptiveMtDataset
timeouts:
  update_minutes: 20
properties:
  - name: displayName
    type: String
`,
			wantCount: 0,
		},
		{
			name: "allows immutable resource with top-level KeyValueLabels",
			path: yamlPath,
			after: `---
name: AdaptiveMtDataset
immutable: true
timeouts:
  update_minutes: 20
properties:
  - name: labels
    type: KeyValueLabels
`,
			wantCount: 0,
		},
		{
			name: "allows immutable resource with virtual_fields",
			path: yamlPath,
			after: `---
name: AdaptiveMtDataset
immutable: true
timeouts:
  update_minutes: 20
virtual_fields:
  - name: deletion_policy
    type: String
`,
			wantCount: 0,
		},
		{
			name: "allows immutable resource with nested update_url",
			path: yamlPath,
			after: `---
name: AdaptiveMtDataset
immutable: true
timeouts:
  update_minutes: 20
properties:
  - name: config
    type: NestedObject
    properties:
      - name: mode
        type: String
        update_url: 'projects/{{project}}/locations/{{location}}/setMode'
`,
			wantCount: 0,
		},
		{
			name: "allows excluded immutable resource",
			path: yamlPath,
			after: `---
name: AdaptiveMtDataset
exclude: true
immutable: true
timeouts:
  update_minutes: 20
`,
			wantCount: 0,
		},
		{
			name: "skips pre-existing update_minutes in diff",
			path: yamlPath,
			before: `---
name: AdaptiveMtDataset
immutable: true
timeouts:
  insert_minutes: 20
  update_minutes: 20
  delete_minutes: 20
`,
			after: `---
name: AdaptiveMtDataset
immutable: true
timeouts:
  insert_minutes: 30
  update_minutes: 20
  delete_minutes: 20
`,
			wantCount: 0,
		},
		{
			name: "handles multi-document YAML and ignores product.yaml",
			path: yamlPath,
			after: `---
name: First
immutable: false
timeouts:
  update_minutes: 20
---
name: Second
immutable: true
timeouts:
  update_minutes: 15
`,
			wantCount: 1,
			wantLines: []int{10},
		},
		{
			name: "ignores product metadata yaml",
			path: "mmv1/products/translate/product.yaml",
			after: `---
name: translate
immutable: true
timeouts:
  update_minutes: 20
`,
			wantCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			findings, err := immutableUpdateTimeoutRule.Check([]ChangedFile{{
				Path:   tc.path,
				Before: []byte(tc.before),
				After:  []byte(tc.after),
			}})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(findings) != tc.wantCount {
				t.Fatalf("got %d findings, want %d: %+v", len(findings), tc.wantCount, findings)
			}
			for i, wantLine := range tc.wantLines {
				if findings[i].LineNum != wantLine {
					t.Errorf("finding[%d].LineNum = %d, want %d (line: %q)", i, findings[i].LineNum, wantLine, findings[i].Line)
				}
			}
		})
	}
}
