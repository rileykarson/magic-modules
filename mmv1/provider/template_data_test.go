// Copyright 2026 Google Inc.
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/product"
)

func TestGenerateFile(t *testing.T) {
	mockFS := fstest.MapFS{
		"templates/test.go.tmpl": &fstest.MapFile{
			Data: []byte(`package test
{{if .Content}}
// Some content
{{.Content}}
{{end}}`),
		},
		"templates/empty.go.tmpl": &fstest.MapFile{
			Data: []byte(`{{if .Content}}package test
{{.Content}}{{end}}`),
		},
		"templates/whitespace.go.tmpl": &fstest.MapFile{
			Data: []byte(`
   
{{if .Content}}
{{.Content}}
{{end}}
   
`),
		},
	}

	tempDir := t.TempDir()

	td := NewTemplateData(tempDir, "ga", mockFS)

	tests := []struct {
		name         string
		filePath     string
		templatePath string
		input        any
		goFormat     bool
		templates    []string
		wantWrite    bool
		wantContent  string
	}{
		{
			name:         "standard template with content",
			filePath:     filepath.Join(tempDir, "standard.go"),
			templatePath: "templates/test.go.tmpl",
			input:        map[string]any{"Content": "var x = 1"},
			goFormat:     true,
			templates:    []string{"templates/test.go.tmpl"},
			wantWrite:    true,
			wantContent:  "package test\n\n// Some content\nvar x = 1\n", // formatted
		},
		{
			name:         "empty template output",
			filePath:     filepath.Join(tempDir, "empty.go"),
			templatePath: "templates/empty.go.tmpl",
			input:        map[string]any{"Content": ""},
			goFormat:     true,
			templates:    []string{"templates/empty.go.tmpl"},
			wantWrite:    false,
		},
		{
			name:         "whitespace-only template output",
			filePath:     filepath.Join(tempDir, "whitespace.go"),
			templatePath: "templates/whitespace.go.tmpl",
			input:        map[string]any{"Content": ""},
			goFormat:     true,
			templates:    []string{"templates/whitespace.go.tmpl"},
			wantWrite:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			td.GenerateFile(tc.filePath, tc.templatePath, tc.input, tc.goFormat, tc.templates...)

			_, err := os.Stat(tc.filePath)
			exists := !os.IsNotExist(err)

			if tc.wantWrite != exists {
				t.Fatalf("expected write: %t, got: %t", tc.wantWrite, exists)
			}

			if tc.wantWrite {
				content, err := os.ReadFile(tc.filePath)
				if err != nil {
					t.Fatalf("failed to read file: %v", err)
				}
				if string(content) != tc.wantContent {
					t.Errorf("expected content:\n%q\ngot:\n%q", tc.wantContent, string(content))
				}
			}
		})
	}
}

func TestGenerateMetadataFile(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	td := NewTemplateData(tempDir, "ga", fstest.MapFS{})

	p := &api.Product{
		Name: "Example",
		Version: &product.Version{
			Name:    "ga",
			BaseUrl: "https://example.googleapis.com/v1/",
		},
	}
	res := api.Resource{
		Name:            "Widget",
		ProductMetadata: p,
		SourceYamlFile:  "products/example/Widget.yaml",
		BaseUrl:         "projects/{{project}}/locations/{{location}}/widgets",
		Properties: []*api.Type{
			{
				Name:    "longFieldNameForNoWrapCheck",
				ApiName: "longFieldNameForNoWrapCheck",
				Type:    "String",
			},
		},
	}
	res.SetDefault(p)

	outPath := filepath.Join(tempDir, "resource_example_widget_generated_meta.yaml")
	td.GenerateMetadataFile(outPath, res)

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("failed to read generated metadata: %v", err)
	}
	content := string(raw)
	if !strings.Contains(content, "fields:\n    - ") {
		t.Errorf("expected v3-compatible 4-space non-compact sequence indentation in metadata YAML, got:\n%s", content)
	}
}
