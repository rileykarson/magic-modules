package vcr

import (
	"fmt"
	"magician/provider"
	"os"
	"path/filepath"
	"slices"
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
	return &fakeExecRunner{
		cwd:   cwd,
		files: make(map[string]string),
		dirs:  make(map[string]bool),
	}
}

func (f *fakeExecRunner) abs(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(f.cwd, p)
}

func (f *fakeExecRunner) GetCWD() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cwd
}

func (f *fakeExecRunner) Copy(src, dest string) error { return nil }

func (f *fakeExecRunner) Mkdir(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirs[f.abs(path)] = true
	return nil
}

func (f *fakeExecRunner) RemoveAll(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.dirs, f.abs(path))
	return nil
}

func (f *fakeExecRunner) PushDir(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirStack = append(f.dirStack, f.cwd)
	f.cwd = f.abs(path)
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
	v, ok := f.files[f.abs(name)]
	if !ok {
		return "", os.ErrNotExist
	}
	return v, nil
}

func (f *fakeExecRunner) WriteFile(name, data string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[f.abs(name)] = data
	return nil
}

func (f *fakeExecRunner) Walk(root string, fn filepath.WalkFunc) error { return nil }

func (f *fakeExecRunner) Run(name string, args []string, env map[string]string) (string, error) {
	envCopy := make(map[string]string, len(env))
	for k, v := range env {
		envCopy[k] = v
	}
	argsCopy := append([]string(nil), args...)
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

func (f *fakeExecRunner) MustRun(name string, args []string, env map[string]string) string {
	out, err := f.Run(name, args, env)
	if err != nil {
		panic(err)
	}
	return out
}

func TestRunParallel_DirectModeGA(t *testing.T) {
	baseDir := "/workspace/base"
	rnr := newFakeExecRunner(baseDir)
	rnr.runFn = func(name string, args []string, env map[string]string) (string, error) {
		if name == "go" && len(args) > 0 && args[0] == "test" {
			for _, a := range args {
				if strings.HasPrefix(a, "-run=") {
					testName := strings.TrimSuffix(strings.TrimPrefix(a, "-run="), "$")
					return fmt.Sprintf("--- PASS: %s (1.00s)\n", testName), nil
				}
			}
		}
		return "", nil
	}

	vt, err := NewTester(map[string]string{
		"SA_KEY":   "secret-key",
		"VCR_MODE": "RECORDING",
		"VCR_PATH": "/should-be-stripped",
	}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, true)
	if err != nil {
		t.Fatalf("NewTester() error = %v", err)
	}
	gaRepoPath := "/workspace/gopath/src/github.com/modular-magician/terraform-provider-google"
	vt.SetRepoPath(provider.GA, gaRepoPath)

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

	wantRes := Result{
		PassedTests: []string{"TestAccComputeFoo_basic", "TestAccStorageBar_basic"},
	}
	if diff := cmp.Diff(wantRes, res); diff != "" {
		t.Errorf("RunParallel() result diff (-want +got):\n%s", diff)
	}

	// Only 2 go test invocations (1 per dir/test pair, no cross product).
	if len(rnr.cmds) != 2 {
		t.Fatalf("expected 2 go test commands, got %d: %+v", len(rnr.cmds), rnr.cmds)
	}

	// Verify cassettes dir was never created or recorded.
	if vt.CassettePath(provider.GA) != "" {
		t.Errorf("expected empty GA cassette path in Direct mode, got %q", vt.CassettePath(provider.GA))
	}
	for dir := range rnr.dirs {
		if strings.Contains(dir, "cassettes") {
			t.Errorf("unexpected cassettes directory created in Direct mode: %s", dir)
		}
	}

	seenPairs := make(map[string]bool)
	for _, c := range rnr.cmds {
		if c.name != "go" {
			t.Errorf("unexpected command %q", c.name)
		}
		if c.cwd != gaRepoPath {
			t.Errorf("expected cwd %q, got %q", gaRepoPath, c.cwd)
		}
		if !slices.Contains(c.args, "-ldflags=-X=github.com/hashicorp/terraform-provider-google/version.ProviderVersion=acc") {
			t.Errorf("expected GA ldflags in args %v", c.args)
		}
		if _, ok := c.env["VCR_MODE"]; ok {
			t.Errorf("VCR_MODE should not be set in Direct mode, got %q", c.env["VCR_MODE"])
		}
		if _, ok := c.env["VCR_PATH"]; ok {
			t.Errorf("VCR_PATH should not be set in Direct mode, got %q", c.env["VCR_PATH"])
		}
		if c.env["TF_ACC"] != "1" {
			t.Errorf("expected TF_ACC=1, got %q", c.env["TF_ACC"])
		}
		if wantMask := filepath.Join(baseDir, "testlogs", "direct", "ga", "%s.log"); c.env["TF_LOG_PATH_MASK"] != wantMask {
			t.Errorf("expected TF_LOG_PATH_MASK=%q, got %q", wantMask, c.env["TF_LOG_PATH_MASK"])
		}
		// args[1] is testDir, args[5] is -run=<test>$
		seenPairs[c.args[1]+"|"+c.args[5]] = true
	}
	if !seenPairs["./google/services/compute|-run=TestAccComputeFoo_basic$"] ||
		!seenPairs["./google/services/storage|-run=TestAccStorageBar_basic$"] {
		t.Errorf("unexpected dir/test pairs: %v", seenPairs)
	}

	// Verify UploadLogs uses ga/direct paths.
	rnr.cmds = nil
	if err := vt.UploadLogs(UploadLogsOptions{
		Head:     "auto-pr-42",
		BuildID:  "build-99",
		Parallel: true,
		Mode:     Direct,
		Version:  provider.GA,
	}); err != nil {
		t.Fatalf("UploadLogs() error = %v", err)
	}
	if len(rnr.cmds) != 3 {
		t.Fatalf("expected 3 gcloud storage cp commands, got %d: %+v", len(rnr.cmds), rnr.cmds)
	}
	wantDests := []string{
		"gs://ci-vcr-logs/ga/refs/heads/auto-pr-42/artifacts/build-99/build-log/direct_test.log",
		"gs://ci-vcr-logs/ga/refs/heads/auto-pr-42/artifacts/build-99/build-log/direct_build/",
		"gs://ci-vcr-logs/ga/refs/heads/auto-pr-42/artifacts/build-99/direct/",
	}
	for i, want := range wantDests {
		gotArgs := rnr.cmds[i].args
		if gotDest := gotArgs[len(gotArgs)-1]; gotDest != want {
			t.Errorf("upload %d dest = %q, want %q", i, gotDest, want)
		}
	}
}

func TestRun_DirectModeOmitsVCREnv(t *testing.T) {
	baseDir := "/workspace/base"
	rnr := newFakeExecRunner(baseDir)
	rnr.runFn = func(name string, args []string, env map[string]string) (string, error) {
		return "--- PASS: TestAccComputeFoo_basic (1.00s)\n", nil
	}

	vt, err := NewTester(map[string]string{
		"SA_KEY":   "secret-key",
		"VCR_MODE": "REPLAYING",
		"VCR_PATH": "/should-be-stripped",
	}, "ci-vcr-cassettes", "ci-vcr-logs", rnr, false)
	if err != nil {
		t.Fatalf("NewTester() error = %v", err)
	}
	gaRepoPath := "/workspace/gopath/src/github.com/modular-magician/terraform-provider-google"
	vt.SetRepoPath(provider.GA, gaRepoPath)

	res, err := vt.Run(RunOptions{
		Mode:     Direct,
		Version:  provider.GA,
		TestDirs: []string{"./google/services/compute"},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if diff := cmp.Diff(Result{PassedTests: []string{"TestAccComputeFoo_basic"}}, res); diff != "" {
		t.Errorf("Run() result diff (-want +got):\n%s", diff)
	}
	if len(rnr.cmds) != 1 {
		t.Fatalf("expected 1 go test command, got %d", len(rnr.cmds))
	}
	c := rnr.cmds[0]
	if _, ok := c.env["VCR_MODE"]; ok {
		t.Errorf("VCR_MODE should not be set in Direct mode")
	}
	if _, ok := c.env["VCR_PATH"]; ok {
		t.Errorf("VCR_PATH should not be set in Direct mode")
	}
	if !slices.Contains(c.args, "-ldflags=-X=github.com/hashicorp/terraform-provider-google/version.ProviderVersion=acc") {
		t.Errorf("expected GA ldflags in args %v", c.args)
	}
}
