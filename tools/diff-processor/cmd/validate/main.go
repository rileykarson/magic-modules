package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/GoogleCloudPlatform/magic-modules/tools/diff-processor/validate"
)

const usageText = `Usage: validate [options] [base_ref]

Validate generated provider changes against a base branch or commit, running
all 5 diff-processor checks from CI (.ci/magician/cmd/generate_comment.go)
on both GA and Beta:
  - breaking-changes        (GA and Beta)
  - detect-missing-tests    (GA and Beta)
  - detect-unreadable-tests (GA and Beta)
  - detect-missing-docs     (GA and Beta)
  - detect-missing-identity (GA and Beta)

Options:
  --exhaustive       Pass --exhaustive to detect-missing-tests to verify SET,
                     MODIFY, and UNSET transitions at every nesting level.
  --json             Emit a structured JSON report to stdout.
  --repo-root DIR    Path to the magic-modules repository root.
  -h, --help         Show this help message and exit.

Environment:
  KEEP=1             Preserve the temporary scratch directory on exit.
  VPC_SERIAL=1       Run GA and Beta sequentially instead of in parallel.
  VPC_TMP_DIR=DIR    Override parent directory for temporary scratch files.

Arguments:
  base_ref           Git ref to compare against (default: merge base with
                     upstream/main, origin/main, or main).
`

type options struct {
	repoRoot   string
	baseRef    string
	exhaustive bool
	jsonOutput bool
	keep       bool
	serial     bool
	tmpDir     string
	showHelp   bool
}

