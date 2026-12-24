package acctest

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestPopulateFromDir_InternalMetadataFields(t *testing.T) {
	t.Run("populates Path, ServicePackage, and FileName from file path", func(t *testing.T) {
		servicesDir := filepath.Join(t.TempDir(), "services")
		pkgDir := filepath.Join(servicesDir, "example")
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			t.Fatalf("mkdir failed: %v", err)
		}

		metaPath := filepath.Join(pkgDir, "resource_example_widget_meta.yaml")
		content := "resource: 'google_example_widget'\nfields:\n  - api_field: 'name'\n"
		if err := os.WriteFile(metaPath, []byte(content), 0o644); err != nil {
			t.Fatalf("write failed: %v", err)
		}

		mc := &MetadataCache{mutex: &sync.Mutex{}}
		if err := mc.populateFromDir(servicesDir); err != nil {
			t.Fatalf("populateFromDir() unexpected error: %v", err)
		}

		got, ok := mc.Get("google_example_widget")
		if !ok {
			t.Fatal("expected google_example_widget in cache")
		}
		if got.Path != metaPath || got.ServicePackage != "example" || got.FileName != "resource_example_widget_meta.yaml" {
			t.Errorf("internal fields = (%q, %q, %q), want (%q, %q, %q)",
				got.Path, got.ServicePackage, got.FileName,
				metaPath, "example", "resource_example_widget_meta.yaml")
		}
	})

	t.Run("rejects internal fields via yaml:- tags and formats malformed_yaml_errs", func(t *testing.T) {
		servicesDir := filepath.Join(t.TempDir(), "services")
		pkgDir := filepath.Join(servicesDir, "example")
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			t.Fatalf("mkdir failed: %v", err)
		}

		metaPath := filepath.Join(pkgDir, "resource_example_bad_meta.yaml")
		content := "resource: 'google_example_bad'\npath: '/fake/path'\nservicepackage: 'fake'\nfilename: 'fake_meta.yaml'\n"
		if err := os.WriteFile(metaPath, []byte(content), 0o644); err != nil {
			t.Fatalf("write failed: %v", err)
		}

		mc := &MetadataCache{mutex: &sync.Mutex{}}
		err := mc.populateFromDir(servicesDir)
		if err == nil {
			t.Fatal("populateFromDir() succeeded, expected error rejecting internal fields")
		}

		msg := err.Error()
		for _, want := range []string{
			metaPath + ":2:1: [constructor]",
			metaPath + ":3:1: [constructor]",
			metaPath + ":4:1: [constructor]",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("error missing %q:\n%s", want, msg)
			}
		}
	})
}

func TestFormatMetadataLoadErrors(t *testing.T) {
	const path = "/services/example/resource_example_meta.yaml"
	contextMark := yaml.Mark{Line: 1, Column: 1}
	loadErrs := &yaml.LoadErrors{
		Errors: []*yaml.LoadError{
			{
				Stage:       yaml.ConstructorStage,
				Mark:        yaml.Mark{Line: 4, Column: 3},
				ContextMark: contextMark,
				ContextMsg:  "in mapping",
				Message:     "field bogus not found",
			},
			{
				Stage:   yaml.ParserStage,
				Mark:    yaml.Mark{Line: 7},
				Message: "unexpected token",
			},
		},
	}

	got := formatMetadataLoadErrors(path, loadErrs)
	want := []string{
		path + ":4:3: [constructor (in mapping at " + contextMark.ShortString() + ")] field bogus not found",
		path + ":7: [parser] unexpected token",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("formatMetadataLoadErrors() =\n%#v\nwant:\n%#v", got, want)
	}

	fallback := formatMetadataLoadErrors(path, errors.New("boom"))
	wantFallback := []string{path + ": boom"}
	if !reflect.DeepEqual(fallback, wantFallback) {
		t.Errorf("formatMetadataLoadErrors(fallback) = %#v, want %#v", fallback, wantFallback)
	}
}
