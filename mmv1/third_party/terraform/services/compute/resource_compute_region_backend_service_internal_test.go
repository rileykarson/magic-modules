package compute

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

func TestUnitComputeRegionBackendService_dynamicForwardingDiffSuppress(t *testing.T) {
	ipPort := func(enabled bool) []interface{} {
		return []interface{}{
			map[string]interface{}{
				"ip_port_selection": []interface{}{
					map[string]interface{}{
						"enabled": enabled,
					},
				},
			},
		}
	}
	forwardProxy := func(enabled bool, mode string) []interface{} {
		return []interface{}{
			map[string]interface{}{
				"forward_proxy": []interface{}{
					map[string]interface{}{
						"enabled":    enabled,
						"proxy_mode": mode,
					},
				},
			},
		}
	}

	cases := []struct {
		name string
		old  interface{}
		new  interface{}
		want bool
	}{
		{
			name: "absent to ip_port_selection disabled",
			old:  nil,
			new:  ipPort(false),
			want: true,
		},
		{
			name: "ip_port_selection disabled to absent",
			old:  ipPort(false),
			new:  []interface{}{},
			want: true,
		},
		{
			name: "absent to forward_proxy disabled",
			old:  []interface{}{},
			new:  forwardProxy(false, "CLOUD_RUN"),
			want: true,
		},
		{
			name: "forward_proxy disabled to absent",
			old:  forwardProxy(false, "DIRECT_FORWARDING"),
			new:  nil,
			want: true,
		},
		{
			name: "disabled ip_port_selection to disabled forward_proxy",
			old:  ipPort(false),
			new:  forwardProxy(false, "CLOUD_RUN"),
			want: true,
		},
		{
			name: "absent to ip_port_selection enabled",
			old:  nil,
			new:  ipPort(true),
			want: false,
		},
		{
			name: "ip_port_selection enabled to absent",
			old:  ipPort(true),
			new:  []interface{}{},
			want: false,
		},
		{
			name: "ip_port_selection disabled to enabled",
			old:  ipPort(false),
			new:  ipPort(true),
			want: false,
		},
		{
			name: "ip_port_selection enabled to disabled",
			old:  ipPort(true),
			new:  ipPort(false),
			want: false,
		},
		{
			name: "absent to forward_proxy enabled",
			old:  nil,
			new:  forwardProxy(true, "CLOUD_RUN"),
			want: false,
		},
		{
			name: "forward_proxy enabled to absent",
			old:  forwardProxy(true, "CLOUD_RUN"),
			new:  nil,
			want: false,
		},
		{
			name: "forward_proxy disabled to enabled",
			old:  forwardProxy(false, "CLOUD_RUN"),
			new:  forwardProxy(true, "CLOUD_RUN"),
			want: false,
		},
		{
			name: "forward_proxy enabled to disabled",
			old:  forwardProxy(true, "CLOUD_RUN"),
			new:  forwardProxy(false, "CLOUD_RUN"),
			want: false,
		},
		{
			name: "forward_proxy enabled proxy_mode change",
			old:  forwardProxy(true, "CLOUD_RUN"),
			new:  forwardProxy(true, "DIRECT_FORWARDING"),
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := regionBackendServiceDynamicForwardingDisabledDiffSuppressLogic(tc.old, tc.new); got != tc.want {
				t.Fatalf("regionBackendServiceDynamicForwardingDisabledDiffSuppressLogic(%#v, %#v) = %v, want %v", tc.old, tc.new, got, tc.want)
			}
		})
	}
}

func TestUnitComputeRegionBackendService_dynamicForwardingDiffSuppressOnCreateVsExisting(t *testing.T) {
	r := &schema.Resource{
		Schema: map[string]*schema.Schema{
			"dynamic_forwarding": ResourceComputeRegionBackendService().Schema["dynamic_forwarding"],
		},
	}
	cfg := terraform.NewResourceConfigRaw(map[string]interface{}{
		"dynamic_forwarding": []interface{}{
			map[string]interface{}{
				"ip_port_selection": []interface{}{
					map[string]interface{}{
						"enabled": false,
					},
				},
			},
		},
	})

	createDiff, err := r.Diff(context.Background(), nil, cfg, nil)
	if err != nil {
		t.Fatalf("create Diff error: %v", err)
	}
	if _, ok := createDiff.Attributes["dynamic_forwarding.#"]; !ok {
		t.Fatalf("expected create diff to retain dynamic_forwarding.# so enabled=false is sent on POST; got %#v", createDiff.Attributes)
	}

	existingState := &terraform.InstanceState{
		ID: "projects/test-project/regions/us-central1/backendServices/test-rbs",
	}
	existingDiff, err := r.Diff(context.Background(), existingState, cfg, nil)
	if err != nil {
		t.Fatalf("existing Diff error: %v", err)
	}
	if existingDiff != nil && !existingDiff.Empty() {
		t.Fatalf("expected existing resource diff to suppress disabled dynamic_forwarding; got %#v", existingDiff.Attributes)
	}
}
