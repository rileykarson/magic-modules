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

package loader

import (
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/product"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/schemaversion"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/google"
)

// BuildMMv1Catalog builds a schemaversion.Catalog from all MMv1 product and
// resource definitions (before ExcludeIfNotInVersion mutates Exclude flags).
func BuildMMv1Catalog(products map[string]*api.Product) *schemaversion.Catalog {
	c := schemaversion.NewCatalog()
	for _, p := range products {
		if p == nil {
			continue
		}
		prodLowest := productLowestVersionName(p)
		for _, r := range p.Objects {
			if r != nil {
				recordResourceInCatalog(c, p, r, prodLowest)
			}
		}
	}
	return c
}

func productLowestVersionName(p *api.Product) string {
	for _, ordered := range product.ORDER {
		for _, v := range p.Versions {
			if v.Name == ordered {
				return ordered
			}
		}
	}
	return "ga"
}

func resourceEffectiveMinVersion(r *api.Resource, prodLowest string) string {
	return schemaversion.MaxVersion(prodLowest, r.MinVersion)
}

func recordResourceInCatalog(c *schemaversion.Catalog, p *api.Product, r *api.Resource, prodLowest string) {
	resMinVer := resourceEffectiveMinVersion(r, prodLowest)

	if !r.IsExcluded() {
		tfName := r.TerraformName()
		recordTypeAndFields := func(kind schemaversion.BlockKind) {
			c.RecordType(kind, tfName, resMinVer)
			for _, f := range []string{"id", "project", "deletion_policy", "self_link"} {
				c.RecordField(kind, tfName, f, resMinVer)
			}
			recordPropertiesInCatalog(c, kind, tfName, "", r.Properties, resMinVer)
			recordPropertiesInCatalog(c, kind, tfName, "", r.Parameters, resMinVer)
			recordPropertiesInCatalog(c, kind, tfName, "", r.VirtualFields, resMinVer)
		}
		recordTypeAndFields(schemaversion.KindResource)
		if r.ShouldGenerateSingularDataSource() {
			recordTypeAndFields(schemaversion.KindData)
		}
		if r.GenerateListResource {
			c.RecordType(schemaversion.KindList, tfName, resMinVer)
			if p.Version != nil {
				for _, scope := range r.ListScopeProperties() {
					c.RecordField(schemaversion.KindList, tfName, google.Underscore(scope.Name), typeEffectiveMinVersion(scope, resMinVer))
				}
			}
		}
	}

	if r.IamPolicy != nil && !r.IamPolicy.Exclude {
		iamMinVer := schemaversion.MaxVersion(resMinVer, r.IamPolicy.MinVersion)
		iamBase := r.IamTerraformName()
		c.RecordType(schemaversion.KindResource, iamBase+"_policy", iamMinVer)
		c.RecordType(schemaversion.KindResource, iamBase+"_binding", iamMinVer)
		c.RecordType(schemaversion.KindResource, iamBase+"_member", iamMinVer)
		c.RecordType(schemaversion.KindData, iamBase+"_policy", iamMinVer)
		if r.IamPolicy.MemberListResource().ShouldGenerate() {
			c.RecordType(schemaversion.KindList, r.TerraformName()+"_iam_member", iamMinVer)
		}
	}
}

func typeEffectiveMinVersion(t *api.Type, parentMinVer string) string {
	if t.ExactVersion != "" {
		return schemaversion.MaxVersion(parentMinVer, t.ExactVersion)
	}
	return schemaversion.MaxVersion(parentMinVer, t.MinVersion)
}

func recordPropertiesInCatalog(c *schemaversion.Catalog, kind schemaversion.BlockKind, tfName, prefix string, props []*api.Type, parentMinVer string) {
	for _, prop := range props {
		if prop == nil || prop.Exclude {
			continue
		}
		propMinVer := typeEffectiveMinVersion(prop, parentMinVer)
		if prop.FlattenObject {
			recordPropertiesInCatalog(c, kind, tfName, prefix, prop.Properties, propMinVer)
			continue
		}
		fieldPath := google.Underscore(prop.Name)
		if prefix != "" {
			fieldPath = prefix + "." + fieldPath
		}
		c.RecordField(kind, tfName, fieldPath, propMinVer)

		switch {
		case prop.IsA("NestedObject"):
			recordPropertiesInCatalog(c, kind, tfName, fieldPath, prop.Properties, propMinVer)
		case prop.IsA("Array") && prop.ItemType != nil && prop.ItemType.IsA("NestedObject"):
			recordPropertiesInCatalog(c, kind, tfName, fieldPath, prop.ItemType.Properties, typeEffectiveMinVersion(prop.ItemType, propMinVer))
		case prop.IsA("Map") && prop.ValueType != nil && prop.ValueType.IsA("NestedObject"):
			recordPropertiesInCatalog(c, kind, tfName, fieldPath, prop.ValueType.Properties, typeEffectiveMinVersion(prop.ValueType, propMinVer))
		}
	}
}

// ResolveSampleVersions builds the MMv1 schema version catalog (including
// out-of-version products) and infers minimum provider versions for every
// loaded sample step. In Phase 1 (shadow mode), inferred versions are recorded
// on each Step without changing filtering or rewriting HCL.
func (l *Loader) ResolveSampleVersions() {
	if l.SchemaCatalog == nil {
		allProducts := make(map[string]*api.Product, len(l.Products)+len(l.catalogOnlyProducts))
		for k, p := range l.catalogOnlyProducts {
			allProducts[k] = p
		}
		for k, p := range l.Products {
			allProducts[k] = p
		}
		l.SchemaCatalog = BuildMMv1Catalog(allProducts)
	}

	for _, p := range l.Products {
		for _, r := range p.Objects {
			for _, sample := range r.Samples {
				for _, step := range sample.Steps {
					if step.TestHCLText != "" {
						if v, err := schemaversion.AnalyzeHCL(step.TestHCLText, step.ConfigPath, l.SchemaCatalog); err != nil {
							step.HCLParseErr = err
						} else {
							step.InferredTestMinVersion = v
						}
					}
					if step.DocumentationHCLText != "" {
						if v, err := schemaversion.AnalyzeHCL(step.DocumentationHCLText, step.ConfigPath, l.SchemaCatalog); err != nil {
							if step.HCLParseErr == nil {
								step.HCLParseErr = err
							}
						} else {
							step.InferredDocMinVersion = v
						}
					}
				}
			}
		}
	}
}
