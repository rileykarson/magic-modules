package validate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// LegacyDiffBackend adapts the existing tools/diff-processor binary (which compiles
// old and new providers side by side under google/provider/{old,new}) to generated
// empty-dir provider trees without mutating the repository or relying on git/sed.
type LegacyDiffBackend struct {
	siblingsOnce sync.Once
	siblingsErr  error
}

// Run stages an isolated copy of tools/diff-processor, rewrites imports for old/new,
// compiles diff-processor with -trimpath, and runs all 5 checks.
func (b *LegacyDiffBackend) Run(ctx context.Context, req BackendRequest) (VersionResult, error) {
	b.siblingsOnce.Do(func() {
		for _, tool := range []string{"test-reader", "issue-labeler"} {
			src := filepath.Join(req.RepoRoot, "tools", tool)
			dst := filepath.Join(req.RunDir, tool)
			if err := copyDir(src, dst, nil); err != nil {
				b.siblingsErr = fmt.Errorf("copy tools/%s: %w", tool, err)
				return
			}
		}
	})
	if b.siblingsErr != nil {
		return VersionResult{}, b.siblingsErr
	}

	dpDir := filepath.Join(req.RunDir, "diff-processor-"+req.Version)
	skipTop := map[string]bool{"old": true, "new": true, "bin": true, ".git": true}
	if err := copyDir(filepath.Join(req.RepoRoot, "tools", "diff-processor"), dpDir, skipTop); err != nil {
		return VersionResult{}, fmt.Errorf("copy tools/diff-processor: %w", err)
	}

	oldDst, newDst := filepath.Join(dpDir, "old"), filepath.Join(dpDir, "new")
	if err := os.Rename(req.OldDir, oldDst); err != nil {
		return VersionResult{}, fmt.Errorf("stage old provider: %w", err)
	}
	if err := os.Rename(req.NewDir, newDst); err != nil {
		return VersionResult{}, fmt.Errorf("stage new provider: %w", err)
	}

	repoName, pkgDir := ProviderNaming(req.Version)
	realPkg := "github.com/hashicorp/" + repoName

	var rwWG sync.WaitGroup
	var oldErr, newErr error
	rwWG.Add(2)
	go func() {
		defer rwWG.Done()
		oldErr = RewriteProviderTree(oldDst, realPkg, pkgDir, "google/provider/old")
	}()
	go func() {
		defer rwWG.Done()
		newErr = RewriteProviderTree(newDst, realPkg, pkgDir, "google/provider/new")
	}()
	rwWG.Wait()
	if oldErr != nil {
		return VersionResult{}, fmt.Errorf("rewrite old provider: %w", oldErr)
	}
	if newErr != nil {
		return VersionResult{}, fmt.Errorf("rewrite new provider: %w", newErr)
	}

	goEnv := []string{"GOWORK=off"}
	if _, stderr, err := RunCmd(ctx, dpDir, goEnv, "go", "mod", "tidy"); err != nil {
		return VersionResult{}, fmt.Errorf("go mod tidy diff-processor: %v\n%s", err, strings.TrimSpace(string(stderr)))
	}

	binPath := filepath.Join(dpDir, "bin", "diff-processor")
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		return VersionResult{}, err
	}
	if _, stderr, err := RunCmd(ctx, dpDir, goEnv, "go", "build", "-trimpath", "-o", binPath, "."); err != nil {
		return VersionResult{}, fmt.Errorf("go build diff-processor: %v\n%s", err, strings.TrimSpace(string(stderr)))
	}

	servicesDir := filepath.Join(newDst, "google", "services")
	missingTestArgs := []string{"detect-missing-tests"}
	if req.Exhaustive {
		missingTestArgs = append(missingTestArgs, "--exhaustive")
	}
	missingTestArgs = append(missingTestArgs, servicesDir)

	specs := []struct {
		name string
		args []string
	}{
		{"breaking-changes", []string{"breaking-changes"}},
		{"detect-missing-tests", missingTestArgs},
		{"detect-unreadable-tests", append([]string{"detect-unreadable-tests", servicesDir}, req.ChangedServices...)},
		{"detect-missing-docs", []string{"detect-missing-docs", newDst}},
		{"detect-missing-identity", []string{"detect-missing-identity", servicesDir}},
	}

	checks := make([]CheckResult, 0, len(specs))
	for _, s := range specs {
		stdout, stderr, err := RunCmd(ctx, dpDir, goEnv, binPath, s.args...)
		if err != nil {
			msg := strings.TrimSpace(string(stdout) + "\n" + string(stderr))
			if msg == "" {
				msg = err.Error()
			}
			checks = append(checks, CheckResult{Name: s.name, Status: "error", Error: fmt.Sprintf("%v: %s", err, msg)})
			continue
		}
		checks = append(checks, ClassifyCheck(s.name, stdout))
	}

	return VersionResult{Version: req.Version, ChangedServices: req.ChangedServices, Checks: checks}, nil
}

