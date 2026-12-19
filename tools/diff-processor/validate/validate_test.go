package validate

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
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
		td, err := DiffTrees(oldDir, newDir, "google")
		if err != nil || !td.Equal || td.SchemaChanged || len(td.ChangedServices) != 0 {
			t.Fatalf("got %+v err=%v, want Equal=true SchemaChanged=false ChangedServices=[]", td, err)
		}
	})

	t.Run("docs-only change leaves SchemaChanged false", func(t *testing.T) {
		oldDir, newDir := t.TempDir(), t.TempDir()
		write(oldDir, "google/services/compute/a.go", "same")
		write(newDir, "google/services/compute/a.go", "same")
		write(oldDir, "website/docs/r/foo.html.markdown", "v1")
		write(newDir, "website/docs/r/foo.html.markdown", "v2")
		td, err := DiffTrees(oldDir, newDir, "google")
		if err != nil || td.Equal || td.SchemaChanged || len(td.ChangedServices) != 0 {
			t.Fatalf("got %+v err=%v, want Equal=false SchemaChanged=false ChangedServices=[]", td, err)
		}
	})

	t.Run("test-only change tracks changed service without SchemaChanged", func(t *testing.T) {
		oldDir, newDir := t.TempDir(), t.TempDir()
		write(oldDir, "google-beta/services/pubsub/resource_test.go", "v1")
		write(newDir, "google-beta/services/pubsub/resource_test.go", "v2")
		td, err := DiffTrees(oldDir, newDir, "google-beta")
		want := []string{"pubsub"}
		if err != nil || td.Equal || td.SchemaChanged || !reflect.DeepEqual(td.ChangedServices, want) {
			t.Fatalf("got %+v err=%v, want Equal=false SchemaChanged=false ChangedServices=%v", td, err, want)
		}
	})

	t.Run("added modified and deleted services mark SchemaChanged", func(t *testing.T) {
		oldDir, newDir := t.TempDir(), t.TempDir()
		write(oldDir, "google-beta/services/same/a.go", "x")
		write(newDir, "google-beta/services/same/a.go", "x")
		write(oldDir, "google-beta/services/mod/a.go", "old")
		write(newDir, "google-beta/services/mod/a.go", "new")
		write(oldDir, "google-beta/services/removed/a.go", "gone")
		write(newDir, "google-beta/services/added/a.go", "fresh")

		td, err := DiffTrees(oldDir, newDir, "google-beta")
		want := []string{"added", "mod", "removed"}
		if err != nil || td.Equal || !td.SchemaChanged || !reflect.DeepEqual(td.ChangedServices, want) {
			t.Fatalf("got %+v err=%v, want Equal=false SchemaChanged=true ChangedServices=%v", td, err, want)
		}
	})

	t.Run("missing dir is fatal error", func(t *testing.T) {
		if _, err := DiffTrees(filepath.Join(t.TempDir(), "nope"), t.TempDir(), "google"); err == nil {
			t.Fatal("expected error for missing directory")
		}
	})
}

func TestExternalSchemaDiffBackendTestOnlyChangeSkipsSchemaDump(t *testing.T) {
	newDir := t.TempDir()
	svcDir := filepath.Join(newDir, "google-beta", "services", "sample")
	if err := os.MkdirAll(svcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svcDir, "broken_test.go"), []byte("package sample\nfunc TestAccBroken( {\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	b := &ExternalSchemaDiffBackend{}
	res, err := b.Run(context.Background(), BackendRequest{
		Version:         "beta",
		RunDir:          t.TempDir(),
		OldDir:          t.TempDir(), // intentionally not a valid Go module; must not be compiled!
		NewDir:          newDir,
		ChangedServices: []string{"sample"},
		SchemaChanged:   false,
	})
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if res.OK() {
		t.Fatalf("expected unreadable test failure, got %+v", res)
	}
	foundUnreadableFail := false
	for _, c := range res.Checks {
		if c.Name == "detect-unreadable-tests" && c.Status == "fail" {
			foundUnreadableFail = true
		}
	}
	if !foundUnreadableFail {
		t.Fatalf("expected detect-unreadable-tests fail, got %+v", res.Checks)
	}
}