func main() {
	opts, err := parseArgs(os.Args[1:], os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n\n%s", err, usageText)
		os.Exit(1)
	}
	if opts.showHelp {
		fmt.Print(usageText)
		os.Exit(0)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	report, err := run(ctx, opts, os.Stderr, &validate.ExternalSchemaDiffBackend{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if opts.jsonOutput {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintf(os.Stderr, "Error encoding JSON report: %v\n", err)
			os.Exit(1)
		}
	} else {
		printHumanReport(os.Stdout, report)
	}

	if !report.Passed {
		os.Exit(1)
	}
}

func parseArgs(args []string, getenv func(string) string) (options, error) {
	opts := options{
		keep:   getenv("KEEP") == "1",
		serial: getenv("VPC_SERIAL") == "1",
		tmpDir: getenv("VPC_TMP_DIR"),
	}
	if opts.tmpDir == "" {
		opts.tmpDir = getenv("TMPDIR")
	}

	positionalOnly := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !positionalOnly {
			switch {
			case arg == "--":
				positionalOnly = true
				continue
			case arg == "-h" || arg == "--help":
				opts.showHelp = true
				return opts, nil
			case arg == "--exhaustive":
				opts.exhaustive = true
				continue
			case arg == "--json":
				opts.jsonOutput = true
				continue
			case arg == "--repo-root":
				if i+1 >= len(args) {
					return opts, errors.New("--repo-root requires a value")
				}
				i++
				opts.repoRoot = args[i]
				continue
			case strings.HasPrefix(arg, "--repo-root="):
				opts.repoRoot = strings.TrimPrefix(arg, "--repo-root=")
				continue
			case strings.HasPrefix(arg, "-"):
				return opts, fmt.Errorf("unknown option: %s", arg)
			}
		}
		if opts.baseRef != "" {
			return opts, fmt.Errorf("unexpected extra argument: %s", arg)
		}
		opts.baseRef = arg
	}
	return opts, nil
}

func run(ctx context.Context, opts options, logW io.Writer, backend validate.DiffBackend) (validate.Report, error) {
	repoRoot, err := resolveRepoRoot(ctx, opts.repoRoot)
	if err != nil {
		return validate.Report{}, err
	}
	baseRef, err := resolveBaseRef(ctx, repoRoot, opts.baseRef)
	if err != nil {
		return validate.Report{}, err
	}

	logf(logW, "=== Magic Modules Provider Change Validator ===\n")
	logf(logW, "Comparing current changes against base ref: %s\n", baseRef)
	if opts.exhaustive {
		logf(logW, "Missing tests mode: --exhaustive\n")
	}

	versions := []string{"ga", "beta"}
	anyChanged, compilerChanged, err := mmv1DiffStatus(ctx, repoRoot, baseRef)
	if err != nil {
		return validate.Report{}, err
	}
	if !anyChanged {
		logf(logW, "No changes under mmv1/ relative to %s; skipping generation and diff-processor.\n", baseRef)
		skipped := make([]validate.VersionResult, len(versions))
		for i, v := range versions {
			skipped[i] = validate.VersionResult{Version: v, SkippedNoDiff: true, Checks: validate.AllCleanChecks()}
		}
		return validate.Report{BaseRef: baseRef, Exhaustive: opts.exhaustive, Passed: true, Versions: skipped}, nil
	}

	tmpParent := opts.tmpDir
	createdScratchParent := false
	if tmpParent == "" {
		tmpParent = filepath.Join(repoRoot, "scratch")
		if _, statErr := os.Stat(tmpParent); os.IsNotExist(statErr) {
			createdScratchParent = true
		}
	}
	if err := os.MkdirAll(tmpParent, 0o755); err != nil {
		return validate.Report{}, fmt.Errorf("create temp parent %s: %w", tmpParent, err)
	}
	runDir, err := os.MkdirTemp(tmpParent, "validate-*")
	if err != nil {
		return validate.Report{}, fmt.Errorf("create scratch dir: %w", err)
	}
	defer func() {
		if opts.keep {
			logf(logW, "Preserving scratch directory (KEEP=1): %s\n", runDir)
			return
		}
		_ = os.RemoveAll(runDir)
		if createdScratchParent {
			_ = os.Remove(tmpParent)
		}
	}()

	baseExportDir := filepath.Join(runDir, "base")
	baseMMv1Dir := filepath.Join(baseExportDir, "mmv1")
	newMMv1Dir := filepath.Join(repoRoot, "mmv1")
	newMMv1Bin := filepath.Join(runDir, "bin", "mmv1")
	oldMMv1Bin := newMMv1Bin

	logf(logW, "Building mmv1 binary and exporting base mmv1 (%s)...\n", baseRef)
	var prepWG sync.WaitGroup
	var exportErr, buildNewErr error
	prepWG.Add(2)
	go func() {
		defer prepWG.Done()
		exportErr = exportBaseMMv1(ctx, repoRoot, baseRef, baseExportDir)
	}()
	go func() {
		defer prepWG.Done()
		buildNewErr = buildMMv1(ctx, newMMv1Dir, newMMv1Bin)
	}()
	prepWG.Wait()
	if exportErr != nil {
		return validate.Report{}, exportErr
	}
	if buildNewErr != nil {
		return validate.Report{}, buildNewErr
	}

	if compilerChanged {
		logf(logW, "Detected mmv1 generator Go changes; building base mmv1 binary...\n")
		oldMMv1Bin = filepath.Join(runDir, "bin", "mmv1-base")
		if err := buildMMv1(ctx, baseMMv1Dir, oldMMv1Bin); err != nil {
			return validate.Report{}, fmt.Errorf("build base mmv1: %w", err)
		}
	}

	results := runVersions(ctx, versions, opts.serial, func(ctx context.Context, version string) validate.VersionResult {
		return validateVersion(ctx, version, repoRoot, runDir, oldMMv1Bin, newMMv1Bin, baseMMv1Dir, newMMv1Dir, opts.exhaustive, opts.serial, backend, logW)
	})

	report := validate.Report{BaseRef: baseRef, Exhaustive: opts.exhaustive, Passed: true, Versions: results}
	for _, vr := range results {
		if !vr.OK() {
			report.Passed = false
		}
	}
	return report, nil
}

func runVersions(ctx context.Context, versions []string, serial bool, fn func(context.Context, string) validate.VersionResult) []validate.VersionResult {
	results := make([]validate.VersionResult, len(versions))
	if serial {
		for i, v := range versions {
			results[i] = fn(ctx, v)
		}
		return results
	}
	var wg sync.WaitGroup
	for i, v := range versions {
		wg.Add(1)
		go func(idx int, ver string) {
			defer wg.Done()
			results[idx] = fn(ctx, ver)
		}(i, v)
	}
	wg.Wait()
	return results
}

func validateVersion(
	ctx context.Context,
	version, repoRoot, runDir, oldMMv1Bin, newMMv1Bin, baseMMv1Dir, newMMv1Dir string,
	exhaustive, serial bool,
	backend validate.DiffBackend,
	logW io.Writer,
) validate.VersionResult {
	tag := strings.ToUpper(version)
	repoName, pkgDir := validate.ProviderNaming(version)
	oldDir := filepath.Join(runDir, "gen-"+version, "old", repoName)
	newDir := filepath.Join(runDir, "gen-"+version, "new", repoName)

	logf(logW, "[%s] Generating base and current provider trees...\n", tag)
	var oldErr, newErr error
	if serial {
		oldErr = generateProvider(ctx, oldMMv1Bin, baseMMv1Dir, version, oldDir)
		if oldErr == nil {
			newErr = generateProvider(ctx, newMMv1Bin, newMMv1Dir, version, newDir)
		}
	} else {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			oldErr = generateProvider(ctx, oldMMv1Bin, baseMMv1Dir, version, oldDir)
		}()
		go func() {
			defer wg.Done()
			newErr = generateProvider(ctx, newMMv1Bin, newMMv1Dir, version, newDir)
		}()
		wg.Wait()
	}
	if oldErr != nil {
		return validate.VersionResult{Version: version, Error: fmt.Sprintf("generate base %s provider: %v", version, oldErr)}
	}
	if newErr != nil {
		return validate.VersionResult{Version: version, Error: fmt.Sprintf("generate current %s provider: %v", version, newErr)}
	}

	td, err := validate.DiffTrees(oldDir, newDir, pkgDir)
	if err != nil {
		return validate.VersionResult{Version: version, Error: fmt.Sprintf("diff generated %s trees: %v", version, err)}
	}
	if td.Equal || (!td.SchemaChanged && len(td.ChangedServices) == 0) {
		logf(logW, "[%s] No schema or service test diff detected; skipping checks.\n", tag)
		return validate.VersionResult{Version: version, SkippedNoDiff: true, Checks: validate.AllCleanChecks()}
	}

	logf(logW, "[%s] Running diff-processor checks (changed services: %s, schema changed: %v)...\n", tag, formatServices(td.ChangedServices), td.SchemaChanged)
	res, err := backend.Run(ctx, validate.BackendRequest{
		Version:         version,
		RepoRoot:        repoRoot,
		RunDir:          runDir,
		OldDir:          oldDir,
		NewDir:          newDir,
		ChangedServices: td.ChangedServices,
		SchemaChanged:   td.SchemaChanged,
		Exhaustive:      exhaustive,
		Serial:          serial,
	})
	if err != nil {
		return validate.VersionResult{Version: version, ChangedServices: td.ChangedServices, Error: err.Error()}
	}
	res.Version = version
	res.ChangedServices = td.ChangedServices
	return res
}