// RewriteProviderTree renames google-beta to google when needed and rewrites
// go.mod and Go import paths from realPkg to fakePkg for side-by-side compilation.
func RewriteProviderTree(dir, realPkg, realFolder, fakePkg string) error {
	if realFolder != "google" {
		src := filepath.Join(dir, realFolder)
		if st, err := os.Stat(src); err == nil && st.IsDir() {
			if err := os.Rename(src, filepath.Join(dir, "google")); err != nil {
				return err
			}
		}
	}

	goModPath := filepath.Join(dir, "go.mod")
	modData, err := os.ReadFile(goModPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", goModPath, err)
	}
	if err := os.WriteFile(goModPath, bytes.ReplaceAll(modData, []byte(realPkg), []byte(fakePkg)), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", goModPath, err)
	}

	var goFiles []string
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".go") {
			goFiles = append(goFiles, path)
		}
		return nil
	})
	if err != nil {
		return err
	}

	oldImport, newImport := []byte(realPkg+"/"+realFolder), []byte(fakePkg+"/google")
	oldVer, newVer := []byte(`"`+realPkg+`/version"`), []byte(`"`+fakePkg+`/version"`)

	workers := min(max(runtime.GOMAXPROCS(0), 1), 8)
	jobs := make(chan string, len(goFiles))
	for _, f := range goFiles {
		jobs <- f
	}
	close(jobs)

	var (
		wg       sync.WaitGroup
		firstErr error
		errOnce  sync.Once
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for path := range jobs {
				data, err := os.ReadFile(path)
				if err != nil {
					errOnce.Do(func() { firstErr = err })
					return
				}
				changed := false
				if bytes.Contains(data, oldImport) {
					data = bytes.ReplaceAll(data, oldImport, newImport)
					changed = true
				}
				if bytes.Contains(data, oldVer) {
					data = bytes.ReplaceAll(data, oldVer, newVer)
					changed = true
				}
				if changed {
					if err := os.WriteFile(path, data, 0o644); err != nil {
						errOnce.Do(func() { firstErr = err })
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	return firstErr
}

// ClassifyCheck strictly parses a diff-processor subcommand's JSON output into
// "pass", "fail", or "error" (treating empty or malformed JSON as an error).
func ClassifyCheck(name string, stdout []byte) CheckResult {
	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) == 0 {
		return CheckResult{Name: name, Status: "error", Error: "empty JSON output from diff-processor"}
	}

	hasFindings := false
	var parseErr error
	switch name {
	case "breaking-changes":
		var items []json.RawMessage
		if parseErr = json.Unmarshal(trimmed, &items); parseErr == nil {
			hasFindings = len(items) > 0
		}
	case "detect-missing-tests", "detect-missing-identity":
		var m map[string]json.RawMessage
		if parseErr = json.Unmarshal(trimmed, &m); parseErr == nil {
			hasFindings = len(m) > 0
		}
	case "detect-unreadable-tests":
		var r struct {
			NewUnreadableTests   map[string]json.RawMessage `json:"NewUnreadableTests"`
			StaleUnreadableTests []json.RawMessage          `json:"StaleUnreadableTests"`
		}
		if parseErr = json.Unmarshal(trimmed, &r); parseErr == nil {
			hasFindings = len(r.NewUnreadableTests) > 0 || len(r.StaleUnreadableTests) > 0
		}
	case "detect-missing-docs":
		var s struct {
			Resource   []json.RawMessage `json:"Resource"`
			DataSource []json.RawMessage `json:"DataSource"`
		}
		if parseErr = json.Unmarshal(trimmed, &s); parseErr == nil {
			hasFindings = len(s.Resource) > 0 || len(s.DataSource) > 0
		}
	default:
		return CheckResult{Name: name, Status: "error", Error: fmt.Sprintf("unknown check %q", name)}
	}

	if parseErr != nil {
		return CheckResult{Name: name, Status: "error", Error: fmt.Sprintf("invalid JSON output: %v (raw: %q)", parseErr, string(trimmed))}
	}
	if hasFindings {
		return CheckResult{Name: name, Status: "fail", RawJSON: append(json.RawMessage(nil), trimmed...)}
	}
	return CheckResult{Name: name, Status: "pass"}
}

func copyDir(src, dst string, skipTop map[string]bool) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		if skipTop[strings.Split(filepath.ToSlash(rel), "/")[0]] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			linkTarget, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(linkTarget, target)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}
