package rules

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckProductYAML(t *testing.T) {
	tests := []struct {
		name      string
		diff      string
		wantRules []string
	}{
		{
			name: "unjustified skip_vcr and exclude_test fail",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -10,3 +10,6 @@
 samples:
   - name: 'bar_basic'
+    skip_vcr: true
+  - name: 'bar_doc_only'
+    exclude_test: true
`,
			wantRules: []string{"unjustified-skip", "unjustified-skip"},
		},
		{
			name: "justified skip_vcr and routine ignore_read pass",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -10,3 +10,6 @@
 properties:
   - name: 'tags'
+    ignore_read: true
 samples:
   - name: 'bar_basic'
+    skip_vcr: true # external provider bypasses VCR transport
`,
			wantRules: nil,
		},
		{
			name: "unspecified enum value fails",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -20,2 +20,5 @@
     enum_values:
+      - 'MODE_UNSPECIFIED'
+      - 'ACTIVE'
`,
			wantRules: []string{"unspecified-enum"},
		},
		{
			name: "unjustified ignore_read on regular property fails",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -10,2 +10,7 @@
 properties:
+  - name: 'customConfig'
+    type: String
+    description: 'Custom config string.'
+    ignore_read: true
`,
			wantRules: []string{"unjustified-ignore-read"},
		},
		{
			name: "ignore_read exempted by comment, url_param_only, sensitive, write_only, parameters, description, or routine name",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -1,1 +1,38 @@
+parameters:
+  - name: 'instanceId'
+    type: String
+    ignore_read: true
+properties:
+  - name: 'region'
+    type: String
+    url_param_only: true
+    ignore_read: true
+  - name: 'clientSecret'
+    type: String
+    sensitive: true
+    ignore_read: true
+  - name: 'passwordWo'
+    type: String
+    write_only: true
+    ignore_read: true
+  - name: 'archiveUploadSource'
+    type: String
+    description: |
+      Archive payload. This field is input-only and not returned by the API.
+    ignore_read: true
+  - name: 'etag'
+    type: String
+    ignore_read: true
+  - name: 'sourceModel'
+    type: String
+    # Copy-only source reference omitted from GET response.
+    ignore_read: true
`,
			wantRules: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertRules(t, CheckProductYAML, tc.diff, tc.wantRules)
		})
	}
}

func TestCheckProductYAML_IgnoreReadWithRepoDir(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "mmv1", "products", "foo", "Bar.yaml")
	if err := os.MkdirAll(filepath.Dir(yamlPath), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `name: Bar
properties:
  - name: 'outerBlock'
    type: NestedObject
    # Entire block is create-only and omitted on GET.
    ignore_read: true
    properties:
      - name: 'childDuration'
        type: String
        description: 'Duration inside an ignore_read parent.'
        ignore_read: true
  - name: 'normalField'
    type: String
    description: 'Normal field.'
    ignore_read: true
`
	if err := os.WriteFile(yamlPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// Child of an ignore_read parent should pass even when the parent is outside the diff hunk.
	childDiff := `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -9,3 +9,4 @@
         type: String
         description: 'Duration inside an ignore_read parent.'
+        ignore_read: true
`
	assertRulesInDir(t, CheckProductYAML, childDiff, dir, nil)

	// Unrelated normalField without comment or exemption should fail.
	normalDiff := `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -13,3 +13,4 @@
     type: String
     description: 'Normal field.'
+    ignore_read: true
`
	assertRulesInDir(t, CheckProductYAML, normalDiff, dir, []string{"unjustified-ignore-read"})
}
