package vcr

import (
	"errors"
	"fmt"
	"io/fs"
	"magician/provider"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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
			name: "setup failure and deduplicated build failures",
			output: `FAIL	github.com/hashicorp/terraform-provider-google/google/services/compute [build failed]
FAIL	github.com/hashicorp/terraform-provider-google/google/services/compute [build failed]
FAIL	github.com/hashicorp/terraform-provider-google/google/services/storage [setup failed]
`,
			expected: Result{
				BuildFailures: []string{"compute", "storage"},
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

type recordedCmd struct {
	name string
	args []string
	env  map[string]string
	cwd  string
}

type fakeFileInfo struct{ name string }

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return 0 }
func (f fakeFileInfo) Mode() fs.FileMode  { return 0644 }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return false }
func (f fakeFileInfo) Sys() any           { return nil }

type fakeExecRunner struct {
	mu       sync.Mutex
	cwd      string
	dirStack []string
	files    map[string]string
	dirs     map[string]bool
	cmds     []recordedCmd
	runFn    func(name string, args []string, env map[string]string) (string, error)
}

func newFakeExecRunner(cwd string) *fakeExecRunner {
	return &fakeExecRunner{cwd: cwd, files: make(map[string]string), dirs: make(map[string]bool)}
}

func (f *fakeExecRunner) GetCWD() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cwd
}

func (f *fakeExecRunner) Copy(src, dest string) error { return nil }
func (f *fakeExecRunner) RemoveAll(path string) error { return nil }
func (f *fakeExecRunner) MustRun(name string, args []string, env map[string]string) string {
	return ""
}

func (f *fakeExecRunner) Mkdir(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirs[path] = true
	return nil
}

func (f *fakeExecRunner) PushDir(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirStack = append(f.dirStack, f.cwd)
	f.cwd = path
	return nil
}

func (f *fakeExecRunner) PopDir() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.dirStack) == 0 {
		return fmt.Errorf("empty dir stack")
	}
	f.cwd = f.dirStack[len(f.dirStack)-1]
	f.dirStack = f.dirStack[:len(f.dirStack)-1]
	return nil
}

func (f *fakeExecRunner) ReadFile(name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.files[name]
	if !ok {
		return "", os.ErrNotExist
	}
	return v, nil
}

func (f *fakeExecRunner) WriteFile(name, data string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[name] = data
	return nil
}

func (f *fakeExecRunner) Walk(root string, fn filepath.WalkFunc) error {
	f.mu.Lock()
	paths := slices.Sorted(maps.Keys(f.files))
	f.mu.Unlock()
	prefix := root + string(filepath.Separator)
	for _, p := range paths {
		if strings.HasPrefix(p, prefix) {
			if err := fn(p, fakeFileInfo{name: filepath.Base(p)}, nil); err != nil {
				if errors.Is(err, filepath.SkipAll) {
					return nil
				}
				return err
			}
		}
	}
	return nil
}

func (f *fakeExecRunner) Run(name string, args []string, env map[string]string) (string, error) {
	envCopy := maps.Clone(env)
	argsCopy := slices.Clone(args)
	f.mu.Lock()
	cwd := f.cwd
	f.cmds = append(f.cmds, recordedCmd{name: name, args: argsCopy, env: envCopy, cwd: cwd})
	fn := f.runFn
	f.mu.Unlock()
	if fn != nil {
		return fn(name, argsCopy, envCopy)
	}
	return "", nil
}

