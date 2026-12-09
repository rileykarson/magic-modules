package mmv1lint

import "testing"

func TestUnguardedBetaTest(t *testing.T) {
	tests := []struct {
		name      string
		diff      string
		wantRules []string
		wantLines []int
	}{
		{
			name: "ProtoV5ProviderBetaFactories, provider = google-beta, quoted provider, and provider block fail",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -1,2 +1,12 @@
+func TestAccFooBar_beta(t *testing.T) {
+	acctest.VcrTest(t, resource.TestCase{
+		ProtoV5ProviderBetaFactories: acctest.ProtoV5ProviderBetaFactories(t),
+	})
+}
+const cfg = ` + "`" + `
+provider "google-beta" {}
+resource "google_foo" "bar" {
+  provider = google-beta
+  provider = "google-beta"
+}
+` + "`" + `
`,
			wantRules: []string{
				"unguarded-beta-test",
				"unguarded-beta-test",
				"unguarded-beta-test",
				"unguarded-beta-test",
			},
			wantLines: []int{3, 7, 9, 10},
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
			name: "non-services test file referencing google-beta passes",
			diff: `diff --git a/mmv1/third_party/terraform/acctest/diff_utils_test.go b/mmv1/third_party/terraform/acctest/diff_utils_test.go
+++ b/mmv1/third_party/terraform/acctest/diff_utils_test.go
@@ -1,1 +1,4 @@
+const hcl = ` + "`" + `
+  provider = google-beta
+` + "`" + `
`,
			wantRules: nil,
		},
		{
			name: "Go comments and HCL hash/slash comments do not false-positive",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -1,1 +1,12 @@
+	// ProtoV5ProviderBetaFactories is only for beta tests
+	x := 1 // provider = google-beta
+	/*
+		ProtoV5ProviderBetaFactories: nil,
+	*/
+	const cfg = ` + "`" + `
+	# provider = google-beta
+	# provider "google-beta" {}
+	// provider = google-beta
+	name = "https://example.com" // provider = google-beta
+	name = "foo" # provider = google-beta
+	` + "`" + `
`,
			wantRules: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := assertRuleFindings(t, unguardedBetaTestRule, tc.diff, nil, tc.wantRules)
			for i, wantLine := range tc.wantLines {
				if got[i].LineNum != wantLine {
					t.Errorf("finding[%d].LineNum = %d, want %d", i, got[i].LineNum, wantLine)
				}
			}
		})
	}
}
