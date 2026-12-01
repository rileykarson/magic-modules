package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"magician/github"
	"magician/provider"
	"magician/source"
	"magician/vcr"
)

func TestModifiedPackagesFromDiffs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		diffs    []string
		packages map[string]struct{}
		all      bool
	}{
		{
			name:     "one-package",
			diffs:    []string{"google-beta/services/servicename/resource.go"},
			packages: map[string]struct{}{"servicename": {}},
			all:      false,
		},
		{
			name: "multiple-packages",
			diffs: []string{
				"google-beta/services/serviceone/resource.go",
				"google-beta/services/servicetwo/test-fixtures/fixture.txt",
				"google-beta/services/servicethree/resource_test.go",
			},
			packages: map[string]struct{}{
				"serviceone":   {},
				"servicetwo":   {},
				"servicethree": {},
			},
			all: false,
		},
		{
			name:     "all-packages",
			diffs:    []string{"google-beta/provider/provider.go"},
			packages: map[string]struct{}{},
			all:      true,
		},
		{
			name:     "all-packages-go-mod",
			diffs:    []string{"scripts/go.mod"},
			packages: map[string]struct{}{},
			all:      true,
		},
		{
			name:     "all-packages-go-sum",
			diffs:    []string{"go.sum"},
			packages: map[string]struct{}{},
			all:      true,
		},
		{
			name:     "no-packages",
			diffs:    []string{"website/docs/d/notebooks_runtime_iam_policy.html.markdown"},
			packages: map[string]struct{}{},
			all:      false,
		},
		{
			name: "ignore-provider-resource-registration-files",
			diffs: []string{
				"google-beta/provider/provider_mmv1_resources.go",
				"google-beta/provider/provider_dcl_resources.go",
				"google-beta/provider/provider_register_services.go",
				"google-beta/services/servicename/resource.go",
			},
			packages: map[string]struct{}{"servicename": struct{}{}},
			all:      false,
		},
		{
			name:     "only-provider-register-services",
			diffs:    []string{"google-beta/provider/provider_register_services.go"},
			packages: map[string]struct{}{},
			all:      false,
		},
	} {
		if packages, all := modifiedPackages(tc.diffs, provider.Beta); !reflect.DeepEqual(packages, tc.packages) {
			t.Errorf("Unexpected packages found for test %s: %v, expected %v", tc.name, packages, tc.packages)
		} else if all != tc.all {
			t.Errorf("Unexpected value for all packages for test %s: %v, expected %v", tc.name, all, tc.all)
		}
	}
}

func TestNotRunTests(t *testing.T) {
	cases := map[string]struct {
		gaDiff, betaDiff string
		result           vcr.Result
		wantNotRunBeta   []string
		wantNotRunGa     []string
		wantGATestsByDir map[string][]string
	}{
		"no diff": {
			gaDiff:   "",
			betaDiff: "",
			result: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta: []string{},
			wantNotRunGa:   []string{},
		},
		"no added tests": {
			gaDiff:   "+// some change",
			betaDiff: "+// some change",
			result: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta: []string{},
			wantNotRunGa:   []string{},
		},
		"test added and passed": {
			gaDiff:   "+func TestAccTwo(t *testing.T) {",
			betaDiff: "+func TestAccTwo(t *testing.T) {",
			result: vcr.Result{
				PassedTests: []string{"TestAccTwo"},
				FailedTests: []string{},
			},
			wantNotRunBeta: []string{},
			wantNotRunGa:   []string{},
		},
		"multiple tests added and passed": {
			gaDiff: `+func TestAccTwo(t *testing.T) {
+func TestAccThree(t *testing.T) {`,
			betaDiff: `+func TestAccTwo(t *testing.T) {
+func TestAccThree(t *testing.T) {`,
			result: vcr.Result{
				PassedTests: []string{"TestAccTwo", "TestAccThree"},
				FailedTests: []string{},
			},
			wantNotRunBeta: []string{},
			wantNotRunGa:   []string{},
		},
		"test added and failed": {
			gaDiff:   "+func TestAccTwo(t *testing.T) {",
			betaDiff: "+func TestAccTwo(t *testing.T) {",
			result: vcr.Result{
				PassedTests: []string{},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta: []string{},
			wantNotRunGa:   []string{},
		},
		"tests removed and run": {
			gaDiff:   "-func TestAccOne(t *testing.T) {",
			betaDiff: "-func TestAccTwo(t *testing.T) {",
			result: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta: []string{},
			wantNotRunGa:   []string{},
		},
		"test added and not run": {
			gaDiff:   "+func TestAccThree(t *testing.T) {",
			betaDiff: "+func TestAccFour(t *testing.T) {",
			result: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta: []string{"TestAccFour"},
			wantNotRunGa:   []string{"TestAccThree"},
		},
		"multiple tests added and not run": {
			gaDiff: `+func TestAccTwo(t *testing.T) {
+func TestAccThree(t *testing.T) {`,
			betaDiff: `+func TestAccTwo(t *testing.T) {
+func TestAccThree(t *testing.T) {`,
			result: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccFour"},
			},
			wantNotRunBeta: []string{"TestAccThree", "TestAccTwo"},
			wantNotRunGa:   []string{},
		},
		"tests removed and not run": {
			gaDiff:   "-func TestAccThree(t *testing.T) {",
			betaDiff: "-func TestAccFour(t *testing.T) {",
			result: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta: []string{},
			wantNotRunGa:   []string{},
		},
		"tests added but commented out": {
			gaDiff:   "+//func TestAccThree(t *testing.T) {",
			betaDiff: "+//func TestAccFour(t *testing.T) {",
			result: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta: []string{},
			wantNotRunGa:   []string{},
		},
		"multiline diffs": {
			gaDiff: `diff --git a/google/services/alloydb/resource_alloydb_backup_generated_test.go b/google/services/alloydb/resource_alloydb_backup_generated_test.go
+func TestAccAlloydbBackup_alloydbBackupFullTestNewExample(t *testing.T) {
diff --git a/google/services/cloudrun/resource_cloud_run_service_generated_test.go b/google/services/cloudrun/resource_cloud_run_service_generated_test.go
+func TestAccCloudRunService_cloudRunServiceMulticontainerExample(t *testing.T) {`,
			betaDiff: `diff --git a/google-beta/services/alloydb/resource_alloydb_backup_generated_test.go b/google-beta/services/alloydb/resource_alloydb_backup_generated_test.go
+func TestAccAlloydbBackup_alloydbBackupFullTestNewExample(t *testing.T) {`,
			result: vcr.Result{
				PassedTests: []string{},
				FailedTests: []string{},
			},
			wantNotRunBeta: []string{"TestAccAlloydbBackup_alloydbBackupFullTestNewExample"},
			wantNotRunGa:   []string{"TestAccCloudRunService_cloudRunServiceMulticontainerExample"},
			wantGATestsByDir: map[string][]string{
				"./google/services/cloudrun": {"TestAccCloudRunService_cloudRunServiceMulticontainerExample"},
			},
		},
		"ignores non-test, deleted, scripts, and hunk +++ lines; handles quoted paths": {
			gaDiff: `diff --git a/google/services/compute/resource_compute_instance.go b/google/services/compute/resource_compute_instance.go
+++ b/google/services/compute/resource_compute_instance.go
@@ -1,0 +1,1 @@
+func TestAccNotATestFile(t *testing.T) {
diff --git a/scripts/tool_test.go b/scripts/tool_test.go
+++ b/scripts/tool_test.go
@@ -1,0 +1,1 @@
+func TestAccInScripts(t *testing.T) {
diff --git a/google/services/compute/old_test.go b/google/services/compute/old_test.go
--- a/google/services/compute/old_test.go
+++ /dev/null
@@ -1,1 +0,0 @@
+func TestAccDeletedFile(t *testing.T) {
diff --git "a/google/services/storage/my file_test.go" "b/google/services/storage/my file_test.go"
--- /dev/null
+++ "b/google/services/storage/my file_test.go"
@@ -0,0 +1,2 @@
+++ b/google/services/fake/other_test.go
+func TestAccStorageQuoted(t *testing.T) {`,
			wantNotRunBeta: []string{},
			wantNotRunGa:   []string{"TestAccStorageQuoted"},
			wantGATestsByDir: map[string][]string{
				"./google/services/storage": {"TestAccStorageQuoted"},
			},
		},
		"excludes moved or reformatted GA tests": {
			gaDiff: `diff --git a/google/services/compute/old_test.go b/google/services/compute/old_test.go
--- a/google/services/compute/old_test.go
+++ /dev/null
@@ -1,1 +0,0 @@
-func TestAccMoved(t *testing.T) {
diff --git a/google/services/compute/new_test.go b/google/services/compute/new_test.go
--- /dev/null
+++ b/google/services/compute/new_test.go
@@ -0,0 +1,2 @@
+func TestAccMoved(t *testing.T) {
+func TestAccBrandNew(t *testing.T) {`,
			wantNotRunBeta: []string{},
			wantNotRunGa:   []string{"TestAccBrandNew"},
			wantGATestsByDir: map[string][]string{
				"./google/services/compute": {"TestAccBrandNew"},
			},
		},
		"always detect GA-only added tests even if beta ran same name": {
			gaDiff:   "+func TestAccOne(t *testing.T) {",
			betaDiff: "",
			result: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta: []string{},
			wantNotRunGa:   []string{"TestAccOne"},
		},
	}
	for tn, tc := range cases {
		tc := tc
		t.Run(tn, func(t *testing.T) {
			notRunBeta := notRunBetaTests(tc.betaDiff, tc.result)
			gaOnly, testsByDir := gaOnlyAddedTests(tc.gaDiff, tc.betaDiff)
			assert.Equal(t, tc.wantNotRunBeta, notRunBeta)
			assert.Equal(t, tc.wantNotRunGa, gaOnly)
			wantByDir := tc.wantGATestsByDir
			if wantByDir == nil {
				wantByDir = map[string][]string{}
			}
			assert.Equal(t, wantByDir, testsByDir)
		})
	}
}

