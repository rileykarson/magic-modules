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
	"fmt"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/product"
	apiresource "github.com/GoogleCloudPlatform/magic-modules/mmv1/api/resource"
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
// out-of-version products), infers minimum provider versions for every loaded
// sample step, annotates non-GA documentation HCL with `provider = google-<ver>`,
// validates redundant explicit sample/step `min_version` annotations, and
// recomputes active test config funcs and slugs.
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
		prodLowest := productLowestVersionName(p)
		for _, r := range p.Objects {
			resMinVer := resourceEffectiveMinVersion(r, prodLowest)
			for _, sample := range r.Samples {
				sample.ResetMinVersionErrors()
				for _, step := range sample.Steps {
					if step.TestHCLText != "" {
						if v, err := schemaversion.AnalyzeHCL(step.TestHCLText, step.ConfigPath, l.SchemaCatalog); err != nil {
							step.HCLParseErr = err
							google.LogVerbose("HCL parse error in test config %s: %v", step.ConfigPath, err)
						} else {
							step.InferredTestMinVersion = v
						}
					}
					if step.DocumentationHCLText != "" {
						if v, err := schemaversion.AnalyzeHCL(step.DocumentationHCLText, step.ConfigPath, l.SchemaCatalog); err != nil {
							if step.HCLParseErr == nil {
								step.HCLParseErr = err
							}
							google.LogVerbose("HCL parse error in doc config %s: %v", step.ConfigPath, err)
						} else {
							step.InferredDocMinVersion = v
							step.InferredTestMinVersion = schemaversion.MaxVersion(step.InferredTestMinVersion, v)
						}
					}

					effDocVer := schemaversion.MaxVersion(resMinVer, sample.MinVersion, step.MinVersion, step.InferredDocMinVersion)
					step.ResolvedDocMinVersion = effDocVer
					if step.DocumentationHCLText != "" && schemaversion.VersionIndex(effDocVer) > schemaversion.VersionIndex("ga") {
						if annotated, err := schemaversion.AnnotateProvider(step.DocumentationHCLText, step.ConfigPath, effDocVer); err != nil {
							google.LogVerbose("Skipping provider annotation for %s due to HCL parse error: %v", step.ConfigPath, err)
						} else {
							step.DocumentationHCLText = annotated
						}
					}
				}
				checkRedundantSampleMinVersion(r.Name, resMinVer, sample)
			}
			r.FinalizeSampleSetUp(l.sysfs)
		}
	}
}

func checkRedundantSampleMinVersion(resourceName, resMinVer string, sample *apiresource.Sample) {
	if sample.MinVersion != "" {
		redundant := schemaversion.VersionAtLeast(resMinVer, sample.MinVersion)
		if !redundant && len(sample.Steps) > 0 {
			allCovered := true
			for idx, st := range sample.Steps {
				if st.HCLParseErr != nil || st.InferredTestMinVersion == "" {
					allCovered = false
					break
				}
				if !schemaversion.VersionAtLeast(schemaversion.MaxVersion(resMinVer, st.InferredTestMinVersion), sample.MinVersion) {
					allCovered = false
					break
				}
				if st.ShouldGenerateDoc(idx, sample) {
					if st.InferredDocMinVersion == "" ||
						!schemaversion.VersionAtLeast(schemaversion.MaxVersion(resMinVer, st.InferredDocMinVersion), sample.MinVersion) {
						allCovered = false
						break
					}
				}
			}
			if allCovered {
				redundant = true
			}
		}
		if redundant {
			sample.AddMinVersionError(fmt.Errorf(
				"redundant `min_version: %s` on sample %q of resource %q; omit `min_version` when the resource or referenced MMv1 HCL schemas already require %s or higher",
				sample.MinVersion, sample.Name, resourceName, sample.MinVersion,
			))
		}
	}

	for idx, st := range sample.Steps {
		if st.MinVersion == "" {
			continue
		}
		redundant := schemaversion.VersionAtLeast(schemaversion.MaxVersion(resMinVer, sample.MinVersion), st.MinVersion)
		if !redundant && st.HCLParseErr == nil && st.InferredTestMinVersion != "" {
			effTest := schemaversion.MaxVersion(resMinVer, sample.MinVersion, st.InferredTestMinVersion)
			docOK := !st.ShouldGenerateDoc(idx, sample) || (st.InferredDocMinVersion != "" &&
				schemaversion.VersionAtLeast(schemaversion.MaxVersion(resMinVer, sample.MinVersion, st.InferredDocMinVersion), st.MinVersion))
			if schemaversion.VersionAtLeast(effTest, st.MinVersion) && docOK {
				redundant = true
			}
		}
		if redundant {
			sample.AddMinVersionError(fmt.Errorf(
				"redundant `min_version: %s` on step %q of sample %q in resource %q; omit `min_version` when the resource, parent sample, or referenced MMv1 HCL schemas already require %s or higher",
				st.MinVersion, st.Name, sample.Name, resourceName, st.MinVersion,
			))
		}
	}
}
