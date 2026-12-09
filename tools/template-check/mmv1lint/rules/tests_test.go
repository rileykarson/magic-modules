package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckGoTests(t *testing.T) {
	tests := []struct {
		name      string
		diff      string
		wantRules []string
	}{
		{
			name: "unjustified bare t.Skip, t.SkipNow, and SkipIfVcr fail",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -30,2 +30,6 @@
+		t.Skip()
+		t.SkipNow()
+		acctest.SkipIfVcr(t)
`,
			wantRules: []string{"unjustified-skip", "unjustified-skip", "unjustified-skip"},
		},
		{
			name: "t.Skip with reason string, justified SkipIfVcr, and routine ImportStateVerifyIgnore pass",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -30,2 +30,7 @@
+		t.Skip("Data Catalog has been deprecated and shut down")
+		t.Skipf("unsupported in %s", env)
+		// Requires real org billing account unavailable in VCR
+		acctest.SkipIfVcr(t)
+		ImportStateVerifyIgnore: []string{"labels", "terraform_labels"},
`,
			wantRules: nil,
		},
		{
			name: "time.Sleep in handwritten service test fails",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -30,2 +30,4 @@
+		time.Sleep(10 * time.Second)
`,
			wantRules: []string{"time-sleep-in-test"},
		},
		{
			name: "acctest.Sleep and time.Sleep in comment pass",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -30,2 +30,5 @@
+		// Prefer acctest.Sleep over time.Sleep(10 * time.Second)
+		acctest.Sleep(10 * time.Second) // avoids time.Sleep(10 * time.Second)
`,
			wantRules: nil,
		},
		{
			name: "non-template test file referencing google-beta fails",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -1,2 +1,5 @@
+func TestAccFooBar_beta(t *testing.T) {
+	acctest.VcrTest(t, resource.TestCase{
+		ProtoV5ProviderBetaFactories: acctest.ProtoV5ProviderBetaFactories(t),
+	})
+}
`,
			wantRules: []string{"unguarded-beta-test"},
		},
		{
			name: "template test file referencing google-beta passes",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go.tmpl b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go.tmpl
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go.tmpl
@@ -1,2 +1,5 @@
+func TestAccFooBar_beta(t *testing.T) {
+	acctest.VcrTest(t, resource.TestCase{
+		ProtoV5ProviderBetaFactories: acctest.ProtoV5ProviderBetaFactories(t),
+	})
+}
`,
			wantRules: nil,
		},
		{
			name: "misnamed acceptance and unit tests fail",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -1,2 +1,12 @@
+func TestFooBar_basic(t *testing.T) {
+	acctest.VcrTest(t, resource.TestCase{})
+}
+
+func TestAccFooBar_diffSuppress(t *testing.T) {
+	if got := mySuppress("a", "b"); !got {
+		t.Fatal("expected true")
+	}
+}
`,
			wantRules: []string{"test-func-naming", "test-func-naming"},
		},
		{
			name: "renamed TestAcc func with incomplete diff hunk does not false-positive",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -10,5 +10,5 @@
-func TestAccFooBar_old(t *testing.T) {
+func TestAccFooBar_basic(t *testing.T) {
 	t.Parallel()
 	context := map[string]interface{}{
 		"project": "my-proj",
 	}
`,
			wantRules: nil,
		},
		{
			name: "properly named unit and acceptance tests pass",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -1,2 +1,12 @@
+func TestAccFooBar_basic(t *testing.T) {
+	acctest.VcrTest(t, resource.TestCase{})
+}
+
+func TestFooBar_diffSuppress(t *testing.T) {
+	if got := mySuppress("a", "b"); !got {
+		t.Fatal("expected true")
+	}
+}
`,
			wantRules: nil,
		},
		{
			name: "unjustified ImportStateVerifyIgnore fails on non-routine field",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -20,2 +20,6 @@
+				ImportStateVerifyIgnore: []string{"labels", "terraform_labels", "custom_field"},
`,
			wantRules: []string{"unjustified-import-ignore"},
		},
		{
			name: "ImportStateVerifyIgnore with comment, routine fields, write-only, or removed-line field passes",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -20,3 +20,16 @@
-				ImportStateVerifyIgnore: []string{"legacy_field"},
+				ImportStateVerifyIgnore: []string{"labels", "legacy_field", "terraform_labels"},
+				ImportStateVerifyIgnore: []string{"region", "etag", "update_time", "auth.0.password_wo", "auth.0.password_wo_version"},
+				// API omits custom_field on GET after create
+				ImportStateVerifyIgnore: []string{"custom_field"},
+				ImportStateVerifyIgnore: []string{
+					"labels",
+					"another_field", // write-only on create
+				},
`,
			wantRules: nil,
		},
		{
			name: "ImportStateVerifyIgnore justified by test func doc comment passes",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -1,2 +1,12 @@
+// Standard resources omit special_flag on GET (requiring ImportStateVerifyIgnore).
+func TestAccFooBar_specialFlag(t *testing.T) {
+	acctest.VcrTest(t, resource.TestCase{
+		Steps: []resource.TestStep{
+			{
+				ImportState:             true,
+				ImportStateVerify:       true,
+				ImportStateVerifyIgnore: []string{"special_flag"},
+			},
+		},
+	})
+}
`,
			wantRules: nil,
		},
		{
			name: "ImportStateVerifyIgnore referencing ignore_read field added in same diff passes",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -10,2 +10,7 @@
 properties:
+  - name: 'customToken'
+    type: String
+    sensitive: true
+    ignore_read: true
diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -20,2 +20,4 @@
+				ImportStateVerifyIgnore: []string{"custom_token"},
`,
			wantRules: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertRules(t, CheckGoTests, tc.diff, tc.wantRules)
		})
	}
}

func TestCheckGoTests_ImportIgnoreWithRepoDir(t *testing.T) {
	dir := t.TempDir()

	// Product whose directory name differs from Go service name (saasservicemgmt -> saasruntime),
	// plus a second resource to verify TestStep ResourceName matching.
	prodDir := filepath.Join(dir, "mmv1", "products", "saasservicemgmt")
	if err := os.MkdirAll(prodDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prodDir, "product.yaml"), []byte("name: SaasRuntime\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unitYAML := `name: Unit
parameters:
  - name: 'unitId'
    type: String
properties:
  - name: 'oidc'
    type: NestedObject
    properties:
      - name: 'clientSecret'
        type: NestedObject
        sensitive: true
        properties:
          - name: 'plainText'
            type: String
  - name: 'normalField'
    type: String
`
	if err := os.WriteFile(filepath.Join(prodDir, "Unit.yaml"), []byte(unitYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	versionYAML := `name: UnitVersion
parameters:
  - name: 'unit'
    type: String
  - name: 'unitVersionId'
    type: String
`
	if err := os.WriteFile(filepath.Join(prodDir, "UnitVersion.yaml"), []byte(versionYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	testFileRel := "mmv1/third_party/terraform/services/saasruntime/resource_saas_runtime_unit_test.go"
	testFilePath := filepath.Join(dir, testFileRel)
	if err := os.MkdirAll(filepath.Dir(testFilePath), 0o755); err != nil {
		t.Fatal(err)
	}
	testContent := `package saasruntime_test

func TestAccSaasRuntimeUnit_basic(t *testing.T) {
	acctest.VcrTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ResourceName:            "google_saas_runtime_unit.example",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"preexisting_field"},
			},
			{
				ResourceName:            "google_saas_runtime_unit.example",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"unit_id", "oidc.0.client_secret.0.plain_text", "preexisting_field"},
			},
			{
				ResourceName:            "google_saas_runtime_unit_version.ver",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"unit", "unit_version_id"},
			},
			{
				ResourceName:      "google_saas_runtime_unit.example",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"unit_id",
					"normal_field",
				},
			},
		},
	})
}
`
	if err := os.WriteFile(testFilePath, []byte(testContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Step 2 (unit_id, nested sensitive child, pre-existing field) and Step 3 (sub-resource ResourceName) pass.
	passDiff := `diff --git a/` + testFileRel + ` b/` + testFileRel + `
