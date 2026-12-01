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

func TestNotRunBetaAndGAOnlyAddedTests(t *testing.T) {
	cases := map[string]struct {
		gaDiff, betaDiff string
		betaResult       vcr.Result
		wantNotRunBeta   []string
		wantGAOnly       []string
		wantGATestsByDir map[string][]string
	}{
		"no diff": {
			gaDiff:   "",
			betaDiff: "",
			betaResult: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta:   []string{},
			wantGAOnly:       []string{},
			wantGATestsByDir: map[string][]string{},
		},
		"no added tests": {
			gaDiff:   "+// some change",
			betaDiff: "+// some change",
			betaResult: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta:   []string{},
			wantGAOnly:       []string{},
			wantGATestsByDir: map[string][]string{},
		},
		"test added and passed": {
			gaDiff:   "+func TestAccTwo(t *testing.T) {",
			betaDiff: "+func TestAccTwo(t *testing.T) {",
			betaResult: vcr.Result{
				PassedTests: []string{"TestAccTwo"},
				FailedTests: []string{},
			},
			wantNotRunBeta:   []string{},
			wantGAOnly:       []string{},
			wantGATestsByDir: map[string][]string{},
		},
		"multiple tests added and passed": {
			gaDiff: `+func TestAccTwo(t *testing.T) {
+func TestAccThree(t *testing.T) {`,
			betaDiff: `+func TestAccTwo(t *testing.T) {
+func TestAccThree(t *testing.T) {`,
			betaResult: vcr.Result{
				PassedTests: []string{"TestAccTwo", "TestAccThree"},
				FailedTests: []string{},
			},
			wantNotRunBeta:   []string{},
			wantGAOnly:       []string{},
			wantGATestsByDir: map[string][]string{},
		},
		"test added and failed": {
			gaDiff:   "+func TestAccTwo(t *testing.T) {",
			betaDiff: "+func TestAccTwo(t *testing.T) {",
			betaResult: vcr.Result{
				PassedTests: []string{},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta:   []string{},
			wantGAOnly:       []string{},
			wantGATestsByDir: map[string][]string{},
		},
		"tests removed and run": {
			gaDiff:   "-func TestAccOne(t *testing.T) {",
			betaDiff: "-func TestAccTwo(t *testing.T) {",
			betaResult: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta:   []string{},
			wantGAOnly:       []string{},
			wantGATestsByDir: map[string][]string{},
		},
		"test added and not run": {
			gaDiff:   "+func TestAccThree(t *testing.T) {",
			betaDiff: "+func TestAccFour(t *testing.T) {",
			betaResult: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta:   []string{"TestAccFour"},
			wantGAOnly:       []string{"TestAccThree"},
			wantGATestsByDir: map[string][]string{},
		},
		"multiple tests added and not run": {
			gaDiff: `+func TestAccTwo(t *testing.T) {
+func TestAccThree(t *testing.T) {`,
			betaDiff: `+func TestAccTwo(t *testing.T) {
+func TestAccThree(t *testing.T) {`,
			betaResult: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccFour"},
			},
			wantNotRunBeta:   []string{"TestAccThree", "TestAccTwo"},
			wantGAOnly:       []string{},
			wantGATestsByDir: map[string][]string{},
		},
		"tests removed and not run": {
			gaDiff:   "-func TestAccThree(t *testing.T) {",
			betaDiff: "-func TestAccFour(t *testing.T) {",
			betaResult: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta:   []string{},
			wantGAOnly:       []string{},
			wantGATestsByDir: map[string][]string{},
		},
		"tests added but commented out": {
			gaDiff:   "+//func TestAccThree(t *testing.T) {",
			betaDiff: "+//func TestAccFour(t *testing.T) {",
			betaResult: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta:   []string{},
			wantGAOnly:       []string{},
			wantGATestsByDir: map[string][]string{},
		},
		"multiline diffs with package dirs": {
			gaDiff: `diff --git a/google/services/alloydb/resource_alloydb_backup_generated_test.go b/google/services/alloydb/resource_alloydb_backup_generated_test.go
+func TestAccAlloydbBackup_alloydbBackupFullTestNewExample(t *testing.T) {
diff --git a/google/services/cloudrun/resource_cloud_run_service_generated_test.go b/google/services/cloudrun/resource_cloud_run_service_generated_test.go
+func TestAccCloudRunService_cloudRunServiceMulticontainerExample(t *testing.T) {`,
			betaDiff: `diff --git a/google-beta/services/alloydb/resource_alloydb_backup_generated_test.go b/google-beta/services/alloydb/resource_alloydb_backup_generated_test.go
+func TestAccAlloydbBackup_alloydbBackupFullTestNewExample(t *testing.T) {`,
			betaResult: vcr.Result{
				PassedTests: []string{},
				FailedTests: []string{},
			},
			wantNotRunBeta: []string{"TestAccAlloydbBackup_alloydbBackupFullTestNewExample"},
			wantGAOnly:     []string{"TestAccCloudRunService_cloudRunServiceMulticontainerExample"},
			wantGATestsByDir: map[string][]string{
				"./google/services/cloudrun": {"TestAccCloudRunService_cloudRunServiceMulticontainerExample"},
			},
		},
		"ignores non-test files and deleted files": {
			gaDiff: `diff --git a/google/services/compute/resource_compute_instance.go b/google/services/compute/resource_compute_instance.go
+++ b/google/services/compute/resource_compute_instance.go
+func TestAccNotATestFile(t *testing.T) {
diff --git a/google/services/compute/old_test.go b/google/services/compute/old_test.go
--- a/google/services/compute/old_test.go
+++ /dev/null
+func TestAccDeletedFile(t *testing.T) {
diff --git a/google/services/compute/new_test.go b/google/services/compute/new_test.go
+++ b/google/services/compute/new_test.go
+func TestAccComputeInstance_gaOnly(t *testing.T) {`,
			betaDiff:       "",
			betaResult:     vcr.Result{},
			wantNotRunBeta: []string{},
			wantGAOnly:     []string{"TestAccComputeInstance_gaOnly"},
			wantGATestsByDir: map[string][]string{
				"./google/services/compute": {"TestAccComputeInstance_gaOnly"},
			},
		},
		"always detect GA-only added tests even if beta ran same name": {
			gaDiff:   "+func TestAccOne(t *testing.T) {",
			betaDiff: "",
			betaResult: vcr.Result{
				PassedTests: []string{"TestAccOne"},
				FailedTests: []string{"TestAccTwo"},
			},
			wantNotRunBeta:   []string{},
			wantGAOnly:       []string{"TestAccOne"},
			wantGATestsByDir: map[string][]string{},
		},
	}
	for tn, tc := range cases {
		tc := tc
		t.Run(tn, func(t *testing.T) {
			notRunBeta := notRunBetaTests(tc.betaDiff, tc.betaResult)
			gaOnly, testsByDir := gaOnlyAddedTests(tc.gaDiff, tc.betaDiff)
			assert.Equal(t, tc.wantNotRunBeta, notRunBeta)
			assert.Equal(t, tc.wantGAOnly, gaOnly)
			assert.Equal(t, tc.wantGATestsByDir, testsByDir)
		})
	}
}

