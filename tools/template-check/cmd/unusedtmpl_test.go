package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
	"go.yaml.in/yaml/v4"
)

func TestProcessInput(t *testing.T) {
	fileList := []string{
		"mmv1/templates/terraform/examples/abc.tf.tmpl",
		"mmv1/templates/terraform/examples/abc.go.tmpl",
		"mmv1/templates/terraform/examples/subfolder/abc.tf.tmpl",
		"mmv1/templates/terraform/custom_flatten/abc.go.tmpl",
		"mmv1/templates/terraform/samples/services/workstations/workstation_cluster_custom_urls.tf.tmpl",
		"mmv1/templates/terraform/list_resource.go.tmpl",
		"mmv1/templates/terraform/samples/base_configs/query_test_file.go.tmpl",
	}
	tmpl, examples, samples, baseTmpls := processInputFiles(fileList)
	wantTmpl, wantExamples, wantSamples, wantBaseTmpls := []string{
		"mmv1/templates/terraform/examples/abc.go.tmpl",
		"mmv1/templates/terraform/examples/subfolder/abc.tf.tmpl",
		"mmv1/templates/terraform/custom_flatten/abc.go.tmpl",
	}, []string{
		"mmv1/templates/terraform/examples/abc.tf.tmpl",
	}, []string{
		"mmv1/templates/terraform/samples/services/workstations/workstation_cluster_custom_urls.tf.tmpl",
	}, []string{
		"mmv1/templates/terraform/list_resource.go.tmpl",
		"mmv1/templates/terraform/samples/base_configs/query_test_file.go.tmpl",
	}

	if diff := cmp.Diff(wantTmpl, tmpl); diff != "" {
		t.Errorf("processInputFiles() got diff(-want, got) for template files = %s", diff)
	}
	if diff := cmp.Diff(wantExamples, examples); diff != "" {
		t.Errorf("processInputFiles() got diff(-want, got) for example files = %s", diff)
	}
	if diff := cmp.Diff(wantSamples, samples); diff != "" {
		t.Errorf("processInputFiles() got diff(-want, got) for sample files = %s", diff)
	}
	if diff := cmp.Diff(wantBaseTmpls, baseTmpls); diff != "" {
		t.Errorf("processInputFiles() got diff(-want, got) for base template files = %s", diff)
	}
}

func TestFindTmpls(t *testing.T) {
	yamlFiles := []string{"testdata/product.yaml", "testdata/resource1.yaml", "testdata/resource2.yaml"}
	got, err := findTmpls(yamlFiles)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{
		"templates/terraform/custom_flatten/bigquery_table_ref_query_destinationtable.go.tmpl": true,
		"templates/terraform/custom_expand/bigquery_table_ref.go.tmpl":                         true,
		"templates/terraform/constants/bigquery_job.go.tmpl":                                   true,
		"templates/terraform/encoders/bigquery_job.go.tmpl":                                    true,
		"templates/terraform/custom_flatten/bigquery_table_ref_extract_sourcetable.go.tmpl":    true,
		"templates/terraform/custom_flatten/bigquery_kms_version.go.tmpl":                      true,
		"templates/terraform/custom_flatten/bigquery_table_ref_copy_destinationtable.go.tmpl":  true,
		"templates/terraform/custom_expand/bigquery_table_ref_array.go.tmpl":                   true,
		"templates/terraform/custom_flatten/bigquery_table_ref_copy_sourcetables.go.tmpl":      true,
		"templates/terraform/custom_flatten/bigquery_table_ref_load_destinationtable.go.tmpl":  true,
		"templates/terraform/custom_expand/bigquery_dataset_ref.go.tmpl":                       true,
		"templates/terraform/custom_flatten/bigquery_dataset_ref.go.tmpl":                      true,
		"templates/terraform/iam/example_config_body/app_engine_service.tf.tmpl":               true,
		"templates/terraform/state_migrations/big_query_job.go.tmpl":                           true,
		"custom/path/to/step2.tf.tmpl":                                                         true,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("findTmpls() got unexpected diff(-want, got) = %s", diff)
	}

}

func TestFindExamples(t *testing.T) {
	yamlFiles := []string{"testdata/resource1.yaml", "testdata/resource2.yaml"}
	got, err := findExamples(yamlFiles)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{
		"bigquery_job_query":                   true,
		"bigquery_job_query_continuous":        true,
		"bigquery_job_query_table_reference":   true,
		"bigquery_job_load":                    true,
		"bigquery_job_load_geojson":            true,
		"bigquery_job_load_parquet":            true,
		"bigquery_job_load_table_reference":    true,
		"bigquery_job_copy":                    true,
		"bigquery_job_copy_table_reference":    true,
		"bigquery_job_extract":                 true,
		"bigquery_job_extract_table_reference": true,
		"iap_app_engine_service":               true,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("findExamples() got unexpected diff(-want, got) = %s", diff)
	}
}

func TestFindSamples(t *testing.T) {
	yamlFiles := []string{"testdata/resource1.yaml"}
	got, err := findSamples(yamlFiles)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{
		"templates/terraform/samples/services/testdata/step1.tf.tmpl": true,
		"custom/path/to/step2.tf.tmpl":                                true,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("findSamples() got unexpected diff(-want, got) = %s", diff)
	}
}

