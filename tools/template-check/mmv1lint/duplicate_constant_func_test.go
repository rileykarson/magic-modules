package mmv1lint

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestDuplicateConstantFunc(t *testing.T) {
	tests := []struct {
		name            string
		diff            string
		repoFS          fstest.MapFS
		wantRules       []string
		wantLines       []int
		wantMsgContains string
	}{
		{
			name: "duplicate constants func in internal test package reports redeclaration compile error",
			diff: `diff --git a/mmv1/templates/terraform/constants/network_services_mesh.go.tmpl b/mmv1/templates/terraform/constants/network_services_mesh.go.tmpl
+++ b/mmv1/templates/terraform/constants/network_services_mesh.go.tmpl
@@ -0,0 +1,3 @@
+func myDiffSuppress(k, old, new string, d *schema.ResourceData) bool {
+	return old == new
+}
diff --git a/mmv1/third_party/terraform/services/networkservices/mesh_test.go b/mmv1/third_party/terraform/services/networkservices/mesh_test.go
+++ b/mmv1/third_party/terraform/services/networkservices/mesh_test.go
@@ -0,0 +1,8 @@
+package networkservices
+
+func myDiffSuppress(k, old, new string, d *schema.ResourceData) bool {
+	return old == new
+}
+func TestMyDiffSuppress(t *testing.T) {
+	_ = myDiffSuppress("k", "a", "a", nil)
+}
`,
			wantRules:       []string{"duplicate-constant-func"},
			wantLines:       []int{3},
			wantMsgContains: "redeclaration error",
		},
		{
			name: "duplicate custom_code func in external _test package reports duplicate helper copy via repoFS",
			diff: `diff --git a/mmv1/templates/terraform/custom_code/foo_hash.go.tmpl b/mmv1/templates/terraform/custom_code/foo_hash.go.tmpl
+++ b/mmv1/templates/terraform/custom_code/foo_hash.go.tmpl
@@ -0,0 +1,3 @@
+func hashResources(v interface{}) int {
+	return 42
+}
diff --git a/mmv1/third_party/terraform/services/foo/foo_test.go b/mmv1/third_party/terraform/services/foo/foo_test.go
+++ b/mmv1/third_party/terraform/services/foo/foo_test.go
@@ -20,0 +20,3 @@
+func hashResources(v interface{}) int {
+	return 42
+}
`,
			repoFS: fstest.MapFS{
				"mmv1/third_party/terraform/services/foo/foo_test.go": {Data: []byte(
					"package foo_test\n\n// rest of file\n",
				)},
			},
			wantRules:       []string{"duplicate-constant-func"},
			wantLines:       []int{20},
			wantMsgContains: "external test package",
		},
		{
			name: "duplicate func without visible package uses combined message",
			diff: `diff --git a/mmv1/templates/terraform/constants/foo.go.tmpl b/mmv1/templates/terraform/constants/foo.go.tmpl
+++ b/mmv1/templates/terraform/constants/foo.go.tmpl
@@ -0,0 +1,3 @@
+func sharedHelper() int {
+	return 1
+}
diff --git a/mmv1/third_party/terraform/services/foo/foo_test.go b/mmv1/third_party/terraform/services/foo/foo_test.go
+++ b/mmv1/third_party/terraform/services/foo/foo_test.go
@@ -10,0 +10,3 @@
+func sharedHelper() int {
+	return 1
+}
`,
			wantRules:       []string{"duplicate-constant-func"},
			wantLines:       []int{10},
			wantMsgContains: "redeclaration compile error",
		},
		{
			name: "distinct helper names and testAcc helpers pass",
			diff: `diff --git a/mmv1/templates/terraform/constants/foo.go.tmpl b/mmv1/templates/terraform/constants/foo.go.tmpl
+++ b/mmv1/templates/terraform/constants/foo.go.tmpl
@@ -0,0 +1,3 @@
+func myDiffSuppress(k, old, new string, d *schema.ResourceData) bool {
+	return old == new
+}
diff --git a/mmv1/third_party/terraform/services/foo/foo_test.go b/mmv1/third_party/terraform/services/foo/foo_test.go
+++ b/mmv1/third_party/terraform/services/foo/foo_test.go
@@ -0,0 +1,8 @@
+package foo_test
+
+func testAccFooConfig() string {
+	return ""
+}
+func TestMyDiffSuppress(t *testing.T) {
+	_ = myDiffSuppress("k", "a", "a", nil)
+}
`,
			wantRules: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []Finding
			if tc.repoFS != nil {
				got = assertRuleFindings(t, duplicateConstantFuncRule, tc.diff, tc.repoFS, tc.wantRules)
			} else {
				got = assertRuleFindings(t, duplicateConstantFuncRule, tc.diff, nil, tc.wantRules)
			}
			for i, wantLine := range tc.wantLines {
				if got[i].LineNum != wantLine {
					t.Errorf("finding[%d].LineNum = %d, want %d", i, got[i].LineNum, wantLine)
				}
			}
			if tc.wantMsgContains != "" && len(got) > 0 && !strings.Contains(got[0].Message, tc.wantMsgContains) {
				t.Errorf("message %q does not contain %q", got[0].Message, tc.wantMsgContains)
			}
		})
	}
}
