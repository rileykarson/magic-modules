// Copyright 2026 Google Inc.
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package loader_test

import (
	"testing"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/product"
	apiresource "github.com/GoogleCloudPlatform/magic-modules/mmv1/api/resource"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/schemaversion"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/loader"
)

func TestBuildMMv1CatalogAndResolveSampleVersions(t *testing.T) {
	t.Parallel()

	gaProduct := &api.Product{
		Name:    "Example",
		ApiName: "example",
		Versions: []*product.Version{
			{Name: "ga", BaseUrl: "https://example.googleapis.com/v1/"},
			{Name: "beta", BaseUrl: "https://example.googleapis.com/v1beta1/"},
		},
	}
	gaProduct.Version = gaProduct.Versions[0]

	stepGA := &apiresource.Step{
		Name:                 "widget_basic",
		ConfigPath:           "widget_basic.tf.tmpl",
		TestHCLText:          "resource \"google_example_widget\" \"default\" {\n  name = \"tf-test-%{random_suffix}\"\n}\n",
		DocumentationHCLText: "resource \"google_example_widget\" \"default\" {\n  name = \"my-widget\"\n}\n",
	}
	stepBetaUnsetInDoc := &apiresource.Step{
		Name:                 "widget_beta_unset",
		ConfigPath:           "widget_beta_unset.tf.tmpl",
		TestHCLText:          "resource \"google_example_widget\" \"default\" {\n  name       = \"tf-test-%{random_suffix}\"\n  beta_field = null\n}\n",
		DocumentationHCLText: "resource \"google_example_widget\" \"default\" {\n  name = \"my-widget\"\n}\n",
	}

	gaRes := &api.Resource{
		Name:            "Widget",
		ProductMetadata: gaProduct,
		Properties: []*api.Type{
			{Name: "name", Type: "String"},
			{Name: "betaField", Type: "String", MinVersion: "beta"},
			{Name: "dualField", Type: "String", ExactVersion: "ga"},
			{Name: "dualField", Type: "String", MinVersion: "beta"},
			{
				Name:          "flattenedBlock",
				Type:          "NestedObject",
				FlattenObject: true,
				MinVersion:    "beta",
				Properties:    []*api.Type{{Name: "promotedBetaLeaf", Type: "String"}},
			},
		},
		IamPolicy: &apiresource.IamPolicy{MinVersion: "beta"},
		Samples: []*apiresource.Sample{
			{
				Name:              "widget_update",
				PrimaryResourceId: "default",
				Steps:             []*apiresource.Step{stepGA, stepBetaUnsetInDoc},
			},
		},
	}
	betaOnlyProduct := &api.Product{
		Name:     "BetaOnly",
		ApiName:  "betaonly",
		Versions: []*product.Version{{Name: "beta", BaseUrl: "https://betaonly.googleapis.com/v1beta1/"}},
	}
	betaOnlyProduct.Objects = []*api.Resource{{Name: "Thing", ProductMetadata: betaOnlyProduct}}
	gaProduct.Objects = []*api.Resource{gaRes}

	catalog := loader.BuildMMv1Catalog(map[string]*api.Product{
		"products/example":  gaProduct,
		"products/betaonly": betaOnlyProduct,
	})
	for _, tc := range []struct {
		kind  schemaversion.BlockKind
		typ   string
		field string
		want  string
	}{
		{schemaversion.KindResource, "google_example_widget", "name", "ga"},
		{schemaversion.KindResource, "google_example_widget", "beta_field", "beta"},
		{schemaversion.KindResource, "google_example_widget", "dual_field", "ga"},
		{schemaversion.KindResource, "google_example_widget", "promoted_beta_leaf", "beta"},
		{schemaversion.KindResource, "google_example_widget_iam_member", "", "beta"},
		{schemaversion.KindResource, "google_beta_only_thing", "", "beta"},
	} {
		got := catalog.TypeMinVersion(tc.kind, tc.typ)
		if tc.field != "" {
			got = catalog.FieldMinVersion(tc.kind, tc.typ, tc.field)
		}
		if got != tc.want {
			t.Errorf("catalog(%s, %s, %q) = %q, want %q", tc.kind, tc.typ, tc.field, got, tc.want)
		}
	}

	l := &loader.Loader{Products: map[string]*api.Product{"products/example": gaProduct}}
	l.ResolveSampleVersions()
	if stepGA.InferredTestMinVersion != "ga" || stepGA.InferredDocMinVersion != "ga" {
		t.Errorf("stepGA inferred (%q, %q), want (ga, ga)", stepGA.InferredTestMinVersion, stepGA.InferredDocMinVersion)
	}
	if stepBetaUnsetInDoc.InferredTestMinVersion != "beta" || stepBetaUnsetInDoc.InferredDocMinVersion != "ga" {
		t.Errorf("stepBetaUnsetInDoc inferred (%q, %q), want (beta, ga)", stepBetaUnsetInDoc.InferredTestMinVersion, stepBetaUnsetInDoc.InferredDocMinVersion)
	}
}