func TestAnalyticsComment(t *testing.T) {
	tests := []struct {
		name         string
		data         postReplay
		wantContains []string
	}{
		{
			name: "run full vcr is false and no affected services",
			data: postReplay{
				ReplayingResult: vcr.Result{
					PassedTests:  []string{"a", "b", "c"},
					SkippedTests: []string{"d", "e"},
					FailedTests:  []string{"f"},
				},
				RunFullVCR:       false,
				AffectedServices: []string{},
			},
			wantContains: []string{
				"#### Analytics",
				"| Total Tests | Passed | Skipped | Affected |",
				"| 6 | 3 | 2 | 1 |",
				"<details>",
				"<summary><b>Affected Service Packages</b></summary>",
				"* None",
				"</details>",
			},
		},
		{
			name: "run full vcr is false and has affected services",
			data: postReplay{
				ReplayingResult: vcr.Result{
					PassedTests:  []string{"a", "b", "c"},
					SkippedTests: []string{"d", "e"},
					FailedTests:  []string{"f"},
				},
				RunFullVCR:       false,
				AffectedServices: []string{"svc-a", "svc-b"},
			},
			wantContains: []string{
				"#### Analytics",
				"| Total Tests | Passed | Skipped | Affected |",
				"| 6 | 3 | 2 | 1 |",
				"<details>",
				"<summary><b>Affected Service Packages</b></summary>",
				"* svc-a",
				"* svc-b",
				"</details>",
			},
		},
		{
			name: "run full vcr is true",
			data: postReplay{
				ReplayingResult: vcr.Result{
					PassedTests:  []string{"a", "b", "c"},
					SkippedTests: []string{"d", "e"},
					FailedTests:  []string{"f"},
				},
				RunFullVCR:       true,
				AffectedServices: []string{},
			},
			wantContains: []string{
				"#### Analytics",
				"| Total Tests | Passed | Skipped | Affected |",
				"| 6 | 3 | 2 | 1 |",
				"<details>",
				"<summary><b>Affected Service Packages</b></summary>",
				"* All service packages are affected",
				"</details>",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := formatPostReplay(tc.data, new(strings.Builder))
			if err != nil {
				t.Fatalf("Failed to format comment: %v", err)
			}
			for _, wc := range tc.wantContains {
				if !strings.Contains(got, wc) {
					t.Errorf("formatPostReplay() returned %q, which does not contain %q", got, wc)
				}
			}
		})
	}
}

func TestNonExercisedTestsComment(t *testing.T) {
	tests := []struct {
		name         string
		data         postReplay
		wantContains []string
	}{
		{
			name: "with not run beta tests",
			data: postReplay{
				NotRunBetaTests: []string{"beta-1", "beta-2"},
			},
			wantContains: []string{
				"> [!IMPORTANT]",
				"**Manual Verification Required**",
				"VCR cannot automatically execute the following tests added in this PR. Please verify them manually:",
				"> 🔴 beta-1",
				"> 🔴 beta-2",
				"> [!CAUTION]",
				"**Issues requiring attention before PR completion**",
			},
		},
		{
			name: "with not run ga tests",
			data: postReplay{
				NotRunGATests: []string{"ga-1", "ga-2"},
			},
			wantContains: []string{
				"> [!IMPORTANT]",
				"**Manual Verification Required (GA-only additions)**",
				"The following tests are GA-only additions and cannot be run by VCR in Beta mode. Please verify them manually:",
				"> 🔴 ga-1",
				"> 🔴 ga-2",
				"> [!CAUTION]",
				"**Issues requiring attention before PR completion**",
			},
		},
		{
			name: "with not run ga tests and not run beta tests",
			data: postReplay{
				NotRunGATests:   []string{"ga-1", "ga-2"},
				NotRunBetaTests: []string{"beta-1", "beta-2"},
			},
			wantContains: []string{
				"> [!IMPORTANT]",
				"**Manual Verification Required**",
				"VCR cannot automatically execute the following tests added in this PR. Please verify them manually:",
				"> 🔴 beta-1",
				"> 🔴 beta-2",
				"**Manual Verification Required (GA-only additions)**",
				"The following tests are GA-only additions and cannot be run by VCR in Beta mode. Please verify them manually:",
				"> 🔴 ga-1",
				"> 🔴 ga-2",
				"> [!CAUTION]",
				"**Issues requiring attention before PR completion**",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := formatPostReplay(tc.data, new(strings.Builder))
			if err != nil {
				t.Fatalf("Failed to format comment: %v", err)
			}
			for _, wc := range tc.wantContains {
				if !strings.Contains(got, wc) {
					t.Errorf("formatPostReplay() returned %q, which does not contain %q", got, wc)
				}
			}
		})
	}
}

func TestWithReplayFailedTests(t *testing.T) {
	manyFailedTests := make([]string, 101)
	for i := range manyFailedTests {
		manyFailedTests[i] = "TestAccAlloydbBackup_alloydbBackupFullTestNewExample"
	}
	tests := []struct {
		name               string
		data               postReplay
		wantContains       []string
		wantNotContains    []string
		wantStdoutContains []string
	}{
		{
			name: "with failed tests",
			data: postReplay{
				ReplayingResult: vcr.Result{
					FailedTests: []string{"a", "b"},
				},
			},
			wantContains: []string{
				"#### Action taken",
				"Found 2 affected test(s) by replaying old test recordings. Starting RECORDING based on the most recent commit.",
				"<details>",
				"<summary>Click here to see the affected tests</summary>",
				"* a",
				"* b",
				"</details>",
				"[Learn how VCR tests work](https://googlecloudplatform.github.io/magic-modules/develop/test/test/)",
			},
		},
		{
			name: "Too many failed tests",
			data: postReplay{
				ReplayingResult: vcr.Result{
					FailedTests: manyFailedTests,
				},
				RunFullVCR: true,
			},
			wantContains: []string{
				"More than 100 tests failed in replaying; this is too many to display on GitHub.",
			},
			wantNotContains: []string{manyFailedTests[0]},
			wantStdoutContains: []string{
				"Failed replaying tests",
				manyFailedTests[0],
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sb := new(strings.Builder)
			got, err := formatPostReplay(tc.data, sb)
			gotStdout := sb.String()
			if err != nil {
				t.Fatalf("Failed to format comment: %v", err)
			}
			for _, wc := range tc.wantContains {
				if !strings.Contains(got, wc) {
					t.Errorf("formatPostReplay() returned %q, which does not contain %q", got, wc)
				}
			}
			for _, s := range tc.wantNotContains {
				assert.NotContains(t, got, s)
			}
			for _, s := range tc.wantStdoutContains {
				assert.Contains(t, gotStdout, s)
			}
		})
	}
}

func TestWithoutReplayFailedTests(t *testing.T) {
	tests := []struct {
		name         string
		data         postReplay
		wantContains []string
	}{
		{
			name: "with replay error",
			data: postReplay{
				ReplayingErr: fmt.Errorf("some error"),
				BuildID:      "build-123",
				Head:         "auto-pr-123",
				LogBucket:    "ci-vcr-logs",
				Version:      provider.Beta.String(),
			},
			wantContains: []string{
				"> [!CAUTION]",
				"🔴 Errors occurred during REPLAYING mode. Please check the build log for details.",
				"View the [replaying VCR build log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/replaying_test.log)",
			},
		},
		{
			name: "without replay error",
			data: postReplay{
				BuildID:   "build-123",
				Head:      "auto-pr-123",
				LogBucket: "ci-vcr-logs",
				Version:   provider.Beta.String(),
			},
			wantContains: []string{
				"🟢 **All tests passed in Replaying mode! No Recording was needed.**",
				"View the [replaying VCR build log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/replaying_test.log)",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := formatPostReplay(tc.data, new(strings.Builder))
			if err != nil {
				t.Fatalf("Failed to format comment: %v", err)
			}
			for _, wc := range tc.wantContains {
				if !strings.Contains(got, wc) {
					t.Errorf("formatPostReplay() returned %q, which does not contain %q", got, wc)
				}
			}
		})
	}
}