+++ b/` + testFileRel + `
@@ -12,2 +12,12 @@
+			{
+				ResourceName:            "google_saas_runtime_unit.example",
+				ImportState:             true,
+				ImportStateVerify:       true,
+				ImportStateVerifyIgnore: []string{"unit_id", "oidc.0.client_secret.0.plain_text", "preexisting_field"},
+			},
+			{
+				ResourceName:            "google_saas_runtime_unit_version.ver",
+				ImportState:             true,
+				ImportStateVerify:       true,
+				ImportStateVerifyIgnore: []string{"unit", "unit_version_id"},
+			},
`
	assertRulesInDir(t, CheckGoTests, passDiff, dir, nil)

	// Appending normal_field inside an existing multi-line ImportStateVerifyIgnore block fails and names normal_field.
	appendDiff := `diff --git a/` + testFileRel + ` b/` + testFileRel + `
+++ b/` + testFileRel + `
@@ -28,3 +28,4 @@
 				ImportStateVerifyIgnore: []string{
 					"unit_id",
+					"normal_field",
 				},
`
	findings := assertRulesInDir(t, CheckGoTests, appendDiff, dir, []string{"unjustified-import-ignore"})
	if !strings.Contains(findings[0].Message, "`normal_field`") {
		t.Errorf("expected finding message to mention `normal_field`, got %q", findings[0].Message)
	}
}
