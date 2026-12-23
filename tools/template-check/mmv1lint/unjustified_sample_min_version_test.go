package mmv1lint

import (
	"testing"
)

func TestUnjustifiedSampleMinVersionRule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		file      ChangedFile
		wantCount int
	}{
		{
			name: "resource and field min_version are ignored",
			file: ChangedFile{
				Path: "mmv1/products/example/Widget.yaml",
				After: []byte(`name: Widget
min_version: beta
properties:
  - name: foo
    type: String
    min_version: beta
samples:
  - name: widget_basic
    primary_resource_id: default
`),
			},
			wantCount: 0,
		},
		{
			name: "rejects unjustified sample min_version",
			file: ChangedFile{
				Path: "mmv1/products/example/Widget.yaml",
				After: []byte(`name: Widget
samples:
  - name: widget_beta_enum
    primary_resource_id: default
    min_version: beta
`),
			},
			wantCount: 1,
		},
		{
			name: "rejects unjustified step min_version",
			file: ChangedFile{
				Path: "mmv1/products/example/Widget.yaml",
				After: []byte(`name: Widget
samples:
  - name: widget_update
    primary_resource_id: default
    steps:
      - name: widget_basic
      - name: widget_beta_enum
        min_version: beta
`),
			},
			wantCount: 1,
		},
		{
			name: "allows commented sample and step min_version",
			file: ChangedFile{
				Path: "mmv1/products/example/Widget.yaml",
				After: []byte(`name: Widget
samples:
  - name: widget_beta_enum
    primary_resource_id: default
    # purpose = PRIVATE_NAT is beta-only at the API level on a GA String field
    min_version: beta
    steps:
      - name: widget_beta_step
        min_version: beta # requires beta-only server behavior
`),
			},
			wantCount: 0,
		},
		{
			name: "ignores pre-existing sample min_version when untouched",
			file: ChangedFile{
				Path: "mmv1/products/example/Widget.yaml",
				Before: []byte(`name: Widget
samples:
  - name: widget_legacy
    primary_resource_id: default
    min_version: beta
`),
				After: []byte(`name: Widget
samples:
  - name: widget_legacy
    primary_resource_id: default
    min_version: beta
  - name: widget_new
    primary_resource_id: default
`),
			},
			wantCount: 0,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			findings, err := unjustifiedSampleMinVersionRule.Check([]ChangedFile{tc.file})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(findings) != tc.wantCount {
				t.Fatalf("got %d findings (%+v), want %d", len(findings), findings, tc.wantCount)
			}
		})
	}
}
