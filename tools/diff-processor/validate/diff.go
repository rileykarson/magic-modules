package validate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// BackendRequest describes one provider version (ga or beta) ready for diffing.
type BackendRequest struct {
	Version         string
	RepoRoot        string
	RunDir          string
	OldDir          string
	NewDir          string
	ChangedServices []string
	SchemaChanged   bool
	Exhaustive      bool
	Serial          bool
}

// TreeDiff summarizes differences between generated old and new provider trees.
type TreeDiff struct {
	Equal           bool
	SchemaChanged   bool
	ChangedServices []string
}

// CheckResult holds the outcome of a single diff-processor check.
type CheckResult struct {
	Name    string          `json:"name"`
	Status  string          `json:"status"` // "pass", "fail", "error"
	RawJSON json.RawMessage `json:"findings,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// VersionResult aggregates check results for one provider version (ga or beta).
type VersionResult struct {
	Version         string        `json:"version"`
	SkippedNoDiff   bool          `json:"skipped_no_diff"`
	ChangedServices []string      `json:"changed_services,omitempty"`
	Checks          []CheckResult `json:"checks,omitempty"`
	Error           string        `json:"error,omitempty"`
}

// OK reports whether this version passed all checks without error.
func (v VersionResult) OK() bool {
	if v.Error != "" {
		return false
	}
	for _, c := range v.Checks {
		if c.Status != "pass" {
			return false
		}
	}
	return true
}

// Report is the top-level structured result emitted by the validator CLI.
type Report struct {
	BaseRef    string          `json:"base_ref"`
	Exhaustive bool            `json:"exhaustive"`
	Passed     bool            `json:"passed"`
	Versions   []VersionResult `json:"versions"`
}

// DiffBackend runs all 5 validation checks against generated old/new provider trees.
type DiffBackend interface {
	Run(ctx context.Context, req BackendRequest) (VersionResult, error)
}

// ProviderNaming returns the canonical repo directory name and Go package dir for a version.
func ProviderNaming(version string) (repoName, pkgDir string) {
	if version == "ga" {
		return "terraform-provider-google", "google"
	}
	return "terraform-provider-google-beta", "google-beta"
}

// AllCleanChecks returns passing CheckResult entries for all 5 validation checks.
func AllCleanChecks() []CheckResult {
	names := []string{
		"breaking-changes",
		"detect-missing-tests",
		"detect-unreadable-tests",
		"detect-missing-docs",
		"detect-missing-identity",
	}
	out := make([]CheckResult, len(names))
	for i, n := range names {
		out[i] = CheckResult{Name: n, Status: "pass"}
	}
	return out
}

// DiffTrees compares two generated provider trees byte-for-byte across all files
// (including docs, non-service packages, additions, and deletions) and returns
// equality, whether any schema-affecting (non-website, non-*_test.go) files
// changed, and the sorted list of changed service names.
func DiffTrees(oldDir, newDir, pkgDir string) (TreeDiff, error) {
	oldFiles, err := indexTree(oldDir)
	if err != nil {
		return TreeDiff{}, err
	}
	newFiles, err := indexTree(newDir)
	if err != nil {
		return TreeDiff{}, err
	}

	res := TreeDiff{Equal: true}
	changedSvc := make(map[string]struct{})
	svcPrefix := pkgDir + "/services/"
	markDiff := func(rel string) {
		res.Equal = false
		if !strings.HasPrefix(rel, "website/") && !strings.HasSuffix(rel, "_test.go") {
			res.SchemaChanged = true
		}
		if strings.HasPrefix(rel, svcPrefix) {
			if svc, _, ok := strings.Cut(strings.TrimPrefix(rel, svcPrefix), "/"); ok && svc != "" {
				changedSvc[svc] = struct{}{}
			}
		}
	}

	for rel, oldEntry := range oldFiles {
		newEntry, ok := newFiles[rel]
		if !ok {
			markDiff(rel)
			continue
		}
		same, err := entriesEqual(filepath.Join(oldDir, filepath.FromSlash(rel)), oldEntry, filepath.Join(newDir, filepath.FromSlash(rel)), newEntry)
		if err != nil {
			return TreeDiff{}, err
		}
		if !same {
			markDiff(rel)
		}
	}
	for rel := range newFiles {
		if _, ok := oldFiles[rel]; !ok {
			markDiff(rel)
		}
	}

	res.ChangedServices = make([]string, 0, len(changedSvc))
	for svc := range changedSvc {
		res.ChangedServices = append(res.ChangedServices, svc)
	}
	sort.Strings(res.ChangedServices)
	return res, nil
}

type indexedEntry struct {
	size    int64
	symlink bool
}

func indexTree(root string) (map[string]indexedEntry, error) {
	if st, err := os.Stat(root); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	files := make(map[string]indexedEntry)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = indexedEntry{
			size:    info.Size(),
			symlink: info.Mode()&os.ModeSymlink != 0,
		}
		return nil
	})
	return files, err
}

func entriesEqual(p1 string, e1 indexedEntry, p2 string, e2 indexedEntry) (bool, error) {
	if e1.symlink != e2.symlink {
		return false, nil
	}
	if e1.symlink {
		l1, err := os.Readlink(p1)
		if err != nil {
			return false, err
		}
		l2, err := os.Readlink(p2)
		if err != nil {
			return false, err
		}
		return l1 == l2, nil
	}
	if e1.size != e2.size {
		return false, nil
	}
	b1, err := os.ReadFile(p1)
	if err != nil {
		return false, err
	}
	b2, err := os.ReadFile(p2)
	if err != nil {
		return false, err
	}
	return bytes.Equal(b1, b2), nil
}

// NewCommand constructs an exec.Cmd in its own process group so context cancellation
// cleanly terminates child process trees (e.g., go build compiler workers).
func NewCommand(ctx context.Context, dir string, extraEnv []string, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// RunCmd executes a command with process-group cancellation and returns stdout and stderr.
func RunCmd(ctx context.Context, dir string, extraEnv []string, name string, args ...string) ([]byte, []byte, error) {
	cmd := NewCommand(ctx, dir, extraEnv, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}
