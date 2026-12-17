package vcr

import (
	"errors"
	"fmt"
	magexec "magician/exec"
	"magician/provider"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParseTestJSON(t *testing.T) {
	const (
		pkgOne   = "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/one"
		pkgTwo   = "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/two"
		pkgBuild = "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/corebilling"
		pkgNoTst = "github.com/hashicorp/terraform-provider-google-beta/google-beta/envvar"
	)

	for _, test := range []struct {
		name         string
		output       string
		expected     Result
		wantLogParts []string
	}{
		{
			name: "interleaved multi-package pass fail skip compound tests and no-test-files",
			output: strings.Join([]string{
				`{"Action":"start","Package":"` + pkgNoTst + `"}`,
				`{"Action":"output","Package":"` + pkgNoTst + `","Output":"?   \t` + pkgNoTst + `\t[no test files]\n"}`,
				`{"Action":"skip","Package":"` + pkgNoTst + `","Elapsed":0}`,
				`{"Action":"start","Package":"` + pkgOne + `"}`,
				`{"Action":"start","Package":"` + pkgTwo + `"}`,
				`{"Action":"output","Package":"` + pkgOne + `","Test":"TestAccServiceOneResourceOne","Output":"=== RUN   TestAccServiceOneResourceOne\n"}`,
				`{"Action":"output","Package":"` + pkgTwo + `","Test":"TestAccServiceTwoResourceOne","Output":"=== RUN   TestAccServiceTwoResourceOne\n"}`,
				`{"Action":"output","Package":"` + pkgTwo + `","Test":"TestAccServiceTwoResourceOne","Output":"--- PASS: TestAccServiceTwoResourceOne (1.00s)\n"}`,
				`{"Action":"pass","Package":"` + pkgTwo + `","Test":"TestAccServiceTwoResourceOne","Elapsed":1}`,
				`{"Action":"output","Package":"` + pkgTwo + `","Test":"TestAccServiceTwoSkipped","Output":"--- SKIP: TestAccServiceTwoSkipped (0.00s)\n"}`,
				`{"Action":"skip","Package":"` + pkgTwo + `","Test":"TestAccServiceTwoSkipped","Elapsed":0}`,
				`{"Action":"output","Package":"` + pkgTwo + `","Output":"PASS\nok  \t` + pkgTwo + `\t1.01s\n"}`,
				`{"Action":"pass","Package":"` + pkgTwo + `","Elapsed":1.01}`,
				`{"Action":"output","Package":"` + pkgOne + `","Test":"TestAccServiceOneResourceOne","Output":"--- FAIL: TestAccServiceOneResourceOne (2.00s)\n"}`,
				`{"Action":"fail","Package":"` + pkgOne + `","Test":"TestAccServiceOneResourceOne","Elapsed":2}`,
				`{"Action":"pass","Package":"` + pkgOne + `","Test":"TestAccServiceOneCompound/test_one","Elapsed":1}`,
				`{"Action":"fail","Package":"` + pkgOne + `","Test":"TestAccServiceOneCompound/test_two","Elapsed":1}`,
				`{"Action":"pass","Package":"` + pkgOne + `","Test":"TestAccServiceOneCompound/test_one/nested_leaf","Elapsed":0.1}`,
				`{"Action":"skip","Package":"` + pkgOne + `","Test":"TestAccServiceOneCompound/test_three","Elapsed":0}`,
				`{"Action":"fail","Package":"` + pkgOne + `","Test":"TestAccServiceOneCompound","Elapsed":2}`,
				`{"Action":"output","Package":"` + pkgOne + `","Output":"FAIL\nFAIL\t` + pkgOne + `\t4.02s\n"}`,
				`{"Action":"fail","Package":"` + pkgOne + `","Elapsed":4.02}`,
			}, "\n"),
			expected: Result{
				PassedTests:     []string{"TestAccServiceTwoResourceOne"},
				SkippedTests:    []string{"TestAccServiceTwoSkipped"},
				FailedTests:     []string{"TestAccServiceOneCompound", "TestAccServiceOneResourceOne"},
				PassedSubtests:  []string{"TestAccServiceOneCompound__test_one"},
				FailedSubtests:  []string{"TestAccServiceOneCompound__test_two"},
				SkippedSubtests: []string{"TestAccServiceOneCompound__test_three"},
				TestPackages: map[string]string{
					"TestAccServiceOneResourceOne": pkgOne,
					"TestAccServiceOneCompound":    pkgOne,
					"TestAccServiceTwoResourceOne": pkgTwo,
					"TestAccServiceTwoSkipped":     pkgTwo,
				},
			},
			wantLogParts: []string{
				// pkgTwo finishes first and must appear completely before pkgOne (un-interleaved).
				"=== RUN   TestAccServiceTwoResourceOne\n--- PASS: TestAccServiceTwoResourceOne (1.00s)\n--- SKIP: TestAccServiceTwoSkipped (0.00s)\nPASS\nok  \t" + pkgTwo + "\t1.01s\n" +
					"=== RUN   TestAccServiceOneResourceOne\n--- FAIL: TestAccServiceOneResourceOne (2.00s)\nFAIL\nFAIL\t" + pkgOne + "\t4.02s\n",
			},
		},
		{
			name: "build failure and panic",
			output: strings.Join([]string{
				`{"ImportPath":"` + pkgBuild + ` [` + pkgBuild + `.test]","Action":"build-output","Output":"# ` + pkgBuild + `\n"}`,
				`{"ImportPath":"` + pkgBuild + ` [` + pkgBuild + `.test]","Action":"build-output","Output":"resource.go:10: undefined: foo\n"}`,
				`{"ImportPath":"` + pkgBuild + ` [` + pkgBuild + `.test]","Action":"build-fail"}`,
				`{"Action":"start","Package":"` + pkgBuild + `"}`,
				`{"Action":"output","Package":"` + pkgBuild + `","Output":"FAIL\t` + pkgBuild + ` [build failed]\n"}`,
				`{"Action":"fail","Package":"` + pkgBuild + `","Elapsed":0,"FailedBuild":"` + pkgBuild + ` [` + pkgBuild + `.test]"}`,
				`{"Action":"start","Package":"` + pkgOne + `"}`,
				`{"Action":"output","Package":"` + pkgOne + `","Test":"TestAccPanic","Output":"=== RUN   TestAccPanic\n"}`,
				`{"Action":"output","Package":"` + pkgOne + `","Test":"TestAccPanic","Output":"panic: kaboom [recovered, repanicked]\n"}`,
				`{"Action":"fail","Package":"` + pkgOne + `","Test":"TestAccPanic","Elapsed":0}`,
				`{"Action":"fail","Package":"` + pkgOne + `","Elapsed":0.1}`,
			}, "\n"),
			expected: Result{
				FailedTests:   []string{"TestAccPanic"},
				Panics:        []string{"panic: kaboom [recovered, repanicked]"},
				BuildFailures: []string{"corebilling"},
				TestPackages: map[string]string{
					"TestAccPanic": pkgOne,
				},
			},
			wantLogParts: []string{
				"resource.go:10: undefined: foo\n",
				"FAIL\t" + pkgBuild + " [build failed]\n",
				"panic: kaboom [recovered, repanicked]\n",
			},
		},
		{
			name: "non-json diagnostic line and non-test-event json preserved, non-TestAcc filtered",
			output: "go: downloading example.com/mod v1.0.0\n" +
				`{"foo":"bar"}` + "\n" +
				`{"Action":"pass","Package":"` + pkgOne + `","Test":"TestUnitHelper","Elapsed":0.1}` + "\n" +
				`{"Action":"pass","Package":"` + pkgOne + `","Test":"TestUnitHelper/sub","Elapsed":0.1}` + "\n" +
				`{"Action":"pass","Package":"` + pkgOne + `","Test":"TestAccOne","Elapsed":0.5}`,
			expected: Result{
				PassedTests: []string{"TestAccOne"},
				TestPackages: map[string]string{
					"TestAccOne": pkgOne,
				},
			},
			wantLogParts: []string{
				"go: downloading example.com/mod v1.0.0\n",
				"{\"foo\":\"bar\"}\n",
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, gotLog := parseTestJSON(test.output)
			if diff := cmp.Diff(test.expected, got); diff != "" {
				t.Errorf("parseTestJSON() result diff (-want +got):\n%s", diff)
			}
			for _, want := range test.wantLogParts {
				if !strings.Contains(gotLog, want) {
					t.Errorf("parseTestJSON() log:\n%s\ndoes not contain:\n%s", gotLog, want)
				}
			}
		})
	}
}

func TestParseTestBinaryOutput(t *testing.T) {
	const pkg = "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/compute"
	for _, tc := range []struct {
		name   string
		stdout string
		stderr string
		want   Result
	}{
		{
			name: "compound test with subtests",
			stdout: `=== RUN   TestAccCompound
=== RUN   TestAccCompound/sub_pass
=== RUN   TestAccCompound/sub_fail
=== RUN   TestAccCompound/sub_skip
--- FAIL: TestAccCompound (1.00s)
    --- PASS: TestAccCompound/sub_pass (0.50s)
        --- PASS: TestAccCompound/sub_pass/deep (0.10s)
    --- FAIL: TestAccCompound/sub_fail (0.50s)
    --- SKIP: TestAccCompound/sub_skip (0.00s)
FAIL
`,
			want: Result{
				FailedTests:     []string{"TestAccCompound"},
				PassedSubtests:  []string{"TestAccCompound__sub_pass"},
				FailedSubtests:  []string{"TestAccCompound__sub_fail"},
				SkippedSubtests: []string{"TestAccCompound__sub_skip"},
				TestPackages:    map[string]string{"TestAccCompound": pkg},
			},
		},
		{
			name: "panic on stderr",
			stdout: `=== RUN   TestAccPanic
--- FAIL: TestAccPanic (0.00s)
`,
			stderr: `panic: kaboom [recovered, repanicked]

goroutine 7 [running]:
`,
			want: Result{
				FailedTests:  []string{"TestAccPanic"},
				Panics:       []string{"panic: kaboom [recovered, repanicked]"},
				TestPackages: map[string]string{"TestAccPanic": pkg},
			},
		},
		{
			name:   "timeout panic on stderr with no test result line",
			stdout: "=== RUN   TestAccSlow\n",
			stderr: "panic: test timed out after 360m0s\n\trunning tests:\n",
			want: Result{
				Panics: []string{"panic: test timed out after 360m0s"},
			},
		},
		{
			name: "non-TestAcc outcomes filtered",
			stdout: `--- PASS: TestUnitHelper (0.00s)
    --- PASS: TestUnitHelper/sub (0.00s)
--- PASS: TestAccReal (0.01s)
PASS
`,
			want: Result{
				PassedTests:  []string{"TestAccReal"},
				TestPackages: map[string]string{"TestAccReal": pkg},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parseTestBinaryOutput(pkg, tc.stdout, tc.stderr)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("parseTestBinaryOutput() diff (-want +got):\n%s", diff)
			}
		})
	}
}

