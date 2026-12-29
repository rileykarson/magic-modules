package modelarmor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestResourceModelArmorTemplate_dataResidencyCompliantSchema(t *testing.T) {
	t.Parallel()

	res := ResourceModelArmorTemplate()
	p := &schema.Provider{
		ResourcesMap: map[string]*schema.Resource{
			"google_model_armor_template": res,
		},
	}
	if err := p.InternalValidate(); err != nil {
		t.Fatalf("Provider.InternalValidate failed: %v", err)
	}

	tmSchema, ok := res.Schema["template_metadata"]
	if !ok {
		t.Fatal("missing template_metadata schema")
	}
	tmElem, ok := tmSchema.Elem.(*schema.Resource)
	if !ok {
		t.Fatalf("template_metadata.Elem = %T, want *schema.Resource", tmSchema.Elem)
	}
	drc, ok := tmElem.Schema["data_residency_compliant"]
	if !ok {
		t.Fatal("missing template_metadata.data_residency_compliant schema")
	}
	if drc.Type != schema.TypeBoolWithPresence {
		t.Errorf("data_residency_compliant.Type = %v, want %v", drc.Type, schema.TypeBoolWithPresence)
	}
	if !drc.Optional || !drc.Computed || drc.Required {
		t.Errorf("data_residency_compliant flags = (Optional:%v, Computed:%v, Required:%v), want (true, true, false)",
			drc.Optional, drc.Computed, drc.Required)
	}
	if drc.Default != nil {
		t.Errorf("data_residency_compliant.Default = %#v, want nil", drc.Default)
	}
}

func TestResourceModelArmorTemplate_dataResidencyCompliantExpandAndFlatten(t *testing.T) {
	t.Parallel()

	t.Run("expander", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name    string
			input   interface{}
			wantNil bool
			wantVal bool
		}{
			{
				name:    "absent BoolWithPresence returns nil",
				input:   schema.BoolWithPresence{},
				wantNil: true,
			},
			{
				name:    "present false returns *bool(false)",
				input:   schema.NewBoolWithPresence(false),
				wantNil: false,
				wantVal: false,
			},
			{
				name:    "present true returns *bool(true)",
				input:   schema.NewBoolWithPresence(true),
				wantNil: false,
				wantVal: true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				got, err := expandModelArmorTemplateTemplateMetadataDataResidencyCompliant(tc.input, nil, nil)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if tc.wantNil {
					if got != nil {
						t.Fatalf("got %#v (%T), want nil", got, got)
					}
					return
				}
				ptr, ok := got.(*bool)
				if !ok || ptr == nil {
					t.Fatalf("got %#v (%T), want non-nil *bool", got, got)
				}
				if *ptr != tc.wantVal {
					t.Errorf("*got = %v, want %v", *ptr, tc.wantVal)
				}
			})
		}
	})

	t.Run("parent template_metadata expand JSON omission vs explicit false", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name        string
			drc         schema.BoolWithPresence
			wantPresent bool
			wantVal     bool
		}{
			{
				name:        "unset omits dataResidencyCompliant key",
				drc:         schema.BoolWithPresence{},
				wantPresent: false,
			},
			{
				name:        "explicit false includes dataResidencyCompliant=false",
				drc:         schema.NewBoolWithPresence(false),
				wantPresent: true,
				wantVal:     false,
			},
			{
				name:        "explicit true includes dataResidencyCompliant=true",
				drc:         schema.NewBoolWithPresence(true),
				wantPresent: true,
				wantVal:     true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				expanded, err := expandModelArmorTemplateTemplateMetadata([]interface{}{
					map[string]interface{}{
						"data_residency_compliant": tc.drc,
					},
				}, nil, nil)
				if err != nil {
					t.Fatalf("expandModelArmorTemplateTemplateMetadata failed: %v", err)
				}
				rawJSON, err := json.Marshal(expanded)
				if err != nil {
					t.Fatalf("json.Marshal failed: %v", err)
				}
				var decoded map[string]interface{}
				if err := json.Unmarshal(rawJSON, &decoded); err != nil {
					t.Fatalf("json.Unmarshal failed: %v", err)
				}
				val, present := decoded["dataResidencyCompliant"]
				if present != tc.wantPresent {
					t.Fatalf("JSON %s: dataResidencyCompliant present=%v, want %v", string(rawJSON), present, tc.wantPresent)
				}
				if tc.wantPresent && val != tc.wantVal {
					t.Errorf("JSON %s: dataResidencyCompliant=%#v, want %v", string(rawJSON), val, tc.wantVal)
				}
			})
		}
	})

	t.Run("flattener", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name string
			in   interface{}
			want schema.BoolWithPresence
		}{
			{
				name: "nil flattens to absent BoolWithPresence",
				in:   nil,
				want: schema.BoolWithPresence{},
			},
			{
				name: "false flattens to present false",
				in:   false,
				want: schema.NewBoolWithPresence(false),
			},
			{
				name: "true flattens to present true",
				in:   true,
				want: schema.NewBoolWithPresence(true),
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				got := flattenModelArmorTemplateTemplateMetadataDataResidencyCompliant(tc.in, nil, nil)
				bwp, ok := got.(schema.BoolWithPresence)
				if !ok {
					t.Fatalf("got %#v (%T), want schema.BoolWithPresence", got, got)
				}
				if !bwp.Equal(tc.want) {
					t.Errorf("got %s, want %s", bwp, tc.want)
				}

				// Also verify parent custom flattener propagates the BoolWithPresence struct.
				apiObj := map[string]interface{}{}
				if tc.in != nil {
					apiObj["dataResidencyCompliant"] = tc.in
				}
				parentOut := flattenModelArmorTemplateTemplateMetadata(apiObj, nil, nil).([]interface{})
				parentMap := parentOut[0].(map[string]interface{})
				parentVal, ok := parentMap["data_residency_compliant"].(schema.BoolWithPresence)
				if !ok {
					t.Fatalf("parent transformed[data_residency_compliant] = %#v (%T), want schema.BoolWithPresence",
						parentMap["data_residency_compliant"], parentMap["data_residency_compliant"])
				}
				if !parentVal.Equal(tc.want) {
					t.Errorf("parent transformed[data_residency_compliant] = %s, want %s", parentVal, tc.want)
				}
			})
		}
	})
}

