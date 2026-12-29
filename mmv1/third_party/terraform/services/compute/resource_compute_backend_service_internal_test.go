package compute

import (
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestComputeBackendServiceBackendHash_preference(t *testing.T) {
	t.Parallel()

	backend := func(preference interface{}, includeKey bool) map[string]interface{} {
		b := map[string]interface{}{
			"group":           "https://www.googleapis.com/compute/v1/projects/my-project/zones/us-central1-a/instanceGroups/my-group",
			"balancing_mode":  "UTILIZATION",
			"capacity_scaler": 1.0,
			"description":     "",
			"max_utilization": 0.8,
		}
		if includeKey {
			b["preference"] = preference
		}
		return b
	}

	withoutKey := resourceGoogleComputeBackendServiceBackendHash(backend(nil, false))

	cases := []struct {
		name      string
		a, b      map[string]interface{}
		wantEqual bool
	}{
		{
			name:      "missing key and nil preference match",
			a:         backend(nil, false),
			b:         backend(nil, true),
			wantEqual: true,
		},
		{
			name:      "missing key and empty preference match",
			a:         backend(nil, false),
			b:         backend("", true),
			wantEqual: true,
		},
		{
			name:      "same preference matches",
			a:         backend("PREFERRED", true),
			b:         backend("PREFERRED", true),
			wantEqual: true,
		},
		{
			name:      "PREFERRED and empty differ",
			a:         backend("PREFERRED", true),
			b:         backend("", true),
			wantEqual: false,
		},
		{
			name:      "PREFERRED and DEFAULT differ",
			a:         backend("PREFERRED", true),
			b:         backend("DEFAULT", true),
			wantEqual: false,
		},
		{
			name:      "DEFAULT and empty differ",
			a:         backend("DEFAULT", true),
			b:         backend("", true),
			wantEqual: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ha := resourceGoogleComputeBackendServiceBackendHash(tc.a)
			hb := resourceGoogleComputeBackendServiceBackendHash(tc.b)
			if (ha == hb) != tc.wantEqual {
				t.Errorf("hash(%v) = %d, hash(%v) = %d, wantEqual = %v", tc.a["preference"], ha, tc.b["preference"], hb, tc.wantEqual)
			}
		})
	}

	if got := resourceGoogleComputeBackendServiceBackendHash(backend("", true)); got != withoutKey {
		t.Errorf("empty preference hash %d != missing-key hash %d", got, withoutKey)
	}
}

func TestComputeBackendService_cdnPolicyTtlSchema(t *testing.T) {
	t.Parallel()

	p := &schema.Provider{
		ResourcesMap: map[string]*schema.Resource{
			"google_compute_backend_service":        ResourceComputeBackendService(),
			"google_compute_region_backend_service": ResourceComputeRegionBackendService(),
		},
		DataSourcesMap: map[string]*schema.Resource{
			"google_compute_backend_service":        DataSourceGoogleComputeBackendService(),
			"google_compute_region_backend_service": DataSourceGoogleComputeRegionBackendService(),
		},
	}
	if err := p.InternalValidate(); err != nil {
		t.Fatalf("Provider.InternalValidate failed: %v", err)
	}

	ttlFields := []string{"default_ttl", "max_ttl", "client_ttl"}

	for name, res := range p.ResourcesMap {
		cdnSchema := res.Schema["cdn_policy"].Elem.(*schema.Resource).Schema
		for _, field := range ttlFields {
			s, ok := cdnSchema[field]
			if !ok {
				t.Fatalf("%s: missing cdn_policy.%s", name, field)
			}
			if s.Type != schema.TypeIntWithPresence {
				t.Errorf("%s.cdn_policy.%s.Type = %v, want %v", name, field, s.Type, schema.TypeIntWithPresence)
			}
			if !s.Optional || !s.Computed || s.Required {
				t.Errorf("%s.cdn_policy.%s flags = (Optional:%v, Computed:%v, Required:%v), want (true, true, false)",
					name, field, s.Optional, s.Computed, s.Required)
			}
			if s.Default != nil {
				t.Errorf("%s.cdn_policy.%s.Default = %#v, want nil", name, field, s.Default)
			}
		}
	}

	for name, ds := range p.DataSourcesMap {
		cdnSchema := ds.Schema["cdn_policy"].Elem.(*schema.Resource).Schema
		for _, field := range ttlFields {
			s, ok := cdnSchema[field]
			if !ok {
				t.Fatalf("data.%s: missing cdn_policy.%s", name, field)
			}
			if s.Type != schema.TypeIntWithPresence {
				t.Errorf("data.%s.cdn_policy.%s.Type = %v, want %v", name, field, s.Type, schema.TypeIntWithPresence)
			}
			if !s.Computed || s.Optional || s.Required {
				t.Errorf("data.%s.cdn_policy.%s flags = (Optional:%v, Computed:%v, Required:%v), want (false, true, false)",
					name, field, s.Optional, s.Computed, s.Required)
			}
		}
	}
}

