package acctest

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestParseMetadataYAML_Valid(t *testing.T) {
	input := `
resource: 'google_example_widget'
generation_type: 'mmv1'
source_file: 'products/example/Widget.yaml'
api_service_name: 'example.googleapis.com'
api_version: 'v1'
api_resource_type_kind: 'Widget'
cai_asset_name_formats:
  - '//example.googleapis.com/projects/{{project}}/widgets/{{name}}'
api_variant_patterns:
  - 'projects/{project}/widgets/{widget}'
autogen_status: true
autogen_version: 2
fields:
  - api_field: 'displayName'
  - api_field: 'rawConfig'
    field: 'config_json'
    json: true
  - field: 'deletion_policy'
    provider_only: true
`
	got, err := parseMetadataYAML([]byte(input))
	if err != nil {
		t.Fatalf("parseMetadataYAML() unexpected error: %v", err)
	}

	want := Metadata{
		Resource:            "google_example_widget",
		GenerationType:      "mmv1",
		SourceFile:          "products/example/Widget.yaml",
		ApiServiceName:      "example.googleapis.com",
		ApiVersion:          "v1",
		ApiResourceTypeKind: "Widget",
		CaiAssetNameFormats: []string{"//example.googleapis.com/projects/{{project}}/widgets/{{name}}"},
		ApiVariantPatterns:  []string{"projects/{project}/widgets/{widget}"},
		AutogenStatus:       true,
		AutogenVersion:      2,
		Fields: []MetadataField{
			{ApiField: "displayName"},
			{ApiField: "rawConfig", Field: "config_json", Json: true},
			{Field: "deletion_policy", ProviderOnly: true},
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseMetadataYAML() mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}
	if got.Path != "" || got.ServicePackage != "" || got.FileName != "" {
		t.Fatalf("expected internal metadata fields to remain empty, got Path=%q ServicePackage=%q FileName=%q",
			got.Path, got.ServicePackage, got.FileName)
	}
}

func TestParseMetadataYAML_RejectsInvalidInputs(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		wantErrSubstr  string
		wantLoadErrors bool
		wantLoadError  bool
	}{
		{
			name: "unknown top-level field",
			input: `
resource: 'google_example_widget'
cai_asset_name_format: '//example.googleapis.com/{{name}}'
`,
			wantErrSubstr:  "cai_asset_name_format",
			wantLoadErrors: true,
		},
		{
			name: "unknown nested field attribute",
			input: `
resource: 'google_example_widget'
fields:
  - api_field: 'name'
    unknown_attr: true
`,
			wantErrSubstr:  "unknown_attr",
			wantLoadErrors: true,
		},
		{
			name: "internal Path field rejected via yaml:- tag",
			input: `
resource: 'google_example_widget'
path: '/fake/path'
`,
			wantErrSubstr:  "path",
			wantLoadErrors: true,
		},
		{
			name: "internal ServicePackage field rejected via yaml:- tag",
			input: `
resource: 'google_example_widget'
servicepackage: 'fake'
`,
			wantErrSubstr:  "servicepackage",
			wantLoadErrors: true,
		},
		{
			name: "internal FileName field rejected via yaml:- tag",
			input: `
resource: 'google_example_widget'
filename: 'fake_meta.yaml'
`,
			wantErrSubstr:  "filename",
			wantLoadErrors: true,
		},
		{
			name: "duplicate top-level key",
			input: `
resource: 'google_example_widget'
api_version: 'v1'
api_version: 'v2'
`,
			wantErrSubstr: "already defined",
			wantLoadError: true,
		},
		{
			name: "duplicate nested field key",
			input: `
resource: 'google_example_widget'
fields:
  - api_field: 'name'
    api_field: 'other'
`,
			wantErrSubstr: "already defined",
			wantLoadError: true,
		},
		{
			name: "multi-document stream rejected",
			input: `
resource: 'google_example_widget'
---
resource: 'google_example_other'
`,
			wantErrSubstr: "single document",
			wantLoadError: true,
		},
		{
			name:           "empty document rejected",
			input:          "# comment only\n",
			wantErrSubstr:  "no documents",
			wantLoadErrors: true,
		},
		{
			name: "alias reference rejected",
			input: `
resource: &res 'google_example_widget'
source_file: *res
`,
			wantErrSubstr: "alias",
			wantLoadError: true,
		},
		{
			name: "plain merge key rejected",
			input: `
resource: 'google_example_widget'
<<:
  api_version: 'v1'
`,
			wantErrSubstr:  "<<",
			wantLoadErrors: true,
		},
		{
			name: "explicit merge tag rejected",
			input: `
resource: 'google_example_widget'
!!merge "<<":
  api_version: 'v1'
`,
			wantErrSubstr: "merge",
			wantLoadError: true,
		},
		{
			name: "syntax error",
			input: `
resource: 'google_example_widget'
fields: [unterminated
`,
			wantLoadError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseMetadataYAML([]byte(tc.input))
			if err == nil {
				t.Fatalf("parseMetadataYAML() succeeded, expected error")
			}
			if tc.wantErrSubstr != "" && !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErrSubstr)) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.wantErrSubstr)
			}
			if tc.wantLoadErrors {
				var loadErrs *yaml.LoadErrors
				if !errors.As(err, &loadErrs) || len(loadErrs.Errors) == 0 {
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

func TestPopulateFromDir_StructuredDiagnosticsAndInternalFields(t *testing.T) {
	t.Run("valid files populate internal metadata from filesystem", func(t *testing.T) {
		servicesDir := filepath.Join(t.TempDir(), "services")
		pkgDir := filepath.Join(servicesDir, "example")
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			t.Fatalf("mkdir failed: %v", err)
		}

		metaPath := filepath.Join(pkgDir, "resource_example_widget_meta.yaml")
		content := `resource: 'google_example_widget'
generation_type: 'handwritten'
api_service_name: 'example.googleapis.com'
api_version: 'v1'
api_resource_type_kind: 'Widget'
cai_asset_name_formats:
  - '//example.googleapis.com/projects/{{project}}/widgets/{{name}}'
fields:
  - api_field: 'name'
`
		if err := os.WriteFile(metaPath, []byte(content), 0o644); err != nil {
			t.Fatalf("write failed: %v", err)
		}

		mc := &MetadataCache{mutex: &sync.Mutex{}}
		if err := mc.populateFromDir(servicesDir); err != nil {
			t.Fatalf("populateFromDir() unexpected error: %v", err)
		}

		got, ok := mc.Get("google_example_widget")
		if !ok {
			t.Fatalf("expected google_example_widget in cache")
		}
		if got.Path != metaPath {
			t.Errorf("Path = %q, want %q", got.Path, metaPath)
		}
		if got.ServicePackage != "example" {
			t.Errorf("ServicePackage = %q, want %q", got.ServicePackage, "example")
		}
		if got.FileName != "resource_example_widget_meta.yaml" {
			t.Errorf("FileName = %q, want %q", got.FileName, "resource_example_widget_meta.yaml")
		}
	})

	t.Run("multiple construct errors surface line, column, and stage", func(t *testing.T) {
		servicesDir := filepath.Join(t.TempDir(), "services")
		pkgDir := filepath.Join(servicesDir, "example")
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			t.Fatalf("mkdir failed: %v", err)
		}

		metaPath := filepath.Join(pkgDir, "resource_example_bad_meta.yaml")
		content := "resource: 'google_example_bad'\nunknown_one: 'a'\nunknown_two: 'b'\n"
		if err := os.WriteFile(metaPath, []byte(content), 0o644); err != nil {
			t.Fatalf("write failed: %v", err)
		}

		mc := &MetadataCache{mutex: &sync.Mutex{}}
		err := mc.populateFromDir(servicesDir)
		if err == nil {
			t.Fatalf("populateFromDir() succeeded, expected error")
		}

		msg := err.Error()
		wantSnippets := []string{
			metaPath + ":2:1: [constructor]",
			"unknown_one",
			metaPath + ":3:1: [constructor]",
			"unknown_two",
		}
		for _, snippet := range wantSnippets {
			if !strings.Contains(msg, snippet) {
				t.Errorf("expected error message to contain %q, got:\n%s", snippet, msg)
			}
		}
	})

	t.Run("scanner error surfaces line, column, and stage", func(t *testing.T) {
		servicesDir := filepath.Join(t.TempDir(), "services")
		pkgDir := filepath.Join(servicesDir, "example")
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			t.Fatalf("mkdir failed: %v", err)
		}

		metaPath := filepath.Join(pkgDir, "resource_example_syntax_meta.yaml")
		content := "resource: 'google_example_syntax'\nfields: [unterminated\n"
		if err := os.WriteFile(metaPath, []byte(content), 0o644); err != nil {
			t.Fatalf("write failed: %v", err)
		}

		mc := &MetadataCache{mutex: &sync.Mutex{}}
		err := mc.populateFromDir(servicesDir)
		if err == nil {
			t.Fatalf("populateFromDir() succeeded, expected error")
		}

		msg := err.Error()
		if !strings.Contains(msg, metaPath+":") || !strings.Contains(msg, "[") {
			t.Errorf("expected path:line:col and [stage] diagnostic, got:\n%s", msg)
		}
	})
}