type recordedModelArmorRequest struct {
	Method     string
	Path       string
	UpdateMask string
	Body       map[string]interface{}
}

type modelArmorGRPCHarness struct {
	t        *testing.T
	server   *schema.GRPCProviderServer
	typeName string
	block    *tfprotov5.SchemaBlock
	ty       cty.Type
}

func newModelArmorGRPCHarness(t *testing.T, cfg *transport_tpg.Config) *modelArmorGRPCHarness {
	t.Helper()

	res := ResourceModelArmorTemplate()
	p := &schema.Provider{
		ResourcesMap: map[string]*schema.Resource{
			"google_model_armor_template": res,
		},
		ConfigureContextFunc: func(_ context.Context, _ *schema.ResourceData) (interface{}, diag.Diagnostics) {
			return cfg, nil
		},
	}
	if err := p.InternalValidate(); err != nil {
		t.Fatalf("Provider.InternalValidate failed: %v", err)
	}

	srv := schema.NewGRPCProviderServer(p)
	ctx := context.Background()

	schemaResp, err := srv.GetProviderSchema(ctx, &tfprotov5.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatalf("GetProviderSchema failed: %v", err)
	}
	if hasModelArmorProtoErrors(schemaResp.Diagnostics) {
		t.Fatalf("GetProviderSchema diagnostics: %s", formatModelArmorProtoDiags(schemaResp.Diagnostics))
	}

	provMP, err := msgpack.Marshal(cty.EmptyObjectVal, cty.EmptyObject)
	if err != nil {
		t.Fatalf("marshal empty provider config: %v", err)
	}
	cfgResp, err := srv.ConfigureProvider(ctx, &tfprotov5.ConfigureProviderRequest{
		Config: &tfprotov5.DynamicValue{MsgPack: provMP},
	})
	if err != nil {
		t.Fatalf("ConfigureProvider failed: %v", err)
	}
	if hasModelArmorProtoErrors(cfgResp.Diagnostics) {
		t.Fatalf("ConfigureProvider diagnostics: %s", formatModelArmorProtoDiags(cfgResp.Diagnostics))
	}

	return &modelArmorGRPCHarness{
		t:        t,
		server:   srv,
		typeName: "google_model_armor_template",
		block:    schemaResp.ResourceSchemas["google_model_armor_template"].Block,
		ty:       res.CoreConfigSchema().ImpliedType(),
	}
}

func (h *modelArmorGRPCHarness) marshal(v cty.Value) *tfprotov5.DynamicValue {
	h.t.Helper()
	b, err := msgpack.Marshal(v, h.ty)
	if err != nil {
		h.t.Fatalf("msgpack.Marshal failed: %v\nval: %#v", err, v)
	}
	return &tfprotov5.DynamicValue{MsgPack: b}
}

func (h *modelArmorGRPCHarness) unmarshal(dv *tfprotov5.DynamicValue) cty.Value {
	h.t.Helper()
	if dv == nil {
		return cty.NullVal(h.ty)
	}
	v, err := msgpack.Unmarshal(dv.MsgPack, h.ty)
	if err != nil {
		h.t.Fatalf("msgpack.Unmarshal failed: %v", err)
	}
	return v
}

func (h *modelArmorGRPCHarness) nullState() cty.Value {
	return cty.NullVal(h.ty)
}

