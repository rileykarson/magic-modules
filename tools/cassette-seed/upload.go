package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ManifestTestEntry represents a single test entry in a verified migration manifest.
type ManifestTestEntry struct {
	Old           string `json:"old"`
	New           string `json:"new"`
	SeedSHA256    string `json:"seed_sha256,omitempty"`
	YAMLSHA256    string `json:"yaml_sha256,omitempty"`
	NewYAMLSHA256 string `json:"new_yaml_sha256,omitempty"`
}

func (e ManifestTestEntry) expectedYAMLSHA() string {
	if e.NewYAMLSHA256 != "" {
		return e.NewYAMLSHA256
	}
	return e.YAMLSHA256
}

type uploadPlan struct {
	Destination string
	TestCount   int
	Files       []string // exact absolute paths (.seed and .yaml)
	TotalBytes  int64
}

func runUpload(args []string) error {
	fs := flag.NewFlagSet("upload", flag.ContinueOnError)
	prNum := fs.Int("pr", 0, "Magic Modules PR number (required, > 0)")
	cassettesDir := fs.String("cassettes-dir", "", "Directory containing verified .seed and .yaml files (required)")
	manifestPath := fs.String("manifest", "", "Path to verified manifest JSON (required)")
	dryRun := fs.Bool("dry-run", false, "Validate files and auth without uploading anything to GCS")
	bucket := fs.String("bucket", "ci-vcr-cassettes", "Target GCS bucket")
	version := fs.String("version", "beta", "Provider version (beta or ga)")
	batchSize := fs.Int("batch-size", 0, "Optional max files per gcloud storage cp -I invocation (0 = single call)")
	skipAuthCheck := fs.Bool("skip-auth-check", false, "Skip read-only gcloud auth check during --dry-run")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("upload: unexpected positional args: %v", fs.Args())
	}
	if *prNum <= 0 {
		return fmt.Errorf("upload: --pr must be a positive integer")
	}
	if *cassettesDir == "" || *manifestPath == "" {
		return fmt.Errorf("upload: --cassettes-dir and --manifest are required")
	}
	if *batchSize < 0 {
		return fmt.Errorf("upload: --batch-size must be >= 0")
	}

	dest, err := buildUploadDestination(*bucket, *version, *prNum)
	if err != nil {
		return err
	}

	entries, err := parseManifest(*manifestPath)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return fmt.Errorf("upload: manifest %s contains 0 tests", *manifestPath)
	}

	plan, err := buildUploadPlan(*cassettesDir, entries, dest)
	if err != nil {
		return err
	}

	fmt.Printf("Destination: %s\n", plan.Destination)
	fmt.Printf("Tests:       %d\n", plan.TestCount)
	fmt.Printf("Files:       %d (.seed + .yaml)\n", len(plan.Files))
	fmt.Printf("Total size:  %s (%d bytes)\n", formatBytes(plan.TotalBytes), plan.TotalBytes)

	if *dryRun {
		if !*skipAuthCheck {
			account, authErr := checkGcloudAuth()
			if authErr != nil {
				return fmt.Errorf("gcloud auth check failed: %w", authErr)
			}
			fmt.Printf("gcloud auth: ACTIVE (%s)\n", account)
		} else {
			fmt.Printf("gcloud auth: skipped (--skip-auth-check)\n")
		}
		fmt.Printf("Mode:        DRY RUN (no GCS writes performed)\n")
		fmt.Printf("Command:     gcloud storage cp --read-paths-from-stdin %s  (%d explicit file paths)\n", plan.Destination, len(plan.Files))
		fmt.Printf("Sample files:\n")
		limit := 6
		if len(plan.Files) < limit {
			limit = len(plan.Files)
		}
		for _, f := range plan.Files[:limit] {
			fmt.Printf("  %s -> %s%s\n", f, plan.Destination, filepath.Base(f))
		}
		if len(plan.Files) > limit {
			fmt.Printf("  ... (%d more files)\n", len(plan.Files)-limit)
			last := plan.Files[len(plan.Files)-1]
			fmt.Printf("  %s -> %s%s\n", last, plan.Destination, filepath.Base(last))
		}
		return nil
	}

	// Live upload using explicit stdin file list (never shell globs, so stray files are never uploaded).
	chunks := chunkStrings(plan.Files, *batchSize)
	uploaded := 0
	for i, chunk := range chunks {
		if len(chunks) > 1 {
			fmt.Printf("Uploading batch %d/%d (%d files)...\n", i+1, len(chunks), len(chunk))
		} else {
			fmt.Printf("Uploading %d files via gcloud storage cp --read-paths-from-stdin...\n", len(chunk))
		}
		cmd := exec.Command("gcloud", "storage", "cp", "--read-paths-from-stdin", plan.Destination)
		cmd.Stdin = strings.NewReader(strings.Join(chunk, "\n") + "\n")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("gcloud storage cp failed on batch %d/%d (uploaded %d/%d before failure): %w",
				i+1, len(chunks), uploaded, len(plan.Files), err)
		}
		uploaded += len(chunk)
	}

	fmt.Printf("OK uploaded %d files (%d tests, %s) to %s\n", uploaded, plan.TestCount, formatBytes(plan.TotalBytes), plan.Destination)
	fmt.Printf("Next steps:\n")
	fmt.Printf("  1. Verify listing: gcloud storage ls %s | wc -l  (expect %d)\n", plan.Destination, uploaded)
	fmt.Printf("  2. Mark PR #%d ready for review and comment /gcbrun so CI overlays these cassettes.\n", *prNum)
	fmt.Printf("  3. On merge, vcr-merge promotes auto-pr-%d/fixtures/* into fixtures/ and cleans up auto-pr-%d/.\n", *prNum, *prNum)
	return nil
}