func TestRecordReplay(t *testing.T) {
	manyRows := make([]VCRTestTableRow, 101)
	for i := range manyRows {
		manyRows[i] = VCRTestTableRow{
			DisplayName:                   "TestAcc_a",
			RecordingStatus:               "Passed",
			RecordingLogUrl:               "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/a.log",
			ReplayingAfterRecordingStatus: "Passed",
		}
	}
	tests := []struct {
		name               string
		data               recordReplay
		wantContains       []string
		wantNotContains    []string
		wantStdoutContains []string
	}{
		{
			name: "ReplayingAfterRecordingResult has failed tests",
			data: recordReplay{
				TestRows: []VCRTestTableRow{
					{
						DisplayName:                   "TestAcc_a",
						RecordingStatus:               "Passed",
						RecordingLogUrl:               "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/a.log",
						ReplayingAfterRecordingStatus: "Passed",
					},
					{
						DisplayName:                     "TestAcc_b",
						RecordingStatus:                 "Passed",
						RecordingLogUrl:                 "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/b.log",
						ReplayingAfterRecordingStatus:   "Failed",
						ReplayingAfterRecordingErrorUrl: "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/replaying_build_after_recording/b_replaying_test.log",
						ReplayingAfterRecordingLogUrl:   "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/replaying_after_recording/b.log",
					},
					{
						DisplayName:                     "TestAcc_c",
						RecordingStatus:                 "Passed",
						RecordingLogUrl:                 "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/c.log",
						ReplayingAfterRecordingStatus:   "Failed",
						ReplayingAfterRecordingErrorUrl: "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/replaying_build_after_recording/c_replaying_test.log",
						ReplayingAfterRecordingLogUrl:   "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/replaying_after_recording/c.log",
					},
					{
						DisplayName:                   "TestAcc_d",
						RecordingStatus:               "Failed",
						RecordingErrorUrl:             "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/recording_build/d_recording_test.log",
						RecordingLogUrl:               "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/d.log",
						ReplayingAfterRecordingStatus: "-",
					},
					{
						DisplayName:                   "TestAcc_e",
						RecordingStatus:               "Failed",
						RecordingErrorUrl:             "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/recording_build/e_recording_test.log",
						RecordingLogUrl:               "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/e.log",
						ReplayingAfterRecordingStatus: "-",
					},
				},
				HasTerminatedTests: true,
				RecordingErr:       fmt.Errorf("some error"),
				BuildID:            "build-123",
				LogBucket:          "ci-vcr-logs",
				Version:            provider.Beta.String(),
				Head:               "auto-pr-123",
			},
			wantContains: []string{
				"| Recording Mode | Findings | Test Name |",
				"| ✅&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/a.log) | - | TestAcc_a |",
				"| ✅&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/b.log) | `❌ Replay rerun failed`&nbsp;[Error](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/replaying_build_after_recording/b_replaying_test.log)&nbsp;·&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/replaying_after_recording/b.log) | TestAcc_b |",
				"| ✅&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/c.log) | `❌ Replay rerun failed`&nbsp;[Error](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/replaying_build_after_recording/c_replaying_test.log)&nbsp;·&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/replaying_after_recording/c.log) | TestAcc_c |",
				"| ❌&nbsp;[Error](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/recording_build/d_recording_test.log)&nbsp;·&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/d.log) | - | TestAcc_d |",
				"| ❌&nbsp;[Error](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/recording_build/e_recording_test.log)&nbsp;·&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/e.log) | - | TestAcc_e |",

				"Please address these issues to complete your PR",
				"View the [recording VCR build log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/recording_test.log) or the [debug logs folder](https://console.cloud.google.com/storage/browser/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording) for detailed results.",
			},
		},
		{
			name: "ReplayingAfterRecordingResult does not have failed tests",
			data: recordReplay{
				TestRows: []VCRTestTableRow{
					{
						DisplayName:                   "TestAcc_a",
						RecordingStatus:               "Passed",
						RecordingLogUrl:               "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/a.log",
						ReplayingAfterRecordingStatus: "Passed",
					},
					{
						DisplayName:                   "TestAcc_b",
						RecordingStatus:               "Passed",
						RecordingLogUrl:               "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/b.log",
						ReplayingAfterRecordingStatus: "Passed",
					},
					{
						DisplayName:                   "TestAcc_c",
						RecordingStatus:               "Passed",
						RecordingLogUrl:               "https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/c.log",
						ReplayingAfterRecordingStatus: "Passed",
					},
				},
				AllRecordingPassed: true,
				BuildID:            "build-123",
				Head:               "auto-pr-123",
				Version:            provider.Beta.String(),
				LogBucket:          "ci-vcr-logs",
			},
			wantContains: []string{
				"| Recording Mode | Findings | Test Name |",
				"| ✅&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/a.log) | - | TestAcc_a |",
				"| ✅&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/b.log) | - | TestAcc_b |",
				"| ✅&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/c.log) | - | TestAcc_c |",
				"🟢 **All tests passed!**",
				"View the [recording VCR build log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/build-log/recording_test.log) or the [debug logs folder](https://console.cloud.google.com/storage/browser/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording) for detailed results.",
			},
		},
		{
			name: "Too many rows",
			data: recordReplay{
				TestRows:           manyRows,
				AllRecordingPassed: true,
				BuildID:            "build-123",
				Head:               "auto-pr-123",
				Version:            provider.Beta.String(),
				LogBucket:          "ci-vcr-logs",
			},
			wantContains: []string{
				"More than 100 tests ran in recording mode; this is too many to display on GitHub.",
			},
			wantNotContains: []string{
				manyRows[0].DisplayName,
			},
			wantStdoutContains: []string{
				"| Recording Mode | Findings | Test Name |",
				"| ✅&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-123/recording/a.log) | - | TestAcc_a |",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sb := new(strings.Builder)
			got, err := formatRecordReplay(tc.data, sb)
			gotStdout := sb.String()
			if err != nil {
				t.Fatalf("Failed to format comment: %v", err)
			}
			for _, s := range tc.wantContains {
				assert.Contains(t, got, s)
			}
			for _, s := range tc.wantNotContains {
				assert.NotContains(t, got, s)
			}
			for _, s := range tc.wantStdoutContains {
				assert.Contains(t, gotStdout, s)
			}
		})
	}
}

func TestHandleBuildFailures(t *testing.T) {
	gh := &mockGithub{
		calledMethods: make(map[string][][]any),
	}
	result := vcr.Result{
		BuildFailures: []string{"package1", "package2"},
	}

	sb := newSandbox(t)
	sb.RequireAllowlist()
	handled, err := handleBuildFailures("123", "build-456", "http://target", "sha789", sb.Dir, result, vcr.Replaying, provider.Beta, true, gh, sb.Runner)

	assert.NoError(t, err)
	assert.True(t, handled)

	assert.Len(t, gh.calledMethods["PostComment"], 1)
	assert.Equal(t, "123", gh.calledMethods["PostComment"][0][0])
	comment := gh.calledMethods["PostComment"][0][1].(string)
	assert.Contains(t, comment, "**Step 1: Replaying Mode**")
	assert.Contains(t, comment, "package1")
	assert.Contains(t, comment, "package2")
	assert.Contains(t, comment, "ci-vcr-logs/beta/refs/heads/auto-pr-123/artifacts/build-456/build-log/replaying_test.log")

	assert.Len(t, gh.calledMethods["PostBuildStatus"], 1)
	assert.Equal(t, "123", gh.calledMethods["PostBuildStatus"][0][0])
	assert.Equal(t, "VCR-test", gh.calledMethods["PostBuildStatus"][0][1])
	assert.Equal(t, "failure", gh.calledMethods["PostBuildStatus"][0][2])
}

func TestHandleBuildFailures_Recording(t *testing.T) {
	gh := &mockGithub{
		calledMethods: make(map[string][][]any),
	}
	result := vcr.Result{
		BuildFailures: []string{"package1", "package2"},
	}

	sb := newSandbox(t)
	sb.RequireAllowlist()
	handled, err := handleBuildFailures("123", "build-456", "http://target", "sha789", sb.Dir, result, vcr.Recording, provider.Beta, false, gh, sb.Runner)

	assert.NoError(t, err)
	assert.True(t, handled)

	assert.Len(t, gh.calledMethods["PostComment"], 1)
	comment := gh.calledMethods["PostComment"][0][1].(string)
	assert.Contains(t, comment, "**Step 2: Recording Mode**")
	assert.Contains(t, comment, "package1")
	assert.Contains(t, comment, "package2")
}

