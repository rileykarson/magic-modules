package copy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestProcessResourceFile_ValidAndAliases(t *testing.T) {
	tmpDir := t.TempDir()
	examplesDir := filepath.Join(tmpDir, "examples")
	samplesDir := filepath.Join(tmpDir, "samples")
	if err := os.MkdirAll(examplesDir, 0755); err != nil {
		t.Fatalf("failed to create examples dir: %v", err)
	}

	tmplPath := filepath.Join(examplesDir, "feed_basic.tf.tmpl")
	if err := os.WriteFile(tmplPath, []byte(`resource "google_chronicle_feed" "default" { name = "$.Vars.name" }`), 0644); err != nil {
		t.Fatalf("failed to write template: %v", err)
	}

	// Includes unknown fields and YAML anchors/aliases (matching real MMv1 YAMLs
	// such as mmv1/products/chronicle/Feed.yaml).
	yamlPath := filepath.Join(tmpDir, "Feed.yaml")
	yamlContent := `---
name: Feed
properties:
  - name: a
    exactly_one_of: &all_settings
      - a
      - b
  - name: b
    exactly_one_of: *all_settings
examples:
  - name: feed_basic
    primary_resource_id: default
`
	if err := os.WriteFile(yamlPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write yaml: %v", err)
	}

	if err := ProcessResourceFile(yamlPath, "chronicle", examplesDir, samplesDir); err != nil {
		t.Fatalf("ProcessResourceFile failed: %v", err)
	}

	copiedPath := filepath.Join(samplesDir, "chronicle", "feed_basic.tf.tmpl")
	copiedBytes, err := os.ReadFile(copiedPath)
	if err != nil {
		t.Fatalf("expected copied template at %s: %v", copiedPath, err)
	}
	if !strings.Contains(string(copiedBytes), "$.ResourceIdVars.name") {
		t.Errorf("expected $.Vars to be rewritten to $.ResourceIdVars, got: %s", string(copiedBytes))
	}
}

func TestProcessResourceFile_StrictYAMLValidation(t *testing.T) {
	cases := map[string]struct {
		content        string
		wantLoadErrors bool
		wantLoadError  bool
		wantErrContain string
	}{
		"duplicate keys rejected": {
			content: `---
name: AccessLevel
name: DuplicateName
examples: []
`,
			wantLoadErrors: true,
			wantErrContain: "already defined",
		},
		"multi-document yaml rejected": {
			content: `---
name: First
---
name: Second
`,
			wantLoadErrors: true,
			wantErrContain: "expected single document",
		},
		"empty yaml rejected": {
			content:        ``,
			wantLoadErrors: true,
			wantErrContain: "no documents in stream",
		},
		"explicit merge tag rejected": {
			content: `---
name: AccessLevel
!!merge <<:
  description: merged
`,
			wantLoadError:  true,
			wantErrContain: "merge-key: merge tag is disabled",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tmpDir := t.TempDir()
			yamlPath := filepath.Join(tmpDir, "Resource.yaml")
			if err := os.WriteFile(yamlPath, []byte(tc.content), 0644); err != nil {
				t.Fatalf("failed to write yaml: %v", err)
			}

			err := ProcessResourceFile(yamlPath, "svc", tmpDir, filepath.Join(tmpDir, "samples"))
			if err == nil {
				t.Fatalf("expected error for %s, got nil", name)
			}
			if !strings.Contains(err.Error(), tc.wantErrContain) {
				t.Errorf("expected error containing %q, got: %v", tc.wantErrContain, err)
			}
			if tc.wantLoadErrors {
				var loadErrs *yaml.LoadErrors
				if !errors.As(err, &loadErrs) {
					t.Errorf("expected *yaml.LoadErrors, got %T: %v", err, err)
				}
			}
			if tc.wantLoadError {
				var loadErr *yaml.LoadError
				if !errors.As(err, &loadErr) {
					t.Errorf("expected *yaml.LoadError, got %T: %v", err, err)
				}
			}
		})
	}
}