func TestComputeBackendService_cdnPolicyTtlExpandAndFlatten(t *testing.T) {
	t.Parallel()

	expanders := []struct {
		name string
		fn   func(interface{}, tpgresource.TerraformResourceData, *transport_tpg.Config) (interface{}, error)
	}{
		{"global.default_ttl", expandComputeBackendServiceCdnPolicyDefaultTtl},
		{"global.max_ttl", expandComputeBackendServiceCdnPolicyMaxTtl},
		{"global.client_ttl", expandComputeBackendServiceCdnPolicyClientTtl},
		{"regional.default_ttl", expandComputeRegionBackendServiceCdnPolicyDefaultTtl},
		{"regional.max_ttl", expandComputeRegionBackendServiceCdnPolicyMaxTtl},
		{"regional.client_ttl", expandComputeRegionBackendServiceCdnPolicyClientTtl},
	}

	expandCases := []struct {
		name    string
		input   interface{}
		wantNil bool
		wantVal int
	}{
		{
			name:    "absent IntWithPresence returns nil",
			input:   schema.IntWithPresence{},
			wantNil: true,
		},
		{
			name:    "present 0 returns *int(0)",
			input:   schema.NewIntWithPresence(0),
			wantNil: false,
			wantVal: 0,
		},
		{
			name:    "present 3600 returns *int(3600)",
			input:   schema.NewIntWithPresence(3600),
			wantNil: false,
			wantVal: 3600,
		},
	}

	for _, exp := range expanders {
		t.Run("expand/"+exp.name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range expandCases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					got, err := exp.fn(tc.input, nil, nil)
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
					if tc.wantNil {
						if got != nil {
							t.Fatalf("got %#v (%T), want nil", got, got)
						}
						return
					}
					ptr, ok := got.(*int)
					if !ok || ptr == nil {
						t.Fatalf("got %#v (%T), want non-nil *int", got, got)
					}
					if *ptr != tc.wantVal {
						t.Errorf("*got = %d, want %d", *ptr, tc.wantVal)
					}
				})
			}
		})
	}

	flatteners := []struct {
		name string
		fn   func(interface{}, *schema.ResourceData, *transport_tpg.Config) interface{}
	}{
		{"global.default_ttl", flattenComputeBackendServiceCdnPolicyDefaultTtl},
		{"global.max_ttl", flattenComputeBackendServiceCdnPolicyMaxTtl},
		{"global.client_ttl", flattenComputeBackendServiceCdnPolicyClientTtl},
		{"regional.default_ttl", flattenComputeRegionBackendServiceCdnPolicyDefaultTtl},
		{"regional.max_ttl", flattenComputeRegionBackendServiceCdnPolicyMaxTtl},
		{"regional.client_ttl", flattenComputeRegionBackendServiceCdnPolicyClientTtl},
	}

	flattenCases := []struct {
		name string
		in   interface{}
		want schema.IntWithPresence
	}{
		{
			name: "nil flattens to absent IntWithPresence",
			in:   nil,
			want: schema.IntWithPresence{},
		},
		{
			name: "float64(0) flattens to present 0",
			in:   float64(0),
			want: schema.NewIntWithPresence(0),
		},
		{
			name: "float64(3600) flattens to present 3600",
			in:   float64(3600),
			want: schema.NewIntWithPresence(3600),
		},
		{
			name: "string 0 flattens to present 0",
			in:   "0",
			want: schema.NewIntWithPresence(0),
		},
		{
			name: "string 3600 flattens to present 3600",
			in:   "3600",
			want: schema.NewIntWithPresence(3600),
		},
	}

	for _, flt := range flatteners {
		t.Run("flatten/"+flt.name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range flattenCases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					got := flt.fn(tc.in, nil, nil)
					iwp, ok := got.(schema.IntWithPresence)
					if !ok {
						t.Fatalf("got %#v (%T), want schema.IntWithPresence", got, got)
					}
					if !iwp.Equal(tc.want) {
						t.Errorf("got %s, want %s", iwp, tc.want)
					}
				})
			}
		})
	}

	t.Run("parent cdn_policy expand and flatten preserve presence", func(t *testing.T) {
		t.Parallel()

		parents := []struct {
			name    string
			expand  func(interface{}, tpgresource.TerraformResourceData, *transport_tpg.Config) (interface{}, error)
			flatten func(interface{}, *schema.ResourceData, *transport_tpg.Config) interface{}
		}{
			{"global", expandComputeBackendServiceCdnPolicy, flattenComputeBackendServiceCdnPolicy},
			{"regional", expandComputeRegionBackendServiceCdnPolicy, flattenComputeRegionBackendServiceCdnPolicy},
		}

		for _, p := range parents {
			t.Run(p.name, func(t *testing.T) {
				t.Parallel()

				// Mixed: default_ttl=0, max_ttl=3600, client_ttl=unset.
				expanded, err := p.expand([]interface{}{
					map[string]interface{}{
						"cache_mode":  "CACHE_ALL_STATIC",
						"default_ttl": schema.NewIntWithPresence(0),
						"max_ttl":     schema.NewIntWithPresence(3600),
						"client_ttl":  schema.IntWithPresence{},
					},
				}, nil, nil)
				if err != nil {
					t.Fatalf("expand failed: %v", err)
				}
				rawJSON, err := json.Marshal(expanded)
				if err != nil {
					t.Fatalf("json.Marshal failed: %v", err)
				}
				var decoded map[string]interface{}
				if err := json.Unmarshal(rawJSON, &decoded); err != nil {
					t.Fatalf("json.Unmarshal failed: %v", err)
				}

				if val, ok := decoded["defaultTtl"]; !ok || val != float64(0) {
					t.Errorf("JSON %s: defaultTtl = (%#v, ok=%v), want (0, true)", string(rawJSON), val, ok)
				}
				if val, ok := decoded["maxTtl"]; !ok || val != float64(3600) {
					t.Errorf("JSON %s: maxTtl = (%#v, ok=%v), want (3600, true)", string(rawJSON), val, ok)
				}
				if _, ok := decoded["clientTtl"]; ok {
					t.Errorf("JSON %s: clientTtl should be omitted when unset", string(rawJSON))
				}

				// Round-trip through parent flattener.
				flattened := p.flatten(decoded, nil, nil).([]interface{})
				flatMap := flattened[0].(map[string]interface{})
				if got := flatMap["default_ttl"].(schema.IntWithPresence); !got.Equal(schema.NewIntWithPresence(0)) {
					t.Errorf("flattened default_ttl = %s, want 0", got)
				}
				if got := flatMap["max_ttl"].(schema.IntWithPresence); !got.Equal(schema.NewIntWithPresence(3600)) {
					t.Errorf("flattened max_ttl = %s, want 3600", got)
				}
				if got := flatMap["client_ttl"].(schema.IntWithPresence); got.IsPresent() {
					t.Errorf("flattened client_ttl = %s, want <unset>", got)
				}
			})
		}
	})
}