func TestExtractStderr(t *testing.T) {
	stdoutWithLiteralStderr := "line1\nstderr:\npanic: fake inside stdout\nline2\n"
	realStderr := "panic: real stderr panic\n"
	err := fmt.Errorf("error running bin: exit status 2\nstdout:\n%sstderr:\n%s", stdoutWithLiteralStderr, realStderr)

	if got := extractStderr(stdoutWithLiteralStderr, err); got != realStderr {
		t.Errorf("extractStderr() = %q, want %q", got, realStderr)
	}

	// Empty real stderr even when stdout contains literal "\nstderr:\n".
	errEmptyStderr := fmt.Errorf("error running go: exit status 1\nstdout:\n%sstderr:\n", stdoutWithLiteralStderr)
	if got := extractStderr(stdoutWithLiteralStderr, errEmptyStderr); got != "" {
		t.Errorf("extractStderr() with empty stderr = %q, want empty", got)
	}

	// Non-ExitError format returns empty string.
	if got := extractStderr("anything", errors.New("plain error")); got != "" {
		t.Errorf("extractStderr() on plain error = %q, want empty", got)
	}
}

func TestTestBinaryFilename(t *testing.T) {
	a := testBinaryFilename(provider.Beta, "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/compute")
	b := testBinaryFilename(provider.Beta, "github.com/hashicorp/terraform-provider-google-beta/other/compute")
	c := testBinaryFilename(provider.GA, "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/compute")
	if a == b {
		t.Errorf("expected distinct binary filenames for same basename in different paths, both got %q", a)
	}
	if a == c {
		t.Errorf("expected distinct binary filenames across provider versions, both got %q", a)
	}
	if !strings.HasSuffix(a, ".test") {
		t.Errorf("expected .test suffix, got %q", a)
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

type runCall struct {
	dir  string
	name string
	args []string
	env  map[string]string
}

type fakeExecRunner struct {
	mu           sync.Mutex
	cwd          string
	runArgs      [][]string
	calls        []runCall
	removedPaths []string
	runFunc      func(dir, name string, args []string, env map[string]string) (string, error)
	files        map[string]string
}

func (f *fakeExecRunner) GetCWD() string                               { return f.cwd }
func (f *fakeExecRunner) Copy(src, dest string) error                  { return nil }
func (f *fakeExecRunner) Mkdir(path string) error                      { return nil }
func (f *fakeExecRunner) PushDir(path string) error                    { return nil }
func (f *fakeExecRunner) PopDir() error                                { return nil }
func (f *fakeExecRunner) Walk(root string, fn filepath.WalkFunc) error { return nil }
func (f *fakeExecRunner) RemoveAll(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removedPaths = append(f.removedPaths, path)
	return nil
}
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
	return f.RunInDir("", name, args, env)
}
func (f *fakeExecRunner) RunInDir(dir, name string, args []string, env map[string]string) (string, error) {
	argsCopy := append([]string(nil), args...)
	f.mu.Lock()
	f.runArgs = append(f.runArgs, append([]string{name}, argsCopy...))
	f.calls = append(f.calls, runCall{dir: dir, name: name, args: argsCopy, env: env})
	fn := f.runFunc
	f.mu.Unlock()
	if fn != nil {
		return fn(dir, name, argsCopy, env)
	}
	return "", nil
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

func TestGoogleTestDirectory(t *testing.T) {
	rnr := &fakeExecRunner{
		cwd: "/base",
		runFunc: func(dir, name string, args []string, env map[string]string) (string, error) {
			if dir != "/repo" {
				t.Errorf("googleTestDirectory dir = %q, want /repo", dir)
			}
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
	got, err := vt.googleTestDirectory("/repo")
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

func TestRun_ParsesRawJSONOnNonZeroExit(t *testing.T) {
	const pkgCompute = "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/compute"
	rnr := &fakeExecRunner{
		cwd: "/base",
		runFunc: func(dir, name string, args []string, env map[string]string) (string, error) {
			if name == "gcloud" {
				return "", nil
			}
			if dir != "/repo" {
				t.Errorf("Run dir = %q, want /repo", dir)
			}
			jsonOut := strings.Join([]string{
				`{"Action":"start","Package":"` + pkgCompute + `"}`,
				`{"Action":"output","Package":"` + pkgCompute + `","Test":"TestAccCompute_fail","Output":"=== RUN   TestAccCompute_fail\nstderr:\nembedded marker\n--- FAIL: TestAccCompute_fail (1.00s)\n"}`,
				`{"Action":"fail","Package":"` + pkgCompute + `","Test":"TestAccCompute_fail","Elapsed":1}`,
				`{"Action":"output","Package":"` + pkgCompute + `","Output":"FAIL\nFAIL\t` + pkgCompute + `\t1.01s\n"}`,
				`{"Action":"fail","Package":"` + pkgCompute + `","Elapsed":1.01}`,
			}, "\n") + "\n"
			// Mirror exec.Runner wrapping raw stdout + stderr in the error, with literal "\nstderr:\n" in stdout.
			jsonOutWithMarker := jsonOut + "stderr:\nnot-real-stderr\n"
			return jsonOutWithMarker, fmt.Errorf("error running go: exit status 1\nstdout:\n%sstderr:\n", jsonOutWithMarker)
		},
	}
	vt, err := NewTester(map[string]string{}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
	if err != nil {
		t.Fatalf("NewTester() error: %v", err)
	}
	vt.SetRepoPath(provider.Beta, "/repo")
	if err := vt.FetchCassettes(provider.Beta, "main", ""); err != nil {
		t.Fatalf("FetchCassettes() error: %v", err)
	}

	res, runErr := vt.Run(RunOptions{
		Mode:     Replaying,
		Version:  provider.Beta,
		TestDirs: []string{"./google-beta/services/compute"},
	})
	if runErr == nil {
		t.Fatal("expected non-nil error from failing go test")
	}
	want := Result{
		FailedTests:  []string{"TestAccCompute_fail"},
		TestPackages: map[string]string{"TestAccCompute_fail": pkgCompute},
	}
	if diff := cmp.Diff(want, res); diff != "" {
		t.Errorf("Run() result diff (-want +got):\n%s", diff)
	}
	logContent := rnr.files[filepath.Join("/base", "testlogs", "replaying_test.log")]
	if !strings.Contains(logContent, "--- FAIL: TestAccCompute_fail") || strings.Contains(logContent, `{"Action":`) {
		t.Errorf("expected clean human-readable replaying_test.log, got:\n%s", logContent)
	}
}

func TestRunParallel(t *testing.T) {
	const (
		pkgCompute = "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/compute"
		pkgStorage = "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/storage"
		pkgNoTests = "github.com/hashicorp/terraform-provider-google-beta/google-beta/envvar"
		pkgBroken  = "github.com/hashicorp/terraform-provider-google-beta/google-beta/services/corebilling"
		dirCompute = "/repo/google-beta/services/compute"
		dirStorage = "/repo/google-beta/services/storage"
	)

	t.Run("targeted compilation, per-package cmd.Dir, binary reuse in RAR, and Cleanup", func(t *testing.T) {
		var mu sync.Mutex
		binToPkg := make(map[string]string)
		var listAllCalls, listDirCalls int
		var compiledPkgs []string
		var binaryRuns []string

		rnr := &fakeExecRunner{
			cwd: "/base",
			runFunc: func(dir, name string, args []string, env map[string]string) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				if name == "go" && len(args) >= 2 && args[0] == "list" {
					if args[1] == "./..." {
						listAllCalls++
						return pkgCompute + "\n" + pkgStorage + "\n", nil
					}
					listDirCalls++
					return pkgCompute + "\t" + dirCompute + "\n" + pkgStorage + "\t" + dirStorage + "\n", nil
				}
				if name == "go" && len(args) >= 4 && args[0] == "test" && args[1] == "-c" {
					outPath := args[3]
					pkg := args[len(args)-1]
					binToPkg[outPath] = pkg
					compiledPkgs = append(compiledPkgs, pkg)
					return "", nil
				}
				if pkg, ok := binToPkg[name]; ok {
					var runFlag string
					for _, a := range args {
						if strings.HasPrefix(a, "-test.run=") {
							runFlag = a
						}
					}
					binaryRuns = append(binaryRuns, fmt.Sprintf("%s|%s|%s|%s", env["VCR_MODE"], dir, pkg, runFlag))
					testName := strings.TrimSuffix(strings.TrimPrefix(runFlag, "-test.run=^"), "$")
					return fmt.Sprintf("=== RUN   %s\n--- PASS: %s (1.00s)\nPASS\n", testName, testName), nil
				}
				return "", fmt.Errorf("unexpected command: %s %v", name, args)
			},
		}

		vt, err := NewTester(map[string]string{"SA_KEY": "secret"}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
		if err != nil {
			t.Fatalf("NewTester() error: %v", err)
		}
		vt.SetRepoPath(provider.Beta, "/repo")

		// Step 2: Recording (2 tests in compute, 1 in storage; TestDirs empty as in runFullVCR).
		recRes, err := vt.RunParallel(RunOptions{
			Mode:    Recording,
			Version: provider.Beta,
			Tests:   []string{"TestAccComputeA", "TestAccComputeB", "TestAccStorageA"},
			TestPackages: map[string]string{
				"TestAccComputeA": pkgCompute,
				"TestAccComputeB": pkgCompute,
				"TestAccStorageA": pkgStorage,
			},
		})
		if err != nil {
			t.Fatalf("Recording RunParallel() error: %v", err)
		}
		sort.Strings(compiledPkgs)
		if listAllCalls != 0 {
			t.Errorf("expected 0 `go list ./...` calls, got %d", listAllCalls)
		}
		if listDirCalls != 1 {
			t.Errorf("expected 1 `go list -e -f` call, got %d", listDirCalls)
		}
		if diff := cmp.Diff([]string{pkgCompute, pkgStorage}, compiledPkgs); diff != "" {
			t.Errorf("compiled packages diff (-want +got):\n%s", diff)
		}
		wantRecRes := Result{
			PassedTests: []string{"TestAccComputeA", "TestAccComputeB", "TestAccStorageA"},
			TestPackages: map[string]string{
				"TestAccComputeA": pkgCompute,
				"TestAccComputeB": pkgCompute,
				"TestAccStorageA": pkgStorage,
			},
		}
		if diff := cmp.Diff(wantRecRes, recRes); diff != "" {
			t.Errorf("recording result diff (-want +got):\n%s", diff)
		}

		// Step 2b: Replaying-after-recording must reuse compiled binaries and cached package dirs.
		rarRes, err := vt.RunParallel(RunOptions{
			Mode:         Replaying,
			Version:      provider.Beta,
			Tests:        recRes.PassedTests,
			TestPackages: recRes.TestPackages,
		})
		if err != nil {
			t.Fatalf("RAR RunParallel() error: %v", err)
		}
		if listDirCalls != 1 {
			t.Errorf("expected cached package dirs (still 1 go list call), got %d", listDirCalls)
		}
		if len(compiledPkgs) != 2 {
			t.Errorf("expected 0 recompilations in RAR (still 2 total compiles), got %d: %v", len(compiledPkgs), compiledPkgs)
		}
		if diff := cmp.Diff(wantRecRes, rarRes); diff != "" {
			t.Errorf("RAR result diff (-want +got):\n%s", diff)
		}

		sort.Strings(binaryRuns)
		wantRuns := []string{
			"RECORDING|" + dirCompute + "|" + pkgCompute + "|-test.run=^TestAccComputeA$",
			"RECORDING|" + dirCompute + "|" + pkgCompute + "|-test.run=^TestAccComputeB$",
			"RECORDING|" + dirStorage + "|" + pkgStorage + "|-test.run=^TestAccStorageA$",
			"REPLAYING|" + dirCompute + "|" + pkgCompute + "|-test.run=^TestAccComputeA$",
			"REPLAYING|" + dirCompute + "|" + pkgCompute + "|-test.run=^TestAccComputeB$",
			"REPLAYING|" + dirStorage + "|" + pkgStorage + "|-test.run=^TestAccStorageA$",
		}
		if diff := cmp.Diff(wantRuns, binaryRuns); diff != "" {
			t.Errorf("binary runs diff (-want +got):\n%s", diff)
		}

		// Cleanup must remove sa_key.json and testbins directory.
		rnr.removedPaths = nil
		if err := vt.Cleanup(); err != nil {
			t.Fatalf("Cleanup() error: %v", err)
		}
		wantRemoved := []string{
			filepath.Join("/base", "sa_key.json"),
			filepath.Join("/base", "testbins"),
		}
		if diff := cmp.Diff(wantRemoved, rnr.removedPaths); diff != "" {
			t.Errorf("Cleanup() removed paths diff (-want +got):\n%s", diff)
		}
	})

	t.Run("mixed mapped and unmapped tests", func(t *testing.T) {
		var mu sync.Mutex
		binToPkg := make(map[string]string)
		var runs []string

		rnr := &fakeExecRunner{
			cwd: "/base",
			runFunc: func(dir, name string, args []string, env map[string]string) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				if name == "go" && args[0] == "list" {
					return pkgCompute + "\t" + dirCompute + "\n" + pkgStorage + "\t" + dirStorage + "\n", nil
				}
				if name == "go" && args[0] == "test" && args[1] == "-c" {
					binToPkg[args[3]] = args[len(args)-1]
					return "", nil
				}
				if pkg, ok := binToPkg[name]; ok {
					var runFlag string
					for _, a := range args {
						if strings.HasPrefix(a, "-test.run=") {
							runFlag = a
						}
					}
					runs = append(runs, pkg+" "+runFlag)
					testName := strings.TrimSuffix(strings.TrimPrefix(runFlag, "-test.run=^"), "$")
					if (pkg == pkgCompute && testName == "TestAccMapped") || (pkg == pkgStorage && testName == "TestAccUnmapped") {
						return fmt.Sprintf("=== RUN   %s\n--- PASS: %s (1.00s)\nPASS\n", testName, testName), nil
					}
					return "testing: warning: no tests to run\nPASS\n", nil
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
			Mode:         Recording,
			Version:      provider.Beta,
			TestDirs:     []string{pkgCompute, pkgStorage},
			Tests:        []string{"TestAccMapped", "TestAccUnmapped"},
			TestPackages: map[string]string{"TestAccMapped": pkgCompute},
		})
		if err != nil {
			t.Fatalf("RunParallel() error: %v", err)
		}
		sort.Strings(runs)
		wantRuns := []string{
			pkgCompute + " -test.run=^TestAccMapped$",
			pkgCompute + " -test.run=^TestAccUnmapped$",
			pkgStorage + " -test.run=^TestAccUnmapped$",
		}
		if diff := cmp.Diff(wantRuns, runs); diff != "" {
			t.Errorf("runs diff (-want +got):\n%s", diff)
		}
		wantRes := Result{
			PassedTests: []string{"TestAccMapped", "TestAccUnmapped"},
			TestPackages: map[string]string{
				"TestAccMapped":   pkgCompute,
				"TestAccUnmapped": pkgStorage,
			},
		}
		if diff := cmp.Diff(wantRes, res); diff != "" {
			t.Errorf("result diff (-want +got):\n%s", diff)
		}
	})

	t.Run("fallback handles no-test-files and no-tests-to-run cleanly", func(t *testing.T) {
		var mu sync.Mutex
		binToPkg := make(map[string]string)
		var executedPkgs []string

		rnr := &fakeExecRunner{
			cwd: "/base",
			runFunc: func(dir, name string, args []string, env map[string]string) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				if name == "go" && args[0] == "list" && args[1] == "./..." {
					return pkgNoTests + "\n" + pkgCompute + "\n" + pkgStorage + "\n", nil
				}
				if name == "go" && args[0] == "list" {
					return pkgCompute + "\t" + dirCompute + "\n" + pkgStorage + "\t" + dirStorage + "\n", nil
				}
				if name == "go" && args[0] == "test" && args[1] == "-c" {
					pkg := args[len(args)-1]
					if pkg == pkgNoTests {
						return fmt.Sprintf("?   \t%s\t[no test files]\n", pkg), nil
					}
					binToPkg[args[3]] = pkg
					return "", nil
				}
				if pkg, ok := binToPkg[name]; ok {
					executedPkgs = append(executedPkgs, pkg)
					if pkg == pkgStorage {
						return "=== RUN   TestAccStorageA\n--- PASS: TestAccStorageA (1.00s)\nPASS\n", nil
					}
					return "testing: warning: no tests to run\nPASS\n", nil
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
			Tests:   []string{"TestAccStorageA"},
		})
		if err != nil {
			t.Fatalf("RunParallel() error: %v", err)
		}
		sort.Strings(executedPkgs)
		if diff := cmp.Diff([]string{pkgCompute, pkgStorage}, executedPkgs); diff != "" {
			t.Errorf("executed packages diff (-want +got):\n%s", diff)
		}
		want := Result{
			PassedTests:  []string{"TestAccStorageA"},
			TestPackages: map[string]string{"TestAccStorageA": pkgStorage},
		}
		if diff := cmp.Diff(want, res); diff != "" {
			t.Errorf("result diff (-want +got):\n%s", diff)
		}
		recLog := rnr.files[filepath.Join("/base", "testlogs", "recording_test.log")]
		if strings.Contains(recLog, "no tests to run") {
			t.Errorf("expected recording_test.log to omit no-tests-to-run noise, got:\n%s", recLog)
		}
	})

	t.Run("compile failure and runtime panic captured cleanly", func(t *testing.T) {
		var mu sync.Mutex
		binToPkg := make(map[string]string)

		rnr := &fakeExecRunner{
			cwd: "/base",
			runFunc: func(dir, name string, args []string, env map[string]string) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				if name == "go" && args[0] == "list" {
					return "", nil
				}
				if name == "go" && args[0] == "test" && args[1] == "-c" {
					pkg := args[len(args)-1]
					if pkg == pkgBroken {
						return "", errors.New("error running go: exit status 1\nstdout:\nstderr:\n# corebilling\nbf.go:3: undefined: nope\n")
					}
					binToPkg[args[3]] = pkg
					return "", nil
				}
				if pkg, ok := binToPkg[name]; ok && pkg == pkgCompute {
					stdout := "=== RUN   TestAccComputePanic\n--- FAIL: TestAccComputePanic (0.00s)\n"
					return stdout, fmt.Errorf("error running %s: exit status 2\nstdout:\n%sstderr:\npanic: boom [recovered, repanicked]\n", name, stdout)
				}
				return "", fmt.Errorf("unexpected command: %s %v", name, args)
			},
		}

		vt, err := NewTester(map[string]string{}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
		if err != nil {
			t.Fatalf("NewTester() error: %v", err)
		}
		vt.SetRepoPath(provider.Beta, "/repo")

		res, runErr := vt.RunParallel(RunOptions{
			Mode:    Recording,
			Version: provider.Beta,
			Tests:   []string{"TestAccBroken", "TestAccComputePanic"},
			TestPackages: map[string]string{
				"TestAccBroken":       pkgBroken,
				"TestAccComputePanic": pkgCompute,
			},
		})
		if runErr == nil {
			t.Fatal("expected error from compile failure / panic")
		}
		want := Result{
			FailedTests:   []string{"TestAccComputePanic"},
			Panics:        []string{"panic: boom [recovered, repanicked]"},
			BuildFailures: []string{"corebilling"},
			TestPackages:  map[string]string{"TestAccComputePanic": pkgCompute},
		}
		if diff := cmp.Diff(want, res); diff != "" {
			t.Errorf("result diff (-want +got):\n%s", diff)
		}
		recLog := rnr.files[filepath.Join("/base", "testlogs", "recording_test.log")]
		if !strings.Contains(recLog, "undefined: nope") || !strings.Contains(recLog, "panic: boom") {
			t.Errorf("expected recording_test.log to include compile error and panic stderr, got:\n%s", recLog)
		}
	})
}

// TestTargetedBinariesIntegration exercises real `go test -json`, `go test -c`,
// per-package cmd.Dir fixture resolution, binary reuse across Recording -> RAR,
// stderr panic capture, and Cleanup on a small self-contained Go module.
func TestTargetedBinariesIntegration(t *testing.T) {
	t.Setenv("GOWORK", "off")
	baseDir := t.TempDir()
	repoDir := filepath.Join(baseDir, "repo")
	alphaDir := filepath.Join(repoDir, "alpha")
	betaDir := filepath.Join(repoDir, "beta")
	noTestsDir := filepath.Join(repoDir, "notests")

	for _, d := range []string{
		filepath.Join(alphaDir, "test-fixtures"),
		betaDir,
		noTestsDir,
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	writeFile := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	writeFile(filepath.Join(repoDir, "go.mod"), "module example.com/vcrtest\n\ngo 1.26.0\n")
	writeFile(filepath.Join(alphaDir, "test-fixtures", "greeting.txt"), "hello-from-fixture")
	writeFile(filepath.Join(alphaDir, "alpha_test.go"), `package alpha

import (
	"os"
	"testing"
)

func TestAccAlphaFixture(t *testing.T) {
	data, err := os.ReadFile("test-fixtures/greeting.txt")
	if err != nil {
		t.Fatalf("failed reading relative fixture: %v", err)
	}
	if string(data) != "hello-from-fixture" {
		t.Fatalf("unexpected fixture data: %q", string(data))
	}
	if os.Getenv("FAIL_IN_FIRST_REPLAY") == "1" {
		t.Fatal("simulated stale cassette in first replay")
	}
}

func TestAccAlphaCompound(t *testing.T) {
	t.Run("step1", func(t *testing.T) {})
	t.Run("step2", func(t *testing.T) {
		if os.Getenv("FAIL_IN_FIRST_REPLAY") == "1" {
			t.Fatal("simulated subtest replay failure")
		}
	})
}

func TestAccAlphaPanic(t *testing.T) {
	if os.Getenv("TRIGGER_PANIC") == "1" {
		panic("integration boom")
	}
}
`)
	writeFile(filepath.Join(betaDir, "beta_test.go"), `package beta

import "testing"

func TestAccBetaAlwaysPass(t *testing.T) {}
`)
	writeFile(filepath.Join(noTestsDir, "lib.go"), "package notests\n\nfunc Helper() {}\n")

	rnr, err := magexec.NewRunner()
	if err != nil {
		t.Fatal(err)
	}
	if err := rnr.PushDir(baseDir); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"PATH":                 os.Getenv("PATH"),
		"HOME":                 os.Getenv("HOME"),
		"GOPATH":               os.Getenv("GOPATH"),
		"GOCACHE":              os.Getenv("GOCACHE"),
		"GOWORK":               "off",
		"FAIL_IN_FIRST_REPLAY": "1",
	}
	vt, err := NewTester(env, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
	if err != nil {
		t.Fatal(err)
	}
	defer vt.Cleanup()

	vt.SetRepoPath(provider.Beta, repoDir)
	cassetteDir := filepath.Join(baseDir, "cassettes", provider.Beta.String())
	if err := os.MkdirAll(cassetteDir, 0755); err != nil {
		t.Fatal(err)
	}
	vt.cassettePaths[provider.Beta] = cassetteDir

	// Step 1: Real `go test -json` across all packages (including notests).
	replayRes, replayErr := vt.Run(RunOptions{
		Mode:    Replaying,
		Version: provider.Beta,
	})
	if replayErr == nil {
		t.Fatal("expected replay error for simulated stale cassettes")
	}
	wantReplay := Result{
		PassedTests:    []string{"TestAccAlphaPanic", "TestAccBetaAlwaysPass"},
		FailedTests:    []string{"TestAccAlphaCompound", "TestAccAlphaFixture"},
		PassedSubtests: []string{"TestAccAlphaCompound__step1"},
		FailedSubtests: []string{"TestAccAlphaCompound__step2"},
		TestPackages: map[string]string{
			"TestAccAlphaFixture":   "example.com/vcrtest/alpha",
			"TestAccAlphaCompound":  "example.com/vcrtest/alpha",
			"TestAccAlphaPanic":     "example.com/vcrtest/alpha",
			"TestAccBetaAlwaysPass": "example.com/vcrtest/beta",
		},
	}
	if diff := cmp.Diff(wantReplay, replayRes); diff != "" {
		t.Fatalf("Step 1 Run() result diff (-want +got):\n%s", diff)
	}

	// Step 2: Real `go test -c` + binary execution in alphaDir (relative fixture must load!).
	env["FAIL_IN_FIRST_REPLAY"] = "0"
	recRes, recErr := vt.RunParallel(RunOptions{
		Mode:         Recording,
		Version:      provider.Beta,
		Tests:        replayRes.FailedTests,
		TestPackages: replayRes.TestPackages,
	})
	if recErr != nil {
		t.Fatalf("Step 2 RunParallel(Recording) unexpected error: %v", recErr)
	}
	wantRec := Result{
		PassedTests:    []string{"TestAccAlphaCompound", "TestAccAlphaFixture"},
		PassedSubtests: []string{"TestAccAlphaCompound__step1", "TestAccAlphaCompound__step2"},
		TestPackages: map[string]string{
			"TestAccAlphaFixture":  "example.com/vcrtest/alpha",
			"TestAccAlphaCompound": "example.com/vcrtest/alpha",
		},
	}
	if diff := cmp.Diff(wantRec, recRes); diff != "" {
		t.Fatalf("Step 2 RunParallel(Recording) diff (-want +got):\n%s", diff)
	}

	// Verify ONLY alpha was compiled (not beta or notests), and record its ModTime to confirm reuse.
	entries, err := os.ReadDir(vt.compiledBinariesDir)
	if err != nil {
		t.Fatalf("ReadDir(testbins) error: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected exactly 1 compiled binary (alpha only), got %d", len(entries))
	}
	binInfoBefore, err := entries[0].Info()
	if err != nil {
		t.Fatal(err)
	}

	// Step 2b: Replaying-after-recording reuses the compiled alpha binary without recompiling.
	rarRes, rarErr := vt.RunParallel(RunOptions{
		Mode:         Replaying,
		Version:      provider.Beta,
		Tests:        recRes.PassedTests,
		TestPackages: recRes.TestPackages,
	})
	if rarErr != nil {
		t.Fatalf("Step 2b RunParallel(Replaying) unexpected error: %v", rarErr)
	}
	if diff := cmp.Diff(wantRec, rarRes); diff != "" {
		t.Fatalf("Step 2b RunParallel(Replaying) diff (-want +got):\n%s", diff)
	}
	binInfoAfter, err := os.Stat(filepath.Join(vt.compiledBinariesDir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if !binInfoAfter.ModTime().Equal(binInfoBefore.ModTime()) {
		t.Errorf("expected compiled binary to be reused without recompiling, ModTime changed %v -> %v", binInfoBefore.ModTime(), binInfoAfter.ModTime())
	}

	// Verify real stderr panic capture from a compiled test binary.
	env["TRIGGER_PANIC"] = "1"
	panicRes, panicErr := vt.RunParallel(RunOptions{
		Mode:         Recording,
		Version:      provider.Beta,
		Tests:        []string{"TestAccAlphaPanic"},
		TestPackages: map[string]string{"TestAccAlphaPanic": "example.com/vcrtest/alpha"},
	})
	if panicErr == nil {
		t.Fatal("expected error from panicking compiled test binary")
	}
	if len(panicRes.Panics) != 1 || !strings.Contains(panicRes.Panics[0], "integration boom") {
		t.Errorf("expected panic captured from stderr, got %v", panicRes.Panics)
	}

	// Verify real unmapped fallback across alpha + beta + notests suppresses
	// real compiled binary "PASS\n" no-tests-to-run output cleanly.
	env["TRIGGER_PANIC"] = "0"
	fallbackRes, fallbackErr := vt.RunParallel(RunOptions{
		Mode:    Recording,
		Version: provider.Beta,
		Tests:   []string{"TestAccBetaAlwaysPass"},
	})
	if fallbackErr != nil {
		t.Fatalf("fallback RunParallel(Recording) unexpected error: %v", fallbackErr)
	}
	wantFallback := Result{
		PassedTests:  []string{"TestAccBetaAlwaysPass"},
		TestPackages: map[string]string{"TestAccBetaAlwaysPass": "example.com/vcrtest/beta"},
	}
	if diff := cmp.Diff(wantFallback, fallbackRes); diff != "" {
		t.Fatalf("fallback RunParallel(Recording) diff (-want +got):\n%s", diff)
	}
	fallbackRecLog, err := os.ReadFile(filepath.Join(baseDir, "testlogs", "recording_test.log"))
	if err != nil {
		t.Fatalf("reading fallback recording_test.log: %v", err)
	}
	if got := strings.Count(string(fallbackRecLog), "PASS\n"); got != 1 {
		t.Errorf("expected exactly 1 PASS line (alpha no-tests-to-run suppressed), got %d in:\n%s", got, string(fallbackRecLog))
	}
	fallbackPerTestLog, err := os.ReadFile(filepath.Join(baseDir, "testlogs", "recording_build", "TestAccBetaAlwaysPass_recording_test.log"))
	if err != nil {
		t.Fatalf("reading fallback per-test build log: %v", err)
	}
	if got := strings.Count(string(fallbackPerTestLog), "PASS\n"); got != 1 {
		t.Errorf("expected exactly 1 PASS line in per-test build log, got %d in:\n%s", got, string(fallbackPerTestLog))
	}

	// Verify Cleanup removes the testbins directory from disk.
	binsDir := vt.compiledBinariesDir
	if err := vt.Cleanup(); err != nil {
		t.Fatalf("Cleanup() error: %v", err)
	}
	if _, err := os.Stat(binsDir); !os.IsNotExist(err) {
		t.Errorf("expected %s to be deleted by Cleanup(), stat err = %v", binsDir, err)
	}
}
