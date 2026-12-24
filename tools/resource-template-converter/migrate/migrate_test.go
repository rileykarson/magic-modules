package migrate

import (
	"errors"
	"io/ioutil"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestMigrateFile_Public(t *testing.T) {
	// Set up a temporary directory structure simulating public magic-modules
	tmpDir, err := ioutil.TempDir("", "mm-public-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// Create products and templates subdirectories
	productsDir := filepath.Join(tmpDir, "mmv1", "products", "accesscontextmanager")
	if err := os.MkdirAll(productsDir, 0755); err != nil {
		t.Fatalf("failed to create products dir: %v", err)
	}

	examplesDir := filepath.Join(tmpDir, "mmv1", "templates", "terraform", "examples")
	if err := os.MkdirAll(examplesDir, 0755); err != nil {
		t.Fatalf("failed to create examples dir: %v", err)
	}

	// Create resource YAML file
	yamlPath := filepath.Join(productsDir, "AccessLevel.yaml")
	yamlContent := `---
name: AccessLevel
description: An AccessLevel is a label.
examples:
  - name: access_context_manager_access_level_basic
    primary_resource_id: access-level
    vars:
      access_level_name: chromeos_no_lock
    exclude_test: true
`
	if err := ioutil.WriteFile(yamlPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write yaml file: %v", err)
	}

	// Create mock example template
	tmplPath := filepath.Join(examplesDir, "access_context_manager_access_level_basic.tf.tmpl")
	tmplContent := `resource "google_access_context_manager_access_level" "access-level" {
  title = "$.Vars.access_level_name"
}`
	if err := ioutil.WriteFile(tmplPath, []byte(tmplContent), 0644); err != nil {
		t.Fatalf("failed to write tmpl file: %v", err)
	}

	// Run migration
	err = MigrateFile(yamlPath, "accesscontextmanager", false, false, false, false)
	if err != nil {
		t.Fatalf("MigrateFile failed: %v", err)
	}

	// Verify YAML content changes
	updatedYamlBytes, err := ioutil.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("failed to read updated yaml: %v", err)
	}
	updatedYaml := string(updatedYamlBytes)

	if !strings.Contains(updatedYaml, "samples:") {
		t.Errorf("expected samples block, got: %s", updatedYaml)
	}
	if strings.Contains(updatedYaml, "examples:") {
		t.Errorf("expected examples block to be removed, got: %s", updatedYaml)
	}
	if !strings.Contains(updatedYaml, "resource_id_vars:") {
		t.Errorf("expected resource_id_vars, got: %s", updatedYaml)
	}
}

func TestMigrateFile_PrivateOverrides(t *testing.T) {
	// Set up a temporary directory structure simulating EAP private overrides
	tmpDir, err := ioutil.TempDir("", "mm-private-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// Create products and examples subdirectories directly under root
	productsDir := filepath.Join(tmpDir, "products", "accesscontextmanager")
	if err := os.MkdirAll(productsDir, 0755); err != nil {
		t.Fatalf("failed to create products dir: %v", err)
	}

	examplesDir := filepath.Join(tmpDir, "examples")
	if err := os.MkdirAll(examplesDir, 0755); err != nil {
		t.Fatalf("failed to create examples dir: %v", err)
	}

	// Create resource YAML file
	yamlPath := filepath.Join(productsDir, "ServicePerimeter.yaml")
	yamlContent := `---
name: ServicePerimeter
min_version: private
examples:
  - name: access_context_manager_service_perimeter_weakened_for_testing
    config_path: examples/access_context_manager_service_perimeter_weakened_for_testing.tf.tmpl
    primary_resource_id: service-perimeter
    vars:
      service_perimeter_name: restrict_all
    exclude_test: true
`
	if err := ioutil.WriteFile(yamlPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write yaml file: %v", err)
	}

	// Create mock example template
	tmplPath := filepath.Join(examplesDir, "access_context_manager_service_perimeter_weakened_for_testing.tf.tmpl")
	tmplContent := `resource "google_access_context_manager_service_perimeter" "service-perimeter" {
  title = "$.Vars.service_perimeter_name"
}`
	if err := ioutil.WriteFile(tmplPath, []byte(tmplContent), 0644); err != nil {
		t.Fatalf("failed to write tmpl file: %v", err)
	}

	// Run migration
	err = MigrateFile(yamlPath, "accesscontextmanager", false, false, false, false)
	if err != nil {
		t.Fatalf("MigrateFile failed: %v", err)
	}

	// Verify YAML content changes
	updatedYamlBytes, err := ioutil.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("failed to read updated yaml: %v", err)
	}
	updatedYaml := string(updatedYamlBytes)

	if !strings.Contains(updatedYaml, "samples:") {
		t.Errorf("expected samples block, got: %s", updatedYaml)
	}
	if strings.Contains(updatedYaml, "examples:") {
		t.Errorf("expected examples block to be removed, got: %s", updatedYaml)
	}
	if !strings.Contains(updatedYaml, "resource_id_vars:") {
		t.Errorf("expected resource_id_vars, got: %s", updatedYaml)
	}
}

func TestMigrateFile_PreserveComments(t *testing.T) {
	// Set up a temporary directory structure
	tmpDir, err := ioutil.TempDir("", "mm-comments-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	productsDir := filepath.Join(tmpDir, "mmv1", "products", "accesscontextmanager")
	if err := os.MkdirAll(productsDir, 0755); err != nil {
		t.Fatalf("failed to create products dir: %v", err)
	}

	examplesDir := filepath.Join(tmpDir, "mmv1", "templates", "terraform", "examples")
	if err := os.MkdirAll(examplesDir, 0755); err != nil {
		t.Fatalf("failed to create examples dir: %v", err)
	}

	// Create resource YAML file with comments inside examples
	yamlPath := filepath.Join(productsDir, "AccessLevel.yaml")
	yamlContent := `---
name: AccessLevel
examples:
  # This is a comment for the access level basic example mapping
  - name: access_context_manager_access_level_basic
    # This comment is on the primary_resource_id key
    primary_resource_id: access-level
    vars:
      # This comment is inside vars
      access_level_name: chromeos_no_lock
    exclude_test: true
`
	if err := ioutil.WriteFile(yamlPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write yaml file: %v", err)
	}

	tmplPath := filepath.Join(examplesDir, "access_context_manager_access_level_basic.tf.tmpl")
	if err := ioutil.WriteFile(tmplPath, []byte(`resource "google" "test" {}`), 0644); err != nil {
		t.Fatalf("failed to write tmpl file: %v", err)
	}

	// Run migration
	err = MigrateFile(yamlPath, "accesscontextmanager", false, false, false, false)
	if err != nil {
		t.Fatalf("MigrateFile failed: %v", err)
	}

	// Verify YAML content changes and comments preservation
	updatedYamlBytes, err := ioutil.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("failed to read updated yaml: %v", err)
	}
	updatedYaml := string(updatedYamlBytes)

	if !strings.Contains(updatedYaml, "# This is a comment for the access level basic example mapping") {
		t.Errorf("expected mapping comment to be preserved, got:\n%s", updatedYaml)
	}
	if !strings.Contains(updatedYaml, "# This comment is on the primary_resource_id key") {
		t.Errorf("expected key comment to be preserved, got:\n%s", updatedYaml)
	}
	if !strings.Contains(updatedYaml, "# This comment is inside vars") {
		t.Errorf("expected vars comment to be preserved, got:\n%s", updatedYaml)
	}
}

func TestMigrateFile_DiscardPrimaryResourceName(t *testing.T) {
	// Set up a temporary directory structure
	tmpDir, err := ioutil.TempDir("", "mm-discard-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	productsDir := filepath.Join(tmpDir, "mmv1", "products", "datacatalog")
	if err := os.MkdirAll(productsDir, 0755); err != nil {
		t.Fatalf("failed to create products dir: %v", err)
	}

	examplesDir := filepath.Join(tmpDir, "mmv1", "templates", "terraform", "examples")
	if err := os.MkdirAll(examplesDir, 0755); err != nil {
		t.Fatalf("failed to create examples dir: %v", err)
	}

	// Create resource YAML file with primary_resource_name inside examples
	yamlPath := filepath.Join(productsDir, "PolicyTag.yaml")
	yamlContent := `---
name: PolicyTag
examples:
  - name: data_catalog_taxonomies_policy_tag_basic
    primary_resource_id: basic_policy_tag
    primary_resource_name: fmt.Sprintf("tf_test_my_policy_tag%s", context["random_suffix"])
    vars:
      taxonomy_display_name: taxonomy_display_name
`
	if err := ioutil.WriteFile(yamlPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write yaml file: %v", err)
	}

	tmplPath := filepath.Join(examplesDir, "data_catalog_taxonomies_policy_tag_basic.tf.tmpl")
	if err := ioutil.WriteFile(tmplPath, []byte(`resource "google" "test" {}`), 0644); err != nil {
		t.Fatalf("failed to write tmpl file: %v", err)
	}

	// Run migration
	err = MigrateFile(yamlPath, "datacatalog", false, false, false, false)
	if err != nil {
		t.Fatalf("MigrateFile failed: %v", err)
	}

	// Verify YAML content and that primary_resource_name was discarded
	updatedYamlBytes, err := ioutil.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("failed to read updated yaml: %v", err)
	}
	updatedYaml := string(updatedYamlBytes)

	if strings.Contains(updatedYaml, "primary_resource_name") {
		t.Errorf("expected primary_resource_name to be discarded, but it was present in the migrated YAML:\n%s", updatedYaml)
	}
}

func TestMigrateFile_DiscardUnrecognizedFields(t *testing.T) {
	// Set up a temporary directory structure
	tmpDir, err := ioutil.TempDir("", "mm-unrecognized-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	productsDir := filepath.Join(tmpDir, "mmv1", "products", "artifactregistry")
	if err := os.MkdirAll(productsDir, 0755); err != nil {
		t.Fatalf("failed to create products dir: %v", err)
	}

	examplesDir := filepath.Join(tmpDir, "mmv1", "templates", "terraform", "examples")
	if err := os.MkdirAll(examplesDir, 0755); err != nil {
		t.Fatalf("failed to create examples dir: %v", err)
	}

	// Create resource YAML file with exclude_from_docs inside examples
	yamlPath := filepath.Join(productsDir, "Rule.yaml")
	yamlContent := `---
name: Rule
examples:
  - name: artifact_registry_rule_full
    primary_resource_id: my-rule
    exclude_from_docs: true
    vars:
      repository_id: my-repository
`
	if err := ioutil.WriteFile(yamlPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write yaml file: %v", err)
	}

	tmplPath := filepath.Join(examplesDir, "artifact_registry_rule_full.tf.tmpl")
	if err := ioutil.WriteFile(tmplPath, []byte(`resource "google" "test" {}`), 0644); err != nil {
		t.Fatalf("failed to write tmpl file: %v", err)
	}

	// Run migration
	err = MigrateFile(yamlPath, "artifactregistry", false, false, false, false)
	if err != nil {
		t.Fatalf("MigrateFile failed: %v", err)
	}

	// Verify YAML content and that exclude_from_docs was discarded
	updatedYamlBytes, err := ioutil.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("failed to read updated yaml: %v", err)
	}
	updatedYaml := string(updatedYamlBytes)

	if strings.Contains(updatedYaml, "exclude_from_docs") {
		t.Errorf("expected exclude_from_docs to be discarded, but it was present in the migrated YAML:\n%s", updatedYaml)
	}
}

func TestMigrateFile_OnlyMigration(t *testing.T) {
	tmpDir, err := ioutil.TempDir("", "mm-only-migration-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	productsDir := filepath.Join(tmpDir, "mmv1", "products", "accesscontextmanager")
	os.MkdirAll(productsDir, 0755)

	examplesDir := filepath.Join(tmpDir, "mmv1", "templates", "terraform", "examples")
	os.MkdirAll(examplesDir, 0755)

	// Create resource YAML file with unordered keys and quotes
	yamlPath := filepath.Join(productsDir, "AccessLevel.yaml")
	yamlContent := `---
# Access level yaml
name: "AccessLevel"
description: "An AccessLevel is a label."
examples:
  - name: access_context_manager_access_level_basic
    primary_resource_id: access-level
    vars:
      access_level_name: chromeos_no_lock
    exclude_test: true
`
	ioutil.WriteFile(yamlPath, []byte(yamlContent), 0644)

	tmplPath := filepath.Join(examplesDir, "access_context_manager_access_level_basic.tf.tmpl")
	ioutil.WriteFile(tmplPath, []byte(`resource "google" "test" {}`), 0644)

	// Run migration only
	err = MigrateFile(yamlPath, "accesscontextmanager", true, false, false, false)
	if err != nil {
		t.Fatalf("MigrateFile failed: %v", err)
	}

	updatedYamlBytes, _ := ioutil.ReadFile(yamlPath)
	updatedYaml := string(updatedYamlBytes)

	// Migration should happen:
	if !strings.Contains(updatedYaml, "samples:") {
		t.Errorf("expected samples block, got: %s", updatedYaml)
	}
	// Formatting should NOT happen (quotes should remain):
	if !strings.Contains(updatedYaml, `"AccessLevel"`) {
		t.Errorf("expected string quotes to be preserved under only-migration, got: %s", updatedYaml)
	}
}

func TestMigrateFile_OnlyFormat(t *testing.T) {
	tmpDir, err := ioutil.TempDir("", "mm-only-format-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	productsDir := filepath.Join(tmpDir, "mmv1", "products", "accesscontextmanager")
	os.MkdirAll(productsDir, 0755)

	yamlPath := filepath.Join(productsDir, "AccessLevel.yaml")
	yamlContent := `---
# Access level yaml
examples:
  - name: access_context_manager_access_level_basic
    primary_resource_id: access-level
name: "AccessLevel"
description: "An AccessLevel is a label."
`
	ioutil.WriteFile(yamlPath, []byte(yamlContent), 0644)

	// Run formatting only
	err = MigrateFile(yamlPath, "accesscontextmanager", false, true, false, false)
	if err != nil {
		t.Fatalf("MigrateFile failed: %v", err)
	}

	updatedYamlBytes, _ := ioutil.ReadFile(yamlPath)
	updatedYaml := string(updatedYamlBytes)

	// Migration should NOT happen:
	if strings.Contains(updatedYaml, "samples:") {
		t.Errorf("expected samples block to NOT be created, got: %s", updatedYaml)
	}
	if !strings.Contains(updatedYaml, "examples:") {
		t.Errorf("expected examples block to remain, got: %s", updatedYaml)
	}
	// Formatting should happen (quotes stripped):
	if strings.Contains(updatedYaml, `"AccessLevel"`) {
		t.Errorf("expected string quotes to be stripped under only-format, got: %s", updatedYaml)
	}
}

func TestMigrateFile_ExplicitConfigPath(t *testing.T) {
	// Tests that when explicitConfigPath is enabled, config_path is explicitly written
	// even if it matches the default templates path, or even if the original yaml didn't have it.
	tmpDir, err := ioutil.TempDir("", "mm-explicit-config-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	productsDir := filepath.Join(tmpDir, "mmv1", "products", "accesscontextmanager")
	os.MkdirAll(productsDir, 0755)

	examplesDir := filepath.Join(tmpDir, "mmv1", "templates", "terraform", "examples")
	os.MkdirAll(examplesDir, 0755)

	// Create resource YAML file (without config_path explicitly set)
	yamlPath := filepath.Join(productsDir, "AccessLevel.yaml")
	yamlContent := `---
name: AccessLevel
examples:
  - name: access_context_manager_access_level_basic
    primary_resource_id: access-level
    vars:
      access_level_name: chromeos_no_lock
`
	ioutil.WriteFile(yamlPath, []byte(yamlContent), 0644)

	tmplPath := filepath.Join(examplesDir, "access_context_manager_access_level_basic.tf.tmpl")
	ioutil.WriteFile(tmplPath, []byte(`resource "google" "test" {}`), 0644)

	// Run migration with explicitConfigPath = true
	err = MigrateFile(yamlPath, "accesscontextmanager", false, false, true, false)
	if err != nil {
		t.Fatalf("MigrateFile failed: %v", err)
	}

	updatedYamlBytes, _ := ioutil.ReadFile(yamlPath)
	updatedYaml := string(updatedYamlBytes)

	// Verify YAML content has config_path explicitly set to default samples path, ordered right after name:
	expectedSubstr := `    steps:
      - name: access_context_manager_access_level_basic
        config_path: templates/terraform/samples/services/accesscontextmanager/access_context_manager_access_level_basic.tf.tmpl
        resource_id_vars:`
	if !strings.Contains(updatedYaml, expectedSubstr) {
		t.Errorf("expected sorted keys and config_path right after name. Expected substring:\n%s\n\nGot:\n%s", expectedSubstr, updatedYaml)
	}
}

func TestMigrateFile_OnlyMigrationWithExplicitConfigPath(t *testing.T) {
	tmpDir, err := ioutil.TempDir("", "mm-only-migration-explicit-config-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	productsDir := filepath.Join(tmpDir, "mmv1", "products", "accesscontextmanager")
	os.MkdirAll(productsDir, 0755)

	examplesDir := filepath.Join(tmpDir, "mmv1", "templates", "terraform", "examples")
	os.MkdirAll(examplesDir, 0755)

	// Create resource YAML file
	yamlPath := filepath.Join(productsDir, "AccessLevel.yaml")
	yamlContent := `---
name: "AccessLevel"
examples:
  - name: access_context_manager_access_level_basic
    primary_resource_id: access-level
    vars:
      access_level_name: chromeos_no_lock
`
	ioutil.WriteFile(yamlPath, []byte(yamlContent), 0644)

	tmplPath := filepath.Join(examplesDir, "access_context_manager_access_level_basic.tf.tmpl")
	ioutil.WriteFile(tmplPath, []byte(`resource "google" "test" {}`), 0644)

	// Run migration only
	err = MigrateFile(yamlPath, "accesscontextmanager", true, false, true, false)
	if err != nil {
		t.Fatalf("MigrateFile failed: %v", err)
	}

	updatedYamlBytes, _ := ioutil.ReadFile(yamlPath)
	updatedYaml := string(updatedYamlBytes)

	// Quotes should still be preserved:
	if !strings.Contains(updatedYaml, `name: "AccessLevel"`) {
		t.Errorf("expected name quotes to be preserved, got: %s", updatedYaml)
	}

	// But step key sorting should still happen (config_path sorted right after name):
	expectedSubstr := `    steps:
      - name: access_context_manager_access_level_basic
        config_path: templates/terraform/samples/services/accesscontextmanager/access_context_manager_access_level_basic.tf.tmpl
        resource_id_vars:`
	if !strings.Contains(updatedYaml, expectedSubstr) {
		t.Errorf("expected sorted keys inside steps under only-migration. Expected substring:\n%s\n\nGot:\n%s", expectedSubstr, updatedYaml)
	}
}

func TestMigrateFile_EAP(t *testing.T) {
	// Tests that when isEAP is true, config_path is resolved flatly as samples/<template_name>
	// and explicitly written.
	tmpDir, err := ioutil.TempDir("", "mm-eap-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	productsDir := filepath.Join(tmpDir, "products", "accesscontextmanager")
	os.MkdirAll(productsDir, 0755)

	examplesDir := filepath.Join(tmpDir, "examples")
	os.MkdirAll(examplesDir, 0755)

	// Create resource YAML file (without config_path explicitly set)
	yamlPath := filepath.Join(productsDir, "AccessLevel.yaml")
	yamlContent := `---
name: AccessLevel
examples:
  - name: access_context_manager_access_level_basic
    primary_resource_id: access-level
    vars:
      access_level_name: chromeos_no_lock
`
	ioutil.WriteFile(yamlPath, []byte(yamlContent), 0644)

	tmplPath := filepath.Join(examplesDir, "access_context_manager_access_level_basic.tf.tmpl")
	ioutil.WriteFile(tmplPath, []byte(`resource "google" "test" {}`), 0644)

	// Run migration with isEAP = true, explicitConfigPath = true
	err = MigrateFile(yamlPath, "accesscontextmanager", false, false, true, true)
	if err != nil {
		t.Fatalf("MigrateFile failed: %v", err)
	}

	updatedYamlBytes, _ := ioutil.ReadFile(yamlPath)
	updatedYaml := string(updatedYamlBytes)

	// Verify YAML content has nested config_path under samples/serviceName/:
	expectedSubstr := `    steps:
      - name: access_context_manager_access_level_basic
        config_path: samples/accesscontextmanager/access_context_manager_access_level_basic.tf.tmpl
        resource_id_vars:`
	if !strings.Contains(updatedYaml, expectedSubstr) {
		t.Errorf("expected nested EAP config_path under samples/. Expected substring:\n%s\n\nGot:\n%s", expectedSubstr, updatedYaml)
	}
}

func TestMigrateFile_HeaderAndFormattingOptions(t *testing.T) {
	t.Run("copyright header stays above single explicit start marker", func(t *testing.T) {
		tmpDir := t.TempDir()
		yamlPath := filepath.Join(tmpDir, "AccessLevel.yaml")
		longDesc := "This is a deliberately long single-line description that exceeds eighty characters and must not be wrapped by the YAML dumper."
		yamlContent := "# Copyright 2024 Google Inc.\n# Licensed under the Apache License, Version 2.0.\n\n---\n# Resource comment\nname: \"AccessLevel\"\ndescription: \"" + longDesc + "\"\nself_link: '{{name}}'\ndataset_id: '\"tf_test_dataset\" + randomSuffix'\ncolon_str: \"a: b\"\nempty_str: \"\"\nbool_str: \"true\"\nyes_str: \"yes\"\nnum_str: \"123\"\n"
		if err := os.WriteFile(yamlPath, []byte(yamlContent), 0644); err != nil {
			t.Fatalf("failed to write yaml: %v", err)
		}

		if err := MigrateFile(yamlPath, "accesscontextmanager", false, true, false, false); err != nil {
			t.Fatalf("MigrateFile failed: %v", err)
		}

		gotBytes, err := os.ReadFile(yamlPath)
		if err != nil {
			t.Fatalf("failed to read migrated yaml: %v", err)
		}
		got := string(gotBytes)

		wantPrefix := "# Copyright 2024 Google Inc.\n# Licensed under the Apache License, Version 2.0.\n\n---\n# Resource comment\n"
		if !strings.HasPrefix(got, wantPrefix) {
			t.Errorf("expected copyright header above single --- and resource comment below ---.\nWant prefix:\n%s\nGot:\n%s", wantPrefix, got)
		}
		if strings.Count(got, "\n---\n") != 1 {
			t.Errorf("expected exactly one --- marker, got:\n%s", got)
		}
		// Plain string quotes stripped, long line not wrapped (WithLineWidth(-1)):
		if !strings.Contains(got, "name: AccessLevel\n") {
			t.Errorf("expected plain unquoted name, got:\n%s", got)
		}
		if !strings.Contains(got, "description: "+longDesc+"\n") {
			t.Errorf("expected long description to stay unwrapped on one line, got:\n%s", got)
		}
		// Required-quoted strings match v3 legacy quoting (WithQuotePreference(QuoteLegacy)
		// preserves single-quoted {{...}} templates and embedded double quotes while keeping
		// "" and stripStringQuotes' double-quoted keywords/numbers):
		for _, wantLine := range []string{
			`self_link: '{{name}}'`,
			`dataset_id: '"tf_test_dataset" + randomSuffix'`,
			`colon_str: 'a: b'`,
			`empty_str: ""`,
			`bool_str: "true"`,
			`yes_str: "yes"`,
			`num_str: "123"`,
		} {
			if !strings.Contains(got, wantLine) {
				t.Errorf("expected %q in output, got:\n%s", wantLine, got)
			}
		}
	})

	t.Run("copyright header without blank line stays above explicit start marker", func(t *testing.T) {
		tmpDir := t.TempDir()
		yamlPath := filepath.Join(tmpDir, "Endpoint.yaml")
		yamlContent := "# Copyright 2026 Google Inc.\n---\nname: \"Endpoint\"\n"
		if err := os.WriteFile(yamlPath, []byte(yamlContent), 0644); err != nil {
			t.Fatalf("failed to write yaml: %v", err)
		}

		if err := MigrateFile(yamlPath, "iap", false, true, false, false); err != nil {
			t.Fatalf("MigrateFile failed: %v", err)
		}

		gotBytes, err := os.ReadFile(yamlPath)
		if err != nil {
			t.Fatalf("failed to read migrated yaml: %v", err)
		}
		want := "# Copyright 2026 Google Inc.\n---\nname: Endpoint\n"
		if string(gotBytes) != want {
			t.Errorf("got:\n%s\nwant:\n%s", string(gotBytes), want)
		}
	})

	t.Run("preserves yaml anchors and aliases", func(t *testing.T) {
		tmpDir := t.TempDir()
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
`
		if err := os.WriteFile(yamlPath, []byte(yamlContent), 0644); err != nil {
			t.Fatalf("failed to write yaml: %v", err)
		}

		if err := MigrateFile(yamlPath, "chronicle", false, true, false, false); err != nil {
			t.Fatalf("MigrateFile failed on anchored YAML: %v", err)
		}

		gotBytes, err := os.ReadFile(yamlPath)
		if err != nil {
			t.Fatalf("failed to read migrated yaml: %v", err)
		}
		got := string(gotBytes)
		if !strings.Contains(got, "&all_settings") || !strings.Contains(got, "*all_settings") {
			t.Errorf("expected anchor and alias to be preserved, got:\n%s", got)
		}
	})
}

func TestMigrateFile_StrictYAMLValidation(t *testing.T) {
	cases := map[string]struct {
		content        string
		wantLoadErrors bool
		wantLoadError  bool
		wantErrContain string
	}{
		"duplicate top-level keys rejected": {
			content: `---
name: AccessLevel
name: Duplicate
`,
			wantLoadErrors: true,
			wantErrContain: "already defined",
		},
		"duplicate nested keys rejected": {
			content: `---
name: AccessLevel
examples:
  - name: basic
    vars:
      foo: bar
      foo: baz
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
		"empty yaml after header rejected": {
			content: `# Copyright 2024 Google Inc.

---
`,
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

			err := MigrateFile(yamlPath, "svc", false, false, false, false)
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
