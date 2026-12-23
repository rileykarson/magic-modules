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

package schemaversion

import (
	"slices"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/product"
)

// BlockKind identifies a Terraform top-level schema-bearing HCL block type.
type BlockKind string

const (
	KindResource  BlockKind = "resource"
	KindData      BlockKind = "data"
	KindEphemeral BlockKind = "ephemeral"
	KindList      BlockKind = "list"
	KindAction    BlockKind = "action"
)

// NormalizeVersion normalizes empty version names to "ga".
func NormalizeVersion(v string) string {
	if v == "" {
		return "ga"
	}
	return v
}

// VersionIndex returns the position of v in product.ORDER (treating "" as "ga").
// Unknown versions return -1.
func VersionIndex(v string) int {
	return slices.Index(product.ORDER, NormalizeVersion(v))
}

// MaxVersion returns the highest (most pre-GA) provider version among versions
// according to product.ORDER (ga < beta < nightly < alpha < private < internal).
func MaxVersion(versions ...string) string {
	best := "ga"
	bestIdx := VersionIndex(best)
	for _, v := range versions {
		nv := NormalizeVersion(v)
		if idx := VersionIndex(nv); idx > bestIdx {
			best = nv
			bestIdx = idx
		}
	}
	return best
}

// MinVersion returns the lower (more stable) of two provider versions
// according to product.ORDER.
func MinVersion(a, b string) string {
	na, nb := NormalizeVersion(a), NormalizeVersion(b)
	ia, ib := VersionIndex(na), VersionIndex(nb)
	if ia == -1 {
		return nb
	}
	if ib == -1 {
		return na
	}
	if ib < ia {
		return nb
	}
	return na
}

// VersionAtLeast reports whether targetVersion is at least requiredMinVersion
// in product.ORDER (e.g. VersionAtLeast("beta", "ga") == true,
// VersionAtLeast("ga", "beta") == false).
func VersionAtLeast(targetVersion, requiredMinVersion string) bool {
	return VersionIndex(targetVersion) >= VersionIndex(requiredMinVersion)
}

// Catalog maps Terraform resource/data/ephemeral/list/action types and field
// paths to the minimum provider version (from product.ORDER) in which they exist.
//
// Recording uses minimum-wins semantics: if a type or field exists in both "ga"
// and "beta" (for example, dual-defined YAML properties with exact_version: ga
// and min_version: beta), its recorded minimum version is "ga".
type Catalog struct {
	typeMinVersion  map[BlockKind]map[string]string
	fieldMinVersion map[BlockKind]map[string]map[string]string
}

// NewCatalog creates an empty schema version catalog.
func NewCatalog() *Catalog {
	return &Catalog{
		typeMinVersion:  make(map[BlockKind]map[string]string),
		fieldMinVersion: make(map[BlockKind]map[string]map[string]string),
	}
}

// RecordType records that typeName of kind is available starting at minVersion.
// If already recorded, the lower (more stable) version wins.
func (c *Catalog) RecordType(kind BlockKind, typeName, minVersion string) {
	if typeName == "" {
		return
	}
	minVersion = NormalizeVersion(minVersion)
	if c.typeMinVersion[kind] == nil {
		c.typeMinVersion[kind] = make(map[string]string)
	}
	if existing, ok := c.typeMinVersion[kind][typeName]; ok {
		c.typeMinVersion[kind][typeName] = MinVersion(existing, minVersion)
	} else {
		c.typeMinVersion[kind][typeName] = minVersion
	}
}

// RecordField records that fieldPath on typeName of kind is available starting
// at minVersion. If already recorded, the lower (more stable) version wins.
func (c *Catalog) RecordField(kind BlockKind, typeName, fieldPath, minVersion string) {
	if typeName == "" || fieldPath == "" {
		return
	}
	minVersion = NormalizeVersion(minVersion)
	if c.fieldMinVersion[kind] == nil {
		c.fieldMinVersion[kind] = make(map[string]map[string]string)
	}
	if c.fieldMinVersion[kind][typeName] == nil {
		c.fieldMinVersion[kind][typeName] = make(map[string]string)
	}
	if existing, ok := c.fieldMinVersion[kind][typeName][fieldPath]; ok {
		c.fieldMinVersion[kind][typeName][fieldPath] = MinVersion(existing, minVersion)
	} else {
		c.fieldMinVersion[kind][typeName][fieldPath] = minVersion
	}
}

// ApplyHandwrittenManifest merges handwritten beta-only types and fields into c.
// Existing GA entries recorded from MMv1 are never downgraded to beta.
func (c *Catalog) ApplyHandwrittenManifest(m *HandwrittenManifest) {
	if m == nil {
		return
	}
	c.applyCategory(KindResource, &m.Resources)
	c.applyCategory(KindData, &m.DataSources)
	c.applyCategory(KindEphemeral, &m.EphemeralResources)
	c.applyCategory(KindList, &m.ListResources)
	c.applyCategory(KindAction, &m.Actions)
}

func (c *Catalog) applyCategory(kind BlockKind, cat *CategoryManifest) {
	for _, typeName := range cat.BetaOnlyTypes {
		c.RecordType(kind, typeName, "beta")
	}
	for typeName, fields := range cat.BetaOnlyFields {
		c.RecordType(kind, typeName, "ga")
		for _, fieldPath := range fields {
			c.RecordField(kind, typeName, fieldPath, "beta")
		}
	}
}

// TypeMinVersion returns the minimum provider version required by typeName of
// kind, defaulting to "ga" if not recorded.
func (c *Catalog) TypeMinVersion(kind BlockKind, typeName string) string {
	if c == nil {
		return "ga"
	}
	if m := c.typeMinVersion[kind]; m != nil {
		if v, ok := m[typeName]; ok {
			return v
		}
	}
	return "ga"
}

// FieldMinVersion returns the minimum provider version required by fieldPath on
// typeName of kind, defaulting to "ga" if not recorded.
//
// For data sources that share a type name with an MMv1 resource (many handwritten
// singular data sources derive their schema via DatasourceSchemaFromResourceSchema),
// if no explicit data-source field entry exists, this falls back to the managed
// resource's field version.
func (c *Catalog) FieldMinVersion(kind BlockKind, typeName, fieldPath string) string {
	if c == nil {
		return "ga"
	}
	if tm := c.fieldMinVersion[kind]; tm != nil {
		if fm := tm[typeName]; fm != nil {
			if v, ok := fm[fieldPath]; ok {
				return v
			}
		}
	}
	if kind == KindData {
		if tm := c.fieldMinVersion[KindResource]; tm != nil {
			if fm := tm[typeName]; fm != nil {
				if v, ok := fm[fieldPath]; ok {
					return v
				}
			}
		}
	}
	return "ga"
}

// HasBetaOrHigherType reports whether the catalog already records typeName of
// kind with a minimum version strictly higher than "ga".
func (c *Catalog) HasBetaOrHigherType(kind BlockKind, typeName string) bool {
	return VersionIndex(c.TypeMinVersion(kind, typeName)) > VersionIndex("ga")
}

// HasBetaOrHigherField reports whether the catalog already records fieldPath on
// typeName of kind with a minimum version strictly higher than "ga".
func (c *Catalog) HasBetaOrHigherField(kind BlockKind, typeName, fieldPath string) bool {
	return VersionIndex(c.FieldMinVersion(kind, typeName, fieldPath)) > VersionIndex("ga")
}
