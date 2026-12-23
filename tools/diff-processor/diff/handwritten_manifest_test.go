package diff

import (
	"context"
	"testing"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/schemaversion"
	"github.com/google/go-cmp/cmp"
	fwdatasource "github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

type stubFWDataSource struct {
	suffix string
	schema dsschema.Schema
}

func (s *stubFWDataSource) Metadata(_ context.Context, req fwdatasource.MetadataRequest, resp *fwdatasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + s.suffix
}

func (s *stubFWDataSource) Schema(_ context.Context, _ fwdatasource.SchemaRequest, resp *fwdatasource.SchemaResponse) {
	resp.Schema = s.schema
}

func (s *stubFWDataSource) Read(_ context.Context, _ fwdatasource.ReadRequest, _ *fwdatasource.ReadResponse) {
}

func TestComputeHandwrittenBetaManifest(t *testing.T) {
	t.Parallel()

	ga := ProviderSchemas{
		SDKResources: map[string]*schema.Resource{
			"google_compute_instance": {
				Schema: map[string]*schema.Schema{
					"name": {Type: schema.TypeString, Required: true},
					"scheduling": {
						Type: schema.TypeList,
						Elem: &schema.Resource{
							Schema: map[string]*schema.Schema{
								"preemptible": {Type: schema.TypeBool, Optional: true},
							},
						},
					},
				},
			},
			"google_mmv1_res": {
				Schema: map[string]*schema.Schema{
					"name": {Type: schema.TypeString, Required: true},
				},
			},
		},
		SDKDataSources: map[string]*schema.Resource{},
	}

	beta := ProviderSchemas{
		SDKResources: map[string]*schema.Resource{
			"google_compute_instance": {
				Schema: map[string]*schema.Schema{
					"name": {Type: schema.TypeString, Required: true},
					"scheduling": {
						Type: schema.TypeList,
						Elem: &schema.Resource{
							Schema: map[string]*schema.Schema{
								"preemptible": {Type: schema.TypeBool, Optional: true},
								"beta_option": {Type: schema.TypeString, Optional: true},
							},
						},
					},
				},
			},
			"google_mmv1_res": {
				Schema: map[string]*schema.Schema{
					"name":       {Type: schema.TypeString, Required: true},
					"mmv1_beta":  {Type: schema.TypeString, Optional: true},
					"extra_beta": {Type: schema.TypeString, Optional: true},
				},
			},
			"google_mmv1_beta_only": {
				Schema: map[string]*schema.Schema{
					"name": {Type: schema.TypeString, Required: true},
				},
			},
			"google_project_service_identity": {
				Schema: map[string]*schema.Schema{
					"service": {Type: schema.TypeString, Required: true},
				},
			},
		},
		FWDataSources: []func() fwdatasource.DataSource{
			func() fwdatasource.DataSource {
				return &stubFWDataSource{
					suffix: "_firebase_apple_app_config",
					schema: dsschema.Schema{
						Attributes: map[string]dsschema.Attribute{
							"app_id": dsschema.StringAttribute{Required: true},
						},
					},
				}
			},
		},
	}

	mmv1Catalog := schemaversion.NewCatalog()
	mmv1Catalog.RecordType(schemaversion.KindResource, "google_mmv1_res", "ga")
	mmv1Catalog.RecordField(schemaversion.KindResource, "google_mmv1_res", "mmv1_beta", "beta")
	mmv1Catalog.RecordType(schemaversion.KindResource, "google_mmv1_beta_only", "beta")

	got := ComputeHandwrittenBetaManifest(ga, beta, mmv1Catalog)
	want := &schemaversion.HandwrittenManifest{
		Resources: schemaversion.CategoryManifest{
			BetaOnlyTypes: []string{"google_project_service_identity"},
			BetaOnlyFields: map[string][]string{
				"google_compute_instance": {"scheduling.beta_option"},
				"google_mmv1_res":         {"extra_beta"},
			},
		},
		DataSources: schemaversion.CategoryManifest{
			BetaOnlyTypes: []string{"google_firebase_apple_app_config"},
		},
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ComputeHandwrittenBetaManifest mismatch (-want +got):\n%s", diff)
	}
}