func resolveRepoRoot(ctx context.Context, explicit string) (string, error) {
	root := explicit
	if root == "" {
		out, _, err := validate.RunCmd(ctx, "", nil, "git", "rev-parse", "--show-toplevel")
		if err != nil {
			return "", fmt.Errorf("detect magic-modules repo root: %w", err)
		}
		root = strings.TrimSpace(string(out))
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve repo root: %w", err)
	}
	for _, sub := range []string{"mmv1", filepath.Join("tools", "diff-processor")} {
		if st, err := os.Stat(filepath.Join(abs, sub)); err != nil || !st.IsDir() {
			return "", fmt.Errorf("%s is not a magic-modules repository root (missing %s)", abs, sub)
		}
	}
	return abs, nil
}

func resolveBaseRef(ctx context.Context, repoRoot, explicit string) (string, error) {
	ref := explicit
	if ref == "" {
		for _, candidate := range []string{"upstream/main", "origin/main", "main"} {
			out, _, err := validate.RunCmd(ctx, repoRoot, nil, "git", "merge-base", "HEAD", candidate)
			if err == nil && strings.TrimSpace(string(out)) != "" {
				ref = strings.TrimSpace(string(out))
				break
			}
		}
		if ref == "" {
			ref = "main"
		}
	}
	if _, stderr, err := validate.RunCmd(ctx, repoRoot, nil, "git", "rev-parse", "--verify", ref+"^{commit}"); err != nil {
		return "", fmt.Errorf("invalid base ref %q: %s", ref, strings.TrimSpace(string(stderr)))
	}
	return ref, nil
}

func mmv1DiffStatus(ctx context.Context, repoRoot, baseRef string) (anyChanged, compilerChanged bool, err error) {
	tracked, stderr, err := validate.RunCmd(ctx, repoRoot, nil, "git", "diff", "--name-only", baseRef, "--", "mmv1")
	if err != nil {
		return false, false, fmt.Errorf("check mmv1 diff against %s: %s", baseRef, strings.TrimSpace(string(stderr)))
	}
	untracked, stderr, err := validate.RunCmd(ctx, repoRoot, nil, "git", "ls-files", "--others", "--exclude-standard", "--", "mmv1")
	if err != nil {
		return false, false, fmt.Errorf("check untracked mmv1 files: %s", strings.TrimSpace(string(stderr)))
	}
	for _, line := range strings.Split(string(tracked)+"\n"+string(untracked), "\n") {
		f := strings.TrimSpace(line)
		if f == "" {
			continue
		}
		anyChanged = true
		if strings.HasPrefix(f, "mmv1/third_party/") || strings.HasSuffix(f, "_test.go") {
			continue
		}
		if strings.HasSuffix(f, ".go") || f == "mmv1/go.mod" || f == "mmv1/go.sum" {
			compilerChanged = true
		}
	}
	return anyChanged, compilerChanged, nil
}

