package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/GoogleCloudPlatform/magic-modules/tools/diff-processor/validate"
)

func TestParseArgs(t *testing.T) {
	envMap := map[string]string{
		"KEEP":        "1",
		"VPC_SERIAL":  "1",
		"VPC_TMP_DIR": "/custom/tmp",
		"TMPDIR":      "/ignored/tmp",
	}
	getenv := func(k string) string { return envMap[k] }

	opts, err := parseArgs([]string{"HEAD", "--exhaustive", "--json", "--repo-root", "/repo"}, getenv)
	if err != nil {
		t.Fatalf("parseArgs failed: %v", err)
	}
	if opts.baseRef != "HEAD" || !opts.exhaustive || !opts.jsonOutput || opts.repoRoot != "/repo" {
		t.Fatalf("unexpected opts: %+v", opts)
	}
	if !opts.keep || !opts.serial || opts.tmpDir != "/custom/tmp" {
		t.Fatalf("unexpected env opts: %+v", opts)
	}

	optsFallback, err := parseArgs([]string{"--repo-root=/r2", "--", "-weird-ref"}, func(k string) string {
		if k == "TMPDIR" {
			return "/sys/tmp"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("parseArgs with -- failed: %v", err)
	}
	if optsFallback.baseRef != "-weird-ref" || optsFallback.repoRoot != "/r2" || optsFallback.tmpDir != "/sys/tmp" {
		t.Fatalf("unexpected fallback opts: %+v", optsFallback)
	}

	if _, err := parseArgs([]string{"--unknown"}, func(string) string { return "" }); err == nil {
		t.Fatal("expected error for unknown flag")
	}
	if _, err := parseArgs([]string{"ref1", "ref2"}, func(string) string { return "" }); err == nil {
		t.Fatal("expected error for extra positional arg")
	}
}

func TestExtractTarRejectsTraversal(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "../escape.txt", Mode: 0o644, Size: 3, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("bad"))
	_ = tw.Close()

	if err := extractTar(&buf, t.TempDir()); err == nil {
		t.Fatal("expected path traversal error")
	}

	var okBuf bytes.Buffer
	tw2 := tar.NewWriter(&okBuf)
	_ = tw2.WriteHeader(&tar.Header{Name: "pax_global_header", Typeflag: tar.TypeXGlobalHeader})
	_ = tw2.WriteHeader(&tar.Header{Name: "mmv1/test.txt", Mode: 0o644, Size: 2, Typeflag: tar.TypeReg})
	_, _ = tw2.Write([]byte("ok"))
	_ = tw2.Close()

	dst := t.TempDir()
	if err := extractTar(&okBuf, dst); err != nil {
		t.Fatalf("extractTar failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "mmv1", "test.txt"))
	if err != nil || string(got) != "ok" {
		t.Fatalf("got %q (%v), want \"ok\"", string(got), err)
	}
}

func TestRunVersionsAndReportFormatting(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	res := runVersions(context.Background(), []string{"ga", "beta"}, true, func(_ context.Context, v string) validate.VersionResult {
		cur := inFlight.Add(1)
		if cur > maxInFlight.Load() {
			maxInFlight.Store(cur)
		}
		defer inFlight.Add(-1)
		return validate.VersionResult{Version: v, Checks: validate.AllCleanChecks()}
	})
	if maxInFlight.Load() != 1 {
		t.Fatalf("serial run had maxInFlight=%d, want 1", maxInFlight.Load())
	}
	if len(res) != 2 || res[0].Version != "ga" || res[1].Version != "beta" || !res[0].OK() {
		t.Fatalf("unexpected serial results: %+v", res)
	}

	bad := validate.VersionResult{Version: "ga", Error: errors.New("boom").Error()}
	if bad.OK() {
		t.Fatal("expected error result to report OK()=false")
	}
	rep := validate.Report{BaseRef: "HEAD", Passed: false, Versions: []validate.VersionResult{bad}}
	raw, err := json.Marshal(rep)
	if err != nil || !strings.Contains(string(raw), `"boom"`) {
		t.Fatalf("unexpected marshaled report: %s (%v)", string(raw), err)
	}
	var out bytes.Buffer
	printHumanReport(&out, rep)
	if !strings.Contains(out.String(), "Provider validation checks failed!") {
		t.Fatalf("unexpected human report:\n%s", out.String())
	}
}
