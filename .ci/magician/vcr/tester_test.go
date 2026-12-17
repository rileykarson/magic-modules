package vcr

import (
	"fmt"
	"magician/provider"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestCollectResults(t *testing.T) {
	for _, test := range []struct {
		name     string
		output   string
		expected Result
	}{
		{
			name: "no compound tests",
			output: `--- FAIL: TestAccServiceOneResourceOne (100.00s)
--- PASS: TestAccServiceOneResourceTwo (100.00s)
--- PASS: TestAccServiceTwoResourceOne (100.00s)
--- PASS: TestAccServiceTwoResourceTwo (100.00s)
`,
			expected: Result{
				PassedTests: []string{"TestAccServiceOneResourceTwo", "TestAccServiceTwoResourceOne", "TestAccServiceTwoResourceTwo"},
				FailedTests: []string{"TestAccServiceOneResourceOne"},
			},
		},
		{
			name: "compound tests",
			output: `--- FAIL: TestAccServiceOneResourceOne (100.00s)
--- FAIL: TestAccServiceOneResourceTwo (100.00s)
    --- PASS: TestAccServiceOneResourceTwo/test_one (100.00s)
    --- FAIL: TestAccServiceOneResourceTwo/test_two (100.00s)
--- PASS: TestAccServiceTwoResourceOne (100.00s)
    --- PASS: TestAccServiceTwoResourceOne/test_one (100.00s)
    --- PASS: TestAccServiceTwoResourceOne/test_two (100.00s)
--- PASS: TestAccServiceTwoResourceTwo (100.00s)
`,
			expected: Result{
				PassedTests: []string{
					"TestAccServiceTwoResourceOne",
					"TestAccServiceTwoResourceTwo",
				},
				FailedTests: []string{"TestAccServiceOneResourceOne", "TestAccServiceOneResourceTwo"},
				PassedSubtests: []string{
					"TestAccServiceOneResourceTwo__test_one",
					"TestAccServiceTwoResourceOne__test_one",
					"TestAccServiceTwoResourceOne__test_two",
				},
				FailedSubtests: []string{"TestAccServiceOneResourceTwo__test_two"},
			},
		},
		{
			name: "build failure",
			output: `FAIL	github.com/hashicorp/terraform-provider-google-beta/google-beta/services/corebilling [build failed]
--- PASS: TestAccServiceTwoResourceOne (100.00s)
`,
			expected: Result{
				PassedTests:   []string{"TestAccServiceTwoResourceOne"},
				BuildFailures: []string{"corebilling"},
			},
		},
		{
			name: "build failure in middle",
			output: `Error replaying tests:
error running go: exit status 1
stdout:
FAIL	github.com/hashicorp/terraform-provider-google-beta/google-beta/services/corebilling [build failed]
FAIL
stderr:
go: downloading ...
`,
			expected: Result{
				BuildFailures: []string{"corebilling"},
			},
		},
		{
			name: "multi-package go test -p 16 -v with error wrapper and compound tests",
			output: `Error replaying tests:
error running go: exit status 1
stdout:
?   	github.com/hashicorp/terraform-provider-google-beta	[no test files]
testing: warning: no tests to run
PASS
ok  	github.com/hashicorp/terraform-provider-google-beta/google-beta/acctest	0.142s [no tests to run]
testing: warning: no tests to run
PASS
ok  	github.com/hashicorp/terraform-provider-google-beta/google-beta/allservices	(cached) [no tests to run]
=== RUN   TestAccProviderFunctions
--- PASS: TestAccProviderFunctions (42.82s)
=== RUN   TestAccProviderSkipped
--- SKIP: TestAccProviderSkipped (0.00s)
PASS
ok  	github.com/hashicorp/terraform-provider-google-beta/google-beta/functions	42.960s
=== RUN   TestAccVertexAiEndpoint
--- FAIL: TestAccVertexAiEndpoint (15.00s)
    --- PASS: TestAccVertexAiEndpoint/step1 (5.00s)
    --- FAIL: TestAccVertexAiEndpoint/step2 (10.00s)
FAIL
FAIL	github.com/hashicorp/terraform-provider-google-beta/google-beta/services/vertexai	15.123s
=== RUN   TestAccComputeInstance_basic
--- PASS: TestAccComputeInstance_basic (3.00s)
=== RUN   TestAccComputeInstance_update
--- FAIL: TestAccComputeInstance_update (4.00s)
FAIL
FAIL	github.com/hashicorp/terraform-provider-google-beta/google-beta/services/compute	7.456s
FAIL
stderr:
`,
			expected: Result{
				PassedTests: []string{
					"TestAccComputeInstance_basic",
					"TestAccProviderFunctions",
				},
				SkippedTests: []string{"TestAccProviderSkipped"},
				FailedTests: []string{
					"TestAccComputeInstance_update",
					"TestAccVertexAiEndpoint",
				},
				PassedSubtests: []string{"TestAccVertexAiEndpoint__step1"},
				FailedSubtests: []string{"TestAccVertexAiEndpoint__step2"},
				TestPackages: map[string]string{
					"TestAccProviderFunctions":      "github.com/hashicorp/terraform-provider-google-beta/google-beta/functions",
					"TestAccProviderSkipped":        "github.com/hashicorp/terraform-provider-google-beta/google-beta/functions",
					"TestAccVertexAiEndpoint":       "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/vertexai",
					"TestAccComputeInstance_basic":  "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/compute",
					"TestAccComputeInstance_update": "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/compute",
				},
			},
		},
		{
			name: "orphan tests are not attributed across package boundaries",
			output: `--- PASS: TestAccOrphanOne (1.00s)
?   	github.com/hashicorp/terraform-provider-google-beta/pkg1	[no test files]
--- PASS: TestAccOrphanTwo (1.00s)
ok  	github.com/hashicorp/terraform-provider-google-beta/pkg2	0.010s [no tests to run]
--- PASS: TestAccOrphanThree (1.00s)
FAIL	github.com/hashicorp/terraform-provider-google-beta/pkg3 [setup failed]
--- PASS: TestAccOrphanFour (1.00s)
FAIL	github.com/hashicorp/terraform-provider-google-beta/pkg4 [build failed]
--- PASS: TestAccReal (1.00s)
ok  	github.com/hashicorp/terraform-provider-google-beta/pkg5	1.000s
`,
			expected: Result{
				PassedTests: []string{
					"TestAccOrphanFour",
					"TestAccOrphanOne",
					"TestAccOrphanThree",
					"TestAccOrphanTwo",
					"TestAccReal",
				},
				BuildFailures: []string{"pkg4"},
				TestPackages: map[string]string{
					"TestAccReal": "github.com/hashicorp/terraform-provider-google-beta/pkg5",
				},
			},
		},
	} {
		if diff := cmp.Diff(test.expected, collectResult(test.output)); diff != "" {
			t.Errorf("collectResult(%q) got unexpected diff (-want +got):\n%s", test.output, diff)
		}
	}

}

func TestAsyncCassetteUploadPath(t *testing.T) {
	vt := &Tester{
		cassetteBucket: "ci-vcr-cassettes",
	}

	wantNightly := "gs://ci-vcr-cassettes/beta/fixtures/"
	if got := vt.asyncCassetteUploadPath("main", provider.Beta); got != wantNightly {
		t.Errorf("asyncCassetteUploadPath(\"main\", Beta) = %q; want %q", got, wantNightly)
	}

	wantFallback := "gs://ci-vcr-cassettes/beta/refs/heads//fixtures/"
	if got := vt.asyncCassetteUploadPath("", provider.Beta); got != wantFallback {
		t.Errorf("asyncCassetteUploadPath(\"\", Beta) = %q; want %q", got, wantFallback)
	}

	wantPR := "gs://ci-vcr-cassettes/beta/refs/heads/auto-pr-123/fixtures/"
	if got := vt.asyncCassetteUploadPath("auto-pr-123", provider.Beta); got != wantPR {
		t.Errorf("asyncCassetteUploadPath(\"auto-pr-123\", Beta) = %q; want %q", got, wantPR)
	}
}

type fakeExecRunner struct {
	mu      sync.Mutex
	cwd     string
	runArgs [][]string
	runFunc func(name string, args []string, env map[string]string) (string, error)
	files   map[string]string
}

func (f *fakeExecRunner) GetCWD() string                               { return f.cwd }
func (f *fakeExecRunner) Copy(src, dest string) error                  { return nil }
func (f *fakeExecRunner) Mkdir(path string) error                      { return nil }
func (f *fakeExecRunner) RemoveAll(path string) error                  { return nil }
func (f *fakeExecRunner) PushDir(path string) error                    { return nil }
func (f *fakeExecRunner) PopDir() error                                { return nil }
func (f *fakeExecRunner) Walk(root string, fn filepath.WalkFunc) error { return nil }
func (f *fakeExecRunner) ReadFile(name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.files == nil {
		return "", nil
	}
	return f.files[name], nil
}
func (f *fakeExecRunner) WriteFile(name, data string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.files == nil {
		f.files = make(map[string]string)
	}
	f.files[name] = data
	return nil
}
func (f *fakeExecRunner) MustRun(name string, args []string, env map[string]string) string {
	out, _ := f.Run(name, args, env)
	return out
}
func (f *fakeExecRunner) Run(name string, args []string, env map[string]string) (string, error) {
	call := append([]string{name}, args...)
	f.mu.Lock()
	f.runArgs = append(f.runArgs, call)
	fn := f.runFunc
	f.mu.Unlock()
	if fn != nil {
		return fn(name, args, env)
	}
	return "", nil
}

func TestGoogleTestDirectory(t *testing.T) {
	rnr := &fakeExecRunner{
		cwd: "/base",
		runFunc: func(name string, args []string, env map[string]string) (string, error) {
			return strings.Join([]string{
				"github.com/hashicorp/terraform-provider-google-beta",
				"github.com/hashicorp/terraform-provider-google-beta/google-beta/services/compute",
				"github.com/hashicorp/terraform-provider-google-beta/scripts/tools",
				"  ",
				"github.com/hashicorp/terraform-provider-google-beta/google-beta/services/storage",
				"",
			}, "\n"), nil
		},
	}
	vt, err := NewTester(map[string]string{}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
	if err != nil {
		t.Fatalf("NewTester() error: %v", err)
	}
	got, err := vt.googleTestDirectory()
	if err != nil {
		t.Fatalf("googleTestDirectory() error: %v", err)
	}
	want := []string{
		"github.com/hashicorp/terraform-provider-google-beta",
		"github.com/hashicorp/terraform-provider-google-beta/google-beta/services/compute",
		"github.com/hashicorp/terraform-provider-google-beta/google-beta/services/storage",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("googleTestDirectory() diff (-want +got):\n%s", diff)
	}
}

func TestRunParallel(t *testing.T) {
	const (
		pkgCompute = "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/compute"
		pkgStorage = "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/storage"
		pkgVertex  = "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/vertexai"
	)

	testCallTargets := func(runArgs [][]string) (listCalls int, testTargets []string) {
		for _, call := range runArgs {
			if len(call) >= 2 && call[0] == "go" && call[1] == "list" {
				listCalls++
				continue
			}
			if len(call) >= 6 && call[0] == "go" && call[1] == "test" {
				pkg := call[2]
				var runFlag string
				for _, arg := range call {
					if strings.HasPrefix(arg, "-run=") {
						runFlag = arg
						break
					}
				}
				testTargets = append(testTargets, pkg+" "+runFlag)
			}
		}
		sort.Strings(testTargets)
		return listCalls, testTargets
	}

	t.Run("targeted packages skip go list when TestDirs is empty", func(t *testing.T) {
		rnr := &fakeExecRunner{
			cwd: "/base",
			runFunc: func(name string, args []string, env map[string]string) (string, error) {
				if name == "go" && len(args) >= 6 && args[0] == "test" {
					pkg := args[1]
					testName := strings.TrimSuffix(strings.TrimPrefix(args[5], "-run="), "$")
					// Deliberately omit trailing newline to verify chunk separation.
					return fmt.Sprintf("=== RUN   %s\n--- PASS: %s (1.00s)\nPASS\nok  \t%s\t1.01s", testName, testName, pkg), nil
				}
				return "", fmt.Errorf("unexpected command: %s %v", name, args)
			},
		}
		vt, err := NewTester(map[string]string{}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
		if err != nil {
			t.Fatalf("NewTester() error: %v", err)
		}
		vt.SetRepoPath(provider.Beta, "/repo")

		res, err := vt.RunParallel(RunOptions{
			Mode:    Recording,
			Version: provider.Beta,
			Tests:   []string{"TestAccComputeFoo", "TestAccStorageBar"},
			TestPackages: map[string]string{
				"TestAccComputeFoo": pkgCompute,
				"TestAccStorageBar": pkgStorage,
			},
		})
		if err != nil {
			t.Fatalf("RunParallel() unexpected error: %v", err)
		}
		listCalls, targets := testCallTargets(rnr.runArgs)
		if listCalls != 0 {
			t.Errorf("expected 0 go list calls, got %d", listCalls)
		}
		wantTargets := []string{
			pkgCompute + " -run=TestAccComputeFoo$",
			pkgStorage + " -run=TestAccStorageBar$",
		}
		if diff := cmp.Diff(wantTargets, targets); diff != "" {
			t.Errorf("go test targets diff (-want +got):\n%s", diff)
		}
		wantResult := Result{
			PassedTests: []string{"TestAccComputeFoo", "TestAccStorageBar"},
			TestPackages: map[string]string{
				"TestAccComputeFoo": pkgCompute,
				"TestAccStorageBar": pkgStorage,
			},
		}
		if diff := cmp.Diff(wantResult, res); diff != "" {
			t.Errorf("RunParallel() result diff (-want +got):\n%s", diff)
		}
		for _, testName := range []string{"TestAccComputeFoo", "TestAccStorageBar"} {
			logPath := filepath.Join("/base", "testlogs", "recording_build", testName+"_recording_test.log")
			if content := rnr.files[logPath]; !strings.Contains(content, "--- PASS: "+testName) {
				t.Errorf("expected per-test build log %s to contain test output, got %q", logPath, content)
			}
		}
	})

	t.Run("targeted packages avoid cross-package runs with multiple TestDirs", func(t *testing.T) {
		rnr := &fakeExecRunner{
			cwd: "/base",
			runFunc: func(name string, args []string, env map[string]string) (string, error) {
				pkg := args[1]
				testName := strings.TrimSuffix(strings.TrimPrefix(args[5], "-run="), "$")
				return fmt.Sprintf("--- PASS: %s (1.00s)\nPASS\nok  \t%s\t1.01s\n", testName, pkg), nil
			},
		}
		vt, err := NewTester(map[string]string{}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
		if err != nil {
			t.Fatalf("NewTester() error: %v", err)
		}
		vt.SetRepoPath(provider.Beta, "/repo")

		_, err = vt.RunParallel(RunOptions{
			Mode:     Recording,
			Version:  provider.Beta,
			TestDirs: []string{"./google-beta/services/compute", "./google-beta/services/storage"},
			Tests:    []string{"TestAccComputeFoo", "TestAccStorageBar"},
			TestPackages: map[string]string{
				"TestAccComputeFoo": pkgCompute,
				"TestAccStorageBar": pkgStorage,
			},
		})
		if err != nil {
			t.Fatalf("RunParallel() unexpected error: %v", err)
		}
		listCalls, targets := testCallTargets(rnr.runArgs)
		if listCalls != 0 {
			t.Errorf("expected 0 go list calls, got %d", listCalls)
		}
		wantTargets := []string{
			pkgCompute + " -run=TestAccComputeFoo$",
			pkgStorage + " -run=TestAccStorageBar$",
		}
		if diff := cmp.Diff(wantTargets, targets); diff != "" {
			t.Errorf("go test targets diff (-want +got):\n%s", diff)
		}
	})

	t.Run("fallback to explicit TestDirs when TestPackages is empty", func(t *testing.T) {
		rnr := &fakeExecRunner{
			cwd: "/base",
			runFunc: func(name string, args []string, env map[string]string) (string, error) {
				pkg := args[1]
				testName := strings.TrimSuffix(strings.TrimPrefix(args[5], "-run="), "$")
				if pkg == pkgCompute && testName == "TestAccComputeFoo" {
					return fmt.Sprintf("--- PASS: %s (1.00s)\nPASS\nok  \t%s\t1.01s\n", testName, pkg), nil
				}
				return fmt.Sprintf("testing: warning: no tests to run\nPASS\nok  \t%s\t0.01s [no tests to run]\n", pkg), nil
			},
		}
		vt, err := NewTester(map[string]string{}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
		if err != nil {
			t.Fatalf("NewTester() error: %v", err)
		}
		vt.SetRepoPath(provider.Beta, "/repo")

		res, err := vt.RunParallel(RunOptions{
			Mode:     Recording,
			Version:  provider.Beta,
			TestDirs: []string{pkgCompute, pkgStorage},
			Tests:    []string{"TestAccComputeFoo"},
		})
		if err != nil {
			t.Fatalf("RunParallel() unexpected error: %v", err)
		}
		listCalls, targets := testCallTargets(rnr.runArgs)
		if listCalls != 0 {
			t.Errorf("expected 0 go list calls, got %d", listCalls)
		}
		wantTargets := []string{
			pkgCompute + " -run=TestAccComputeFoo$",
			pkgStorage + " -run=TestAccComputeFoo$",
		}
		if diff := cmp.Diff(wantTargets, targets); diff != "" {
			t.Errorf("go test targets diff (-want +got):\n%s", diff)
		}
		wantResult := Result{
			PassedTests: []string{"TestAccComputeFoo"},
			TestPackages: map[string]string{
				"TestAccComputeFoo": pkgCompute,
			},
		}
		if diff := cmp.Diff(wantResult, res); diff != "" {
			t.Errorf("RunParallel() result diff (-want +got):\n%s", diff)
		}
		logPath := filepath.Join("/base", "testlogs", "recording_build", "TestAccComputeFoo_recording_test.log")
		logContent := rnr.files[logPath]
		if !strings.Contains(logContent, pkgCompute) || !strings.Contains(logContent, pkgStorage) {
			t.Errorf("expected appended build log to contain both package outputs, got %q", logContent)
		}
	})

	t.Run("fallback to go list when both TestDirs and TestPackages are empty", func(t *testing.T) {
		rnr := &fakeExecRunner{
			cwd: "/base",
			runFunc: func(name string, args []string, env map[string]string) (string, error) {
				if name == "go" && len(args) > 0 && args[0] == "list" {
					return pkgCompute + "\n" + pkgStorage + "\n", nil
				}
				pkg := args[1]
				testName := strings.TrimSuffix(strings.TrimPrefix(args[5], "-run="), "$")
				if pkg == pkgStorage {
					return fmt.Sprintf("--- PASS: %s (1.00s)\nPASS\nok  \t%s\t1.01s\n", testName, pkg), nil
				}
				return fmt.Sprintf("testing: warning: no tests to run\nPASS\nok  \t%s\t0.01s [no tests to run]\n", pkg), nil
			},
		}
		vt, err := NewTester(map[string]string{}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
		if err != nil {
			t.Fatalf("NewTester() error: %v", err)
		}
		vt.SetRepoPath(provider.Beta, "/repo")

		res, err := vt.RunParallel(RunOptions{
			Mode:    Recording,
			Version: provider.Beta,
			Tests:   []string{"TestAccStorageBar"},
		})
		if err != nil {
			t.Fatalf("RunParallel() unexpected error: %v", err)
		}
		listCalls, targets := testCallTargets(rnr.runArgs)
		if listCalls != 1 {
			t.Errorf("expected 1 go list call, got %d", listCalls)
		}
		wantTargets := []string{
			pkgCompute + " -run=TestAccStorageBar$",
			pkgStorage + " -run=TestAccStorageBar$",
		}
		if diff := cmp.Diff(wantTargets, targets); diff != "" {
			t.Errorf("go test targets diff (-want +got):\n%s", diff)
		}
		if got := res.TestPackages["TestAccStorageBar"]; got != pkgStorage {
			t.Errorf("TestPackages[TestAccStorageBar] = %q, want %q", got, pkgStorage)
		}
	})

	t.Run("mixed mapped and unmapped tests", func(t *testing.T) {
		rnr := &fakeExecRunner{
			cwd: "/base",
			runFunc: func(name string, args []string, env map[string]string) (string, error) {
				pkg := args[1]
				testName := strings.TrimSuffix(strings.TrimPrefix(args[5], "-run="), "$")
				if (pkg == pkgCompute && testName == "TestAccMapped") || (pkg == pkgVertex && testName == "TestAccUnmapped") {
					return fmt.Sprintf("--- PASS: %s (1.00s)\nPASS\nok  \t%s\t1.01s\n", testName, pkg), nil
				}
				return fmt.Sprintf("testing: warning: no tests to run\nPASS\nok  \t%s\t0.01s [no tests to run]\n", pkg), nil
			},
		}
		vt, err := NewTester(map[string]string{}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
		if err != nil {
			t.Fatalf("NewTester() error: %v", err)
		}
		vt.SetRepoPath(provider.Beta, "/repo")

		res, err := vt.RunParallel(RunOptions{
			Mode:     Recording,
			Version:  provider.Beta,
			TestDirs: []string{pkgStorage, pkgVertex},
			Tests:    []string{"TestAccMapped", "TestAccUnmapped"},
			TestPackages: map[string]string{
				"TestAccMapped": pkgCompute,
			},
		})
		if err != nil {
			t.Fatalf("RunParallel() unexpected error: %v", err)
		}
		listCalls, targets := testCallTargets(rnr.runArgs)
		if listCalls != 0 {
			t.Errorf("expected 0 go list calls, got %d", listCalls)
		}
		wantTargets := []string{
			pkgCompute + " -run=TestAccMapped$",
			pkgStorage + " -run=TestAccUnmapped$",
			pkgVertex + " -run=TestAccUnmapped$",
		}
		if diff := cmp.Diff(wantTargets, targets); diff != "" {
			t.Errorf("go test targets diff (-want +got):\n%s", diff)
		}
		wantPackages := map[string]string{
			"TestAccMapped":   pkgCompute,
			"TestAccUnmapped": pkgVertex,
		}
		if diff := cmp.Diff(wantPackages, res.TestPackages); diff != "" {
			t.Errorf("Result.TestPackages diff (-want +got):\n%s", diff)
		}
	})
}

func TestFetchCassettes_BaseBranchValidation(t *testing.T) {
	for _, tc := range []struct {
		baseBranch string
		wantErr    bool
		wantCalls  [][]string
	}{
		{
			baseBranch: "main",
			wantCalls: [][]string{
				{"gcloud", "storage", "cp", "gs://ci-vcr-cassettes/beta/fixtures/*", "/base/cassettes/beta"},
				{"gcloud", "storage", "cp", "gs://ci-vcr-cassettes/beta/refs/heads/auto-pr-123/fixtures/*", "/base/cassettes/beta"},
			},
		},
		{
			baseBranch: "FEATURE-BRANCH-major-release-8.0.0",
			wantCalls: [][]string{
				{"gcloud", "storage", "cp", "gs://ci-vcr-cassettes/beta/fixtures/*", "/base/cassettes/beta"},
				{"gcloud", "storage", "cp", "gs://ci-vcr-cassettes/beta/refs/branches/FEATURE-BRANCH-major-release-8.0.0/fixtures/*", "/base/cassettes/beta"},
				{"gcloud", "storage", "cp", "gs://ci-vcr-cassettes/beta/refs/heads/auto-pr-123/fixtures/*", "/base/cassettes/beta"},
			},
		},
		{baseBranch: "FEATURE-BRANCH-foo/*", wantErr: true},
		{baseBranch: "--evil", wantErr: true},
		{baseBranch: "arbitrary-branch", wantErr: true},
	} {
		t.Run(tc.baseBranch, func(t *testing.T) {
			rnr := &fakeExecRunner{cwd: "/base"}
			vt, err := NewTester(map[string]string{}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
			if err != nil {
				t.Fatalf("NewTester() error: %v", err)
			}
			err = vt.FetchCassettes(provider.Beta, tc.baseBranch, "auto-pr-123")
			if (err != nil) != tc.wantErr {
				t.Fatalf("FetchCassettes(%q) error = %v, wantErr %v", tc.baseBranch, err, tc.wantErr)
			}
			if diff := cmp.Diff(tc.wantCalls, rnr.runArgs); diff != "" {
				t.Errorf("FetchCassettes(%q) commands diff (-want +got):\n%s", tc.baseBranch, diff)
			}
		})
	}
}
