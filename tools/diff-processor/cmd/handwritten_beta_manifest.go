package cmd

import (
	"fmt"
	"io"
	"os"

	_ "google/provider/new/google/provider"
	newRegistry "google/provider/new/google/registry"
	_ "google/provider/old/google/provider"
	oldRegistry "google/provider/old/google/registry"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/schemaversion"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/loader"
	"github.com/GoogleCloudPlatform/magic-modules/tools/diff-processor/diff"
	"github.com/google/go-cmp/cmp"
	"github.com/spf13/cobra"
)

const handwrittenBetaManifestDesc = `Generate or verify the checked-in handwritten beta schema manifest by comparing compiled GA (old) and Beta (new) provider schemas minus MMv1 YAML definitions.`

type handwrittenBetaManifestOptions struct {
	rootOptions     *rootOptions
	gaSchemas       func() diff.ProviderSchemas
	betaSchemas     func() diff.ProviderSchemas
	loadMMv1Catalog func(mmv1Dir string) (*schemaversion.Catalog, error)
	mmv1Dir         string
	manifestPath    string
	check           bool
	update          bool
	allowIdentical  bool
	stdout          io.Writer
}

func defaultGASchemas() diff.ProviderSchemas {
	return diff.ProviderSchemas{
		SDKResources:    oldRegistry.ResourceMap(),
		SDKDataSources:  oldRegistry.DatasourceMap(),
		FWResources:     oldRegistry.FrameworkResourceFuncs(),
		FWDataSources:   oldRegistry.FrameworkDataSourceFuncs(),
		FWEphemerals:    oldRegistry.FrameworkEphemeralResourceFuncs(),
		FWListResources: oldRegistry.FrameworkListResourceFuncs(),
		FWActions:       oldRegistry.FrameworkActionFuncs(),
	}
}

func defaultBetaSchemas() diff.ProviderSchemas {
	return diff.ProviderSchemas{
		SDKResources:    newRegistry.ResourceMap(),
		SDKDataSources:  newRegistry.DatasourceMap(),
		FWResources:     newRegistry.FrameworkResourceFuncs(),
		FWDataSources:   newRegistry.FrameworkDataSourceFuncs(),
		FWEphemerals:    newRegistry.FrameworkEphemeralResourceFuncs(),
		FWListResources: newRegistry.FrameworkListResourceFuncs(),
		FWActions:       newRegistry.FrameworkActionFuncs(),
	}
}

func newHandwrittenBetaManifestCmd(rootOptions *rootOptions) *cobra.Command {
	o := &handwrittenBetaManifestOptions{
		rootOptions: rootOptions,
		gaSchemas:   defaultGASchemas,
		betaSchemas: defaultBetaSchemas,
		loadMMv1Catalog: func(mmv1Dir string) (*schemaversion.Catalog, error) {
			return loader.LoadMMv1CatalogFromDir(mmv1Dir, "")
		},
		mmv1Dir:      "../../mmv1",
		manifestPath: "../../mmv1/api/schemaversion/handwritten_beta_schemas.yaml",
		stdout:       os.Stdout,
	}
	cmd := &cobra.Command{
		Use:   "handwritten-beta-manifest",
		Short: handwrittenBetaManifestDesc,
		Long:  handwrittenBetaManifestDesc,
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, args []string) error {
			return o.run()
		},
	}
	cmd.Flags().StringVar(&o.mmv1Dir, "mmv1-dir", o.mmv1Dir, "Path to the mmv1 directory containing products/")
	cmd.Flags().StringVar(&o.manifestPath, "manifest", o.manifestPath, "Path to handwritten_beta_schemas.yaml")
	cmd.Flags().BoolVar(&o.check, "check", false, "Fail if the manifest on disk does not match the computed manifest")
	cmd.Flags().BoolVar(&o.update, "update", false, "Overwrite the manifest file on disk with the computed manifest")
	return cmd
}

func (o *handwrittenBetaManifestOptions) run() error {
	if o.check && o.update {
		return fmt.Errorf("--check and --update cannot be used together")
	}

	ga := o.gaSchemas()
	beta := o.betaSchemas()
	if !o.allowIdentical && len(beta.SDKResources) <= len(ga.SDKResources) {
		return fmt.Errorf(
			"expected beta (new) provider to contain more SDK resources than ga (old) provider (got ga=%d, beta=%d); rebuild diff-processor with 'make -C tools/diff-processor build-ga-beta GA_PATH=<tpg> BETA_PATH=<tpgb>'",
			len(ga.SDKResources), len(beta.SDKResources),
		)
	}

	var mmv1Catalog *schemaversion.Catalog
	if o.loadMMv1Catalog != nil {
		var err error
		mmv1Catalog, err = o.loadMMv1Catalog(o.mmv1Dir)
		if err != nil {
			return fmt.Errorf("loading MMv1 schema catalog from %s: %w", o.mmv1Dir, err)
		}
	}

	computed := diff.ComputeHandwrittenBetaManifest(ga, beta, mmv1Catalog)
	formatted, err := schemaversion.FormatHandwrittenManifest(computed)
	if err != nil {
		return err
	}

	if o.update {
		if err := os.WriteFile(o.manifestPath, formatted, 0644); err != nil {
			return fmt.Errorf("writing manifest %s: %w", o.manifestPath, err)
		}
		fmt.Fprintf(o.stdout, "Updated %s\n", o.manifestPath)
		return nil
	}

	if o.check {
		existingBytes, err := os.ReadFile(o.manifestPath)
		if err != nil {
			return fmt.Errorf("reading manifest %s: %w", o.manifestPath, err)
		}
		if string(existingBytes) != string(formatted) {
			existingParsed, parseErr := schemaversion.ParseHandwrittenManifest(existingBytes)
			if parseErr != nil {
				return fmt.Errorf("manifest %s is out of date and could not be parsed (%v); regenerate with 'diff-processor handwritten-beta-manifest --update'", o.manifestPath, parseErr)
			}
			d := cmp.Diff(existingParsed, computed)
			if d == "" {
				d = cmp.Diff(string(existingBytes), string(formatted))
			}
			return fmt.Errorf(
				"handwritten beta schema manifest %s is out of date (-existing +expected):\n%s\nRegenerate with:\n  make -C tools/diff-processor build-ga-beta GA_PATH=<tpg> BETA_PATH=<tpgb>\n  tools/diff-processor/bin/diff-processor handwritten-beta-manifest --update",
				o.manifestPath, d,
			)
		}
		fmt.Fprintf(o.stdout, "%s is up to date.\n", o.manifestPath)
		return nil
	}

	_, err = o.stdout.Write(formatted)
	return err
}