func exportBaseMMv1(ctx context.Context, repoRoot, baseRef, destDir string) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	cmd := validate.NewCommand(ctx, repoRoot, nil, "git", "archive", "--format=tar", baseRef, "--", "mmv1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start git archive: %w", err)
	}
	extractErr := extractTar(stdout, destDir)
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()
	if extractErr != nil {
		return fmt.Errorf("extract base mmv1 archive: %w", extractErr)
	}
	if waitErr != nil {
		return fmt.Errorf("git archive %s mmv1: %v (%s)", baseRef, waitErr, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func extractTar(r io.Reader, destDir string) error {
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeXHeader {
			continue
		}
		clean := filepath.Clean(hdr.Name)
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return fmt.Errorf("unsafe archive path %q", hdr.Name)
		}
		target := filepath.Join(destDir, clean)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := fs.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(f, tr)
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		}
	}
}

func buildMMv1(ctx context.Context, mmv1Dir, outBin string) error {
	if err := os.MkdirAll(filepath.Dir(outBin), 0o755); err != nil {
		return err
	}
	_, stderr, err := validate.RunCmd(ctx, mmv1Dir, []string{"GOWORK=off"}, "go", "build", "-trimpath", "-o", outBin, ".")
	if err != nil {
		return fmt.Errorf("go build mmv1: %v\n%s", err, strings.TrimSpace(string(stderr)))
	}
	return nil
}

func generateProvider(ctx context.Context, mmv1Bin, baseDir, version, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	runOne := func(args ...string) error {
		stdout, stderr, err := validate.RunCmd(ctx, baseDir, nil, mmv1Bin, args...)
		if err != nil {
			return fmt.Errorf("mmv1 %s: %v\n%s%s", strings.Join(args, " "), err, string(stdout), string(stderr))
		}
		return nil
	}
	if version == "ga" {
		if err := runOne("--output", outDir, "--version", "ga", "--no-docs", "--base", baseDir); err != nil {
			return err
		}
		return runOne("--output", outDir, "--version", "beta", "--no-code", "--base", baseDir)
	}
	return runOne("--output", outDir, "--version", version, "--base", baseDir)
}

func printHumanReport(w io.Writer, r validate.Report) {
	for _, vr := range r.Versions {
		tag := strings.ToUpper(vr.Version)
		fmt.Fprintf(w, "\n=====================================================\n")
		fmt.Fprintf(w, "=== %s Provider Validation Results ===\n", tag)
		fmt.Fprintf(w, "=====================================================\n")
		if vr.Error != "" {
			fmt.Fprintf(w, "[%s] Error: %s\n", tag, vr.Error)
			continue
		}
		if vr.SkippedNoDiff {
			fmt.Fprintf(w, "[%s] No generated provider diff detected; all 5 checks passed.\n", tag)
			continue
		}
		fmt.Fprintf(w, "[%s] Changed services: %s\n", tag, formatServices(vr.ChangedServices))
		for _, c := range vr.Checks {
			label := c.Name
			if c.Name == "detect-missing-tests" && r.Exhaustive {
				label += " (--exhaustive)"
			}
			switch c.Status {
			case "pass":
				fmt.Fprintf(w, "  PASS  %s\n", label)
			case "fail":
				fmt.Fprintf(w, "  FAIL  %s\n", label)
				prettyPrintJSON(w, c.RawJSON)
			default:
				fmt.Fprintf(w, "  ERROR %s: %s\n", label, c.Error)
			}
		}
	}
	fmt.Fprintf(w, "\n===========================================\n")
	if r.Passed {
		fmt.Fprintf(w, "=== All provider validation checks passed successfully! ===\n")
	} else {
		fmt.Fprintf(w, "=== Provider validation checks failed! ===\n")
	}
}

func prettyPrintJSON(w io.Writer, raw json.RawMessage) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "    ", "  "); err == nil {
		fmt.Fprintf(w, "    %s\n", buf.String())
		return
	}
	fmt.Fprintf(w, "    %s\n", string(raw))
}

func formatServices(svcs []string) string {
	if len(svcs) == 0 {
		return "(none)"
	}
	return strings.Join(svcs, ", ")
}

var logMu sync.Mutex

func logf(w io.Writer, format string, args ...any) {
	if w == nil {
		return
	}
	logMu.Lock()
	defer logMu.Unlock()
	_, _ = fmt.Fprintf(w, format, args...)
}