func buildBlockObject(t *testing.T, block *tfprotov5.SchemaBlock, objTy cty.Type, overrides map[string]cty.Value) cty.Value {
	t.Helper()
	attrs := make(map[string]cty.Value)
	for _, attr := range block.Attributes {
		attrs[attr.Name] = cty.NullVal(objTy.AttributeType(attr.Name))
	}
	for _, nb := range block.BlockTypes {
		nbTy := objTy.AttributeType(nb.TypeName)
		switch nb.Nesting {
		case tfprotov5.SchemaNestedBlockNestingModeList:
			attrs[nb.TypeName] = cty.ListValEmpty(nbTy.ElementType())
		case tfprotov5.SchemaNestedBlockNestingModeSet:
			attrs[nb.TypeName] = cty.SetValEmpty(nbTy.ElementType())
		case tfprotov5.SchemaNestedBlockNestingModeMap:
			attrs[nb.TypeName] = cty.MapValEmpty(nbTy.ElementType())
		default:
			attrs[nb.TypeName] = cty.NullVal(nbTy)
		}
	}
	for k, v := range overrides {
		if _, ok := attrs[k]; !ok {
			t.Fatalf("unknown attribute/block %q in object", k)
		}
		attrs[k] = v
	}
	return cty.ObjectVal(attrs)
}

func findNestedBlock(t *testing.T, block *tfprotov5.SchemaBlock, name string) *tfprotov5.SchemaNestedBlock {
	t.Helper()
	for _, nb := range block.BlockTypes {
		if nb.TypeName == name {
			return nb
		}
	}
	t.Fatalf("nested block %q not found", name)
	return nil
}

func proposedNewBlockObject(block *tfprotov5.SchemaBlock, objTy cty.Type, prior, cfg cty.Value) cty.Value {
	if cfg.IsNull() {
		return cty.NullVal(objTy)
	}
	if !cfg.IsKnown() {
		return cfg
	}
	attrs := make(map[string]cty.Value)
	for _, attr := range block.Attributes {
		attrTy := objTy.AttributeType(attr.Name)
		cfgVal := cfg.GetAttr(attr.Name)
		priorVal := cty.NullVal(attrTy)
		if !prior.IsNull() && prior.IsKnown() {
			priorVal = prior.GetAttr(attr.Name)
		}
		switch {
		case attr.Computed && !attr.Optional:
			attrs[attr.Name] = priorVal
		case attr.Computed && attr.Optional:
			if cfgVal.IsNull() {
				attrs[attr.Name] = priorVal
			} else {
				attrs[attr.Name] = cfgVal
			}
		default:
			attrs[attr.Name] = cfgVal
		}
	}
	for _, nb := range block.BlockTypes {
		nbTy := objTy.AttributeType(nb.TypeName)
		cfgVal := cfg.GetAttr(nb.TypeName)
		priorVal := cty.NullVal(nbTy)
		if !prior.IsNull() && prior.IsKnown() {
			priorVal = prior.GetAttr(nb.TypeName)
		}
		switch nb.Nesting {
		case tfprotov5.SchemaNestedBlockNestingModeSingle, tfprotov5.SchemaNestedBlockNestingModeGroup:
			if cfgVal.IsNull() {
				attrs[nb.TypeName] = cty.NullVal(nbTy)
			} else {
				attrs[nb.TypeName] = proposedNewBlockObject(nb.Block, nbTy, priorVal, cfgVal)
			}
		case tfprotov5.SchemaNestedBlockNestingModeList:
			if cfgVal.IsNull() || !cfgVal.IsKnown() {
				attrs[nb.TypeName] = cfgVal
				continue
			}
			elemTy := nbTy.ElementType()
			cfgSlice := cfgVal.AsValueSlice()
			if len(cfgSlice) == 0 {
				attrs[nb.TypeName] = cty.ListValEmpty(elemTy)
				continue
			}
			var priorSlice []cty.Value
			if !priorVal.IsNull() && priorVal.IsKnown() {
				priorSlice = priorVal.AsValueSlice()
			}
			merged := make([]cty.Value, len(cfgSlice))
			for i, cv := range cfgSlice {
				pv := cty.NullVal(elemTy)
				if i < len(priorSlice) {
					pv = priorSlice[i]
				}
				merged[i] = proposedNewBlockObject(nb.Block, elemTy, pv, cv)
			}
			attrs[nb.TypeName] = cty.ListVal(merged)
		default:
			attrs[nb.TypeName] = cfgVal
		}
	}
	return cty.ObjectVal(attrs)
}