func TestDirectModeGA(t *testing.T) {
	const (
		baseDir    = "/workspace/base"
		gaRepoPath = "/workspace/gopath/src/github.com/modular-magician/terraform-provider-google"
		gaLDFlags  = "-ldflags=-X=github.com/hashicorp/terraform-provider-google/version.ProviderVersion=acc"
	)

	newDirectTester := func(t *testing.T, runFn func(string, []string, map[string]string) (string, error)) (*Tester, *fakeExecRunner) {
		t.Helper()
		rnr := newFakeExecRunner(baseDir)
		rnr.runFn = runFn
		vt, err := NewTester(map[string]string{
			"SA_KEY":   "secret-key",
			"VCR_MODE": "RECORDING",
			"VCR_PATH": "/should-be-stripped",
		}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, true)
		if err != nil {
			t.Fatalf("NewTester() error = %v", err)
		}
		vt.SetRepoPath(provider.GA, gaRepoPath)
		return vt, rnr
	}

	t.Run("RunParallel pre-warms, strips VCR env, and UploadLogs skips empty dirs", func(t *testing.T) {
		vt, rnr := newDirectTester(t, func(name string, args []string, env map[string]string) (string, error) {
			if name == "go" && len(args) > 0 && args[0] == "test" {
				for _, a := range args {
					if strings.HasPrefix(a, "-run=") && a != "-run=^$" {
						testName := strings.TrimSuffix(strings.TrimPrefix(a, "-run=^"), "$")
						return fmt.Sprintf("--- PASS: %s (1.00s)\n", testName), nil
					}
				}
			}
			return "", nil
		})

		res, err := vt.RunParallel(RunOptions{
			Mode:    Direct,
			Version: provider.GA,
			TestsByDir: map[string][]string{
				"./google/services/compute": {"TestAccComputeFoo_basic"},
				"./google/services/storage": {"TestAccStorageBar_basic"},
			},
		})
		if err != nil {
			t.Fatalf("RunParallel() error = %v", err)
		}
		if diff := cmp.Diff(Result{PassedTests: []string{"TestAccComputeFoo_basic", "TestAccStorageBar_basic"}}, res); diff != "" {
			t.Errorf("RunParallel() result diff (-want +got):\n%s", diff)
		}

		// 1 pre-warm + 2 parallel jobs (no cross product).
		if len(rnr.cmds) != 3 {
			t.Fatalf("expected 3 go test commands (1 pre-warm + 2 jobs), got %d: %+v", len(rnr.cmds), rnr.cmds)
		}
		warm := rnr.cmds[0]
		wantWarmArgs := []string{"test", "-p", "16", "-run=^$", gaLDFlags, "-vet=off", "./google/services/compute", "./google/services/storage"}
		if diff := cmp.Diff(wantWarmArgs, warm.args); diff != "" {
			t.Errorf("pre-warm args diff (-want +got):\n%s", diff)
		}
		if _, ok := warm.env["VCR_MODE"]; ok {
			t.Errorf("pre-warm should omit VCR_MODE")
		}
		if _, ok := warm.env["VCR_PATH"]; ok {
			t.Errorf("pre-warm should omit VCR_PATH")
		}

		if vt.CassettePath(provider.GA) != "" {
			t.Errorf("expected empty GA cassette path, got %q", vt.CassettePath(provider.GA))
		}
		for dir := range rnr.dirs {
			if strings.Contains(dir, "cassettes") {
				t.Errorf("unexpected cassettes dir created: %s", dir)
			}
		}

		seenPairs := make(map[string]bool)
		for _, c := range rnr.cmds[1:] {
			if c.cwd != gaRepoPath {
				t.Errorf("expected cwd %q, got %q", gaRepoPath, c.cwd)
			}
			if !slices.Contains(c.args, gaLDFlags) || !slices.Contains(c.args, "-p") || !slices.Contains(c.args, directTimeout) {
				t.Errorf("missing expected flags in %v", c.args)
			}
			if _, ok := c.env["VCR_MODE"]; ok {
				t.Errorf("VCR_MODE should be stripped")
			}
			if _, ok := c.env["VCR_PATH"]; ok {
				t.Errorf("VCR_PATH should be stripped")
			}
			if wantMask := filepath.Join(baseDir, "testlogs", "direct", "ga", "%s.log"); c.env["TF_LOG_PATH_MASK"] != wantMask {
				t.Errorf("TF_LOG_PATH_MASK = %q, want %q", c.env["TF_LOG_PATH_MASK"], wantMask)
			}
			for _, a := range c.args {
				if strings.HasPrefix(a, "-run=") {
					seenPairs[c.args[1]+"|"+a] = true
				}
			}
		}
		if !seenPairs["./google/services/compute|-run=^TestAccComputeFoo_basic$"] ||
			!seenPairs["./google/services/storage|-run=^TestAccStorageBar_basic$"] {
			t.Errorf("unexpected dir/test pairs: %v", seenPairs)
		}

		// UploadLogs skips empty testlogs/direct/ga/ dir.
		rnr.cmds = nil
		if err := vt.UploadLogs(UploadLogsOptions{Head: "auto-pr-42", BuildID: "build-99", Parallel: true, Mode: Direct, Version: provider.GA}); err != nil {
			t.Fatalf("UploadLogs() error = %v", err)
		}
		if len(rnr.cmds) != 2 {
			t.Fatalf("expected 2 gcloud commands when logPath is empty, got %d: %+v", len(rnr.cmds), rnr.cmds)
		}

		// Once a debug log exists in logPath, all 3 uploads run.
		_ = rnr.WriteFile(filepath.Join(vt.LogPath(Direct, provider.GA), "TestAccComputeFoo_basic.log"), "debug")
		rnr.cmds = nil
		if err := vt.UploadLogs(UploadLogsOptions{Head: "auto-pr-42", BuildID: "build-99", Parallel: true, Mode: Direct, Version: provider.GA}); err != nil {
			t.Fatalf("UploadLogs() error = %v", err)
		}
		wantDests := []string{
			"gs://ci-vcr-logs/ga/refs/heads/auto-pr-42/artifacts/build-99/build-log/direct_test.log",
			"gs://ci-vcr-logs/ga/refs/heads/auto-pr-42/artifacts/build-99/build-log/direct_build/",
			"gs://ci-vcr-logs/ga/refs/heads/auto-pr-42/artifacts/build-99/direct/",
		}
		if len(rnr.cmds) != len(wantDests) {
			t.Fatalf("expected %d gcloud commands, got %d", len(wantDests), len(rnr.cmds))
		}
		for i, want := range wantDests {
			if got := rnr.cmds[i].args[len(rnr.cmds[i].args)-1]; got != want {
				t.Errorf("upload %d dest = %q, want %q", i, got, want)
			}
		}
	})

	t.Run("Run omits VCR env and uses GA ldflags", func(t *testing.T) {
		vt, rnr := newDirectTester(t, func(string, []string, map[string]string) (string, error) {
			return "--- PASS: TestAccComputeFoo_basic (1.00s)\n", nil
		})
		res, err := vt.Run(RunOptions{Mode: Direct, Version: provider.GA, TestDirs: []string{"./google/services/compute"}})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if diff := cmp.Diff(Result{PassedTests: []string{"TestAccComputeFoo_basic"}}, res); diff != "" {
			t.Errorf("Run() diff (-want +got):\n%s", diff)
		}
		c := rnr.cmds[0]
		if _, ok := c.env["VCR_MODE"]; ok {
			t.Errorf("VCR_MODE should not be set")
		}
		if _, ok := c.env["VCR_PATH"]; ok {
			t.Errorf("VCR_PATH should not be set")
		}
		if !slices.Contains(c.args, gaLDFlags) || !slices.Contains(c.args, directTimeout) {
			t.Errorf("missing expected GA flags in %v", c.args)
		}
	})

	t.Run("RunParallel pre-warm fails fast and writes stderr to direct_test.log", func(t *testing.T) {
		vt, rnr := newDirectTester(t, func(name string, args []string, env map[string]string) (string, error) {
			stdout := "FAIL\tgithub.com/hashicorp/terraform-provider-google/google/services/compute [setup failed]\n"
			return stdout, fmt.Errorf("error running go: exit status 1\nstdout:\n%sstderr:\n./foo_test.go:1:1: expected 'package'\n", stdout)
		})
		res, err := vt.RunParallel(RunOptions{
			Mode:    Direct,
			Version: provider.GA,
			TestsByDir: map[string][]string{
				"./google/services/compute": {"TestAccComputeFoo_a", "TestAccComputeFoo_b"},
			},
		})
		if err == nil {
			t.Fatalf("expected error on pre-warm failure")
		}
		if len(rnr.cmds) != 1 {
			t.Fatalf("expected pre-warm fail-fast (1 command), got %d", len(rnr.cmds))
		}
		if diff := cmp.Diff(Result{BuildFailures: []string{"compute"}}, res); diff != "" {
			t.Errorf("result diff (-want +got):\n%s", diff)
		}
		logContent, _ := rnr.ReadFile(filepath.Join(baseDir, "testlogs", "direct_test.log"))
		if !strings.Contains(logContent, "expected 'package'") {
			t.Errorf("direct_test.log missing stderr details: %q", logContent)
		}
		if rnr.GetCWD() != baseDir {
			t.Errorf("cwd not popped after pre-warm failure: got %q, want %q", rnr.GetCWD(), baseDir)
		}
	})

	t.Run("RunParallel preserves stderr, newline-joins outputs, and guards concurrent log writes", func(t *testing.T) {
		vt, rnr := newDirectTester(t, func(name string, args []string, env map[string]string) (string, error) {
			if slices.Contains(args, "-run=^$") {
				return "", nil
			}
			// Return stdout without trailing newline and an error whose message omits stdout (mock style).
			if args[1] == "./google/services/compute" {
				return "--- FAIL: TestAccShared (1.00s)", errors.New("stderr: compiler detail compute")
			}
			return "--- PASS: TestAccOther (1.00s)", nil
		})
		res, err := vt.RunParallel(RunOptions{
			Mode:     Direct,
			Version:  provider.GA,
			TestDirs: []string{"./google/services/compute", "./google/services/storage"},
			Tests:    []string{"TestAccShared"},
		})
		if err == nil {
			t.Fatalf("expected error from failing job")
		}
		wantRes := Result{
			FailedTests: []string{"TestAccShared"},
			PassedTests: []string{"TestAccOther"},
		}
		if diff := cmp.Diff(wantRes, res); diff != "" {
			t.Errorf("result diff (-want +got):\n%s", diff)
		}
		combinedLog, _ := rnr.ReadFile(filepath.Join(baseDir, "testlogs", "direct_test.log"))
		if !strings.Contains(combinedLog, "stderr: compiler detail compute") {
			t.Errorf("direct_test.log missing stderr: %q", combinedLog)
		}
		perTestLog, _ := rnr.ReadFile(filepath.Join(baseDir, "testlogs", "direct_build", "TestAccShared_direct_test.log"))
		if !strings.Contains(perTestLog, "stderr: compiler detail compute") || !strings.Contains(perTestLog, "TestAccOther") {
			t.Errorf("per-test log missing concurrent writes: %q", perTestLog)
		}
	})
}