func TestHandleFatal_DirectGA(t *testing.T) {
	for _, tc := range []struct {
		name         string
		buildID      string
		isStandalone bool
		isPanic      bool
		failUpdate   bool
		result       vcr.Result
		wantContains []string
		wantExclude  []string
	}{
		{
			name:         "standalone build failure",
			buildID:      "build-456",
			isStandalone: true,
			result:       vcr.Result{BuildFailures: []string{"compute"}},
			wantContains: []string{"## Test report\n\n**GA Direct API Mode**", "**Build Failure during GA direct API tests**", "**DIRECT mode**", "`compute`", "ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-456/build-log/direct_test.log"},
		},
		{
			name:         "appended panic without buildID",
			buildID:      "",
			isStandalone: false,
			isPanic:      true,
			result:       vcr.Result{Panics: []string{"panic: boom"}},
			wantContains: []string{"---\n\n**GA Direct API Mode**", "**Panic occurred during GA direct API tests**", "**DIRECT mode**", "ci-vcr-logs/ga/refs/heads/auto-pr-123/build-log/direct_test.log"},
			wantExclude:  []string{"artifacts//"},
		},
		{
			name:         "comment error still posts failure status",
			buildID:      "build-456",
			isStandalone: true,
			failUpdate:   true,
			result:       vcr.Result{BuildFailures: []string{"compute"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			baseGH := &mockGithub{
				calledMethods:       make(map[string][][]any),
				pullRequestComments: []github.PullRequestComment{{ID: 456, Body: "Diff report"}},
			}
			var gh GithubClient = baseGH
			sb := newSandbox(t)
			sb.RequireAllowlist()
			if tc.failUpdate {
				sb.Runner.WriteFile("diff_comment_id.txt", "456")
				gh = &failingUpdateGithub{mockGithub: baseGH, err: errors.New("update failed")}
			}
			var (
				handled bool
				err     error
			)
			if tc.isPanic {
				handled, err = handlePanics("123", tc.buildID, "http://target", "sha789", sb.Dir, tc.result, vcr.Direct, provider.GA, tc.isStandalone, gh, sb.Runner)
			} else {
				handled, err = handleBuildFailures("123", tc.buildID, "http://target", "sha789", sb.Dir, tc.result, vcr.Direct, provider.GA, tc.isStandalone, gh, sb.Runner)
			}
			assert.True(t, handled)
			if tc.failUpdate {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				if assert.Len(t, baseGH.calledMethods["PostComment"], 1) {
					comment := baseGH.calledMethods["PostComment"][0][1].(string)
					for _, s := range tc.wantContains {
						assert.Contains(t, comment, s)
					}
					for _, s := range tc.wantExclude {
						assert.NotContains(t, comment, s)
					}
				}
			}
			assert.Len(t, baseGH.calledMethods["PostBuildStatus"], 1)
		})
	}
}

func TestHandleBuildFailures_NoFailures(t *testing.T) {
	gh := &mockGithub{
		calledMethods: make(map[string][][]any),
	}
	result := vcr.Result{}

	sb := newSandbox(t)
	sb.RequireAllowlist()
	handled, err := handleBuildFailures("123", "build-456", "http://target", "sha789", sb.Dir, result, vcr.Replaying, provider.Beta, true, gh, sb.Runner)

	assert.NoError(t, err)
	assert.False(t, handled)
	assert.Len(t, gh.calledMethods["PostComment"], 0)
	assert.Len(t, gh.calledMethods["PostBuildStatus"], 0)
}

func TestAppendVCRResultToDiffComment_NotExists(t *testing.T) {
	gh := &mockGithub{
		calledMethods: make(map[string][][]any),
		pullRequest: github.PullRequest{
			User: github.User{Login: "author1"},
		},
		requestedReviewers: []github.User{
			{Login: "reviewer1"},
			{Login: "reviewer2"},
		},
		pullRequestComments: []github.PullRequestComment{
			{
				ID:   456,
				Body: "Some other comment",
			},
		},
	}

	sb := newSandbox(t)
	sb.RequireAllowlist()
	err := appendVCRResultToDiffComment("123", "VCR Results", sb.Dir, gh, sb.Runner)

	assert.NoError(t, err)
	assert.Len(t, gh.calledMethods["PostComment"], 1)
	assert.Equal(t, "123", gh.calledMethods["PostComment"][0][0])
	assert.Equal(t, "VCR Results", gh.calledMethods["PostComment"][0][1])
}
func TestAppendVCRResultToDiffComment_UseFileID(t *testing.T) {
	gh := &mockGithub{
		calledMethods: make(map[string][][]any),
		pullRequest: github.PullRequest{
			User: github.User{Login: "author1"},
		},
		requestedReviewers: []github.User{
			{Login: "reviewer1"},
			{Login: "reviewer2"},
		},
		pullRequestComments: []github.PullRequestComment{
			{
				ID:   456,
				Body: "Some comment",
			},
		},
	}
	sb := newSandbox(t)
	sb.RequireAllowlist()

	sb.Runner.WriteFile("diff_comment_id.txt", "456")

	err := appendVCRResultToDiffComment("123", "VCR Results", sb.Dir, gh, sb.Runner)

	assert.NoError(t, err)
	assert.Len(t, gh.calledMethods["UpdateComment"], 1)
	assert.Equal(t, "123", gh.calledMethods["UpdateComment"][0][0])
	assert.Contains(t, gh.calledMethods["UpdateComment"][0][1].(string), "VCR Results")
	assert.Equal(t, 456, gh.calledMethods["UpdateComment"][0][2])
}

func TestAppendVCRResultToDiffComment_ExceedsLengthLimit(t *testing.T) {
	gh := &mockGithub{
		calledMethods: make(map[string][][]any),
		pullRequestComments: []github.PullRequestComment{
			{ID: 456, Body: strings.Repeat("x", maxGithubCommentLength-5)},
		},
	}
	sb := newSandbox(t)
	sb.RequireAllowlist()
	sb.Runner.WriteFile("diff_comment_id.txt", "456")

	err := appendVCRResultToDiffComment("123", "GA Direct Results", sb.Dir, gh, sb.Runner)
	assert.NoError(t, err)
	assert.Empty(t, gh.calledMethods["UpdateComment"])
	if assert.Len(t, gh.calledMethods["PostComment"], 1) {
		assert.Equal(t, "GA Direct Results", gh.calledMethods["PostComment"][0][1])
	}
}

func TestIsCommitOutdated(t *testing.T) {
	cases := map[string]struct {
		mmCommitSha       string
		headSha           string
		getPullRequestErr error
		wantOutdated      bool
		wantHeadSha       string
	}{
		"superseded commit": {
			mmCommitSha:  "old-sha-123",
			headSha:      "new-sha-456",
			wantOutdated: true,
			wantHeadSha:  "new-sha-456",
		},
		"latest commit": {
			mmCommitSha: "old-sha-123",
			headSha:     "old-sha-123",
		},
		"empty head sha": {
			mmCommitSha: "old-sha-123",
		},
		"empty commit sha": {
			headSha: "new-sha-456",
		},
		"pull request lookup error fails open": {
			mmCommitSha:       "old-sha-123",
			headSha:           "new-sha-456",
			getPullRequestErr: errors.New("rate limited"),
		},
	}
	for tn, tc := range cases {
		t.Run(tn, func(t *testing.T) {
			gh := &mockGithub{
				calledMethods:     make(map[string][][]any),
				pullRequest:       github.PullRequest{HeadSha: tc.headSha},
				getPullRequestErr: tc.getPullRequestErr,
			}

			outdated, headSha := isCommitOutdated("123", tc.mmCommitSha, gh)

			assert.Equal(t, tc.wantOutdated, outdated)
			assert.Equal(t, tc.wantHeadSha, headSha)
			assert.Equal(t, [][]any{{"123"}}, gh.calledMethods["GetPullRequest"])
		})
	}
}

func writeTestScript(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0755); err != nil {
		t.Fatalf("Failed to write fake %s: %v", name, err)
	}
}

type failingUpdateGithub struct {
	*mockGithub
	err error
}

func (f *failingUpdateGithub) UpdateComment(prNumber, comment string, id int) error {
	_ = f.mockGithub.UpdateComment(prNumber, comment, id)
	return f.err
}