func (h *modelArmorGRPCHarness) templateConfig(location, templateID string, tmOverrides map[string]cty.Value) cty.Value {
	h.t.Helper()

	fcBlock := findNestedBlock(h.t, h.block, "filter_config")
	fcElemTy := h.ty.AttributeType("filter_config").ElementType()
	raiBlock := findNestedBlock(h.t, fcBlock.Block, "rai_settings")
	raiElemTy := fcElemTy.AttributeType("rai_settings").ElementType()
	filtersBlock := findNestedBlock(h.t, raiBlock.Block, "rai_filters")
	filtersElemTy := raiElemTy.AttributeType("rai_filters").ElementType()

	filterItem := buildBlockObject(h.t, filtersBlock.Block, filtersElemTy, map[string]cty.Value{
		"filter_type":      cty.StringVal("HATE_SPEECH"),
		"confidence_level": cty.StringVal("HIGH"),
	})
	raiObj := buildBlockObject(h.t, raiBlock.Block, raiElemTy, map[string]cty.Value{
		"rai_filters": cty.ListVal([]cty.Value{filterItem}),
	})
	fcObj := buildBlockObject(h.t, fcBlock.Block, fcElemTy, map[string]cty.Value{
		"rai_settings": cty.ListVal([]cty.Value{raiObj}),
	})

	rootOverrides := map[string]cty.Value{
		"location":      cty.StringVal(location),
		"template_id":   cty.StringVal(templateID),
		"filter_config": cty.ListVal([]cty.Value{fcObj}),
	}
	if tmOverrides != nil {
		tmBlock := findNestedBlock(h.t, h.block, "template_metadata")
		tmElemTy := h.ty.AttributeType("template_metadata").ElementType()
		tmObj := buildBlockObject(h.t, tmBlock.Block, tmElemTy, tmOverrides)
		rootOverrides["template_metadata"] = cty.ListVal([]cty.Value{tmObj})
	}
	return buildBlockObject(h.t, h.block, h.ty, rootOverrides)
}

func (h *modelArmorGRPCHarness) plan(prior, cfg cty.Value, priorPrivate []byte) (cty.Value, []byte, []*tfprotov5.Diagnostic, *tfprotov5.PlanResourceChangeResponse) {
	h.t.Helper()
	var proposed cty.Value
	if cfg.IsNull() {
		proposed = cty.NullVal(h.ty)
	} else {
		proposed = proposedNewBlockObject(h.block, h.ty, prior, cfg)
	}
	resp, err := h.server.PlanResourceChange(context.Background(), &tfprotov5.PlanResourceChangeRequest{
		TypeName:         h.typeName,
		PriorState:       h.marshal(prior),
		ProposedNewState: h.marshal(proposed),
		Config:           h.marshal(cfg),
		PriorPrivate:     priorPrivate,
	})
	if err != nil {
		h.t.Fatalf("PlanResourceChange RPC error: %v", err)
	}
	if hasModelArmorProtoErrors(resp.Diagnostics) {
		return cty.NilVal, resp.PlannedPrivate, resp.Diagnostics, resp
	}
	return h.unmarshal(resp.PlannedState), resp.PlannedPrivate, resp.Diagnostics, resp
}

func (h *modelArmorGRPCHarness) apply(prior, planned, cfg cty.Value, plannedPrivate []byte) (cty.Value, []byte, []*tfprotov5.Diagnostic) {
	h.t.Helper()
	resp, err := h.server.ApplyResourceChange(context.Background(), &tfprotov5.ApplyResourceChangeRequest{
		TypeName:       h.typeName,
		PriorState:     h.marshal(prior),
		PlannedState:   h.marshal(planned),
		Config:         h.marshal(cfg),
		PlannedPrivate: plannedPrivate,
	})
	if err != nil {
		h.t.Fatalf("ApplyResourceChange RPC error: %v", err)
	}
	if hasModelArmorProtoErrors(resp.Diagnostics) {
		return cty.NilVal, resp.Private, resp.Diagnostics
	}
	return h.unmarshal(resp.NewState), resp.Private, resp.Diagnostics
}

func (h *modelArmorGRPCHarness) refresh(state cty.Value, private []byte) (cty.Value, []byte, []*tfprotov5.Diagnostic) {
	h.t.Helper()
	resp, err := h.server.ReadResource(context.Background(), &tfprotov5.ReadResourceRequest{
		TypeName:     h.typeName,
		CurrentState: h.marshal(state),
		Private:      private,
	})
	if err != nil {
		h.t.Fatalf("ReadResource RPC error: %v", err)
	}
	if hasModelArmorProtoErrors(resp.Diagnostics) {
		return cty.NilVal, resp.Private, resp.Diagnostics
	}
	return h.unmarshal(resp.NewState), resp.Private, resp.Diagnostics
}