func TestFindSamplesShorthandAndInheritance(t *testing.T) {
	pkgDir := filepath.Join(t.TempDir(), "example")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	yamlPath := filepath.Join(pkgDir, "Widget.yaml")
	content := `samples:
  - name: "example_widget_basic"
  - name: "example_widget_custom_zero_step"
    config_path: "templates/terraform/samples/services/example/custom_zero.tf.tmpl"
  - name: "example_widget_update"
    steps:
      - vars:
          desc: "a"
      - vars:
          desc: "b"
  - name: "example_widget_shared_config"
    config_path: "templates/terraform/samples/services/example/shared.tf.tmpl"
    steps:
      - vars:
          desc: "a"
      - name: "override_step"
        config_path: "templates/terraform/samples/services/example/override.tf.tmpl"
`
	if err := os.WriteFile(yamlPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := findSamples([]string{yamlPath})
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{
		"templates/terraform/samples/services/example/example_widget_basic.tf.tmpl":  true,
		"templates/terraform/samples/services/example/custom_zero.tf.tmpl":           true,
		"templates/terraform/samples/services/example/example_widget_update.tf.tmpl": true,
		"templates/terraform/samples/services/example/shared.tf.tmpl":                true,
		"templates/terraform/samples/services/example/override.tf.tmpl":              true,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("findSamples() got unexpected diff(-want, got) = %s", diff)
	}
}

func TestFindCodeReferencedTmpls(t *testing.T) {
	got, err := findCodeReferencedTmpls("../../../mmv1")
	if err != nil {
		t.Fatal(err)
	}
	if !got["templates/terraform/resource.go.tmpl"] {
		t.Errorf("findCodeReferencedTmpls() expected to find templates/terraform/resource.go.tmpl")
	}
	if !got["templates/terraform/samples/base_configs/test_file.go.tmpl"] {
		t.Errorf("findCodeReferencedTmpls() expected to find templates/terraform/samples/base_configs/test_file.go.tmpl")
	}
}

func TestUnusedTmplYAMLv4Validation(t *testing.T) {
	t.Run("rejects multi-document, duplicate-key, and invalid YAML", func(t *testing.T) {
		tests := []struct {
			name           string
			content        string
			wantLoadErrors bool
			wantLoadError  bool
		}{
			{
				name:           "multi-document",
				content:        "name: First\n---\nname: Second\n",
				wantLoadErrors: true,
			},
			{
				name:           "duplicate-key",
				content:        "name: First\nname: Second\n",
				wantLoadErrors: true,
			},
			{
				name:          "invalid-syntax",
				content:       "name: [unterminated\n",
				wantLoadError: true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				p := filepath.Join(t.TempDir(), "Bad.yaml")
				if err := os.WriteFile(p, []byte(tc.content), 0o644); err != nil {
					t.Fatal(err)
				}

				for _, check := range []struct {
					label string
					fn    func([]string) (map[string]bool, error)
				}{
					{"findTmpls", findTmpls},
					{"findExamples", findExamples},
					{"findSamples", findSamples},
				} {
					_, err := check.fn([]string{p})
					if err == nil {
						t.Errorf("%s() expected error for %s, got nil", check.label, tc.name)
						continue
					}
					if tc.wantLoadErrors {
						var loadErrs *yaml.LoadErrors
						if !errors.As(err, &loadErrs) {
							t.Errorf("%s() expected *yaml.LoadErrors via errors.As, got %T: %v", check.label, err, err)
						}
					}
					if tc.wantLoadError {
						var loadErr *yaml.LoadError
						if !errors.As(err, &loadErr) {
							t.Errorf("%s() expected *yaml.LoadError via errors.As, got %T: %v", check.label, err, err)
						}
					}
				}
			})
		}
	})

	t.Run("partial projection structs ignore unrelated resource keys and support anchors", func(t *testing.T) {
		pkgDir := filepath.Join(t.TempDir(), "chronicle")
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(pkgDir, "Feed.yaml")
		content := `name: Feed
base_url: projects/{{project}}/locations/{{location}}/feeds
properties:
  - name: fieldA
    exactly_one_of: &union
      - field_a
      - field_b
  - name: fieldB
    exactly_one_of: *union
examples:
  - name: chronicle_feed_basic
    primary_resource_id: feed
samples:
  - name: chronicle_feed_sample
    primary_resource_id: feed
`
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}

		examples, err := findExamples([]string{p})
		if err != nil {
			t.Fatalf("findExamples() unexpected error: %v", err)
		}
		if !examples["chronicle_feed_basic"] {
			t.Errorf("findExamples() = %v, want chronicle_feed_basic", examples)
		}

		samples, err := findSamples([]string{p})
		if err != nil {
			t.Fatalf("findSamples() unexpected error: %v", err)
		}
		wantSample := "templates/terraform/samples/services/chronicle/chronicle_feed_sample.tf.tmpl"
		if !samples[wantSample] {
			t.Errorf("findSamples() = %v, want %s", samples, wantSample)
		}

		if _, err := findTmpls([]string{p}); err != nil {
			t.Fatalf("findTmpls() unexpected error: %v", err)
		}
	})
}