func TestResolveSampleVersionsAnnotationAndRedundantMinVersion(t *testing.T) {
	t.Parallel()

	gaProduct := &api.Product{
		Name:    "Example",
		ApiName: "example",
		Versions: []*product.Version{
			{Name: "ga", BaseUrl: "https://example.googleapis.com/v1/"},
			{Name: "beta", BaseUrl: "https://example.googleapis.com/v1beta1/"},
		},
	}
	gaProduct.Version = gaProduct.Versions[1]

	stepBeta := &apiresource.Step{
		Name:                 "widget_beta",
		ConfigPath:           "widget_beta.tf.tmpl",
		TestHCLText:          "resource \"google_example_widget\" \"default\" {\n  beta_field = \"on\"\n}\n",
		DocumentationHCLText: "resource \"google_example_widget\" \"default\" {\n  beta_field = \"on\"\n}\n",
	}
	redundantSample := &apiresource.Sample{
		Name:              "widget_redundant",
		PrimaryResourceId: "default",
		MinVersion:        "beta",
		TargetVersionName: "beta",
		Steps:             []*apiresource.Step{stepBeta},
	}
	nonSchemaBeta := &apiresource.Sample{
		Name:              "widget_non_schema",
		PrimaryResourceId: "default",
		MinVersion:        "beta",
		TargetVersionName: "beta",
		Steps: []*apiresource.Step{
			{
				Name:                 "widget_non_schema",
				ConfigPath:           "widget_non_schema.tf.tmpl",
				TestHCLText:          "resource \"google_example_widget\" \"default\" {\n  name = \"PRIVATE_NAT\"\n}\n",
				DocumentationHCLText: "resource \"google_example_widget\" \"default\" {\n  name = \"PRIVATE_NAT\"\n}\n",
			},
		},
	}

	gaRes := &api.Resource{
		Name:              "Widget",
		TargetVersionName: "beta",
		ProductMetadata:   gaProduct,
		Properties: []*api.Type{
			{Name: "name", Type: "String"},
			{Name: "betaField", Type: "String", MinVersion: "beta"},
		},
		Samples: []*apiresource.Sample{redundantSample, nonSchemaBeta},
	}
	gaProduct.Objects = []*api.Resource{gaRes}

	l := &loader.Loader{Products: map[string]*api.Product{"products/example": gaProduct}}
	l.ResolveSampleVersions()

	if errs := redundantSample.Validate("Widget"); len(errs) == 0 {
		t.Errorf("expected redundant min_version error, got none")
	}
	if errs := nonSchemaBeta.Validate("Widget"); len(errs) != 0 {
		t.Errorf("expected no error for non-schema beta sample, got %v", errs)
	}
	wantDoc := "resource \"google_example_widget\" \"default\" {\n  provider = google-beta\n  name = \"PRIVATE_NAT\"\n}\n"
	if nonSchemaBeta.Steps[0].DocumentationHCLText != wantDoc {
		t.Errorf("nonSchemaBeta doc =\n%s\nwant:\n%s", nonSchemaBeta.Steps[0].DocumentationHCLText, wantDoc)
	}
	if stepBeta.TestHCLText != "resource \"google_example_widget\" \"default\" {\n  beta_field = \"on\"\n}\n" {
		t.Errorf("stepBeta.TestHCLText unexpectedly modified: %s", stepBeta.TestHCLText)
	}
}
