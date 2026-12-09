package mmv1lint

import "testing"

func TestTimeSleepInTest(t *testing.T) {
	tests := []struct {
		name      string
		diff      string
		wantRules []string
		wantLines []int
	}{
		{
			name: "time.Sleep in handwritten service test fails",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -30,2 +30,4 @@
+		time.Sleep(10 * time.Second)
`,
			wantRules: []string{"time-sleep-in-test"},
			wantLines: []int{30},
		},
		{
			name: "time.Sleep in test template dirs fails",
			diff: `diff --git a/mmv1/templates/terraform/custom_check_destroy/foo.go.tmpl b/mmv1/templates/terraform/custom_check_destroy/foo.go.tmpl
+++ b/mmv1/templates/terraform/custom_check_destroy/foo.go.tmpl
@@ -1,1 +1,2 @@
+time.Sleep(5 * time.Second)
diff --git a/mmv1/templates/terraform/test_check_destroy/bar.go.tmpl b/mmv1/templates/terraform/test_check_destroy/bar.go.tmpl
+++ b/mmv1/templates/terraform/test_check_destroy/bar.go.tmpl
@@ -1,1 +1,2 @@
+time.Sleep(5 * time.Second)
diff --git a/mmv1/templates/terraform/test_constants/baz.go.tmpl b/mmv1/templates/terraform/test_constants/baz.go.tmpl
+++ b/mmv1/templates/terraform/test_constants/baz.go.tmpl
@@ -1,1 +1,2 @@
+time.Sleep(5 * time.Second)
`,
			wantRules: []string{"time-sleep-in-test", "time-sleep-in-test", "time-sleep-in-test"},
			wantLines: []int{1, 1, 1},
		},
		{
			name: "acctest.Sleep, comments, and non-service unit tests pass",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -30,2 +30,10 @@
+		// Prefer acctest.Sleep over time.Sleep(10 * time.Second)
+		acctest.Sleep(10 * time.Second) // avoids time.Sleep(10 * time.Second)
+		/*
+		 * time.Sleep(10 * time.Second)
+		 */
+		/* time.Sleep(1 * time.Second) */
diff --git a/mmv1/third_party/terraform/transport/batcher_test.go b/mmv1/third_party/terraform/transport/batcher_test.go
+++ b/mmv1/third_party/terraform/transport/batcher_test.go
@@ -10,1 +10,2 @@
+		time.Sleep(10 * time.Millisecond)
diff --git a/mmv1/templates/terraform/post_create/foo.go.tmpl b/mmv1/templates/terraform/post_create/foo.go.tmpl
+++ b/mmv1/templates/terraform/post_create/foo.go.tmpl
@@ -1,1 +1,2 @@
+time.Sleep(5 * config.SleepUnit)
`,
			wantRules: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := assertRuleFindings(t, timeSleepInTestRule, tc.diff, nil, tc.wantRules)
			for i, wantLine := range tc.wantLines {
				if got[i].LineNum != wantLine {
					t.Errorf("finding[%d].LineNum = %d, want %d", i, got[i].LineNum, wantLine)
				}
			}
		})
	}
}