// TestExecTestTerraformVCR_OutdatedCommit pins where execTestTerraformVCR checks for a newer
// commit: at entry (before cloning/replaying), and again before recording (after posting the Step 1 report).
func TestExecTestTerraformVCR_OutdatedCommit(t *testing.T) {
	cases := map[string]struct {
		// Head SHAs returned by successive pull request lookups.
		headShas           []string
		fallbackHeadSha    string
		diffCommentBody    string
		tpgbNewSha         string
		tpgbOldSha         string
		tpgNewSha          string
		tpgOldSha          string
		updateCommentErr   error
		postBuildStatusErr error
		wantStatuses       []string
		wantReplayed       bool
		wantUpdateCalls    int
		wantComment        string
		wantErr            bool
	}{
		"current commit without diffs in comment": {
			fallbackHeadSha: "mm-sha",
			diffCommentBody: "Your PR hasn't generated any diffs, but I'll let you know if a future commit does.",
		},
		"current commit without downstream commits": {
			fallbackHeadSha: "mm-sha",
			tpgbNewSha:      "same-downstream-sha",
			tpgbOldSha:      "same-downstream-sha",
			tpgNewSha:       "same-ga-sha",
			tpgOldSha:       "same-ga-sha",
		},
		"superseded before replaying": {
			headShas:        []string{"new-sha"},
			wantStatuses:    []string{"failure"},
			wantUpdateCalls: 1,
			wantComment:     "## Test report\n\n**Step 1: Replaying Mode**\n\nSkipped REPLAYING mode because a newer commit (new-sha) was pushed to the PR.",
		},
		"superseded before GA direct on pure-GA PR": {
			headShas:        []string{"new-sha"},
			tpgbNewSha:      "same-beta-sha",
			tpgbOldSha:      "same-beta-sha",
			tpgNewSha:       "new-ga-sha",
			tpgOldSha:       "old-ga-sha",
			wantStatuses:    []string{"failure"},
			wantUpdateCalls: 1,
			wantComment:     "## Test report\n\n**GA Direct API Mode**\n\nSkipped DIRECT mode because a newer commit (new-sha) was pushed to the PR.",
		},
		"superseded before replaying without diffs in comment": {
			fallbackHeadSha: "new-sha",
			diffCommentBody: "Your PR hasn't generated any diffs, but I'll let you know if a future commit does.",
		},
		"superseded before replaying without downstream commits": {
			fallbackHeadSha: "new-sha",
			tpgbNewSha:      "same-downstream-sha",
			tpgbOldSha:      "same-downstream-sha",
			tpgNewSha:       "same-ga-sha",
			tpgOldSha:       "same-ga-sha",
		},
		"superseded before recording": {
			headShas:        []string{"mm-sha", "new-sha"},
			wantStatuses:    []string{"pending", "failure"},
			wantReplayed:    true,
			wantUpdateCalls: 2,
			wantComment:     "---\n\n**Step 2: Recording Mode**\n\nSkipped RECORDING mode because a newer commit (new-sha) was pushed to the PR.",
		},
		"comment error before replaying still posts status": {
			headShas:         []string{"new-sha"},
			updateCommentErr: errors.New("comment too long"),
			wantStatuses:     []string{"failure"},
			wantUpdateCalls:  1,
			wantComment:      "Skipped REPLAYING mode",
		},
		"comment error before recording still posts status": {
			headShas:         []string{"mm-sha", "new-sha"},
			updateCommentErr: errors.New("comment too long"),
			wantStatuses:     []string{"pending", "failure"},
			wantReplayed:     true,
			wantUpdateCalls:  2,
			wantComment:      "Skipped RECORDING mode",
		},
		"status error before replaying is returned": {
			headShas:           []string{"new-sha"},
			postBuildStatusErr: errors.New("forbidden"),
			wantStatuses:       []string{"failure"},
			wantUpdateCalls:    1,
			wantComment:        "Skipped REPLAYING mode",
			wantErr:            true,
		},
		"status error before recording is returned": {
			headShas:           []string{"mm-sha", "new-sha"},
			postBuildStatusErr: errors.New("forbidden"),
			wantStatuses:       []string{"pending", "failure"},
			wantReplayed:       true,
			wantUpdateCalls:    2,
			wantComment:        "Skipped RECORDING mode",
			wantErr:            true,
		},
	}
	for tn, tc := range cases {
		t.Run(tn, func(t *testing.T) {
			sb := newSandbox(t)
			sb.RequireAllowlist()
			// Cloning creates the destination directory, and the diff reports a change to one service.
			writeTestScript(t, sb.Dir, "git", `#!/bin/bash
case "$1" in
  clone) mkdir -p "${@: -1}" ;;
  diff) [[ " $* " == *" --name-only "* ]] && echo "google-beta/services/compute/resource_compute_instance.go" ;;
esac
exit 0`)
			writeTestScript(t, sb.Dir, "gcloud", "#!/bin/bash\nexit 0")
			// Records which VCR modes ran. Replaying fails, so recording would run next.
			writeTestScript(t, sb.Dir, "go", fmt.Sprintf(`#!/bin/bash
if [ "$1" = "test" ]; then
  echo > "%s/go_test_$VCR_MODE"
  if [ "$VCR_MODE" = "REPLAYING" ]; then
    echo "--- FAIL: TestAccComputeInstance_basic (1.00s)"
    exit 1
  fi
fi
exit 0`, sb.Dir))
			sb.Runner.WriteFile("diff_comment_id.txt", "456")
			if tc.tpgbNewSha != "" {
				sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-beta.txt", tc.tpgbNewSha)
			}
			if tc.tpgbOldSha != "" {
				sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-beta-old.txt", tc.tpgbOldSha)
			}
			if tc.tpgNewSha != "" {
				sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google.txt", tc.tpgNewSha)
			}
			if tc.tpgOldSha != "" {
				sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-old.txt", tc.tpgOldSha)
			}

			commentBody := tc.diffCommentBody
			if commentBody == "" {
				commentBody = "Diff report"
			}
			var pullRequests []github.PullRequest
			for _, sha := range tc.headShas {
				pullRequests = append(pullRequests, github.PullRequest{HeadSha: sha})
			}
			gh := &mockGithub{
				calledMethods:       make(map[string][][]any),
				pullRequest:         github.PullRequest{HeadSha: tc.fallbackHeadSha},
				pullRequests:        pullRequests,
				pullRequestComments: []github.PullRequestComment{{ID: 456, Body: commentBody}},
				updateCommentErr:    tc.updateCommentErr,
				postBuildStatusErr:  tc.postBuildStatusErr,
			}
			ctlr := source.NewController(filepath.Join(sb.Dir, "gopath"), "modular-magician", "token", sb.Runner)
			vt, err := vcr.NewTester(map[string]string{"SA_KEY": "sa_key"}, "ci-vcr-cassettes", "ci-vcr-logs", sb.Runner.(vcr.ExecRunner), false)
			if err != nil {
				t.Fatalf("Failed to create VCR tester: %v", err)
			}

			err = execTestTerraformVCR("123", "mm-sha", "build-1", "project-1", "22", "main", sb.Dir, gh, sb.Runner, ctlr, vt, &fakeGCS{objects: map[string][]byte{}})
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			assert.Len(t, gh.calledMethods["GetPullRequest"], len(tc.headShas))

			var statuses []string
			for _, call := range gh.calledMethods["PostBuildStatus"] {
				assert.Equal(t, "mm-sha", call[4])
				statuses = append(statuses, call[2].(string))
			}
			assert.Equal(t, tc.wantStatuses, statuses)

			_, err = os.Stat(filepath.Join(sb.Dir, "gopath"))
			assert.Equal(t, tc.wantReplayed, err == nil, "whether repos were cloned")
			_, err = os.Stat(filepath.Join(sb.Dir, "go_test_REPLAYING"))
			assert.Equal(t, tc.wantReplayed, err == nil, "whether replaying ran")
			_, err = os.Stat(filepath.Join(sb.Dir, "go_test_RECORDING"))
			assert.True(t, os.IsNotExist(err), "recording should not run")

			if assert.Len(t, gh.calledMethods["UpdateComment"], tc.wantUpdateCalls) && tc.wantUpdateCalls > 0 {
				lastComment := gh.calledMethods["UpdateComment"][tc.wantUpdateCalls-1][1].(string)
				assert.Contains(t, lastComment, tc.wantComment)
				if tc.wantReplayed {
					assert.Contains(t, lastComment, "**Step 1: Replaying Mode**")
				}
			}
			assert.Empty(t, gh.calledMethods["PostComment"])
		})
	}
}

func TestHasVCRDiffs(t *testing.T) {
	const (
		betaNew = "commitSHA_modular-magician_terraform-provider-google-beta.txt"
		betaOld = "commitSHA_modular-magician_terraform-provider-google-beta-old.txt"
		gaNew   = "commitSHA_modular-magician_terraform-provider-google.txt"
		gaOld   = "commitSHA_modular-magician_terraform-provider-google-old.txt"
	)
	cases := map[string]struct {
		files           map[string]string
		diffCommentBody string
		want            bool
	}{
		"matching beta and GA SHAs": {
			files: map[string]string{betaNew: "abc123\n", betaOld: "abc123", gaNew: "ga123\n", gaOld: "ga123"},
			want:  false,
		},
		"matching beta SHAs with differing GA SHAs (GA-only diff)": {
			files:           map[string]string{betaNew: "abc123", betaOld: "abc123", gaNew: "ga123", gaOld: "ga456", "diff_comment_id.txt": "456"},
			diffCommentBody: "Diff report",
			want:            true,
		},
		"matching beta SHAs with missing GA SHAs falls open": {
			files: map[string]string{betaNew: "abc123", betaOld: "abc123"},
			want:  true,
		},
		"differing beta SHAs with matching GA SHAs": {
			files:           map[string]string{betaNew: "abc123", betaOld: "def456", gaNew: "ga123", gaOld: "ga123", "diff_comment_id.txt": "456"},
			diffCommentBody: "Diff report",
			want:            true,
		},
		"differing beta SHAs without diffs in comment": {
			files:           map[string]string{betaNew: "abc123", betaOld: "def456", "diff_comment_id.txt": "456"},
			diffCommentBody: "Your PR hasn't generated any diffs, but I'll let you know if a future commit does.",
			want:            false,
		},
		"empty SHAs fall open": {
			files: map[string]string{betaNew: "  \n", betaOld: "", gaNew: "", gaOld: ""},
			want:  true,
		},
		"missing old beta SHA falls open": {
			files: map[string]string{betaNew: "abc123"},
			want:  true,
		},
		"no SHA files or comment falls open": {
			want: true,
		},
	}
	for tn, tc := range cases {
		t.Run(tn, func(t *testing.T) {
			sb := newSandbox(t)
			sb.RequireAllowlist()
			for name, content := range tc.files {
				sb.Runner.WriteFile(name, content)
			}
			gh := &mockGithub{
				calledMethods:       make(map[string][][]any),
				pullRequestComments: []github.PullRequestComment{{ID: 456, Body: tc.diffCommentBody}},
			}
			assert.Equal(t, tc.want, hasVCRDiffs(sb.Dir, gh, sb.Runner))
		})
	}
}

