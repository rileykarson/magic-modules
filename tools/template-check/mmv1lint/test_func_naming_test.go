package mmv1lint

import (
	"testing"
	"testing/fstest"
)

func TestTestFuncNaming(t *testing.T) {
	tests := []struct {
		name      string
		diff      string
		repoFS    fstest.MapFS
		wantRules []string
		wantLines []int
	}{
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
			wantLines: []int{1, 5},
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
+	// Unlike acctest.VcrTest(t, ...), this is a pure unit test.
+	if got := mySuppress("a", "b"); !got {
+		t.Fatal("expected true")
+	}
+}
`,
			wantRules: nil,
		},
		{
			name: "TestAccess unit test does not false-positive as TestAcc",
			diff: `diff --git a/mmv1/third_party/terraform/services/bigquery/iam_bigquery_member_dataset_test.go b/mmv1/third_party/terraform/services/bigquery/iam_bigquery_member_dataset_test.go
+++ b/mmv1/third_party/terraform/services/bigquery/iam_bigquery_member_dataset_test.go
@@ -1,1 +1,6 @@
+func TestAccessToPolicyForIamMemberRejectsCondition(t *testing.T) {
+	if got := check(); got != nil {
+		t.Fatal(got)
+	}
+}
`,
			wantRules: nil,
		},
		{
			name: "TestMain and non-testing.T helpers are ignored while unformatted t* testing.T is checked",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -1,1 +1,14 @@
+func TestMain(m *testing.M) {
+	os.Exit(m.Run())
+}
+func TestHelper(t *testing.T, extra string) {
+	acctest.VcrTest(t, resource.TestCase{})
+}
+func TestBadSpaced(t* testing.T) {
+	acctest.VcrTest(t, resource.TestCase{})
+}
`,
			wantRules: []string{"test-func-naming"},
			wantLines: []int{7},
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
			name: "inline raw HCL string with column-0 closing brace does not prematurely terminate scan",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -1,1 +1,12 @@
+func TestAccFooBar_inlineHCL(t *testing.T) {
+	cfg := ` + "`" + `
+resource "google_foo" "bar" {
+  name = "baz"
+}
+` + "`" + `
+	acctest.VcrTest(t, resource.TestCase{
+		Steps: []resource.TestStep{{Config: cfg}},
+	})
+}
`,
			wantRules: nil,
		},
		{
			name: "template if/else func header sharing one body passes via repoFS",
			diff: `diff --git a/mmv1/third_party/terraform/services/clouddeploy/pipeline_test.go.tmpl b/mmv1/third_party/terraform/services/clouddeploy/pipeline_test.go.tmpl
+++ b/mmv1/third_party/terraform/services/clouddeploy/pipeline_test.go.tmpl
@@ -1,1 +1,10 @@
+{{- if eq $.TargetVersionName "ga" }}
+func TestAccClouddeploy_ga(t *testing.T) {
+{{- else }}
+func TestAccClouddeploy_beta(t *testing.T) {
+{{- end }}
+	t.Parallel()
+	acctest.VcrTest(t, resource.TestCase{})
+}
`,
			repoFS: fstest.MapFS{
				"mmv1/third_party/terraform/services/clouddeploy/pipeline_test.go.tmpl": {Data: []byte(
					"{{- if eq $.TargetVersionName \"ga\" }}\n" +
						"func TestAccClouddeploy_ga(t *testing.T) {\n" +
						"{{- else }}\n" +
						"func TestAccClouddeploy_beta(t *testing.T) {\n" +
						"{{- end }}\n" +
						"\tt.Parallel()\n" +
						"\tacctest.VcrTest(t, resource.TestCase{})\n" +
						"}\n",
				)},
			},
			wantRules: nil,
		},
		{
			name: "plain Go test uses go/parser via repoFS for full-file renamed func",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -5,1 +5,1 @@
-func TestFoo_old(t *testing.T) {
+func TestFoo_new(t *testing.T) {
`,
			repoFS: fstest.MapFS{
				"mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go": {Data: []byte(
					"package foo_test\n" +
						"import \"testing\"\n" +
						"func TestUnitNeighbor(t *testing.T) {\n" +
						"}\n" +
						"func TestFoo_new(t *testing.T) {\n" +
						"\tt.Parallel()\n" +
						"\tacctest.VcrTest(t, resource.TestCase{})\n" +
						"}\n",
				)},
			},
			wantRules: []string{"test-func-naming"},
			wantLines: []int{5},
		},
		{
			name: "AccTestPreCheck, TestEnvVar, and ExecuteSweepers satisfy TestAcc naming",
			diff: `diff --git a/mmv1/third_party/terraform/transport/config_test.go b/mmv1/third_party/terraform/transport/config_test.go
+++ b/mmv1/third_party/terraform/transport/config_test.go
@@ -1,1 +1,12 @@
+func TestAccConfigLoad(t *testing.T) {
+	envvar.AccTestPreCheck(t)
+	_ = envvar.TestEnvVar
+}
+
+func TestAccExecuteSweepers(t *testing.T) {
+	ExecuteSweepers(t)
+}
`,
			wantRules: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []Finding
			if tc.repoFS != nil {
				got = assertRuleFindings(t, testFuncNamingRule, tc.diff, tc.repoFS, tc.wantRules)
			} else {
				got = assertRuleFindings(t, testFuncNamingRule, tc.diff, nil, tc.wantRules)
			}
			for i, wantLine := range tc.wantLines {
				if got[i].LineNum != wantLine {
					t.Errorf("finding[%d].LineNum = %d, want %d", i, got[i].LineNum, wantLine)
				}
			}
		})
	}
}
