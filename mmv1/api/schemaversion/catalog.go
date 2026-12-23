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

// MinVersion returns the lower (more stable) of two provider versions.
func MinVersion(a, b string) string {
	na, nb := NormalizeVersion(a), NormalizeVersion(b)
	ia, ib := VersionIndex(na), VersionIndex(nb)
	if ib >= 0 && (ia < 0 || ib < ia) {
		return nb
	}
	return na
}

// VersionAtLeast reports whether target is at or above required in product.ORDER.
func VersionAtLeast(target, required string) bool {
	return VersionIndex(target) >= VersionIndex(required)
}

type typeKey struct {
	kind   BlockKind
	tfType string
}

// Catalog maps Terraform types and dotted field paths to their minimum
// provider version. When the same type or field is recorded multiple times
// (for example, dual exact_version: ga and min_version: beta definitions),
// the lowest (most stable) version wins.
type Catalog struct {
	types  map[typeKey]string
	fields map[typeKey]map[string]string
}

func NewCatalog() *Catalog {
	return &Catalog{
		types:  make(map[typeKey]string),
		fields: make(map[typeKey]map[string]string),
	}
}

func (c *Catalog) RecordType(kind BlockKind, tfType, version string) {
	k := typeKey{kind: kind, tfType: tfType}
	nv := NormalizeVersion(version)
	if cur, ok := c.types[k]; ok {
		c.types[k] = MinVersion(cur, nv)
	} else {
		c.types[k] = nv
	}
}

func (c *Catalog) RecordField(kind BlockKind, tfType, fieldPath, version string) {
	k := typeKey{kind: kind, tfType: tfType}
	nv := NormalizeVersion(version)
	if c.fields[k] == nil {
		c.fields[k] = make(map[string]string)
	}
	if cur, ok := c.fields[k][fieldPath]; ok {
		c.fields[k][fieldPath] = MinVersion(cur, nv)
	} else {
		c.fields[k][fieldPath] = nv
	}
}

// TypeMinVersion returns the minimum provider version of a Terraform type,
// defaulting to "ga" if unknown.
func (c *Catalog) TypeMinVersion(kind BlockKind, tfType string) string {
	if c == nil {
		return "ga"
	}
	if v, ok := c.types[typeKey{kind: kind, tfType: tfType}]; ok {
		return v
	}
	return "ga"
}

// FieldMinVersion returns the minimum provider version of a dotted field path
// on a Terraform type, defaulting to "ga" if unknown. For data sources, falls
// back to the corresponding resource field when the data source shares its
// schema with a managed resource.
func (c *Catalog) FieldMinVersion(kind BlockKind, tfType, fieldPath string) string {
	if c == nil {
		return "ga"
	}
	if m, ok := c.fields[typeKey{kind: kind, tfType: tfType}]; ok {
		if v, exists := m[fieldPath]; exists {
			return v
		}
	}
	if kind == KindData {
		if m, ok := c.fields[typeKey{kind: KindResource, tfType: tfType}]; ok {
			if v, exists := m[fieldPath]; exists {
				return v
			}
		}
	}
	return "ga"
}
