package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GoogleCloudPlatform/magic-modules/tools/template-check/mmv1lint"
)

func TestFormatMmv1LintFindings(t *testing.T) {
	findings := []mmv1lint.Finding{
		{
			Rule:    "unjustified-skip",
			File:    "mmv1/products/foo/Bar.yaml",
			LineNum: 42,
			Line:    "    skip_vcr: true",
			Message: "needs comment",
		},
		{
			Rule:    "unspecified-enum",
			File:    "mmv1/products/foo/Bar.yaml",
			LineNum: 0,
			Line:    "      - 'FOO_UNSPECIFIED'",
			Message: "omit unspecified",
		},
	}

	var localBuf bytes.Buffer
	formatMmv1LintFindings(&localBuf, findings, false)
	wantLocal := "[unjustified-skip] mmv1/products/foo/Bar.yaml:42: needs comment\n" +
		"  skip_vcr: true\n" +
		"[unspecified-enum] mmv1/products/foo/Bar.yaml: omit unspecified\n" +
		"  - 'FOO_UNSPECIFIED'\n"
	if localBuf.String() != wantLocal {
		t.Errorf("local output mismatch:\ngot:\n%s\nwant:\n%s", localBuf.String(), wantLocal)
	}

	var ghaBuf bytes.Buffer
	formatMmv1LintFindings(&ghaBuf, findings, true)
	wantGHA := "::error file=mmv1/products/foo/Bar.yaml,line=42::[unjustified-skip] needs comment\n" +
		"  skip_vcr: true\n" +
		"::error file=mmv1/products/foo/Bar.yaml::[unspecified-enum] omit unspecified\n" +
		"  - 'FOO_UNSPECIFIED'\n"
	if ghaBuf.String() != wantGHA {
		t.Errorf("GHA output mismatch:\ngot:\n%s\nwant:\n%s", ghaBuf.String(), wantGHA)
	}
}

func TestMmv1Lint_EndToEndGitPathspecs(t *testing.T) {
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	write := func(rel, body string) {
		t.Helper()
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	runGit("init", "-b", "main")
	runGit("config", "user.name", "Test User")
	runGit("config", "user.email", "test@example.com")

	write("mmv1/products/direct.yaml", "name: Direct\n")
	write("mmv1/products/foo/Bar.yaml", "name: Bar\n")
	write("mmv1/third_party/terraform/direct_test.go", "package terraform_test\n")
	runGit("add", ".")
	runGit("commit", "-m", "initial")

	// Tracked changes in both direct and nested files.
	write("mmv1/products/direct.yaml", "name: Direct\nsamples:\n  - name: s\n    skip_vcr: true\n")
	write("mmv1/products/foo/Bar.yaml", "name: Bar\nenum_values:\n  - 'MODE_UNSPECIFIED'\n")
	write("mmv1/third_party/terraform/direct_test.go", "package terraform_test\nfunc TestX(t *testing.T) {\n\tt.Skip()\n}\n")

	// Untracked files matching template and service test pathspecs.
	write("mmv1/templates/terraform/constants/helper.go.tmpl", "package foo\nfunc sharedHelper() int { return 1 }\n")
	write("mmv1/third_party/terraform/services/foo/foo_test.go", "package foo\nfunc sharedHelper() int { return 1 }\n")

	var stdout, stderr bytes.Buffer
	opts := &mmv1LintOptions{
		stdout: &stdout,
		stderr: &stderr,
		diff: diffFlags{
			repoDir:          repo,
			baseRef:          "main",
			includeUntracked: true,
		},
	}

	err := opts.run()
	if err == nil {
		t.Fatalf("expected lint error, got nil")
	}

	out := stderr.String()
	for _, want := range []string{
		"[unjustified-skip] mmv1/products/direct.yaml:4:",
		"[unspecified-enum] mmv1/products/foo/Bar.yaml:3:",
		"[unjustified-skip] mmv1/third_party/terraform/direct_test.go:3:",
		"[fragment-package-decl] mmv1/templates/terraform/constants/helper.go.tmpl:1:",
		"[duplicate-constant-func] mmv1/third_party/terraform/services/foo/foo_test.go:2:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stderr missing %q;\nfull stderr:\n%s", want, out)
		}
	}
}
