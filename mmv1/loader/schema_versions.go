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
	"os"
	"path/filepath"
	"reflect"
	"slices"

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
			if r == nil {
				continue
			}
			recordResourceInCatalog(c, p, r, prodLowest)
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
	if r.MinVersion != "" {
		return schemaversion.MaxVersion(prodLowest, r.MinVersion)
	}
	return prodLowest
}

func recordResourceInCatalog(c *schemaversion.Catalog, p *api.Product, r *api.Resource, prodLowest string) {
	resMinVer := resourceEffectiveMinVersion(r, prodLowest)

	if !r.IsExcluded() {
		tfName := r.TerraformName()
		c.RecordType(schemaversion.KindResource, tfName, resMinVer)
		recordStandardResourceFields(c, schemaversion.KindResource, tfName, resMinVer)
		recordPropertiesInCatalog(c, schemaversion.KindResource, tfName, "", r.Properties, resMinVer)
		recordPropertiesInCatalog(c, schemaversion.KindResource, tfName, "", r.Parameters, resMinVer)
		recordPropertiesInCatalog(c, schemaversion.KindResource, tfName, "", r.VirtualFields, resMinVer)

		if r.ShouldGenerateSingularDataSource() {
			c.RecordType(schemaversion.KindData, tfName, resMinVer)
			recordStandardResourceFields(c, schemaversion.KindData, tfName, resMinVer)
			recordPropertiesInCatalog(c, schemaversion.KindData, tfName, "", r.Properties, resMinVer)
			recordPropertiesInCatalog(c, schemaversion.KindData, tfName, "", r.Parameters, resMinVer)
			recordPropertiesInCatalog(c, schemaversion.KindData, tfName, "", r.VirtualFields, resMinVer)
		}

		if r.GenerateListResource {
			c.RecordType(schemaversion.KindList, tfName, resMinVer)
			if p.Version != nil {
				for _, scope := range r.ListScopeProperties() {
					scopeVer := typeEffectiveMinVersion(scope, resMinVer)
					c.RecordField(schemaversion.KindList, tfName, google.Underscore(scope.Name), scopeVer)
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

func recordStandardResourceFields(c *schemaversion.Catalog, kind schemaversion.BlockKind, tfName, resMinVer string) {
	c.RecordField(kind, tfName, "id", resMinVer)
	c.RecordField(kind, tfName, "project", resMinVer)
	c.RecordField(kind, tfName, "deletion_policy", resMinVer)
	c.RecordField(kind, tfName, "self_link", resMinVer)
}

func typeEffectiveMinVersion(t *api.Type, parentMinVer string) string {
	if t.ExactVersion != "" {
		return schemaversion.MaxVersion(parentMinVer, t.ExactVersion)
	}
	if t.MinVersion != "" {
		return schemaversion.MaxVersion(parentMinVer, t.MinVersion)
	}
	return parentMinVer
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

		name := google.Underscore(prop.Name)
		fieldPath := name
		if prefix != "" {
			fieldPath = prefix + "." + name
		}
		c.RecordField(kind, tfName, fieldPath, propMinVer)

		switch {
		case prop.IsA("NestedObject"):
			recordPropertiesInCatalog(c, kind, tfName, fieldPath, prop.Properties, propMinVer)
		case prop.IsA("Array") && prop.ItemType != nil && prop.ItemType.IsA("NestedObject"):
			itemMinVer := typeEffectiveMinVersion(prop.ItemType, propMinVer)
			recordPropertiesInCatalog(c, kind, tfName, fieldPath, prop.ItemType.Properties, itemMinVer)
		case prop.IsA("Map") && prop.ValueType != nil && prop.ValueType.IsA("NestedObject"):
			valMinVer := typeEffectiveMinVersion(prop.ValueType, propMinVer)
			recordPropertiesInCatalog(c, kind, tfName, fieldPath, prop.ValueType.Properties, valMinVer)
		}
	}
}

// LoadMMv1CatalogFromDir loads all MMv1 product/resource definitions from
// baseDirectory (and optional overrideDirectory) across all provider versions
// and returns the resulting MMv1-only schema version catalog.
func LoadMMv1CatalogFromDir(baseDirectory, overrideDirectory string) (*schemaversion.Catalog, error) {
	ofs, err := google.NewOverlayFS(overrideDirectory, baseDirectory)
	if err != nil {
		return nil, fmt.Errorf("creating overlay fs: %w", err)
	}
	wrappedFS := NewVarsReplacingFS(ofs)
	// Load at the highest version in product.ORDER so every product/resource is visible
	// before ExcludeIfNotInVersion runs.
	highestVersion := product.ORDER[len(product.ORDER)-1]
	l := NewLoader(Config{
		Version:           highestVersion,
		BaseDirectory:     baseDirectory,
		OverrideDirectory: overrideDirectory,
		Sysfs:             wrappedFS,
	})
	products, err := l.loadAllProductsForCatalogOnly()
	if err != nil {
		return nil, err
	}
	return BuildMMv1Catalog(products), nil
}

// loadAllProductsForCatalogOnly loads all product and resource YAMLs without
// rendering sample templates or running validation.
func (l *Loader) loadAllProductsForCatalogOnly() (map[string]*api.Product, error) {
	allProductFiles, err := l.discoverProductDirs()
	if err != nil {
		return nil, err
	}
	products := make(map[string]*api.Product, len(allProductFiles))
	for _, productName := range allProductFiles {
		p, err := l.loadProductMetadataOnly(productName)
		if err != nil {
			return nil, fmt.Errorf("loading catalog product %s: %w", productName, err)
		}
		products[productName] = p
	}
	return products, nil
}

func (l *Loader) loadProductMetadataOnly(productName string) (*api.Product, error) {
	p := &api.Product{}
	productYamlPath := filepath.Join(productName, "product.yaml")

	var productOverridePath string
	if l.overrideDirectory != "" {
		productOverridePath = filepath.Join(l.overrideDirectory, productYamlPath)
	}
	baseProductPath := filepath.Join(l.baseDirectory, productYamlPath)

	baseProductExists := Exists(baseProductPath)
	overrideProductExists := Exists(productOverridePath)
	if !(baseProductExists || overrideProductExists) {
		return nil, fmt.Errorf("%s does not contain a product.yaml file", productName)
	}

	if overrideProductExists {
		if baseProductExists {
			api.Compile(baseProductPath, p)
			overrideApiProduct := &api.Product{}
			api.Compile(productOverridePath, overrideApiProduct)
			api.Merge(reflect.ValueOf(p).Elem(), reflect.ValueOf(*overrideApiProduct), l.version)
		} else {
			api.Compile(productOverridePath, p)
		}
	} else {
		api.Compile(baseProductPath, p)
	}

	p.PackagePath = productName
	p.Version = p.VersionObjOrClosest(productLowestVersionName(p))
	resources, err := l.loadResourcesMetadataOnly(p)
	if err != nil {
		return nil, err
	}
	p.Objects = resources
	return p, nil
}

func (l *Loader) loadResourcesMetadataOnly(p *api.Product) ([]*api.Resource, error) {
	var resources []*api.Resource

	resourceFiles, err := filepath.Glob(filepath.Join(l.baseDirectory, p.PackagePath, "*"))
	if err != nil {
		return nil, fmt.Errorf("cannot get resource files: %w", err)
	}

	for _, resourceYamlPath := range resourceFiles {
		if filepath.Base(resourceYamlPath) == "product.yaml" || filepath.Ext(resourceYamlPath) != ".yaml" {
			continue
		}
		relPath, err := filepath.Rel(l.baseDirectory, resourceYamlPath)
		if err != nil {
			return nil, err
		}
		if l.overrideDirectory != "" && Exists(l.overrideDirectory, relPath) {
			continue
		}
		r := l.compileResourceMetadataOnly(p, resourceYamlPath, "")
		resources = append(resources, r)
	}

	if l.overrideDirectory != "" {
		overrideFiles, err := filepath.Glob(filepath.Join(l.overrideDirectory, p.PackagePath, "*"))
		if err != nil {
			return nil, fmt.Errorf("cannot get override files: %w", err)
		}
		for _, overrideYamlPath := range overrideFiles {
			if filepath.Base(overrideYamlPath) == "product.yaml" || filepath.Ext(overrideYamlPath) != ".yaml" {
				continue
			}
			baseResourcePath := filepath.Join(l.baseDirectory, p.PackagePath, filepath.Base(overrideYamlPath))
			r := l.compileResourceMetadataOnly(p, baseResourcePath, overrideYamlPath)
			resources = append(resources, r)
		}
	}

	return resources, nil
}

func (l *Loader) compileResourceMetadataOnly(p *api.Product, baseResourcePath, overrideResourcePath string) *api.Resource {
	r := &api.Resource{}
	baseExists := Exists(baseResourcePath)
	if overrideResourcePath != "" {
		if baseExists {
			api.Compile(baseResourcePath, r)
			overrideResource := &api.Resource{}
			api.Compile(overrideResourcePath, overrideResource)
			api.Merge(reflect.ValueOf(r).Elem(), reflect.ValueOf(*overrideResource), l.version)
		} else {
			api.Compile(overrideResourcePath, r)
		}
	} else {
		api.Compile(baseResourcePath, r)
	}
	if p.Version != nil {
		r.TargetVersionName = p.Version.Name
	} else {
		r.TargetVersionName = l.version
	}
	r.SetDefault(p)
	r.Properties = r.AddExtraFields(r.PropertiesWithExcluded(), nil)
	r.SetDefault(p)
	return r
}

// BuildSchemaCatalog builds and caches the unified schema version catalog
// combining all loaded MMv1 products (including out-of-version products) with
// the checked-in handwritten beta schema manifest (and any override manifest).
func (l *Loader) BuildSchemaCatalog() (*schemaversion.Catalog, error) {
	allProducts := make(map[string]*api.Product, len(l.Products)+len(l.catalogOnlyProducts))
	for k, p := range l.catalogOnlyProducts {
		allProducts[k] = p
	}
	for k, p := range l.Products {
		allProducts[k] = p
	}

	c := BuildMMv1Catalog(allProducts)

	manifest, err := schemaversion.DefaultHandwrittenManifest()
	if err != nil {
		return nil, err
	}
	if l.overrideDirectory != "" {
		overrideManifestPath := filepath.Join(l.overrideDirectory, "handwritten_beta_schemas.yaml")
		if data, readErr := os.ReadFile(overrideManifestPath); readErr == nil {
			overlay, parseErr := schemaversion.ParseHandwrittenManifest(data)
			if parseErr != nil {
				return nil, fmt.Errorf("parsing override manifest %s: %w", overrideManifestPath, parseErr)
			}
			manifest.Merge(overlay)
		}
	}

	c.ApplyHandwrittenManifest(manifest)
	l.SchemaCatalog = c
	return c, nil
}

// ResolveSampleVersions infers minimum provider versions for every loaded sample
// step across l.Products using l.SchemaCatalog (building it if needed),
// annotates non-GA documentation HCL with `provider = google-<ver>`, and
// recomputes active test sample config funcs and slugs.
func (l *Loader) ResolveSampleVersions() error {
	if l.SchemaCatalog == nil {
		if _, err := l.BuildSchemaCatalog(); err != nil {
			return err
		}
	}

	for _, p := range l.Products {
		prodLowest := productLowestVersionName(p)
		for _, r := range p.Objects {
			resMinVer := resourceEffectiveMinVersion(r, prodLowest)
			for _, sample := range r.Samples {
				sample.ResetMinVersionErrors()
				for _, step := range sample.Steps {
					if step.TestHCLText != "" {
						res, err := schemaversion.AnalyzeHCL(step.TestHCLText, step.ConfigPath, l.SchemaCatalog)
						if err != nil {
							step.HCLParseErr = err
							google.LogVerbose("HCL parse error in test config %s: %v", step.ConfigPath, err)
						} else {
							step.InferredTestMinVersion = res.MinVersion
							step.InferredBetaReasons = res.Reasons
						}
					}
					if step.DocumentationHCLText != "" {
						res, err := schemaversion.AnalyzeHCL(step.DocumentationHCLText, step.ConfigPath, l.SchemaCatalog)
						if err != nil {
							if step.HCLParseErr == nil {
								step.HCLParseErr = err
							}
							google.LogVerbose("HCL parse error in doc config %s: %v", step.ConfigPath, err)
						} else {
							step.InferredDocMinVersion = res.MinVersion
							// When a var expands to a full HCL block in docs (while TestHCLText
							// only sees a %{var} placeholder), propagate inferred doc version
							// into InferredTestMinVersion as well.
							step.InferredTestMinVersion = schemaversion.MaxVersion(step.InferredTestMinVersion, res.MinVersion)
							if len(step.InferredBetaReasons) == 0 {
								step.InferredBetaReasons = res.Reasons
							}
						}
					}

					effDocVer := schemaversion.MaxVersion(resMinVer, sample.MinVersion, step.MinVersion, step.InferredDocMinVersion)
					step.ResolvedDocMinVersion = effDocVer
					if step.DocumentationHCLText != "" && schemaversion.VersionIndex(effDocVer) > schemaversion.VersionIndex("ga") {
						annotated, err := schemaversion.AnnotateProvider(step.DocumentationHCLText, step.ConfigPath, effDocVer)
						if err != nil {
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
	return nil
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
				testEff := schemaversion.MaxVersion(resMinVer, st.InferredTestMinVersion)
				if !schemaversion.VersionAtLeast(testEff, sample.MinVersion) {
					allCovered = false
					break
				}
				if st.ShouldGenerateDoc(idx, sample) {
					if st.InferredDocMinVersion == "" {
						allCovered = false
						break
					}
					docEff := schemaversion.MaxVersion(resMinVer, st.InferredDocMinVersion)
					if !schemaversion.VersionAtLeast(docEff, sample.MinVersion) {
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
				"redundant `min_version: %s` on sample %q of resource %q; omit `min_version` when the resource or referenced HCL schemas already require %s or higher",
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
			docOK := true
			if st.ShouldGenerateDoc(idx, sample) {
				docOK = st.InferredDocMinVersion != "" &&
					schemaversion.VersionAtLeast(schemaversion.MaxVersion(resMinVer, sample.MinVersion, st.InferredDocMinVersion), st.MinVersion)
			}
			if schemaversion.VersionAtLeast(effTest, st.MinVersion) && docOK {
				redundant = true
			}
		}
		if redundant {
			sample.AddMinVersionError(fmt.Errorf(
				"redundant `min_version: %s` on step %q of sample %q in resource %q; omit `min_version` when the resource, parent sample, or referenced HCL schemas already require %s or higher",
				st.MinVersion, st.Name, sample.Name, resourceName, st.MinVersion,
			))
		}
	}
}

func (l *Loader) discoverProductDirs() ([]string, error) {
	var allProductFiles []string
	files, err := filepath.Glob(filepath.Join(l.baseDirectory, "products/**/product.yaml"))
	if err != nil {
		return nil, err
	}
	for _, filePath := range files {
		dir := filepath.Dir(filePath)
		allProductFiles = append(allProductFiles, fmt.Sprintf("products/%s", filepath.Base(dir)))
	}
	if l.overrideDirectory != "" {
		overrideFiles, err := filepath.Glob(filepath.Join(l.overrideDirectory, "products/**/product.yaml"))
		if err != nil {
			return nil, err
		}
		for _, filePath := range overrideFiles {
			rel, err := filepath.Rel(l.overrideDirectory, filePath)
			if err != nil {
				return nil, err
			}
			productFile := fmt.Sprintf("products/%s", filepath.Base(filepath.Dir(rel)))
			if !slices.Contains(allProductFiles, productFile) {
				allProductFiles = append(allProductFiles, productFile)
			}
		}
	}
	return allProductFiles, nil
}