func ctyValuesEquivalent(a, b cty.Value) bool {
	if a.RawEquals(b) {
		return true
	}
	if !a.Type().Equals(b.Type()) {
		return false
	}
	// In SDKv2, ReadResource normalizes unset optional List/Map/Set attributes
	// from null to an empty collection, whereas Plan/Apply restore null from
	// config. Treat null and empty collections as equivalent while keeping
	// primitive null vs zero/false strictly distinct.
	ty := a.Type()
	if ty.IsListType() || ty.IsMapType() || ty.IsSetType() {
		aEmpty := a.IsNull() || (a.IsKnown() && a.LengthInt() == 0)
		bEmpty := b.IsNull() || (b.IsKnown() && b.LengthInt() == 0)
		if aEmpty && bEmpty {
			return true
		}
	}
	if a.IsNull() || b.IsNull() || !a.IsKnown() || !b.IsKnown() {
		return false
	}
	switch {
	case ty.IsObjectType():
		for name := range ty.AttributeTypes() {
			if !ctyValuesEquivalent(a.GetAttr(name), b.GetAttr(name)) {
				return false
			}
		}
		return true
	case ty.IsListType():
		as, bs := a.AsValueSlice(), b.AsValueSlice()
		if len(as) != len(bs) {
			return false
		}
		for i := range as {
			if !ctyValuesEquivalent(as[i], bs[i]) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func (h *modelArmorGRPCHarness) assertPlanNoOp(step string, state cty.Value, private []byte, cfg cty.Value) {
	h.t.Helper()
	planned, _, diags, resp := h.plan(state, cfg, private)
	if hasModelArmorProtoErrors(diags) {
		h.t.Fatalf("%s: plan no-op failed:\n%s", step, formatModelArmorProtoDiags(diags))
	}
	if len(resp.RequiresReplace) > 0 {
		h.t.Fatalf("%s: unexpected RequiresReplace: %#v", step, resp.RequiresReplace)
	}
	if !ctyValuesEquivalent(planned, state) {
		h.t.Fatalf("%s: expected no-op plan, got diff:\nprior:   %#v\nplanned: %#v", step, state, planned)
	}
}

func (h *modelArmorGRPCHarness) applyRefreshAndAssertNoOp(step string, prior cty.Value, private []byte, cfg cty.Value, expectDiff bool) (cty.Value, []byte) {
	h.t.Helper()
	valResp, err := h.server.ValidateResourceTypeConfig(context.Background(), &tfprotov5.ValidateResourceTypeConfigRequest{
		TypeName: h.typeName,
		Config:   h.marshal(cfg),
	})
	if err != nil {
		h.t.Fatalf("%s: ValidateResourceTypeConfig RPC error: %v", step, err)
	}
	if hasModelArmorProtoErrors(valResp.Diagnostics) {
		h.t.Fatalf("%s: validate failed:\n%s", step, formatModelArmorProtoDiags(valResp.Diagnostics))
	}

	planned, plannedPriv, diags, resp := h.plan(prior, cfg, private)
	if hasModelArmorProtoErrors(diags) {
		h.t.Fatalf("%s: plan failed:\n%s", step, formatModelArmorProtoDiags(diags))
	}
	if len(resp.RequiresReplace) > 0 && !prior.IsNull() {
		h.t.Fatalf("%s: unexpected RequiresReplace on update: %#v", step, resp.RequiresReplace)
	}
	if expectDiff && !prior.IsNull() && ctyValuesEquivalent(planned, prior) {
		h.t.Fatalf("%s: expected non-empty plan diff, but planned == prior", step)
	}
	if !expectDiff && !prior.IsNull() && !ctyValuesEquivalent(planned, prior) {
		h.t.Fatalf("%s: expected no-op plan, got diff:\nprior:   %#v\nplanned: %#v", step, prior, planned)
	}

	applied, newPriv, diags := h.apply(prior, planned, cfg, plannedPriv)
	if hasModelArmorProtoErrors(diags) {
		h.t.Fatalf("%s: apply failed:\n%s", step, formatModelArmorProtoDiags(diags))
	}
	h.assertPlanNoOp(step+" (post-apply)", applied, newPriv, cfg)

	refreshed, refPriv, diags := h.refresh(applied, newPriv)
	if hasModelArmorProtoErrors(diags) {
		h.t.Fatalf("%s: refresh failed:\n%s", step, formatModelArmorProtoDiags(diags))
	}
	if !getStateDRC(h.t, refreshed).RawEquals(getStateDRC(h.t, applied)) {
		h.t.Fatalf("%s: refresh drifted data_residency_compliant: applied=%#v refreshed=%#v",
			step, getStateDRC(h.t, applied), getStateDRC(h.t, refreshed))
	}
	if !ctyValuesEquivalent(refreshed, applied) {
		h.t.Fatalf("%s: refresh drifted from applied state:\napplied:   %#v\nrefreshed: %#v", step, applied, refreshed)
	}
	h.assertPlanNoOp(step+" (post-refresh)", refreshed, refPriv, cfg)
	return refreshed, refPriv
}

func (h *modelArmorGRPCHarness) destroy(state cty.Value, private []byte) {
	h.t.Helper()
	planned, plannedPriv, diags, _ := h.plan(state, h.nullState(), private)
	if hasModelArmorProtoErrors(diags) {
		h.t.Fatalf("destroy plan failed:\n%s", formatModelArmorProtoDiags(diags))
	}
	if !planned.IsNull() {
		h.t.Fatalf("destroy planned state should be null, got %#v", planned)
	}
	newState, _, diags := h.apply(state, planned, h.nullState(), plannedPriv)
	if hasModelArmorProtoErrors(diags) {
		h.t.Fatalf("destroy apply failed:\n%s", formatModelArmorProtoDiags(diags))
	}
	if !newState.IsNull() {
		h.t.Fatalf("destroy new state should be null, got %#v", newState)
	}
}

func hasModelArmorProtoErrors(diags []*tfprotov5.Diagnostic) bool {
	for _, d := range diags {
		if d.Severity == tfprotov5.DiagnosticSeverityError {
			return true
		}
	}
	return false
}

func formatModelArmorProtoDiags(diags []*tfprotov5.Diagnostic) string {
	var b strings.Builder
	for _, d := range diags {
		fmt.Fprintf(&b, "[%s] %s: %s\n", d.Severity, d.Summary, d.Detail)
	}
	return b.String()
}

func getStateDRC(t *testing.T, state cty.Value) cty.Value {
	t.Helper()
	tm := state.GetAttr("template_metadata")
	if tm.IsNull() || !tm.IsKnown() || tm.LengthInt() != 1 {
		t.Fatalf("expected template_metadata with 1 element, got %#v", tm)
	}
	return tm.AsValueSlice()[0].GetAttr("data_residency_compliant")
}

func newMockModelArmorServer(t *testing.T, project, location, templateID string, defaultDRCOnCreate *bool) (*httptest.Server, func() []recordedModelArmorRequest, func()) {
	t.Helper()

	var mu sync.Mutex
	var stored map[string]interface{}
	var requests []recordedModelArmorRequest

	createPath := fmt.Sprintf("/projects/%s/locations/%s/templates", project, location)
	itemPath := fmt.Sprintf("%s/%s", createPath, templateID)
	fullName := strings.TrimPrefix(itemPath, "/")

	cloneMap := func(in map[string]interface{}) map[string]interface{} {
		raw, err := json.Marshal(in)
		if err != nil {
			t.Errorf("mock clone marshal failed: %v", err)
			return nil
		}
		var out map[string]interface{}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Errorf("mock clone unmarshal failed: %v", err)
			return nil
		}
		return out
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		w.Header().Set("Content-Type", "application/json")

		var body map[string]interface{}
		if r.Body != nil {
			raw, _ := io.ReadAll(r.Body)
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &body); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": map[string]interface{}{"code": 400, "message": err.Error()}})
					return
				}
			}
		}

		if r.Method == http.MethodPost || r.Method == http.MethodPatch {
			requests = append(requests, recordedModelArmorRequest{
				Method:     r.Method,
				Path:       r.URL.Path,
				UpdateMask: r.URL.Query().Get("updateMask"),
				Body:       cloneMap(body),
			})
		}

		switch {
		case r.Method == http.MethodPost && r.URL.Path == createPath && r.URL.Query().Get("templateId") == templateID:
			obj := map[string]interface{}{
				"name":       fullName,
				"createTime": "2026-01-01T00:00:00Z",
				"updateTime": "2026-01-01T00:00:00Z",
			}
			if fc, ok := body["filterConfig"]; ok {
				obj["filterConfig"] = fc
			}
			tm := map[string]interface{}{}
			if rawTM, ok := body["templateMetadata"].(map[string]interface{}); ok {
				for k, v := range rawTM {
					tm[k] = v
				}
			}
			if _, hasDRC := tm["dataResidencyCompliant"]; !hasDRC && defaultDRCOnCreate != nil {
				tm["dataResidencyCompliant"] = *defaultDRCOnCreate
			}
			if len(tm) > 0 {
				obj["templateMetadata"] = tm
			}
			stored = cloneMap(obj)
			_ = json.NewEncoder(w).Encode(stored)

		case r.Method == http.MethodGet && r.URL.Path == itemPath:
			if stored == nil {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": map[string]interface{}{"code": 404, "message": "not found"}})
				return
			}
			_ = json.NewEncoder(w).Encode(stored)

		case r.Method == http.MethodPatch && r.URL.Path == itemPath:
			if stored == nil {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": map[string]interface{}{"code": 404, "message": "not found"}})
				return
			}
			for _, field := range strings.Split(r.URL.Query().Get("updateMask"), ",") {
				switch field {
				case "filterConfig":
					stored["filterConfig"] = body["filterConfig"]
				case "templateMetadata":
					rawTM, ok := body["templateMetadata"].(map[string]interface{})
					if !ok {
						w.WriteHeader(http.StatusBadRequest)
						_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": map[string]interface{}{"code": 400, "message": "REQUEST_FIELD_MISSING: templateMetadata"}})
						return
					}
					nextTM := cloneMap(rawTM)
					if _, hasDRC := nextTM["dataResidencyCompliant"]; !hasDRC && defaultDRCOnCreate != nil {
						nextTM["dataResidencyCompliant"] = *defaultDRCOnCreate
					}
					stored["templateMetadata"] = nextTM
				case "labels":
					stored["labels"] = body["labels"]
				}
			}
			stored["updateTime"] = "2026-01-01T00:00:01Z"
			_ = json.NewEncoder(w).Encode(stored)

		case r.Method == http.MethodDelete && r.URL.Path == itemPath:
			stored = nil
			_ = json.NewEncoder(w).Encode(map[string]interface{}{})

		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"error": map[string]interface{}{
					"code":    404,
					"message": fmt.Sprintf("unexpected request %s %s", r.Method, r.URL.RequestURI()),
				},
			})
		}
	}))

	getRequests := func() []recordedModelArmorRequest {
		mu.Lock()
		defer mu.Unlock()
		out := make([]recordedModelArmorRequest, len(requests))
		copy(out, requests)
		return out
	}
	resetRequests := func() {
		mu.Lock()
		defer mu.Unlock()
		requests = nil
	}

	return srv, getRequests, resetRequests
}

