package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/schemaversion"
	"github.com/GoogleCloudPlatform/magic-modules/tools/diff-processor/diff"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func TestHandwrittenBetaManifestCmd(t *testing.T) {
	t.Parallel()

	ga := diff.ProviderSchemas{
		SDKResources: map[string]*schema.Resource{
			"google_compute_instance": {
				Schema: map[string]*schema.Schema{
					"name": {Type: schema.TypeString, Required: true},
				},
			},
		},
	}
	beta := diff.ProviderSchemas{
		SDKResources: map[string]*schema.Resource{
			"google_compute_instance": {
				Schema: map[string]*schema.Schema{
					"name":       {Type: schema.TypeString, Required: true},
					"beta_field": {Type: schema.TypeString, Optional: true},
				},
			},
			"google_project_service_identity": {
				Schema: map[string]*schema.Schema{
					"service": {Type: schema.TypeString, Required: true},
				},
			},
		},
	}

	manifestPath := filepath.Join(t.TempDir(), "handwritten_beta_schemas.yaml")

	t.Run("update-and-check-pass", func(t *testing.T) {
		var buf bytes.Buffer
		o := &handwrittenBetaManifestOptions{
			gaSchemas:       func() diff.ProviderSchemas { return ga },
			betaSchemas:     func() diff.ProviderSchemas { return beta },
			loadMMv1Catalog: func(string) (*schemaversion.Catalog, error) { return schemaversion.NewCatalog(), nil },
			manifestPath:    manifestPath,
			update:          true,
			stdout:          &buf,
		}
		if err := o.run(); err != nil {
			t.Fatalf("update failed: %v", err)
		}

		buf.Reset()
		o.update = false
		o.check = true
		if err := o.run(); err != nil {
			t.Fatalf("check failed after update: %v", err)
		}
	})

	t.Run("check-detects-drift", func(t *testing.T) {
		stalePath := filepath.Join(t.TempDir(), "stale.yaml")
		if err := os.WriteFile(stalePath, []byte("{}\n"), 0644); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		o := &handwrittenBetaManifestOptions{
			gaSchemas:       func() diff.ProviderSchemas { return ga },
			betaSchemas:     func() diff.ProviderSchemas { return beta },
			loadMMv1Catalog: func(string) (*schemaversion.Catalog, error) { return schemaversion.NewCatalog(), nil },
			manifestPath:    stalePath,
			check:           true,
			stdout:          &buf,
		}
		err := o.run()
		if err == nil {
			t.Fatalf("expected drift error, got nil")
		}
		if !strings.Contains(err.Error(), "google_project_service_identity") {
			t.Errorf("expected drift error to mention google_project_service_identity, got: %v", err)
		}
	})

	t.Run("rejects-identical-ga-beta", func(t *testing.T) {
		var buf bytes.Buffer
		o := &handwrittenBetaManifestOptions{
			gaSchemas:       func() diff.ProviderSchemas { return ga },
			betaSchemas:     func() diff.ProviderSchemas { return ga },
			loadMMv1Catalog: func(string) (*schemaversion.Catalog, error) { return schemaversion.NewCatalog(), nil },
			manifestPath:    manifestPath,
			update:          true,
			stdout:          &buf,
		}
		if err := o.run(); err == nil {
			t.Fatalf("expected error when GA and Beta have equal resource counts")
		}
	})
}
