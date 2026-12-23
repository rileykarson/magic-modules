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

func TestBuildMMv1Catalog(t *testing.T) {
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
				Properties: []*api.Type{
					{Name: "promotedBetaLeaf", Type: "String"},
				},
			},
			{
				Name: "nestedArray",
				Type: "Array",
				ItemType: &api.Type{
					Type: "NestedObject",
					Properties: []*api.Type{
						{Name: "gaItem", Type: "String"},
						{Name: "betaItem", Type: "String", MinVersion: "beta"},
					},
				},
			},
		},
		IamPolicy: &apiresource.IamPolicy{
			MinVersion: "beta",
		},
		GenerateListResource: true,
	}

	betaRes := &api.Resource{
		Name:            "BetaGadget",
		MinVersion:      "beta",
		ProductMetadata: gaProduct,
		Properties: []*api.Type{
			{Name: "name", Type: "String"},
		},
	}

	gaProduct.Objects = []*api.Resource{gaRes, betaRes}

	betaOnlyProduct := &api.Product{
		Name:    "BetaOnly",
		ApiName: "betaonly",
		Versions: []*product.Version{
			{Name: "beta", BaseUrl: "https://betaonly.googleapis.com/v1beta1/"},
		},
	}
	betaOnlyRes := &api.Resource{
		Name:            "Thing",
		ProductMetadata: betaOnlyProduct,
		Properties: []*api.Type{
			{Name: "name", Type: "String"},
		},
	}
	betaOnlyProduct.Objects = []*api.Resource{betaOnlyRes}

	catalog := loader.BuildMMv1Catalog(map[string]*api.Product{
		"products/example":  gaProduct,
		"products/betaonly": betaOnlyProduct,
	})

	checks := []struct {
		kind  schemaversion.BlockKind
		typ   string
		field string
		want  string
	}{
		{schemaversion.KindResource, "google_example_widget", "", "ga"},
		{schemaversion.KindResource, "google_example_widget", "name", "ga"},
		{schemaversion.KindResource, "google_example_widget", "beta_field", "beta"},
		{schemaversion.KindResource, "google_example_widget", "dual_field", "ga"},
		{schemaversion.KindResource, "google_example_widget", "promoted_beta_leaf", "beta"},
		{schemaversion.KindResource, "google_example_widget", "nested_array.ga_item", "ga"},
		{schemaversion.KindResource, "google_example_widget", "nested_array.beta_item", "beta"},
		{schemaversion.KindResource, "google_example_widget_iam_member", "", "beta"},
		{schemaversion.KindData, "google_example_widget_iam_policy", "", "beta"},
		{schemaversion.KindList, "google_example_widget", "", "ga"},
		{schemaversion.KindResource, "google_example_beta_gadget", "", "beta"},
		{schemaversion.KindResource, "google_beta_only_thing", "", "beta"},
	}

	for _, tc := range checks {
		var got string
		if tc.field == "" {
			got = catalog.TypeMinVersion(tc.kind, tc.typ)
		} else {
			got = catalog.FieldMinVersion(tc.kind, tc.typ, tc.field)
		}
		if got != tc.want {
			t.Errorf("catalog(%s, %s, %q) = %q, want %q", tc.kind, tc.typ, tc.field, got, tc.want)
		}
	}
}

func TestResolveSampleVersionsShadowMode(t *testing.T) {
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
		},
		Samples: []*apiresource.Sample{
			{
				Name:              "widget_update",
				PrimaryResourceId: "default",
				Steps:             []*apiresource.Step{stepGA, stepBetaUnsetInDoc},
			},
		},
	}
	gaProduct.Objects = []*api.Resource{gaRes}

	l := &loader.Loader{
		Products: map[string]*api.Product{
			"products/example": gaProduct,
		},
	}

	if err := l.ResolveSampleVersions(); err != nil {
		t.Fatalf("ResolveSampleVersions failed: %v", err)
	}

	if stepGA.InferredTestMinVersion != "ga" || stepGA.InferredDocMinVersion != "ga" {
		t.Errorf("stepGA inferred (%q, %q), want (ga, ga)", stepGA.InferredTestMinVersion, stepGA.InferredDocMinVersion)
	}
	// When a beta field is set to `null` in TestHCLText (to unset it) and omitted
	// from DocumentationHCLText, test inference must require beta while doc stays ga.
	if stepBetaUnsetInDoc.InferredTestMinVersion != "beta" {
		t.Errorf("stepBetaUnsetInDoc.InferredTestMinVersion = %q, want beta", stepBetaUnsetInDoc.InferredTestMinVersion)
	}
	if stepBetaUnsetInDoc.InferredDocMinVersion != "ga" {
		t.Errorf("stepBetaUnsetInDoc.InferredDocMinVersion = %q, want ga", stepBetaUnsetInDoc.InferredDocMinVersion)
	}
}