func TestNotRunGATests(t *testing.T) {
	cases := map[string]struct {
		gaOnlyTests []string
		result      vcr.Result
		want        []string
	}{
		"all passed": {
			gaOnlyTests: []string{"TestAccA", "TestAccB"},
			result:      vcr.Result{PassedTests: []string{"TestAccA", "TestAccB"}},
			want:        []string{},
		},
		"failed test is considered run": {
			gaOnlyTests: []string{"TestAccA"},
			result:      vcr.Result{FailedTests: []string{"TestAccA"}},
			want:        []string{},
		},
		"skipped test requires manual verification": {
			gaOnlyTests: []string{"TestAccA", "TestAccB"},
			result: vcr.Result{
				PassedTests:  []string{"TestAccA"},
				SkippedTests: []string{"TestAccB"},
			},
			want: []string{"TestAccB"},
		},
		"terminated test is not reported as skipped": {
			gaOnlyTests: []string{"TestAccA"},
			result:      vcr.Result{},
			want:        []string{},
		},
		"compound test with skipped subtest": {
			gaOnlyTests: []string{"TestAccComp"},
			result: vcr.Result{
				PassedTests:     []string{"TestAccComp"},
				PassedSubtests:  []string{"TestAccComp__sub1"},
				SkippedSubtests: []string{"TestAccComp__sub2"},
			},
			want: []string{"TestAccComp/sub2"},
		},
	}
	for tn, tc := range cases {
		t.Run(tn, func(t *testing.T) {
			assert.Equal(t, tc.want, notRunGATests(tc.gaOnlyTests, tc.result))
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

func TestHandleBuildFailures_DirectGA(t *testing.T) {
	gh := &mockGithub{
		calledMethods: make(map[string][][]any),
	}
	result := vcr.Result{
		BuildFailures: []string{"compute"},
	}

	sb := newSandbox(t)
	sb.RequireAllowlist()
	handled, err := handleBuildFailures("123", "build-456", "http://target", "sha789", sb.Dir, result, vcr.Direct, provider.GA, true, gh, sb.Runner)

	assert.NoError(t, err)
	assert.True(t, handled)

	assert.Len(t, gh.calledMethods["PostComment"], 1)
	comment := gh.calledMethods["PostComment"][0][1].(string)
	assert.Contains(t, comment, "## Test report\n\n**GA Direct API Mode**")
	assert.Contains(t, comment, "**Build Failure during GA direct API tests**")
	assert.Contains(t, comment, "**DIRECT mode**")
	assert.Contains(t, comment, "compute")
	assert.Contains(t, comment, "ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-456/build-log/direct_test.log")
}

func TestHandlePanics_DirectGA(t *testing.T) {
	gh := &mockGithub{
		calledMethods: make(map[string][][]any),
	}
	result := vcr.Result{
		Panics: []string{"panic: boom"},
	}

	sb := newSandbox(t)
	sb.RequireAllowlist()
	handled, err := handlePanics("123", "build-456", "http://target", "sha789", sb.Dir, result, vcr.Direct, provider.GA, false, gh, sb.Runner)

	assert.NoError(t, err)
	assert.True(t, handled)

	assert.Len(t, gh.calledMethods["PostComment"], 1)
	comment := gh.calledMethods["PostComment"][0][1].(string)
	assert.Contains(t, comment, "---\n\n**GA Direct API Mode**")
	assert.Contains(t, comment, "**Panic occurred during GA direct API tests**")
	assert.Contains(t, comment, "**DIRECT mode**")
	assert.Contains(t, comment, "ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-456/build-log/direct_test.log")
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
			writeScript := func(name, script string) {
				if err := os.WriteFile(filepath.Join(sb.Dir, name), []byte(script), 0755); err != nil {
					t.Fatalf("Failed to write fake %s: %v", name, err)
				}
			}
			// Cloning creates the destination directory, and the diff reports a change to one service.
			writeScript("git", `#!/bin/bash
case "$1" in
  clone) mkdir -p "${@: -1}" ;;
  diff) [[ " $* " == *" --name-only "* ]] && echo "google-beta/services/compute/resource_compute_instance.go" ;;
esac
exit 0`)
			writeScript("gcloud", "#!/bin/bash\nexit 0")
			// Records which VCR modes ran. Replaying fails, so recording would run next.
			writeScript("go", fmt.Sprintf(`#!/bin/bash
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
	cases := map[string]struct {
		tpgbNewSha      string
		tpgbOldSha      string
		writeBetaNewSha bool
		writeBetaOldSha bool
		tpgNewSha       string
		tpgOldSha       string
		writeGANewSha   bool
		writeGAOldSha   bool
		diffCommentID   string
		diffCommentBody string
		want            bool
	}{
		"matching beta and GA SHAs": {
			tpgbNewSha:      "abc123\n",
			tpgbOldSha:      "abc123",
			writeBetaNewSha: true,
			writeBetaOldSha: true,
			tpgNewSha:       "ga123\n",
			tpgOldSha:       "ga123",
			writeGANewSha:   true,
			writeGAOldSha:   true,
			want:            false,
		},
		"matching beta SHAs with differing GA SHAs (GA-only diff)": {
			tpgbNewSha:      "abc123",
			tpgbOldSha:      "abc123",
			writeBetaNewSha: true,
			writeBetaOldSha: true,
			tpgNewSha:       "ga123",
			tpgOldSha:       "ga456",
			writeGANewSha:   true,
			writeGAOldSha:   true,
			diffCommentID:   "456",
			diffCommentBody: "Diff report",
			want:            true,
		},
		"matching beta SHAs with missing GA SHAs falls open": {
			tpgbNewSha:      "abc123",
			tpgbOldSha:      "abc123",
			writeBetaNewSha: true,
			writeBetaOldSha: true,
			want:            true,
		},
		"differing beta SHAs with matching GA SHAs": {
			tpgbNewSha:      "abc123",
			tpgbOldSha:      "def456",
			writeBetaNewSha: true,
			writeBetaOldSha: true,
			tpgNewSha:       "ga123",
			tpgOldSha:       "ga123",
			writeGANewSha:   true,
			writeGAOldSha:   true,
			diffCommentID:   "456",
			diffCommentBody: "Diff report",
			want:            true,
		},
		"differing beta SHAs without diffs in comment": {
			tpgbNewSha:      "abc123",
			tpgbOldSha:      "def456",
			writeBetaNewSha: true,
			writeBetaOldSha: true,
			diffCommentID:   "456",
			diffCommentBody: "Your PR hasn't generated any diffs, but I'll let you know if a future commit does.",
			want:            false,
		},
		"empty SHAs fall open": {
			tpgbNewSha:      "  \n",
			tpgbOldSha:      "",
			writeBetaNewSha: true,
			writeBetaOldSha: true,
			tpgNewSha:       "",
			tpgOldSha:       "",
			writeGANewSha:   true,
			writeGAOldSha:   true,
			want:            true,
		},
		"missing old beta SHA falls open": {
			tpgbNewSha:      "abc123",
			writeBetaNewSha: true,
			want:            true,
		},
		"no SHA files or comment falls open": {
			want: true,
		},
	}
	for tn, tc := range cases {
		t.Run(tn, func(t *testing.T) {
			sb := newSandbox(t)
			sb.RequireAllowlist()
			if tc.writeBetaNewSha {
				sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-beta.txt", tc.tpgbNewSha)
			}
			if tc.writeBetaOldSha {
				sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-beta-old.txt", tc.tpgbOldSha)
			}
			if tc.writeGANewSha {
				sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google.txt", tc.tpgNewSha)
			}
			if tc.writeGAOldSha {
				sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-old.txt", tc.tpgOldSha)
			}
			if tc.diffCommentID != "" {
				sb.Runner.WriteFile("diff_comment_id.txt", tc.diffCommentID)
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
	logBaseUrl := "https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123"
	nightly := &NightlyTestHistoryReport{
		EndDate: "2026-11-30",
		Tests: map[string]*NightlyTestHistory{
			"TestAccFailed": {
				Passes:     10,
				Failures:   0,
				LastStatus: "SUCCESS",
				TestNameId: "ga-999",
			},
		},
	}

	gaOnlyTests := []string{"TestAccPassed", "TestAccFailed", "TestAccSkipped", "TestAccTerminated", "TestAccComp"}
	result := vcr.Result{
		PassedTests:     []string{"TestAccPassed", "TestAccComp"},
		FailedTests:     []string{"TestAccFailed"},
		SkippedTests:    []string{"TestAccSkipped"},
		PassedSubtests:  []string{"TestAccComp__sub1"},
		SkippedSubtests: []string{"TestAccComp__sub2"},
	}

	rows := buildDirectGATestRows(gaOnlyTests, result, logBaseUrl, nightly)
	assert.Len(t, rows, 6)

	// Ordering: Passed -> Failed -> Skipped -> Terminated
	assert.Equal(t, "TestAccComp/sub1", rows[0].DisplayName)
	assert.Equal(t, "Passed", rows[0].RecordingStatus)
	assert.Equal(t, logBaseUrl+"/direct/TestAccComp__sub1.log", rows[0].RecordingLogUrl)

	assert.Equal(t, "TestAccPassed", rows[1].DisplayName)
	assert.Equal(t, "Passed", rows[1].RecordingStatus)

	assert.Equal(t, "TestAccFailed", rows[2].DisplayName)
	assert.Equal(t, "Failed", rows[2].RecordingStatus)
	assert.Equal(t, logBaseUrl+"/build-log/direct_build/TestAccFailed_direct_test.log", rows[2].RecordingErrorUrl)
	assert.Equal(t, logBaseUrl+"/direct/TestAccFailed.log", rows[2].RecordingLogUrl)
	assert.Equal(t, NightlyStatusPassing, rows[2].NightlyStatus)
	assert.Equal(t, "https://hashicorp.teamcity.com/test/ga-999?currentProjectId=TerraformProviders_GoogleCloud_GOOGLE_NIGHTLYTESTS", rows[2].NightlyTestUrl)

	assert.Equal(t, "TestAccComp/sub2", rows[3].DisplayName)
	assert.Equal(t, "Skipped", rows[3].RecordingStatus)
	assert.Equal(t, logBaseUrl+"/build-log/direct_build/TestAccComp_direct_test.log", rows[3].RecordingLogUrl)

	assert.Equal(t, "TestAccSkipped", rows[4].DisplayName)
	assert.Equal(t, "Skipped", rows[4].RecordingStatus)
	assert.Equal(t, logBaseUrl+"/build-log/direct_build/TestAccSkipped_direct_test.log", rows[4].RecordingLogUrl)

	assert.Equal(t, "TestAccTerminated", rows[5].DisplayName)
	assert.Equal(t, "Terminated", rows[5].RecordingStatus)
}

func TestFormatDirectGA(t *testing.T) {
	manyRows := make([]VCRTestTableRow, 101)
	for i := range manyRows {
		manyRows[i] = VCRTestTableRow{
			DisplayName:                   "TestAccGA_a",
			RecordingStatus:               "Passed",
			RecordingLogUrl:               "https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123/direct/TestAccGA_a.log",
			ReplayingAfterRecordingStatus: "-",
		}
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
				IsStandalone: true,
				TestRows: []VCRTestTableRow{
					{
						DisplayName:                   "TestAccGA_basic",
						RecordingStatus:               "Passed",
						RecordingLogUrl:               "https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123/direct/TestAccGA_basic.log",
						ReplayingAfterRecordingStatus: "-",
					},
				},
				DirectResult: vcr.Result{PassedTests: []string{"TestAccGA_basic"}},
				LogBucket:    "ci-vcr-logs",
				Version:      provider.GA.String(),
				Head:         "auto-pr-123",
				BuildID:      "build-123",
			},
			wantContains: []string{
				"## Test report",
				"**GA Direct API Mode**",
				"Ran GA-only added tests directly against the live API without VCR cassette recordings.",
				"| Direct API Mode (GA) | Findings | Test Name |",
				"| ✅&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123/direct/TestAccGA_basic.log) | - | TestAccGA_basic |",
				"🟢 **All GA direct API tests passed!**",
				"View the [GA direct API build log](https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123/build-log/direct_test.log) or the [debug logs folder](https://console.cloud.google.com/storage/browser/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123/direct) for detailed results.",
			},
			wantNotContains: []string{"---\n\n**GA Direct API Mode**", "[!CAUTION]"},
		},
		{
			name: "appended after beta with failures, skips, and terminated",
			data: directGA{
				IsStandalone: false,
				TestRows: []VCRTestTableRow{
					{
						DisplayName:                   "TestAccGA_fail",
						RecordingStatus:               "Failed",
						RecordingErrorUrl:             "https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123/build-log/direct_build/TestAccGA_fail_direct_test.log",
						RecordingLogUrl:               "https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123/direct/TestAccGA_fail.log",
						ReplayingAfterRecordingStatus: "-",
						NightlyStatus:                 NightlyStatusFailing,
						NightlyDetail:                 "100% of 10",
						NightlyTestUrl:                "https://hashicorp.teamcity.com/test/123?currentProjectId=TerraformProviders_GoogleCloud_GOOGLE_NIGHTLYTESTS",
					},
					{
						DisplayName:                   "TestAccGA_skip",
						RecordingStatus:               "Skipped",
						RecordingLogUrl:               "https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123/build-log/direct_build/TestAccGA_skip_direct_test.log",
						ReplayingAfterRecordingStatus: "-",
					},
					{
						DisplayName:                   "TestAccGA_term",
						RecordingStatus:               "Terminated",
						ReplayingAfterRecordingStatus: "-",
					},
				},
				DirectResult:         vcr.Result{FailedTests: []string{"TestAccGA_fail"}, SkippedTests: []string{"TestAccGA_skip"}},
				HasTerminatedTests:   true,
				DirectErr:            errors.New("exit status 1"),
				NotRunGATests:        []string{"TestAccGA_skip"},
				NightlyKnownFailures: 1,
				LogBucket:            "ci-vcr-logs",
				Version:              provider.GA.String(),
				Head:                 "auto-pr-123",
				BuildID:              "build-123",
			},
			wantContains: []string{
				"---",
				"**GA Direct API Mode**",
				"**Manual Verification Required (GA-only additions)**",
				"> 🔴 TestAccGA_skip",
				"| ❌&nbsp;[Error](https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123/build-log/direct_build/TestAccGA_fail_direct_test.log)&nbsp;·&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123/direct/TestAccGA_fail.log) | `⚪ Nightly fails 100% of 10` | [TestAccGA_fail](https://hashicorp.teamcity.com/test/123?currentProjectId=TerraformProviders_GoogleCloud_GOOGLE_NIGHTLYTESTS) |",
				"| ⏭️&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-123/build-log/direct_build/TestAccGA_skip_direct_test.log) | `Skipped` | TestAccGA_skip |",
				"| 🔴 | - | TestAccGA_term |",
				"**GA Direct API Tests Failed**",
				"**Known Nightly Failures**",
				"**Terminated Tests**",
			},
			wantNotContains: []string{"## Test report", "All GA direct API tests passed"},
		},
		{
			name: "too many rows printed to stdout",
			data: directGA{
				IsStandalone: true,
				TestRows:     manyRows,
				LogBucket:    "ci-vcr-logs",
				Version:      provider.GA.String(),
				Head:         "auto-pr-123",
				BuildID:      "build-123",
				BuildStepUrl: "https://console.cloud.google.com/cloud-build/builds/build-123",
			},
			wantContains: []string{
				"More than 100 GA-only tests ran in direct API mode; this is too many to display on GitHub.",
			},
			wantNotContains: []string{"TestAccGA_a"},
			wantStdoutContains: []string{
				"| Direct API Mode (GA) | Findings | Test Name |",
				"TestAccGA_a",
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

func TestExecTestTerraformVCR_GADirectFallback(t *testing.T) {
	gaNightlyBytes, err := json.Marshal(NightlyTestHistoryReport{
		EndDate: "2026-11-30",
		Tests: map[string]*NightlyTestHistory{
			"TestAccComputeFoo_gaFail": {
				Passes:     12,
				Failures:   0,
				LastStatus: "SUCCESS",
				TestNameId: "ga-777",
			},
		},
	})
	if err != nil {
		t.Fatalf("failed to marshal nightly history: %v", err)
	}

	cases := map[string]struct {
		tpgbNewSha      string
		tpgbOldSha      string
		tpgNewSha       string
		tpgOldSha       string
		betaNameOnly    string
		betaUnifiedDiff string
		gaNameOnly      string
		gaUnifiedDiff   string
		headShas        []string
		goTestBehavior  string
		wantStatuses    []string
		wantUpdateCalls int
		wantBetaCloned  bool
		wantGACloned    bool
		wantBetaReplay  bool
		wantBetaRecord  bool
		wantGADirect    bool
		wantCassettes   bool
		wantLastContain []string
		wantLastExclude []string
		wantFirstCheck  func(t *testing.T, firstComment string)
	}{
		"pure GA promotion all tests pass": {
			tpgbNewSha: "same-beta",
			tpgbOldSha: "same-beta",
			tpgNewSha:  "ga-new",
			tpgOldSha:  "ga-old",
			gaNameOnly: "google/services/compute/resource_compute_foo_test.go",
			gaUnifiedDiff: `diff --git a/google/services/compute/resource_compute_foo_test.go b/google/services/compute/resource_compute_foo_test.go
+++ b/google/services/compute/resource_compute_foo_test.go
+func TestAccComputeFoo_gaBasic(t *testing.T) {
+func TestAccComputeFoo_gaFull(t *testing.T) {`,
			headShas:        []string{"mm-sha"},
			goTestBehavior:  "ga_pass",
			wantStatuses:    []string{"pending", "success"},
			wantUpdateCalls: 1,
			wantBetaCloned:  false,
			wantGACloned:    true,
			wantBetaReplay:  false,
			wantBetaRecord:  false,
			wantGADirect:    true,
			wantCassettes:   false,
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
			wantLastExclude: []string{
				"Step 1: Replaying Mode",
				"Manual Verification Required",
			},
		},
		"pure GA promotion test fails with GA nightly context": {
			tpgbNewSha: "same-beta",
			tpgbOldSha: "same-beta",
			tpgNewSha:  "ga-new",
			tpgOldSha:  "ga-old",
			gaNameOnly: "google/services/compute/resource_compute_foo_test.go",
			gaUnifiedDiff: `diff --git a/google/services/compute/resource_compute_foo_test.go b/google/services/compute/resource_compute_foo_test.go
+++ b/google/services/compute/resource_compute_foo_test.go
+func TestAccComputeFoo_gaFail(t *testing.T) {`,
			headShas:        []string{"mm-sha"},
			goTestBehavior:  "ga_fail",
			wantStatuses:    []string{"pending", "failure"},
			wantUpdateCalls: 1,
			wantBetaCloned:  false,
			wantGACloned:    true,
			wantGADirect:    true,
			wantLastContain: []string{
				"**GA Direct API Mode**",
				"❌&nbsp;[Error](https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/build-log/direct_build/TestAccComputeFoo_gaFail_direct_test.log)&nbsp;·&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/direct/TestAccComputeFoo_gaFail.log)",
				"`🔴 Nightly passes 100% of 12`",
				"[TestAccComputeFoo_gaFail](https://hashicorp.teamcity.com/test/ga-777?currentProjectId=TerraformProviders_GoogleCloud_GOOGLE_NIGHTLYTESTS)",
				"**GA Direct API Tests Failed**",
			},
		},
		"pure GA promotion test skipped": {
			tpgbNewSha: "same-beta",
			tpgbOldSha: "same-beta",
			tpgNewSha:  "ga-new",
			tpgOldSha:  "ga-old",
			gaNameOnly: "google/services/compute/resource_compute_foo_test.go",
			gaUnifiedDiff: `diff --git a/google/services/compute/resource_compute_foo_test.go b/google/services/compute/resource_compute_foo_test.go
+++ b/google/services/compute/resource_compute_foo_test.go
+func TestAccComputeFoo_gaSkip(t *testing.T) {`,
			headShas:        []string{"mm-sha"},
			goTestBehavior:  "ga_skip",
			wantStatuses:    []string{"pending", "success"},
			wantUpdateCalls: 1,
			wantBetaCloned:  false,
			wantGACloned:    true,
			wantGADirect:    true,
			wantLastContain: []string{
				"**Manual Verification Required (GA-only additions)**",
				"> 🔴 TestAccComputeFoo_gaSkip",
				"⏭️&nbsp;[Log](https://storage.cloud.google.com/ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/build-log/direct_build/TestAccComputeFoo_gaSkip_direct_test.log)",
				"`Skipped`",
			},
			wantLastExclude: []string{
				"Terminated Tests",
				"All GA direct API tests passed",
			},
		},
		"pure GA promotion build failure": {
			tpgbNewSha: "same-beta",
			tpgbOldSha: "same-beta",
			tpgNewSha:  "ga-new",
			tpgOldSha:  "ga-old",
			gaNameOnly: "google/services/compute/resource_compute_foo_test.go",
			gaUnifiedDiff: `diff --git a/google/services/compute/resource_compute_foo_test.go b/google/services/compute/resource_compute_foo_test.go
+++ b/google/services/compute/resource_compute_foo_test.go
+func TestAccComputeFoo_gaBasic(t *testing.T) {`,
			headShas:        []string{"mm-sha"},
			goTestBehavior:  "ga_build_fail",
			wantStatuses:    []string{"pending", "failure"},
			wantUpdateCalls: 1,
			wantBetaCloned:  false,
			wantGACloned:    true,
			wantGADirect:    true,
			wantLastContain: []string{
				"## Test report\n\n**GA Direct API Mode**",
				"**Build Failure during GA direct API tests**",
				"`compute`",
				"ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/build-log/direct_test.log",
			},
		},
		"pure GA non-test diff skips cleanly": {
			tpgbNewSha:      "same-beta",
			tpgbOldSha:      "same-beta",
			tpgNewSha:       "ga-new",
			tpgOldSha:       "ga-old",
			gaNameOnly:      "website/docs/r/compute_foo.html.markdown",
			gaUnifiedDiff:   "+docs only",
			headShas:        []string{"mm-sha"},
			wantStatuses:    nil,
			wantUpdateCalls: 0,
			wantBetaCloned:  false,
			wantGACloned:    true,
			wantGADirect:    false,
		},
		"mixed beta pass and GA direct pass": {
			tpgbNewSha:   "beta-new",
			tpgbOldSha:   "beta-old",
			tpgNewSha:    "ga-new",
			tpgOldSha:    "ga-old",
			betaNameOnly: "google-beta/services/compute/resource_compute_instance.go",
			gaNameOnly:   "google/services/compute/resource_compute_foo_test.go",
			gaUnifiedDiff: `diff --git a/google/services/compute/resource_compute_foo_test.go b/google/services/compute/resource_compute_foo_test.go
+++ b/google/services/compute/resource_compute_foo_test.go
+func TestAccComputeFoo_gaBasic(t *testing.T) {`,
			headShas:        []string{"mm-sha", "mm-sha"},
			goTestBehavior:  "beta_pass_ga_pass",
			wantStatuses:    []string{"pending", "success"},
			wantUpdateCalls: 2,
			wantBetaCloned:  true,
			wantGACloned:    true,
			wantBetaReplay:  true,
			wantBetaRecord:  false,
			wantGADirect:    true,
			wantCassettes:   true,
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
			tpgbNewSha:   "beta-new",
			tpgbOldSha:   "beta-old",
			tpgNewSha:    "ga-new",
			tpgOldSha:    "ga-old",
			betaNameOnly: "google-beta/services/compute/resource_compute_instance.go",
			gaNameOnly:   "google/services/compute/resource_compute_foo_test.go",
			gaUnifiedDiff: `diff --git a/google/services/compute/resource_compute_foo_test.go b/google/services/compute/resource_compute_foo_test.go
+++ b/google/services/compute/resource_compute_foo_test.go
+func TestAccComputeFoo_gaBasic(t *testing.T) {`,
			headShas:        []string{"mm-sha", "mm-sha", "mm-sha"},
			goTestBehavior:  "beta_fail_ga_pass",
			wantStatuses:    []string{"pending", "failure"},
			wantUpdateCalls: 3,
			wantBetaCloned:  true,
			wantGACloned:    true,
			wantBetaReplay:  true,
			wantBetaRecord:  true,
			wantGADirect:    true,
			wantCassettes:   true,
			wantLastContain: []string{
				"---\n\n**GA Direct API Mode**",
				"🟢 **All GA direct API tests passed!**",
				"@author1 VCR tests complete for mm-sha!",
			},
		},
		"mixed PR commit becomes outdated before GA direct": {
			tpgbNewSha:   "beta-new",
			tpgbOldSha:   "beta-old",
			tpgNewSha:    "ga-new",
			tpgOldSha:    "ga-old",
			betaNameOnly: "google-beta/services/compute/resource_compute_instance.go",
			gaNameOnly:   "google/services/compute/resource_compute_foo_test.go",
			gaUnifiedDiff: `diff --git a/google/services/compute/resource_compute_foo_test.go b/google/services/compute/resource_compute_foo_test.go
+++ b/google/services/compute/resource_compute_foo_test.go
+func TestAccComputeFoo_gaBasic(t *testing.T) {`,
			headShas:        []string{"mm-sha", "newer-sha"},
			goTestBehavior:  "beta_pass_ga_pass",
			wantStatuses:    []string{"pending", "failure"},
			wantUpdateCalls: 2,
			wantBetaCloned:  true,
			wantGACloned:    true,
			wantBetaReplay:  true,
			wantBetaRecord:  false,
			wantGADirect:    false,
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
			writeScript := func(name, script string) {
				if err := os.WriteFile(filepath.Join(sb.Dir, name), []byte(script), 0755); err != nil {
					t.Fatalf("Failed to write fake %s: %v", name, err)
				}
			}

			sb.Runner.WriteFile("beta_name_only.txt", tc.betaNameOnly)
			sb.Runner.WriteFile("beta_unified.txt", tc.betaUnifiedDiff)
			sb.Runner.WriteFile("ga_name_only.txt", tc.gaNameOnly)
			sb.Runner.WriteFile("ga_unified.txt", tc.gaUnifiedDiff)

			writeScript("git", fmt.Sprintf(`#!/bin/bash
case "$1" in
  clone)
    mkdir -p "${@: -1}"
    ;;
  diff)
    repo=$(basename "$PWD")
    if [[ " $* " == *" --name-only "* ]]; then
      if [ "$repo" = "terraform-provider-google-beta" ]; then
        cat "%s/beta_name_only.txt"
      else
        cat "%s/ga_name_only.txt"
      fi
    elif [[ " $* " == *" --unified=0 "* ]]; then
      if [ "$repo" = "terraform-provider-google-beta" ]; then
        cat "%s/beta_unified.txt"
      else
        cat "%s/ga_unified.txt"
      fi
    fi
    ;;
esac
exit 0`, sb.Dir, sb.Dir, sb.Dir, sb.Dir))

			writeScript("gcloud", fmt.Sprintf(`#!/bin/bash
echo "$*" >> "%s/gcloud_calls.log"
exit 0`, sb.Dir))

			writeScript("go", fmt.Sprintf(`#!/bin/bash
if [ "$1" = "test" ]; then
  repo=$(basename "$PWD")
  echo "repo=$repo vcr_mode=$VCR_MODE vcr_path=$VCR_PATH args=$*" >> "%s/go_test_calls.log"
  if [ "$repo" = "terraform-provider-google" ]; then
    touch "%s/go_test_GA_DIRECT"
    if [ -n "$VCR_MODE" ] || [ -n "$VCR_PATH" ]; then
      echo "unexpected VCR env in GA direct mode" >&2
      exit 99
    fi
    if [[ " $* " != *"github.com/hashicorp/terraform-provider-google/version.ProviderVersion=acc"* ]]; then
      echo "missing GA ldflags: $*" >&2
      exit 98
    fi
    case "%s" in
      ga_pass|beta_pass_ga_pass|beta_fail_ga_pass)
        for arg in "$@"; do
          if [[ "$arg" == -run=* ]]; then
            tname="${arg#-run=}"
            tname="${tname%%\$}"
            echo "--- PASS: $tname (1.00s)"
          fi
        done
        exit 0
        ;;
      ga_fail)
        echo "--- FAIL: TestAccComputeFoo_gaFail (1.00s)"
        exit 1
        ;;
      ga_skip)
        echo "--- SKIP: TestAccComputeFoo_gaSkip (0.00s)"
        exit 0
        ;;
      ga_build_fail)
        echo "FAIL	github.com/hashicorp/terraform-provider-google/google/services/compute [build failed]"
        exit 1
        ;;
    esac
  else
    touch "%s/go_test_BETA_$VCR_MODE"
    case "%s" in
      beta_pass_ga_pass)
        echo "--- PASS: TestAccComputeInstance_basic (1.00s)"
        exit 0
        ;;
      beta_fail_ga_pass)
        echo "--- FAIL: TestAccComputeInstance_basic (1.00s)"
        exit 1
        ;;
    esac
  fi
fi
exit 0`, sb.Dir, sb.Dir, tc.goTestBehavior, sb.Dir, tc.goTestBehavior))

			sb.Runner.WriteFile("diff_comment_id.txt", "456")
			sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-beta.txt", tc.tpgbNewSha)
			sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-beta-old.txt", tc.tpgbOldSha)
			sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google.txt", tc.tpgNewSha)
			sb.Runner.WriteFile("commitSHA_modular-magician_terraform-provider-google-old.txt", tc.tpgOldSha)

			var pullRequests []github.PullRequest
			for _, sha := range tc.headShas {
				pullRequests = append(pullRequests, github.PullRequest{HeadSha: sha})
			}
			gh := &mockGithub{
				calledMethods:       make(map[string][][]any),
				pullRequest:         github.PullRequest{HeadSha: "mm-sha", User: github.User{Login: "author1"}},
				pullRequests:        pullRequests,
				pullRequestComments: []github.PullRequestComment{{ID: 456, Body: "Diff report"}},
			}
			ctlr := source.NewController(filepath.Join(sb.Dir, "gopath"), "modular-magician", "token", sb.Runner)
			vt, err := vcr.NewTester(map[string]string{"SA_KEY": "sa_key"}, "ci-vcr-cassettes", "ci-vcr-logs", sb.Runner.(vcr.ExecRunner), true)
			if err != nil {
				t.Fatalf("Failed to create VCR tester: %v", err)
			}

			gcs := &fakeGCS{
				objects: map[string][]byte{
					nightlyDataBucket + "/" + nightlyTestHistoryObjectName(provider.GA): gaNightlyBytes,
				},
			}

			err = execTestTerraformVCR("123", "mm-sha", "build-1", "project-1", "22", "main", sb.Dir, gh, sb.Runner, ctlr, vt, gcs)
			assert.NoError(t, err)

			var statuses []string
			for _, call := range gh.calledMethods["PostBuildStatus"] {
				assert.Equal(t, "VCR-test", call[1])
				assert.Equal(t, "mm-sha", call[4])
				statuses = append(statuses, call[2].(string))
			}
			assert.Equal(t, tc.wantStatuses, statuses)

			_, betaCloneErr := os.Stat(filepath.Join(sb.Dir, "gopath/src/github.com/modular-magician/terraform-provider-google-beta"))
			assert.Equal(t, tc.wantBetaCloned, betaCloneErr == nil, "whether beta repo was cloned")
			_, gaCloneErr := os.Stat(filepath.Join(sb.Dir, "gopath/src/github.com/modular-magician/terraform-provider-google"))
			assert.Equal(t, tc.wantGACloned, gaCloneErr == nil, "whether GA repo was cloned")

			_, betaReplayErr := os.Stat(filepath.Join(sb.Dir, "go_test_BETA_REPLAYING"))
			assert.Equal(t, tc.wantBetaReplay, betaReplayErr == nil, "whether beta replaying ran")
			_, betaRecordErr := os.Stat(filepath.Join(sb.Dir, "go_test_BETA_RECORDING"))
			assert.Equal(t, tc.wantBetaRecord, betaRecordErr == nil, "whether beta recording ran")
			_, gaDirectErr := os.Stat(filepath.Join(sb.Dir, "go_test_GA_DIRECT"))
			assert.Equal(t, tc.wantGADirect, gaDirectErr == nil, "whether GA direct mode ran")

			gcloudCalls, _ := os.ReadFile(filepath.Join(sb.Dir, "gcloud_calls.log"))
			assert.Equal(t, tc.wantCassettes, strings.Contains(string(gcloudCalls), "ci-vcr-cassettes"), "whether cassettes bucket was accessed")
			if tc.wantGADirect {
				assert.Contains(t, string(gcloudCalls), "gs://ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/build-log/direct_test.log")
				assert.Contains(t, string(gcloudCalls), "gs://ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/build-log/direct_build/")
				assert.Contains(t, string(gcloudCalls), "gs://ci-vcr-logs/ga/refs/heads/auto-pr-123/artifacts/build-1/direct/")
			}

			if assert.Len(t, gh.calledMethods["UpdateComment"], tc.wantUpdateCalls) && tc.wantUpdateCalls > 0 {
				if tc.wantFirstCheck != nil {
					tc.wantFirstCheck(t, gh.calledMethods["UpdateComment"][0][1].(string))
				}
				lastComment := gh.calledMethods["UpdateComment"][tc.wantUpdateCalls-1][1].(string)
				for _, want := range tc.wantLastContain {
					assert.Contains(t, lastComment, want)
				}
				for _, exclude := range tc.wantLastExclude {
					assert.NotContains(t, lastComment, exclude)
				}
			}
			assert.Empty(t, gh.calledMethods["PostComment"])
		})
	}
}