func TestResourceModelArmorTemplate_dataResidencyCompliantGRPC(t *testing.T) {
	t.Parallel()

	const (
		project    = "test-project"
		location   = "us"
		templateID = "tpl-presence"
	)

	t.Run("unset create defaults true then update false true unset", func(t *testing.T) {
		t.Parallel()

		apiDefault := true
		srv, getReqs, resetReqs := newMockModelArmorServer(t, project, location, templateID, &apiDefault)
		defer srv.Close()

		h := newModelArmorGRPCHarness(t, &transport_tpg.Config{
			Project: project,
			Client:  srv.Client(),
			CustomEndpoints: map[string]string{
				Product.CustomEndpointField: srv.URL + "/",
			},
		})

		// 1. Create with data_residency_compliant omitted -> POST omits key, API defaults to true.
		cfgUnset := h.templateConfig(location, templateID, map[string]cty.Value{
			"log_template_operations": cty.True,
		})
		state, priv := h.applyRefreshAndAssertNoOp("create unset", h.nullState(), nil, cfgUnset, false)
		if got := getStateDRC(t, state); !got.RawEquals(cty.True) {
			t.Fatalf("after create unset: data_residency_compliant = %#v, want true", got)
		}
		reqs := getReqs()
		if len(reqs) != 1 || reqs[0].Method != http.MethodPost {
			t.Fatalf("expected 1 POST request, got %#v", reqs)
		}
		postTM, ok := reqs[0].Body["templateMetadata"].(map[string]interface{})
		if !ok {
			t.Fatalf("expected templateMetadata in POST body, got %#v", reqs[0].Body)
		}
		if _, exists := postTM["dataResidencyCompliant"]; exists {
			t.Errorf("POST templateMetadata unexpectedly contained dataResidencyCompliant when unset: %#v", postTM)
		}

		// 2. Update to explicit false -> PATCH explicitly sends "dataResidencyCompliant": false.
		resetReqs()
		cfgFalse := h.templateConfig(location, templateID, map[string]cty.Value{
			"log_template_operations":  cty.True,
			"data_residency_compliant": cty.False,
		})
		state, priv = h.applyRefreshAndAssertNoOp("update to false", state, priv, cfgFalse, true)
		if got := getStateDRC(t, state); !got.RawEquals(cty.False) {
			t.Fatalf("after update false: data_residency_compliant = %#v, want false", got)
		}
		reqs = getReqs()
		if len(reqs) != 1 || reqs[0].Method != http.MethodPatch {
			t.Fatalf("expected 1 PATCH request, got %#v", reqs)
		}
		patchTM, ok := reqs[0].Body["templateMetadata"].(map[string]interface{})
		if !ok {
			t.Fatalf("expected templateMetadata in PATCH body, got %#v", reqs[0].Body)
		}
		val, exists := patchTM["dataResidencyCompliant"]
		if !exists || val != false {
			t.Errorf("PATCH templateMetadata.dataResidencyCompliant = (%#v, exists=%v), want (false, true)", val, exists)
		}

		// 3. Omit data_residency_compliant while updating another template_metadata field:
		// Optional+Computed preserves prior false in plan and sends false in the PATCH replacement.
		resetReqs()
		cfgUnsetOtherChange := h.templateConfig(location, templateID, map[string]cty.Value{
			"log_template_operations": cty.True,
			"enforcement_type":        cty.StringVal("INSPECT_ONLY"),
		})
		state, priv = h.applyRefreshAndAssertNoOp("unset preserves prior false on sibling update", state, priv, cfgUnsetOtherChange, true)
		if got := getStateDRC(t, state); !got.RawEquals(cty.False) {
			t.Fatalf("after sibling update with unset drc: data_residency_compliant = %#v, want false", got)
		}
		reqs = getReqs()
		if len(reqs) != 1 || reqs[0].Method != http.MethodPatch {
			t.Fatalf("expected 1 PATCH request, got %#v", reqs)
		}
		patchTM = reqs[0].Body["templateMetadata"].(map[string]interface{})
		if val, exists := patchTM["dataResidencyCompliant"]; !exists || val != false {
			t.Errorf("PATCH templateMetadata.dataResidencyCompliant = (%#v, exists=%v), want (false, true)", val, exists)
		}

		// 4. Update to explicit true -> PATCH explicitly sends "dataResidencyCompliant": true.
		resetReqs()
		cfgTrue := h.templateConfig(location, templateID, map[string]cty.Value{
			"log_template_operations":  cty.True,
			"enforcement_type":         cty.StringVal("INSPECT_ONLY"),
			"data_residency_compliant": cty.True,
		})
		state, priv = h.applyRefreshAndAssertNoOp("update to true", state, priv, cfgTrue, true)
		if got := getStateDRC(t, state); !got.RawEquals(cty.True) {
			t.Fatalf("after update true: data_residency_compliant = %#v, want true", got)
		}
		reqs = getReqs()
		if len(reqs) != 1 || reqs[0].Method != http.MethodPatch {
			t.Fatalf("expected 1 PATCH request, got %#v", reqs)
		}
		patchTM = reqs[0].Body["templateMetadata"].(map[string]interface{})
		if val, exists := patchTM["dataResidencyCompliant"]; !exists || val != true {
			t.Errorf("PATCH templateMetadata.dataResidencyCompliant = (%#v, exists=%v), want (true, true)", val, exists)
		}

		// 5. Removing data_residency_compliant from config with no other changes is a no-op (Optional+Computed).
		h.assertPlanNoOp("unset after true is no-op", state, priv, cfgUnsetOtherChange)

		h.destroy(state, priv)
	})

	t.Run("create explicitly false sends false on POST", func(t *testing.T) {
		t.Parallel()

		apiDefault := true
		srv, getReqs, _ := newMockModelArmorServer(t, project, location, templateID, &apiDefault)
		defer srv.Close()

		h := newModelArmorGRPCHarness(t, &transport_tpg.Config{
			Project: project,
			Client:  srv.Client(),
			CustomEndpoints: map[string]string{
				Product.CustomEndpointField: srv.URL + "/",
			},
		})

		cfgFalse := h.templateConfig(location, templateID, map[string]cty.Value{
			"data_residency_compliant": cty.False,
		})
		state, priv := h.applyRefreshAndAssertNoOp("create explicit false", h.nullState(), nil, cfgFalse, false)
		if got := getStateDRC(t, state); !got.RawEquals(cty.False) {
			t.Fatalf("after create explicit false: data_residency_compliant = %#v, want false", got)
		}
		reqs := getReqs()
		if len(reqs) != 1 || reqs[0].Method != http.MethodPost {
			t.Fatalf("expected 1 POST request, got %#v", reqs)
		}
		postTM, ok := reqs[0].Body["templateMetadata"].(map[string]interface{})
		if !ok {
			t.Fatalf("expected templateMetadata in POST body, got %#v", reqs[0].Body)
		}
		if val, exists := postTM["dataResidencyCompliant"]; !exists || val != false {
			t.Errorf("POST templateMetadata.dataResidencyCompliant = (%#v, exists=%v), want (false, true)", val, exists)
		}

		h.destroy(state, priv)
	})

	t.Run("null state transitions to explicit false without swallowing diff", func(t *testing.T) {
		t.Parallel()

		srv, getReqs, resetReqs := newMockModelArmorServer(t, project, location, templateID, nil)
		defer srv.Close()

		h := newModelArmorGRPCHarness(t, &transport_tpg.Config{
			Project: project,
			Client:  srv.Client(),
			CustomEndpoints: map[string]string{
				Product.CustomEndpointField: srv.URL + "/",
			},
		})

		// Create unset when API omits dataResidencyCompliant -> state stores null.
		cfgUnset := h.templateConfig(location, templateID, map[string]cty.Value{
			"log_template_operations": cty.True,
		})
		state, priv := h.applyRefreshAndAssertNoOp("create unset null", h.nullState(), nil, cfgUnset, false)
		if got := getStateDRC(t, state); !got.IsNull() {
			t.Fatalf("after create with API omitting field: data_residency_compliant = %#v, want null", got)
		}
		reqs := getReqs()
		if len(reqs) != 1 || reqs[0].Method != http.MethodPost {
			t.Fatalf("expected 1 POST request, got %#v", reqs)
		}
		if postTM, ok := reqs[0].Body["templateMetadata"].(map[string]interface{}); ok {
			if _, exists := postTM["dataResidencyCompliant"]; exists {
				t.Errorf("POST templateMetadata unexpectedly contained dataResidencyCompliant: %#v", postTM)
			}
		}

		// Transition null -> explicit false must plan a diff and send false on PATCH.
		resetReqs()
		cfgFalse := h.templateConfig(location, templateID, map[string]cty.Value{
			"log_template_operations":  cty.True,
			"data_residency_compliant": cty.False,
		})
		state, priv = h.applyRefreshAndAssertNoOp("null -> false", state, priv, cfgFalse, true)
		if got := getStateDRC(t, state); !got.RawEquals(cty.False) {
			t.Fatalf("after null -> false: data_residency_compliant = %#v, want false", got)
		}
		reqs = getReqs()
		if len(reqs) != 1 || reqs[0].Method != http.MethodPatch {
			t.Fatalf("expected 1 PATCH request, got %#v", reqs)
		}
		patchTM := reqs[0].Body["templateMetadata"].(map[string]interface{})
		if val, exists := patchTM["dataResidencyCompliant"]; !exists || val != false {
			t.Errorf("PATCH templateMetadata.dataResidencyCompliant = (%#v, exists=%v), want (false, true)", val, exists)
		}

		h.destroy(state, priv)
	})
}