func TestComputeBackendServiceEncoder_cdnPolicyTtlPresence(t *testing.T) {
	t.Parallel()

	resSchema := ResourceComputeBackendService().Schema

	t.Run("CACHE_ALL_STATIC preserves explicit 0 TTLs and omits unset TTLs", func(t *testing.T) {
		t.Parallel()

		d := schema.TestResourceDataRaw(t, resSchema, map[string]interface{}{
			"name": "test-bs",
			"cdn_policy": []interface{}{
				map[string]interface{}{
					"cache_mode":  "CACHE_ALL_STATIC",
					"default_ttl": schema.NewIntWithPresence(0),
					"max_ttl":     schema.NewIntWithPresence(0),
					"client_ttl":  schema.IntWithPresence{},
				},
			},
		})

		cdnPolicyProp, err := expandComputeBackendServiceCdnPolicy(d.Get("cdn_policy"), d, nil)
		if err != nil {
			t.Fatalf("expandComputeBackendServiceCdnPolicy failed: %v", err)
		}
		obj := map[string]interface{}{
			"backends":  []interface{}{},
			"cdnPolicy": cdnPolicyProp,
		}

		encoded, err := resourceComputeBackendServiceEncoder(d, nil, obj)
		if err != nil {
			t.Fatalf("resourceComputeBackendServiceEncoder failed: %v", err)
		}
		rawJSON, err := json.Marshal(encoded["cdnPolicy"])
		if err != nil {
			t.Fatalf("json.Marshal failed: %v", err)
		}
		var decoded map[string]interface{}
		if err := json.Unmarshal(rawJSON, &decoded); err != nil {
			t.Fatalf("json.Unmarshal failed: %v", err)
		}

		if val, ok := decoded["defaultTtl"]; !ok || val != float64(0) {
			t.Errorf("JSON %s: defaultTtl = (%#v, ok=%v), want (0, true)", string(rawJSON), val, ok)
		}
		if val, ok := decoded["maxTtl"]; !ok || val != float64(0) {
			t.Errorf("JSON %s: maxTtl = (%#v, ok=%v), want (0, true)", string(rawJSON), val, ok)
		}
		if _, ok := decoded["clientTtl"]; ok {
			t.Errorf("JSON %s: unset clientTtl should be omitted", string(rawJSON))
		}
	})

	t.Run("USE_ORIGIN_HEADERS omits unset TTLs and strips carried-over TTLs", func(t *testing.T) {
		t.Parallel()

		// 1. Omitted TTLs stay absent after expand + encode.
		dOmitted := schema.TestResourceDataRaw(t, resSchema, map[string]interface{}{
			"name": "test-bs-origin-omitted",
			"cdn_policy": []interface{}{
				map[string]interface{}{
					"cache_mode": "USE_ORIGIN_HEADERS",
				},
			},
		})

		cdnPolicyOmitted, err := expandComputeBackendServiceCdnPolicy(dOmitted.Get("cdn_policy"), dOmitted, nil)
		if err != nil {
			t.Fatalf("expandComputeBackendServiceCdnPolicy failed: %v", err)
		}
		encodedOmitted, err := resourceComputeBackendServiceEncoder(dOmitted, nil, map[string]interface{}{
			"backends":  []interface{}{},
			"cdnPolicy": cdnPolicyOmitted,
		})
		if err != nil {
			t.Fatalf("resourceComputeBackendServiceEncoder failed: %v", err)
		}
		omittedMap := encodedOmitted["cdnPolicy"].(map[string]interface{})
		for _, k := range []string{"defaultTtl", "maxTtl", "clientTtl"} {
			if _, ok := omittedMap[k]; ok {
				t.Errorf("USE_ORIGIN_HEADERS with omitted TTLs unexpectedly kept %s: %#v", k, omittedMap)
			}
		}

		// 2. Carried-over TTLs (including explicit 0 and non-zero) are stripped by encoder under USE_ORIGIN_HEADERS.
		dCarried := schema.TestResourceDataRaw(t, resSchema, map[string]interface{}{
			"name": "test-bs-origin-carried",
			"cdn_policy": []interface{}{
				map[string]interface{}{
					"cache_mode":  "USE_ORIGIN_HEADERS",
					"default_ttl": schema.NewIntWithPresence(0),
					"max_ttl":     schema.NewIntWithPresence(3600),
					"client_ttl":  schema.NewIntWithPresence(0),
				},
			},
		})

		cdnPolicyCarried, err := expandComputeBackendServiceCdnPolicy(dCarried.Get("cdn_policy"), dCarried, nil)
		if err != nil {
			t.Fatalf("expandComputeBackendServiceCdnPolicy failed: %v", err)
		}
		carriedBefore := cdnPolicyCarried.(map[string]interface{})
		for _, k := range []string{"defaultTtl", "maxTtl", "clientTtl"} {
			if _, ok := carriedBefore[k]; !ok {
				t.Fatalf("expected %s to be expanded before encoder runs, got %#v", k, carriedBefore)
			}
		}

		encodedCarried, err := resourceComputeBackendServiceEncoder(dCarried, nil, map[string]interface{}{
			"backends":  []interface{}{},
			"cdnPolicy": cdnPolicyCarried,
		})
		if err != nil {
			t.Fatalf("resourceComputeBackendServiceEncoder failed: %v", err)
		}
		carriedAfter := encodedCarried["cdnPolicy"].(map[string]interface{})
		for _, k := range []string{"defaultTtl", "maxTtl", "clientTtl"} {
			if _, ok := carriedAfter[k]; ok {
				t.Errorf("USE_ORIGIN_HEADERS encoder failed to strip %s: %#v", k, carriedAfter)
			}
		}
	})
}
