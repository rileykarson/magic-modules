package validate

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDiffTrees(t *testing.T) {
	write := func(root, rel, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("identical trees", func(t *testing.T) {
		oldDir, newDir := t.TempDir(), t.TempDir()
		write(oldDir, "google/services/compute/a.go", "package compute")
		write(newDir, "google/services/compute/a.go", "package compute")
		equal, svcs, err := DiffTrees(oldDir, newDir, "google")
		if err != nil || !equal || len(svcs) != 0 {
			t.Fatalf("got equal=%v svcs=%v err=%v, want true [] nil", equal, svcs, err)
		}
	})

	t.Run("docs-only change marks not equal with no changed services", func(t *testing.T) {
		oldDir, newDir := t.TempDir(), t.TempDir()
		write(oldDir, "google/services/compute/a.go", "same")
		write(newDir, "google/services/compute/a.go", "same")
		write(oldDir, "website/docs/r/foo.html.markdown", "v1")
		write(newDir, "website/docs/r/foo.html.markdown", "v2")
		equal, svcs, err := DiffTrees(oldDir, newDir, "google")
		if err != nil || equal || len(svcs) != 0 {
			t.Fatalf("got equal=%v svcs=%v err=%v, want false [] nil", equal, svcs, err)
		}
	})

	t.Run("added modified and deleted services", func(t *testing.T) {
		oldDir, newDir := t.TempDir(), t.TempDir()
		write(oldDir, "google-beta/services/same/a.go", "x")
		write(newDir, "google-beta/services/same/a.go", "x")
		write(oldDir, "google-beta/services/mod/a.go", "old")
		write(newDir, "google-beta/services/mod/a.go", "new")
		write(oldDir, "google-beta/services/removed/a.go", "gone")
		write(newDir, "google-beta/services/added/a.go", "fresh")

		equal, svcs, err := DiffTrees(oldDir, newDir, "google-beta")
		want := []string{"added", "mod", "removed"}
		if err != nil || equal || !reflect.DeepEqual(svcs, want) {
			t.Fatalf("got equal=%v svcs=%v err=%v, want false %v nil", equal, svcs, err, want)
		}
	})

	t.Run("missing dir is fatal error", func(t *testing.T) {
		if _, _, err := DiffTrees(filepath.Join(t.TempDir(), "nope"), t.TempDir(), "google"); err == nil {
			t.Fatal("expected error for missing directory")
		}
	})
}

func TestRewriteProviderTree(t *testing.T) {
	dir := t.TempDir()
	goFile := filepath.Join(dir, "google-beta", "services", "foo", "res.go")
	if err := os.MkdirAll(filepath.Dir(goFile), 0o755); err != nil {
		t.Fatal(err)
	}
	src := `package foo
import (
	"github.com/hashicorp/terraform-provider-google-beta/google-beta/tpgresource"
	"github.com/hashicorp/terraform-provider-google-beta/version"
)
// https://github.com/hashicorp/terraform-provider-google-beta/issues/1
`
	if err := os.WriteFile(goFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	modSrc := "module github.com/hashicorp/terraform-provider-google-beta\n\ngo 1.26.0\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(modSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	err := RewriteProviderTree(dir, "github.com/hashicorp/terraform-provider-google-beta", "google-beta", "google/provider/new")
	if err != nil {
		t.Fatalf("RewriteProviderTree error: %v", err)
	}

	rewritten, err := os.ReadFile(filepath.Join(dir, "google", "services", "foo", "res.go"))
	if err != nil {
		t.Fatalf("read rewritten go file: %v", err)
	}
	got := string(rewritten)
	if !strings.Contains(got, `"google/provider/new/google/tpgresource"`) {
		t.Fatalf("package import not rewritten:\n%s", got)
	}
	if !strings.Contains(got, `"google/provider/new/version"`) {
		t.Fatalf("version import not rewritten:\n%s", got)
	}
	if !strings.Contains(got, "https://github.com/hashicorp/terraform-provider-google-beta/issues/1") {
		t.Fatalf("issue URL comment unexpectedly mangled:\n%s", got)
	}

	modGot, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(modGot), "module google/provider/new\n") {
		t.Fatalf("go.mod not rewritten:\n%s", string(modGot))
	}
}

func TestClassifyCheck(t *testing.T) {
	tests := []struct {
		name   string
		check  string
		input  string
		status string
	}{
		{"breaking clean empty", "breaking-changes", `[]`, "pass"},
		{"breaking clean null", "breaking-changes", `null`, "pass"},
		{"breaking finding", "breaking-changes", `[{"Message":"removed"}]`, "fail"},
		{"breaking malformed", "breaking-changes", `{not-json`, "error"},
		{"missing tests clean", "detect-missing-tests", `{}`, "pass"},
		{"missing tests finding", "detect-missing-tests", `{"google_foo":{"Tests":[]}}`, "fail"},
		{"missing tests malformed", "detect-missing-tests", `[]`, "error"},
		{"unreadable clean", "detect-unreadable-tests", `{"NewUnreadableTests":{},"StaleUnreadableTests":[]}`, "pass"},
		{"unreadable new", "detect-unreadable-tests", `{"NewUnreadableTests":{"TestAccX":"err"},"StaleUnreadableTests":[]}`, "fail"},
		{"unreadable stale", "detect-unreadable-tests", `{"NewUnreadableTests":{},"StaleUnreadableTests":["TestAccY"]}`, "fail"},
		{"unreadable malformed", "detect-unreadable-tests", `truncated`, "error"},
		{"docs clean", "detect-missing-docs", `{"Resource":[],"DataSource":[]}`, "pass"},
		{"docs resource finding", "detect-missing-docs", `{"Resource":[{"Name":"google_foo"}],"DataSource":[]}`, "fail"},
		{"docs datasource finding", "detect-missing-docs", `{"Resource":[],"DataSource":[{"Name":"google_bar"}]}`, "fail"},
		{"docs malformed", "detect-missing-docs", ``, "error"},
		{"identity clean", "detect-missing-identity", `{}`, "pass"},
		{"identity finding", "detect-missing-identity", `{"google_foo":["missing"]}`, "fail"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyCheck(tc.check, []byte(tc.input))
			if got.Status != tc.status {
				t.Fatalf("ClassifyCheck(%q, %q) = %+v, want status %q", tc.check, tc.input, got, tc.status)
			}
		})
	}
}