func buildUploadDestination(bucket, version string, prNum int) (string, error) {
	bucket = strings.TrimSpace(bucket)
	if bucket == "" || strings.ContainsAny(bucket, "/ \t\n") {
		return "", fmt.Errorf("invalid --bucket %q", bucket)
	}
	// Matches .ci/magician/provider/version.go BucketPath() and .ci/magician/cmd/vcr_merge.go:
	// beta -> "beta/", ga -> "".
	switch version {
	case "beta":
		return fmt.Sprintf("gs://%s/beta/refs/heads/auto-pr-%d/fixtures/", bucket, prNum), nil
	case "ga":
		return fmt.Sprintf("gs://%s/refs/heads/auto-pr-%d/fixtures/", bucket, prNum), nil
	default:
		return "", fmt.Errorf("unsupported --version %q (expected 'beta' or 'ga')", version)
	}
}

// parseManifest accepts:
//  1. A flat JSON array: [{"new": "...", "seed_sha256": "...", ...}]
//  2. An object with top-level "tests": {"tests": [{"new": "..."}]}
//  3. A combined PR manifest: {"resources": [{"tests": [{"new": "..."}]}]}
func parseManifest(path string) ([]ManifestTestEntry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read manifest %s: %w", path, err)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("manifest %s is empty", path)
	}

	if trimmed[0] == '[' {
		var entries []ManifestTestEntry
		if err := json.Unmarshal(trimmed, &entries); err != nil {
			return nil, fmt.Errorf("parse array manifest %s: %w", path, err)
		}
		return entries, nil
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("manifest %s must be a JSON array or object", path)
	}

	var raw struct {
		Tests     []ManifestTestEntry `json:"tests"`
		Resources []struct {
			Tests []ManifestTestEntry `json:"tests"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, fmt.Errorf("parse object manifest %s: %w", path, err)
	}
	if len(raw.Tests) > 0 && len(raw.Resources) > 0 {
		return nil, fmt.Errorf("manifest %s has both top-level 'tests' and 'resources'; ambiguous schema", path)
	}
	if len(raw.Tests) > 0 {
		return raw.Tests, nil
	}
	if len(raw.Resources) > 0 {
		var entries []ManifestTestEntry
		for _, r := range raw.Resources {
			entries = append(entries, r.Tests...)
		}
		return entries, nil
	}
	return nil, nil
}

func validateCassettePrefix(testName string) (string, error) {
	if strings.TrimSpace(testName) == "" {
		return "", fmt.Errorf("empty 'new' test name in manifest")
	}
	if strings.ContainsAny(testName, "\\\x00\n\r\t *?[") {
		return "", fmt.Errorf("invalid characters in test name %q", testName)
	}
	if strings.Contains(testName, "..") {
		return "", fmt.Errorf("path traversal sequence '..' in test name %q", testName)
	}
	prefix := vcrFileName(testName)
	if prefix == "" || prefix == "." || prefix == ".." || strings.Contains(prefix, "/") {
		return "", fmt.Errorf("invalid cassette prefix %q derived from %q", prefix, testName)
	}
	return prefix, nil
}

func buildUploadPlan(cassettesDir string, entries []ManifestTestEntry, dest string) (*uploadPlan, error) {
	absDir, err := filepath.Abs(cassettesDir)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absDir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("cassettes-dir %s is not an accessible directory", absDir)
	}

	seen := make(map[string]string, len(entries))
	files := make([]string, 0, len(entries)*2)
	var totalBytes int64
	var errs []string

	for i, e := range entries {
		prefix, err := validateCassettePrefix(e.New)
		if err != nil {
			errs = append(errs, fmt.Sprintf("entry[%d]: %v", i, err))
			continue
		}
		if prev, dup := seen[prefix]; dup {
			errs = append(errs, fmt.Sprintf("entry[%d]: cassette filename collision %q between %q and %q", i, prefix, prev, e.New))
			continue
		}
		seen[prefix] = e.New

		for _, spec := range []struct {
			ext    string
			expSHA string
		}{
			{ext: ".seed", expSHA: strings.ToLower(strings.TrimSpace(e.SeedSHA256))},
			{ext: ".yaml", expSHA: strings.ToLower(strings.TrimSpace(e.expectedYAMLSHA()))},
		} {
			p := filepath.Join(absDir, prefix+spec.ext)
			if filepath.Dir(p) != absDir {
				errs = append(errs, fmt.Sprintf("entry[%d] (%s): path escapes cassettes-dir", i, e.New))
				continue
			}
			fi, err := os.Stat(p)
			if err != nil {
				errs = append(errs, fmt.Sprintf("missing %s%s (test %s)", prefix, spec.ext, e.New))
				continue
			}
			if !fi.Mode().IsRegular() {
				errs = append(errs, fmt.Sprintf("not a regular file: %s%s", prefix, spec.ext))
				continue
			}
			if fi.Size() == 0 {
				errs = append(errs, fmt.Sprintf("empty file: %s%s", prefix, spec.ext))
				continue
			}
			if spec.expSHA != "" {
				gotSHA, _, err := sha256File(p)
				if err != nil {
					errs = append(errs, fmt.Sprintf("hash %s%s: %v", prefix, spec.ext, err))
					continue
				}
				if gotSHA != spec.expSHA {
					errs = append(errs, fmt.Sprintf("SHA-256 mismatch for %s%s: expected %s, got %s", prefix, spec.ext, spec.expSHA, gotSHA))
					continue
				}
			}
			files = append(files, p)
			totalBytes += fi.Size()
		}
	}

	if len(errs) > 0 {
		limit := 20
		msg := strings.Join(errs[:min(len(errs), limit)], "\n  - ")
		if len(errs) > limit {
			msg += fmt.Sprintf("\n  ... and %d more errors", len(errs)-limit)
		}
		return nil, fmt.Errorf("manifest/cassette validation failed (%d error(s)):\n  - %s", len(errs), msg)
	}

	return &uploadPlan{
		Destination: dest,
		TestCount:   len(entries),
		Files:       files,
		TotalBytes:  totalBytes,
	}, nil
}

func checkGcloudAuth() (string, error) {
	cmd := exec.Command("gcloud", "auth", "list", "--filter=status:ACTIVE", "--format=value(account)")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	acct := strings.TrimSpace(string(out))
	if acct == "" {
		return "", fmt.Errorf("no ACTIVE gcloud account found; run 'gcloud auth login'")
	}
	if nl := strings.IndexByte(acct, '\n'); nl >= 0 {
		acct = strings.TrimSpace(acct[:nl])
	}
	return acct, nil
}

func chunkStrings(items []string, batchSize int) [][]string {
	if batchSize <= 0 || len(items) <= batchSize {
		return [][]string{items}
	}
	var chunks [][]string
	for i := 0; i < len(items); i += batchSize {
		end := min(i+batchSize, len(items))
		chunks = append(chunks, items[i:end])
	}
	return chunks
}

func formatBytes(n int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.2f GiB", float64(n)/gb)
	case n >= mb:
		return fmt.Sprintf("%.2f MiB", float64(n)/mb)
	case n >= kb:
		return fmt.Sprintf("%.2f KiB", float64(n)/kb)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