func TestBuildDirectGATestRows(t *testing.T) {
	logBaseUrl := "https://logs/ga"
	nightly := &NightlyTestHistoryReport{
		EndDate: "2026-11-30",
		Tests: map[string]*NightlyTestHistory{
			"TestAccFailed":       {Passes: 10, LastStatus: "SUCCESS", TestNameId: "ga-999"},
			"TestAccCompTearFail": {Failures: 10, LastStatus: "FAILURE", LastFailureDate: "2026-11-30", TestNameId: "ga-888"},
		},
	}

	gaOnlyTests := []string{"TestAccPassed", "TestAccFailed", "TestAccSkipped", "TestAccTerminated", "TestAccComp", "TestAccCompTearFail", "TestAccCompPartial"}
	result := vcr.Result{
		PassedTests:     []string{"TestAccPassed", "TestAccComp"},
		FailedTests:     []string{"TestAccFailed", "TestAccCompTearFail"},
		SkippedTests:    []string{"TestAccSkipped"},
		PassedSubtests:  []string{"TestAccComp__sub1", "TestAccCompTearFail__sub1", "TestAccCompPartial__sub1"},
		SkippedSubtests: []string{"TestAccComp__sub2"},
	}

	rows := buildTestRows(gaOnlyTests, vcr.Direct, provider.GA, result, vcr.Result{}, logBaseUrl, nightly)
	assert.Len(t, rows, 10)

	// Ordering: Passed -> Failed -> Skipped -> Terminated
	byName := make(map[string]VCRTestTableRow, len(rows))
	var statuses []string
	for _, r := range rows {
		byName[r.DisplayName] = r
		statuses = append(statuses, r.RecordingStatus)
	}
	assert.Equal(t, []string{"Passed", "Passed", "Passed", "Passed", "Failed", "Failed", "Skipped", "Skipped", "Terminated", "Terminated"}, statuses)

	assert.Equal(t, logBaseUrl+"/direct/TestAccComp__sub1.log", byName["TestAccComp/sub1"].RecordingLogUrl)

	failed := byName["TestAccFailed"]
	assert.Equal(t, logBaseUrl+"/build-log/direct_build/TestAccFailed_direct_test.log", failed.RecordingErrorUrl)
	assert.Equal(t, logBaseUrl+"/direct/TestAccFailed.log", failed.RecordingLogUrl)
	assert.Equal(t, NightlyStatusPassing, failed.NightlyStatus)
	assert.Equal(t, "https://hashicorp.teamcity.com/test/ga-999?currentProjectId=TerraformProviders_GoogleCloud_GOOGLE_NIGHTLYTESTS", failed.NightlyTestUrl)

	// Compound parent failing without failed subtests is preserved with nightly annotation.
	tearFail := byName["TestAccCompTearFail"]
	assert.Equal(t, "Failed", tearFail.RecordingStatus)
	assert.Equal(t, NightlyStatusFailing, tearFail.NightlyStatus)
	assert.Equal(t, logBaseUrl+"/build-log/direct_build/TestAccCompTearFail_direct_test.log", tearFail.RecordingErrorUrl)

	// Skipped tests link to per-test direct build log and feed skippedTestNames.
	assert.Equal(t, logBaseUrl+"/build-log/direct_build/TestAccComp_direct_test.log", byName["TestAccComp/sub2"].RecordingLogUrl)
	assert.Equal(t, []string{"TestAccComp/sub2", "TestAccSkipped"}, skippedTestNames(rows))
	assert.Equal(t, []string{}, skippedTestNames(nil))

	// Terminated rows (including compound parent terminated after partial subtests) link to direct_build log.
	assert.Equal(t, logBaseUrl+"/build-log/direct_build/TestAccTerminated_direct_test.log", byName["TestAccTerminated"].RecordingErrorUrl)
	assert.Equal(t, "Terminated", byName["TestAccCompPartial"].RecordingStatus)
	assert.Equal(t, logBaseUrl+"/build-log/direct_build/TestAccCompPartial_direct_test.log", byName["TestAccCompPartial"].RecordingErrorUrl)
}

func TestGADirectRunOptions(t *testing.T) {
	mapped := gaDirectRunOptions(
		[]string{"TestAccA"},
		map[string][]string{"./google/services/compute": {"TestAccA"}},
		[]string{"google/provider/provider.go", "google/services/compute/a_test.go"},
	)
	assert.Equal(t, map[string][]string{"./google/services/compute": {"TestAccA"}}, mapped.TestsByDir)
	assert.Empty(t, mapped.Tests)

	partial := gaDirectRunOptions(
		[]string{"TestAccA", "TestAccUnmapped"},
		map[string][]string{"./google/services/compute": {"TestAccA"}},
		[]string{"google/provider/provider.go", "go.mod", "scripts/tool_test.go", "google/services/storage/bar_test.go"},
	)
	assert.Equal(t, map[string][]string{
		"./google/services/compute": {"TestAccA"},
		"./google/services/storage": {"TestAccUnmapped"},
	}, partial.TestsByDir)
	assert.Empty(t, partial.TestDirs)
}

func TestFormatDirectGA(t *testing.T) {
	manyRows := make([]VCRTestTableRow, 101)
	manySkipped := make([]string, 101)
	for i := range manyRows {
		manyRows[i] = VCRTestTableRow{DisplayName: "TestAccGA_a", RecordingStatus: "Passed", RecordingLogUrl: "https://logs/direct/a.log", ReplayingAfterRecordingStatus: "-"}
		manySkipped[i] = fmt.Sprintf("TestAccGA_skip_%03d", i)
	}
	tests := []struct {
		name               string
		data               directGA
		wantContains       []string
		wantNotContains    []string
		wantStdoutContains []string
	}{
		{
			name: "standalone all passed",
			data: directGA{
				IsStandalone:     true,
				TestRows:         []VCRTestTableRow{{DisplayName: "TestAccGA_basic", RecordingStatus: "Passed", RecordingLogUrl: "https://logs/direct/basic.log", ReplayingAfterRecordingStatus: "-"}},
				DirectResult:     vcr.Result{PassedTests: []string{"TestAccGA_basic"}},
				LogBaseUrl:       "https://logs",
				BrowseLogBaseUrl: "https://browse",
			},
			wantContains: []string{
				"## Test report",
				"**GA Direct API Mode**",
				"| Direct API Mode (GA) | Findings | Test Name |",
				"| ✅&nbsp;[Log](https://logs/direct/basic.log) | - | TestAccGA_basic |",
				"🟢 **All GA direct API tests passed!**",
				"View the [GA direct API build log](https://logs/build-log/direct_test.log) or the [debug logs folder](https://browse/direct) for detailed results.",
			},
			wantNotContains: []string{"---\n\n**GA Direct API Mode**", "[!CAUTION]"},
		},
		{
			name: "appended after beta with failures, skips, and terminated",
			data: directGA{
				TestRows: []VCRTestTableRow{
					{DisplayName: "TestAccGA_fail", RecordingStatus: "Failed", RecordingErrorUrl: "https://logs/err", RecordingLogUrl: "https://logs/log", ReplayingAfterRecordingStatus: "-", NightlyStatus: NightlyStatusFailing, NightlyDetail: "100% of 10", NightlyTestUrl: "https://tc/123"},
					{DisplayName: "TestAccGA_skip", RecordingStatus: "Skipped", RecordingLogUrl: "https://logs/skip", ReplayingAfterRecordingStatus: "-"},
					{DisplayName: "TestAccGA_term", RecordingStatus: "Terminated", RecordingErrorUrl: "https://logs/term", ReplayingAfterRecordingStatus: "-"},
				},
				DirectResult:         vcr.Result{FailedTests: []string{"TestAccGA_fail"}, SkippedTests: []string{"TestAccGA_skip"}},
				HasTerminatedTests:   true,
				DirectErr:            errors.New("exit status 1"),
				NotRunGATests:        []string{"TestAccGA_skip"},
				NightlyKnownFailures: 1,
				LogBaseUrl:           "https://logs",
				BrowseLogBaseUrl:     "https://browse",
			},
			wantContains: []string{
				"---\n\n**GA Direct API Mode**",
				"**Manual Verification Required (GA-only additions)**",
				"> 🔴 TestAccGA_skip",
				"| ❌&nbsp;[Error](https://logs/err)&nbsp;·&nbsp;[Log](https://logs/log) | `⚪ Nightly fails 100% of 10` | [TestAccGA_fail](https://tc/123) |",
				"| ⏭️&nbsp;[Log](https://logs/skip) | `Skipped` | TestAccGA_skip |",
				"| 🔴&nbsp;[Error](https://logs/term) | - | TestAccGA_term |",
				"**GA Direct API Tests Failed**",
				"**Known Nightly Failures**",
				"**Terminated Tests**",
			},
			wantNotContains: []string{"## Test report", "All GA direct API tests passed"},
		},
		{
			name: "too many rows and skipped tests printed to stdout",
			data: directGA{
				IsStandalone:     true,
				TestRows:         manyRows,
				NotRunGATests:    manySkipped,
				BuildStepUrl:     "https://console.cloud.google.com/cloud-build/builds/build-123",
				LogBaseUrl:       "https://logs",
				BrowseLogBaseUrl: "https://browse",
			},
			wantContains: []string{
				"More than 100 GA-only tests ran in direct API mode; this is too many to display on GitHub.",
				"More than 100 GA-only tests were skipped during direct API execution (101 total)",
			},
			wantNotContains: []string{"TestAccGA_a", "TestAccGA_skip_000"},
			wantStdoutContains: []string{
				"| Direct API Mode (GA) | Findings | Test Name |",
				"TestAccGA_a",
				"Skipped GA direct API tests:",
				"* TestAccGA_skip_000",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sb := new(strings.Builder)
			got, err := formatDirectGA(tc.data, sb)
			assert.NoError(t, err)
			for _, s := range tc.wantContains {
				assert.Contains(t, got, s)
			}
			for _, s := range tc.wantNotContains {
				assert.NotContains(t, got, s)
			}
			for _, s := range tc.wantStdoutContains {
				assert.Contains(t, sb.String(), s)
			}
		})
	}
}

