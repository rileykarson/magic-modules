package diff

import (
	"context"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/schemaversion"
	fwaction "github.com/hashicorp/terraform-plugin-framework/action"
	actionschema "github.com/hashicorp/terraform-plugin-framework/action/schema"
	fwdatasource "github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	fwephemeral "github.com/hashicorp/terraform-plugin-framework/ephemeral"
	ephschema "github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	fwlist "github.com/hashicorp/terraform-plugin-framework/list"
	listschema "github.com/hashicorp/terraform-plugin-framework/list/schema"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	resschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// ProviderSchemas groups all SDKv2 and Plugin Framework schema providers for a
// single compiled Terraform provider version (e.g. GA or Beta).
type ProviderSchemas struct {
	SDKResources    map[string]*schema.Resource
	SDKDataSources  map[string]*schema.Resource
	FWResources     []func() fwresource.Resource
	FWDataSources   []func() fwdatasource.DataSource
	FWEphemerals    []func() fwephemeral.EphemeralResource
	FWListResources []func() fwlist.ListResource
	FWActions       []func() fwaction.Action
}

type schemaFieldSets map[string]map[string]struct{}

// ComputeHandwrittenBetaManifest computes the residual schema diff between
// compiled GA and Beta providers that is not already represented as beta+ in
// mmv1Catalog.
func ComputeHandwrittenBetaManifest(ga, beta ProviderSchemas, mmv1Catalog *schemaversion.Catalog) *schemaversion.HandwrittenManifest {
	gaRes := extractAllResources(ga)
	betaRes := extractAllResources(beta)

	gaDS := extractAllDataSources(ga)
	betaDS := extractAllDataSources(beta)

	gaEph := extractFWEphemerals(ga.FWEphemerals)
	betaEph := extractFWEphemerals(beta.FWEphemerals)

	gaList := extractFWListResources(ga.FWListResources)
	betaList := extractFWListResources(beta.FWListResources)

	gaAct := extractFWActions(ga.FWActions)
	betaAct := extractFWActions(beta.FWActions)

	m := &schemaversion.HandwrittenManifest{
		Resources:          diffCategoryManifest(schemaversion.KindResource, gaRes, betaRes, mmv1Catalog),
		DataSources:        diffCategoryManifest(schemaversion.KindData, gaDS, betaDS, mmv1Catalog),
		EphemeralResources: diffCategoryManifest(schemaversion.KindEphemeral, gaEph, betaEph, mmv1Catalog),
		ListResources:      diffCategoryManifest(schemaversion.KindList, gaList, betaList, mmv1Catalog),
		Actions:            diffCategoryManifest(schemaversion.KindAction, gaAct, betaAct, mmv1Catalog),
	}
	m.Normalize()
	return m
}

func diffCategoryManifest(kind schemaversion.BlockKind, gaTypes, betaTypes schemaFieldSets, mmv1Catalog *schemaversion.Catalog) schemaversion.CategoryManifest {
	var cat schemaversion.CategoryManifest
	for typeName, betaFields := range betaTypes {
		gaFields, existsInGA := gaTypes[typeName]
		if !existsInGA {
			if mmv1Catalog != nil && mmv1Catalog.HasBetaOrHigherType(kind, typeName) {
				continue
			}
			cat.BetaOnlyTypes = append(cat.BetaOnlyTypes, typeName)
			continue
		}

		for fieldPath := range betaFields {
			if _, existsInGAField := gaFields[fieldPath]; existsInGAField {
				continue
			}
			if mmv1Catalog != nil && mmv1Catalog.HasBetaOrHigherField(kind, typeName, fieldPath) {
				continue
			}
			if cat.BetaOnlyFields == nil {
				cat.BetaOnlyFields = make(map[string][]string)
			}
			cat.BetaOnlyFields[typeName] = append(cat.BetaOnlyFields[typeName], fieldPath)
		}
	}
	return cat
}

func extractAllResources(ps ProviderSchemas) schemaFieldSets {
	out := make(schemaFieldSets)
	for name, res := range ps.SDKResources {
		if res == nil {
			continue
		}
		out[name] = flattenSDKFields("", res.Schema)
	}
	ctx := context.Background()
	for _, fn := range ps.FWResources {
		r := fn()
		var metaResp fwresource.MetadataResponse
		r.Metadata(ctx, fwresource.MetadataRequest{ProviderTypeName: "google"}, &metaResp)
		var schemaResp fwresource.SchemaResponse
		r.Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
		if metaResp.TypeName == "" {
			continue
		}
		fields := make(map[string]struct{})
		collectResourceAttrs("", schemaResp.Schema.Attributes, fields)
		collectResourceBlocks("", schemaResp.Schema.Blocks, fields)
		out[metaResp.TypeName] = fields
	}
	return out
}

func extractAllDataSources(ps ProviderSchemas) schemaFieldSets {
	out := make(schemaFieldSets)
	for name, ds := range ps.SDKDataSources {
		if ds == nil {
			continue
		}
		out[name] = flattenSDKFields("", ds.Schema)
	}
	ctx := context.Background()
	for _, fn := range ps.FWDataSources {
		d := fn()
		var metaResp fwdatasource.MetadataResponse
		d.Metadata(ctx, fwdatasource.MetadataRequest{ProviderTypeName: "google"}, &metaResp)
		var schemaResp fwdatasource.SchemaResponse
		d.Schema(ctx, fwdatasource.SchemaRequest{}, &schemaResp)
		if metaResp.TypeName == "" {
			continue
		}
		fields := make(map[string]struct{})
		collectDataSourceAttrs("", schemaResp.Schema.Attributes, fields)
		collectDataSourceBlocks("", schemaResp.Schema.Blocks, fields)
		out[metaResp.TypeName] = fields
	}
	return out
}

func extractFWEphemerals(fns []func() fwephemeral.EphemeralResource) schemaFieldSets {
	out := make(schemaFieldSets)
	ctx := context.Background()
	for _, fn := range fns {
		e := fn()
		var metaResp fwephemeral.MetadataResponse
		e.Metadata(ctx, fwephemeral.MetadataRequest{ProviderTypeName: "google"}, &metaResp)
		var schemaResp fwephemeral.SchemaResponse
		e.Schema(ctx, fwephemeral.SchemaRequest{}, &schemaResp)
		if metaResp.TypeName == "" {
			continue
		}
		fields := make(map[string]struct{})
		collectEphemeralAttrs("", schemaResp.Schema.Attributes, fields)
		collectEphemeralBlocks("", schemaResp.Schema.Blocks, fields)
		out[metaResp.TypeName] = fields
	}
	return out
}

func extractFWListResources(fns []func() fwlist.ListResource) schemaFieldSets {
	out := make(schemaFieldSets)
	ctx := context.Background()
	for _, fn := range fns {
		l := fn()
		var metaResp fwresource.MetadataResponse
		l.Metadata(ctx, fwresource.MetadataRequest{ProviderTypeName: "google"}, &metaResp)
		var schemaResp fwlist.ListResourceSchemaResponse
		l.ListResourceConfigSchema(ctx, fwlist.ListResourceSchemaRequest{}, &schemaResp)
		if metaResp.TypeName == "" {
			continue
		}
		fields := make(map[string]struct{})
		collectListAttrs("", schemaResp.Schema.Attributes, fields)
		collectListBlocks("", schemaResp.Schema.Blocks, fields)
		out[metaResp.TypeName] = fields
	}
	return out
}

func extractFWActions(fns []func() fwaction.Action) schemaFieldSets {
	out := make(schemaFieldSets)
	ctx := context.Background()
	for _, fn := range fns {
		a := fn()
		var metaResp fwaction.MetadataResponse
		a.Metadata(ctx, fwaction.MetadataRequest{ProviderTypeName: "google"}, &metaResp)
		var schemaResp fwaction.SchemaResponse
		a.Schema(ctx, fwaction.SchemaRequest{}, &schemaResp)
		if metaResp.TypeName == "" {
			continue
		}
		fields := make(map[string]struct{})
		collectActionAttrs("", schemaResp.Schema.Attributes, fields)
		collectActionBlocks("", schemaResp.Schema.Blocks, fields)
		out[metaResp.TypeName] = fields
	}
	return out
}

func flattenSDKFields(prefix string, s map[string]*schema.Schema) map[string]struct{} {
	out := make(map[string]struct{})
	for name, field := range s {
		if field == nil {
			continue
		}
		key := joinFieldPath(prefix, name)
		out[key] = struct{}{}
		if nested, ok := field.Elem.(*schema.Resource); ok && nested != nil {
			for childKey := range flattenSDKFields(key, nested.Schema) {
				out[childKey] = struct{}{}
			}
		}
	}
	return out
}

func joinFieldPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

func collectResourceAttrs(prefix string, attrs map[string]resschema.Attribute, out map[string]struct{}) {
	for name, attr := range attrs {
		key := joinFieldPath(prefix, name)
		out[key] = struct{}{}
		switch a := attr.(type) {
		case resschema.SingleNestedAttribute:
			collectResourceAttrs(key, a.Attributes, out)
		case resschema.ListNestedAttribute:
			collectResourceAttrs(key, a.NestedObject.Attributes, out)
		case resschema.SetNestedAttribute:
			collectResourceAttrs(key, a.NestedObject.Attributes, out)
		case resschema.MapNestedAttribute:
			collectResourceAttrs(key, a.NestedObject.Attributes, out)
		}
	}
}

func collectResourceBlocks(prefix string, blocks map[string]resschema.Block, out map[string]struct{}) {
	for name, blk := range blocks {
		key := joinFieldPath(prefix, name)
		out[key] = struct{}{}
		switch b := blk.(type) {
		case resschema.SingleNestedBlock:
			collectResourceAttrs(key, b.Attributes, out)
			collectResourceBlocks(key, b.Blocks, out)
		case resschema.ListNestedBlock:
			collectResourceAttrs(key, b.NestedObject.Attributes, out)
			collectResourceBlocks(key, b.NestedObject.Blocks, out)
		case resschema.SetNestedBlock:
			collectResourceAttrs(key, b.NestedObject.Attributes, out)
			collectResourceBlocks(key, b.NestedObject.Blocks, out)
		}
	}
}

func collectDataSourceAttrs(prefix string, attrs map[string]dsschema.Attribute, out map[string]struct{}) {
	for name, attr := range attrs {
		key := joinFieldPath(prefix, name)
		out[key] = struct{}{}
		switch a := attr.(type) {
		case dsschema.SingleNestedAttribute:
			collectDataSourceAttrs(key, a.Attributes, out)
		case dsschema.ListNestedAttribute:
			collectDataSourceAttrs(key, a.NestedObject.Attributes, out)
		case dsschema.SetNestedAttribute:
			collectDataSourceAttrs(key, a.NestedObject.Attributes, out)
		case dsschema.MapNestedAttribute:
			collectDataSourceAttrs(key, a.NestedObject.Attributes, out)
		}
	}
}

func collectDataSourceBlocks(prefix string, blocks map[string]dsschema.Block, out map[string]struct{}) {
	for name, blk := range blocks {
		key := joinFieldPath(prefix, name)
		out[key] = struct{}{}
		switch b := blk.(type) {
		case dsschema.SingleNestedBlock:
			collectDataSourceAttrs(key, b.Attributes, out)
			collectDataSourceBlocks(key, b.Blocks, out)
		case dsschema.ListNestedBlock:
			collectDataSourceAttrs(key, b.NestedObject.Attributes, out)
			collectDataSourceBlocks(key, b.NestedObject.Blocks, out)
		case dsschema.SetNestedBlock:
			collectDataSourceAttrs(key, b.NestedObject.Attributes, out)
			collectDataSourceBlocks(key, b.NestedObject.Blocks, out)
		}
	}
}

func collectEphemeralAttrs(prefix string, attrs map[string]ephschema.Attribute, out map[string]struct{}) {
	for name, attr := range attrs {
		key := joinFieldPath(prefix, name)
		out[key] = struct{}{}
		switch a := attr.(type) {
		case ephschema.SingleNestedAttribute:
			collectEphemeralAttrs(key, a.Attributes, out)
		case ephschema.ListNestedAttribute:
			collectEphemeralAttrs(key, a.NestedObject.Attributes, out)
		case ephschema.SetNestedAttribute:
			collectEphemeralAttrs(key, a.NestedObject.Attributes, out)
		case ephschema.MapNestedAttribute:
			collectEphemeralAttrs(key, a.NestedObject.Attributes, out)
		}
	}
}

func collectEphemeralBlocks(prefix string, blocks map[string]ephschema.Block, out map[string]struct{}) {
	for name, blk := range blocks {
		key := joinFieldPath(prefix, name)
		out[key] = struct{}{}
		switch b := blk.(type) {
		case ephschema.SingleNestedBlock:
			collectEphemeralAttrs(key, b.Attributes, out)
			collectEphemeralBlocks(key, b.Blocks, out)
		case ephschema.ListNestedBlock:
			collectEphemeralAttrs(key, b.NestedObject.Attributes, out)
			collectEphemeralBlocks(key, b.NestedObject.Blocks, out)
		case ephschema.SetNestedBlock:
			collectEphemeralAttrs(key, b.NestedObject.Attributes, out)
			collectEphemeralBlocks(key, b.NestedObject.Blocks, out)
		}
	}
}

func collectListAttrs(prefix string, attrs map[string]listschema.Attribute, out map[string]struct{}) {
	for name, attr := range attrs {
		key := joinFieldPath(prefix, name)
		out[key] = struct{}{}
		switch a := attr.(type) {
		case listschema.SingleNestedAttribute:
			collectListAttrs(key, a.Attributes, out)
		case listschema.ListNestedAttribute:
			collectListAttrs(key, a.NestedObject.Attributes, out)
		case listschema.MapNestedAttribute:
			collectListAttrs(key, a.NestedObject.Attributes, out)
		}
	}
}

func collectListBlocks(prefix string, blocks map[string]listschema.Block, out map[string]struct{}) {
	for name, blk := range blocks {
		key := joinFieldPath(prefix, name)
		out[key] = struct{}{}
		switch b := blk.(type) {
		case listschema.SingleNestedBlock:
			collectListAttrs(key, b.Attributes, out)
			collectListBlocks(key, b.Blocks, out)
		case listschema.ListNestedBlock:
			collectListAttrs(key, b.NestedObject.Attributes, out)
			collectListBlocks(key, b.NestedObject.Blocks, out)
		}
	}
}

func collectActionAttrs(prefix string, attrs map[string]actionschema.Attribute, out map[string]struct{}) {
	for name, attr := range attrs {
		key := joinFieldPath(prefix, name)
		out[key] = struct{}{}
		switch a := attr.(type) {
		case actionschema.SingleNestedAttribute:
			collectActionAttrs(key, a.Attributes, out)
		case actionschema.ListNestedAttribute:
			collectActionAttrs(key, a.NestedObject.Attributes, out)
		case actionschema.SetNestedAttribute:
			collectActionAttrs(key, a.NestedObject.Attributes, out)
		case actionschema.MapNestedAttribute:
			collectActionAttrs(key, a.NestedObject.Attributes, out)
		}
	}
}

func collectActionBlocks(prefix string, blocks map[string]actionschema.Block, out map[string]struct{}) {
	for name, blk := range blocks {
		key := joinFieldPath(prefix, name)
		out[key] = struct{}{}
		switch b := blk.(type) {
		case actionschema.SingleNestedBlock:
			collectActionAttrs(key, b.Attributes, out)
			collectActionBlocks(key, b.Blocks, out)
		case actionschema.ListNestedBlock:
			collectActionAttrs(key, b.NestedObject.Attributes, out)
			collectActionBlocks(key, b.NestedObject.Blocks, out)
		case actionschema.SetNestedBlock:
			collectActionAttrs(key, b.NestedObject.Attributes, out)
			collectActionBlocks(key, b.NestedObject.Blocks, out)
		}
	}
}
