package mmv1lint

import (
	"testing"
	"testing/fstest"
)

func TestUnjustifiedSkip_YAML(t *testing.T) {
	tests := []struct {
		name      string
		diff      string
		repoFS    fstest.MapFS
		wantRules []string
		wantLines []int
	}{
		{
			name: "unjustified skip_vcr and exclude_test fail including quoted true",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -10,3 +10,8 @@
 samples:
   - name: 'bar_basic'
+    skip_vcr: true
+  - name: 'bar_doc_only'
+    exclude_test: 'true'
+  - name: 'bar_quoted_double'
+    skip_vcr: "true"
`,
			wantRules: []string{"unjustified-skip", "unjustified-skip", "unjustified-skip"},
			wantLines: []int{12, 14, 16},
		},
		{
			name: "inline comment and comment immediately above skip pass",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -10,3 +10,12 @@
 properties:
   - name: 'tags'
+    ignore_read: true
 samples:
   - name: 'bar_basic'
+    skip_vcr: true # external provider bypasses VCR transport
+  - name: 'bar_above'
+    # API is eventually consistent beyond VCR playback
+    exclude_test: true
`,
			wantRules: nil,
		},
		{
			name: "comment above enclosing sample header passes via repoFS even with -U0 hunk",
			diff: `diff --git a/mmv1/products/monitoring/AlertPolicy.yaml b/mmv1/products/monitoring/AlertPolicy.yaml
+++ b/mmv1/products/monitoring/AlertPolicy.yaml
@@ -5,0 +6,1 @@
+    exclude_test: true
`,
			repoFS: fstest.MapFS{
				"mmv1/products/monitoring/AlertPolicy.yaml": {Data: []byte(
					"samples:\n" +
						"  # skipping tests because the API is full of race conditions\n" +
						"  - name: monitoring_alert_policy_basic\n" +
						"    primary_resource_id: alert_policy\n" +
						"    external_providers: [\"random\"]\n" +
						"    exclude_test: true\n",
				)},
			},
			wantRules: nil,
		},
		{
			name: "comment from prior sample does not justify next sample",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -1,6 +1,9 @@
 samples:
   # comment on sample 1
   - name: 'sample_1'
     primary_resource_id: 's1'
+  - name: 'sample_2'
+    primary_resource_id: 's2'
+    exclude_test: true
`,
			wantRules: []string{"unjustified-skip"},
			wantLines: []int{7},
		},
		{
			name: "comment inside prior nested field does not justify skip at lower indent",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -1,5 +1,6 @@
 samples:
   - name: 'sample_1'
     vars:
       # comment for vars block
+    skip_vcr: true
`,
			wantRules: []string{"unjustified-skip"},
			wantLines: []int{5},
		},
		{
			name: "comment above samples parent key does not justify sample skip",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -1,4 +1,5 @@
 # general samples section
 samples:
   - name: 'sample_1'
+    exclude_test: true
`,
			wantRules: []string{"unjustified-skip"},
			wantLines: []int{4},
		},
		{
			name: "empty hash comment does not justify skip",
			diff: `diff --git a/mmv1/products/foo/Bar.yaml b/mmv1/products/foo/Bar.yaml
+++ b/mmv1/products/foo/Bar.yaml
@@ -1,3 +1,5 @@
 samples:
   - name: 'sample_1'
+    #
+    skip_vcr: true #
`,
			wantRules: []string{"unjustified-skip"},
			wantLines: []int{4},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var fsys fstest.MapFS
			if tc.repoFS != nil {
				fsys = tc.repoFS
			}
			var got []Finding
			if fsys != nil {
				got = assertRuleFindings(t, unjustifiedSkipRule, tc.diff, fsys, tc.wantRules)
			} else {
				got = assertRuleFindings(t, unjustifiedSkipRule, tc.diff, nil, tc.wantRules)
			}
			for i, wantLine := range tc.wantLines {
				if got[i].LineNum != wantLine {
					t.Errorf("finding[%d].LineNum = %d, want %d", i, got[i].LineNum, wantLine)
				}
			}
		})
	}
}

func TestUnjustifiedSkip_Go(t *testing.T) {
	tests := []struct {
		name      string
		diff      string
		repoFS    fstest.MapFS
		wantRules []string
	}{
		{
			name: "bare skips and whitespace skips fail",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -30,2 +30,10 @@
+		t.Skip()
+		t.Skip("")
+		t.Skip("   ")
+		t.Skip(` + "``" + `)
+		t.Skipf("")
+		t.Skipf("  ", env)
+		t.SkipNow()
+		acctest.SkipIfVcr(t)
`,
			wantRules: []string{
				"unjustified-skip",
				"unjustified-skip",
				"unjustified-skip",
				"unjustified-skip",
				"unjustified-skip",
				"unjustified-skip",
				"unjustified-skip",
				"unjustified-skip",
			},
		},
		{
			name: "skip with message, inline comments, and preceding comments pass",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -30,2 +30,14 @@
+		t.Skip("Data Catalog has been deprecated and shut down")
+		t.Skipf("unsupported in %s", env)
+		// Requires real org billing account unavailable in VCR
+		acctest.SkipIfVcr(t)
+		acctest.SkipIfVcr(t) // uses random external provider
+		acctest.SkipIfVcr(t) /* uses non-deterministic IDs */
+		/*
+		 * Multi-line justification
+		 */
+		t.SkipNow()
+		ImportStateVerifyIgnore: []string{"labels", "terraform_labels"},
`,
			wantRules: nil,
		},
		{
			name: "skip at top of -U0 hunk justified via repoFS passes",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -4,0 +4,1 @@
+	acctest.SkipIfVcr(t)
`,
			repoFS: fstest.MapFS{
				"mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go": {Data: []byte(
					"package foo_test\n" +
						"func TestAccFoo(t *testing.T) {\n" +
						"\t// Uses real time-sensitive token\n" +
						"\tacctest.SkipIfVcr(t)\n" +
						"}\n",
				)},
			},
			wantRules: nil,
		},
		{
			name: "skip inside Go block comment is ignored",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -1,1 +1,5 @@
+/*
+	acctest.SkipIfVcr(t)
+*/
+	// t.Skip()
`,
			wantRules: nil,
		},
		{
			name: "empty inline comment does not justify skip",
			diff: `diff --git a/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
+++ b/mmv1/third_party/terraform/services/foo/resource_foo_bar_test.go
@@ -1,1 +1,3 @@
+	acctest.SkipIfVcr(t) //
+	t.SkipNow() /* */
`,
			wantRules: []string{"unjustified-skip", "unjustified-skip"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.repoFS != nil {
				assertRuleFindings(t, unjustifiedSkipRule, tc.diff, tc.repoFS, tc.wantRules)
			} else {
				assertRuleFindings(t, unjustifiedSkipRule, tc.diff, nil, tc.wantRules)
			}
		})
	}
}