func makeGADiff(tests ...string) string {
	var sb strings.Builder
	sb.WriteString("diff --git a/google/services/compute/resource_compute_foo_test.go b/google/services/compute/resource_compute_foo_test.go\n+++ b/google/services/compute/resource_compute_foo_test.go\n@@ -0,0 +1,10 @@\n")
	for _, t := range tests {
		fmt.Fprintf(&sb, "+func %s(t *testing.T) {\n", t)
	}
	return sb.String()
}

func TestExecTestTerraformVCR_GADirectFallback(t *testing.T) {
	gaNightlyBytes, err := json.Marshal(NightlyTestHistoryReport{
		EndDate: "2026-11-30",
		Tests: map[string]*NightlyTestHistory{
			"TestAccComputeFoo_gaFail": {Passes: 12, LastStatus: "SUCCESS", TestNameId: "ga-777"},
		},
	})
	if err != nil {
		t.Fatalf("failed to marshal nightly history: %v", err)
	}

	cases := map[string]struct {
		betaChanged       bool
		gaTests           []string
		gaNameOnly        string
		gaUnifiedDiff     string
		headShas          []string
		betaBehavior      string
		gaBehavior        string
		failUpdateComment bool
		wantStatuses      []string
		wantUpdateCalls   int
		wantBetaCloned    bool
		wantGACloned      bool
		wantBetaReplay    bool
		wantBetaRecord    bool
		wantGADirect      bool
		wantGADebugUpload bool
		wantCassettes     bool
		wantErr           bool
		wantLastContain   []string
		wantLastExclude   []string
		wantFirstCheck    func(t *testing.T, firstComment string)
	}{
		"pure GA promotion all tests pass": {
			gaTests:           []string{"TestAccComputeFoo_gaBasic", "TestAccComputeFoo_gaFull"},
			headShas:          []string{"mm-sha"},
			gaBehavior:        "pass",
			wantStatuses:      []string{"pending", "success"},
			wantUpdateCalls:   1,
			wantGACloned:      true,
			wantGADirect:      true,
			wantGADebugUpload: true,
			wantLastContain: []string{
				"## Test report",
				"**GA Direct API Mode**",
				"| Direct API Mode (GA) | Findings | Test Name |",
				"TestAccComputeFoo_gaBasic",
				"TestAccComputeFoo_gaFull",
				"🟢 **All GA direct API tests passed!**",
				"ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/build-log/direct_test.log",
				"@author1 VCR tests complete for mm-sha!",
			},
			wantLastExclude: []string{"Step 1: Replaying Mode", "Manual Verification Required"},
		},
		"pure GA promotion test fails with GA nightly context": {
			gaTests:           []string{"TestAccComputeFoo_gaFail"},
			headShas:          []string{"mm-sha"},
			gaBehavior:        "fail",
			wantStatuses:      []string{"pending", "failure"},
			wantUpdateCalls:   1,
			wantGACloned:      true,
			wantGADirect:      true,
			wantGADebugUpload: true,
			wantLastContain: []string{
				"**GA Direct API Mode**",
				"❌&nbsp;[Error](https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/build-log/direct_build/TestAccComputeFoo_gaFail_direct_test.log)&nbsp;·&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/direct/TestAccComputeFoo_gaFail.log)",
				"`🔴 Nightly passes 100% of 12`",
				"[TestAccComputeFoo_gaFail](https://hashicorp.teamcity.com/test/ga-777?currentProjectId=TerraformProviders_GoogleCloud_GOOGLE_NIGHTLYTESTS)",
				"**GA Direct API Tests Failed**",
			},
		},
		"pure GA promotion test skipped": {
			gaTests:         []string{"TestAccComputeFoo_gaSkip"},
			headShas:        []string{"mm-sha"},
			gaBehavior:      "skip",
			wantStatuses:    []string{"pending", "success"},
			wantUpdateCalls: 1,
			wantGACloned:    true,
			wantGADirect:    true,
			wantLastContain: []string{
				"**Manual Verification Required (GA-only additions)**",
				"> 🔴 TestAccComputeFoo_gaSkip",
				"⏭️&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/build-log/direct_build/TestAccComputeFoo_gaSkip_direct_test.log)",
				"`Skipped`",
			},
			wantLastExclude: []string{"Terminated Tests", "All GA direct API tests passed"},
		},
		"pure GA promotion build failure": {
			gaTests:         []string{"TestAccComputeFoo_gaBasic"},
			headShas:        []string{"mm-sha"},
			gaBehavior:      "build_fail",
			wantStatuses:    []string{"pending", "failure"},
			wantUpdateCalls: 1,
			wantGACloned:    true,
			wantGADirect:    true,
			wantLastContain: []string{
				"## Test report\n\n**GA Direct API Mode**",
				"**Build Failure during GA direct API tests**",
				"`compute`",
				"ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/build-log/direct_test.log",
			},
		},
		"pure GA comment append error still posts final status": {
			gaTests:           []string{"TestAccComputeFoo_gaBasic"},
			headShas:          []string{"mm-sha"},
			gaBehavior:        "pass",
			failUpdateComment: true,
			wantStatuses:      []string{"pending", "success"},
			wantUpdateCalls:   1,
			wantGACloned:      true,
			wantGADirect:      true,
			wantGADebugUpload: true,
			wantErr:           true,
		},
		"pure GA non-test diff skips cleanly": {
			gaNameOnly:    "website/docs/r/compute_foo.html.markdown",
			gaUnifiedDiff: "+docs only",
			headShas:      []string{"mm-sha"},
			wantGACloned:  true,
		},
		"mixed beta pass and GA direct pass": {
			betaChanged:       true,
			gaTests:           []string{"TestAccComputeFoo_gaBasic"},
			headShas:          []string{"mm-sha", "mm-sha"},
			betaBehavior:      "pass",
			gaBehavior:        "pass",
			wantStatuses:      []string{"pending", "success"},
			wantUpdateCalls:   2,
			wantBetaCloned:    true,
			wantGACloned:      true,
			wantBetaReplay:    true,
			wantGADirect:      true,
			wantGADebugUpload: true,
			wantCassettes:     true,
			wantFirstCheck: func(t *testing.T, firstComment string) {
				assert.Contains(t, firstComment, "**Step 1: Replaying Mode**")
				assert.Contains(t, firstComment, "Found 1 GA-only added test(s). Starting direct API fallback (without VCR recordings)")
				assert.NotContains(t, firstComment, "Manual Verification Required (GA-only additions)")
				assert.NotContains(t, firstComment, "VCR tests complete for mm-sha!")
			},
			wantLastContain: []string{
				"---\n\n**GA Direct API Mode**",
				"TestAccComputeFoo_gaBasic",
				"🟢 **All GA direct API tests passed!**",
				"@author1 VCR tests complete for mm-sha!",
			},
		},
		"mixed beta recording fails and GA direct passes keeps failure status": {
			betaChanged:       true,
			gaTests:           []string{"TestAccComputeFoo_gaBasic"},
			headShas:          []string{"mm-sha", "mm-sha", "mm-sha"},
			betaBehavior:      "fail",
			gaBehavior:        "pass",
			wantStatuses:      []string{"pending", "failure"},
			wantUpdateCalls:   3,
			wantBetaCloned:    true,
			wantGACloned:      true,
			wantBetaReplay:    true,
			wantBetaRecord:    true,
			wantGADirect:      true,
			wantGADebugUpload: true,
			wantCassettes:     true,
			wantLastContain: []string{
				"---\n\n**GA Direct API Mode**",
				"🟢 **All GA direct API tests passed!**",
				"@author1 VCR tests complete for mm-sha!",
			},
		},
		"mixed PR commit becomes outdated before GA direct": {
			betaChanged:     true,
			gaTests:         []string{"TestAccComputeFoo_gaBasic"},
			headShas:        []string{"mm-sha", "newer-sha"},
			betaBehavior:    "pass",
			gaBehavior:      "pass",
			wantStatuses:    []string{"pending", "failure"},
			wantUpdateCalls: 2,
			wantBetaCloned:  true,
			wantGACloned:    true,
			wantBetaReplay:  true,
			wantCassettes:   true,
			wantLastContain: []string{
				"---\n\n**GA Direct API Mode**\n\nSkipped DIRECT mode because a newer commit (newer-sha) was pushed to the PR.",
			},
		},
	}

	for tn, tc := range cases {
		t.Run(tn, func(t *testing.T) {
			sb := newSandbox(t)
			sb.RequireAllowlist()

			betaNameOnly, betaNewSha, betaOldSha := "", "same-beta", "same-beta"
			if tc.betaChanged {
				betaNameOnly, betaNewSha, betaOldSha = "google-beta/services/compute/resource_compute_instance.go", "beta-new", "beta-old"
			}
			gaNameOnly := tc.gaNameOnly
			gaUnifiedDiff := tc.gaUnifiedDiff
			if len(tc.gaTests) > 0 {
				if gaNameOnly == "" {
					gaNameOnly = "google/services/compute/resource_compute_foo_test.go"
				}
				if gaUnifiedDiff == "" {
					gaUnifiedDiff = makeGADiff(tc.gaTests...)
				}
			}

			sb.Runner.WriteFile("beta_name_only.txt", betaNameOnly)
			sb.Runner.WriteFile("beta_unified.txt", "")
			sb.Runner.WriteFile("ga_name_only.txt", gaNameOnly)
			sb.Runner.WriteFile("ga_unified.txt", gaUnifiedDiff)

			writeTestScript(t, sb.Dir, "git", fmt.Sprintf(`#!/bin/bash
case "$1" in
  clone) mkdir -p "${@: -1}" ;;
  diff)
    repo=$(basename "$PWD")
    [[ " $* " == *" --name-only "* ]] && { [ "$repo" = "terraform-provider-google-beta" ] && cat "%s/beta_name_only.txt" || cat "%s/ga_name_only.txt"; }
    [[ " $* " == *" --unified=0 "* ]] && { [ "$repo" = "terraform-provider-google-beta" ] && cat "%s/beta_unified.txt" || cat "%s/ga_unified.txt"; }
    ;;
esac
exit 0`, sb.Dir, sb.Dir, sb.Dir, sb.Dir))

			writeTestScript(t, sb.Dir, "gcloud", fmt.Sprintf("#!/bin/bash\necho \"$*\" >> \"%s/gcloud_calls.log\"\nexit 0", sb.Dir))

			writeTestScript(t, sb.Dir, "go", fmt.Sprintf(`#!/bin/bash
if [ "$1" = "test" ]; then
  repo=$(basename "$PWD")
  if [ "$repo" = "terraform-provider-google" ]; then
    touch "%s/go_test_GA_DIRECT"
    [ -n "$VCR_MODE" ] || [ -n "$VCR_PATH" ] && { echo "unexpected VCR env" >&2; exit 99; }
    [[ " $* " != *"github.com/hashicorp/terraform-provider-google/version.ProviderVersion=acc"* ]] && { echo "missing GA ldflags" >&2; exit 98; }
    [[ " $* " == *" -run=^\$ "* ]] && exit 0
    case "%s" in
      pass)
        for arg in "$@"; do
          if [[ "$arg" == -run=* ]]; then
            tname="${arg#-run=^}"; tname="${tname%%\$}"
            [ -n "$TF_LOG_PATH_MASK" ] && echo "log" > "${TF_LOG_PATH_MASK//%%s/$tname}"
            echo "--- PASS: $tname (1.00s)"
          fi
        done
        exit 0 ;;
      fail)
        [ -n "$TF_LOG_PATH_MASK" ] && echo "log" > "${TF_LOG_PATH_MASK//%%s/TestAccComputeFoo_gaFail}"
        echo "--- FAIL: TestAccComputeFoo_gaFail (1.00s)"
        exit 1 ;;
      skip)
        echo "--- SKIP: TestAccComputeFoo_gaSkip (0.00s)"
        exit 0 ;;
      build_fail)
        echo "FAIL	github.com/hashicorp/terraform-provider-google/google/services/compute [build failed]"
        echo "./resource_compute_foo_test.go:10: undefined: badVar" >&2
        exit 1 ;;
    esac
  else
    touch "%s/go_test_BETA_$VCR_MODE"
    case "%s" in
      pass) echo "--- PASS: TestAccComputeInstance_basic (1.00s)"; exit 0 ;;
      fail) echo "--- FAIL: TestAccComputeInstance_basic (1.00s)"; exit 1 ;;
    esac
  fi
fi
exit 0`, sb.Dir, tc.gaBehavior, sb.Dir, tc.betaBehavior))

			sb.Runner.WriteFile("diff_comment_id.txt", "456")
			sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-beta.txt", betaNewSha)
			sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-beta-old.txt", betaOldSha)
			sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google.txt", "ga-new")
			sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-old.txt", "ga-old")

			var pullRequests []github.PullRequest
			for _, sha := range tc.headShas {
				pullRequests = append(pullRequests, github.PullRequest{HeadSha: sha})
			}
			baseGH := &mockGithub{
				calledMethods:       make(map[string][][]any),
				pullRequest:         github.PullRequest{HeadSha: "mm-sha", User: github.User{Login: "author1"}},
				pullRequests:        pullRequests,
				pullRequestComments: []github.PullRequestComment{{ID: 456, Body: "Diff report"}},
			}
			var gh GithubClient = baseGH
			if tc.failUpdateComment {
				gh = &failingUpdateGithub{mockGithub: baseGH, err: errors.New("update failed")}
			}
			ctlr := source.NewController(filepath.Join(sb.Dir, "gopath"), "modular-magician", "token", sb.Runner)
			vt, err := vcr.NewTester(map[string]string{"SA_KEY": "sa_key"}, "ci-vcr-cassettes", "ci-vcr-logs", sb.Runner.(vcr.ExecRunner), true)
			if err != nil {
				t.Fatalf("Failed to create VCR tester: %v", err)
			}
			gcs := &fakeGCS{objects: map[string][]byte{nightlyDataBucket + "/" + nightlyTestHistoryObjectName(provider.GA): gaNightlyBytes}}

			err = execTestTerraformVCR("123", "mm-sha", "build-1", "project-1", "22", "main", sb.Dir, gh, sb.Runner, ctlr, vt, gcs)
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			var statuses []string
			for _, call := range baseGH.calledMethods["PostBuildStatus"] {
				assert.Equal(t, "VCR-test", call[1])
				assert.Equal(t, "mm-sha", call[4])
				statuses = append(statuses, call[2].(string))
			}
			assert.Equal(t, tc.wantStatuses, statuses)

			_, betaCloneErr := os.Stat(filepath.Join(sb.Dir, "gopath/src/github.com/modular-magician/terraform-provider-google-beta"))
			assert.Equal(t, tc.wantBetaCloned, betaCloneErr == nil, "beta cloned")
			_, gaCloneErr := os.Stat(filepath.Join(sb.Dir, "gopath/src/github.com/modular-magician/terraform-provider-google"))
			assert.Equal(t, tc.wantGACloned, gaCloneErr == nil, "GA cloned")

			_, betaReplayErr := os.Stat(filepath.Join(sb.Dir, "go_test_BETA_REPLAYING"))
			assert.Equal(t, tc.wantBetaReplay, betaReplayErr == nil, "beta replaying")
			_, betaRecordErr := os.Stat(filepath.Join(sb.Dir, "go_test_BETA_RECORDING"))
			assert.Equal(t, tc.wantBetaRecord, betaRecordErr == nil, "beta recording")
			_, gaDirectErr := os.Stat(filepath.Join(sb.Dir, "go_test_GA_DIRECT"))
			assert.Equal(t, tc.wantGADirect, gaDirectErr == nil, "GA direct")

			gcloudCalls, _ := os.ReadFile(filepath.Join(sb.Dir, "gcloud_calls.log"))
			assert.Equal(t, tc.wantCassettes, strings.Contains(string(gcloudCalls), "ci-vcr-cassettes"), "cassettes accessed")
			if tc.wantGADirect {
				assert.Contains(t, string(gcloudCalls), "gs://ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/build-log/direct_test.log")
				assert.Contains(t, string(gcloudCalls), "gs://ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/build-log/direct_build/")
				assert.Equal(t, tc.wantGADebugUpload, strings.Contains(string(gcloudCalls), "gs://ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/direct/"))
			}

			if assert.Len(t, baseGH.calledMethods["UpdateComment"], tc.wantUpdateCalls) && tc.wantUpdateCalls > 0 {
				if tc.wantFirstCheck != nil {
					tc.wantFirstCheck(t, baseGH.calledMethods["UpdateComment"][0][1].(string))
				}
				lastComment := baseGH.calledMethods["UpdateComment"][tc.wantUpdateCalls-1][1].(string)
				for _, want := range tc.wantLastContain {
					assert.Contains(t, lastComment, want)
				}
				for _, exclude := range tc.wantLastExclude {
					assert.NotContains(t, lastComment, exclude)
				}
			}
			assert.Empty(t, baseGH.calledMethods["PostComment"])
		})
	}
}
