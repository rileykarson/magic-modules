package compute

import (
	"testing"
)

func TestIsBackendServiceDynamicForwardingEnabled(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		val  interface{}
		want bool
	}{
		{
			name: "nil",
			val:  nil,
			want: false,
		},
		{
			name: "empty slice",
			val:  []interface{}{},
			want: false,
		},
		{
			name: "empty dynamic_forwarding block",
			val:  []interface{}{map[string]interface{}{}},
			want: false,
		},
		{
			name: "ip_port_selection disabled",
			val: []interface{}{map[string]interface{}{
				"ip_port_selection": []interface{}{map[string]interface{}{"enabled": false}},
			}},
			want: false,
		},
		{
			name: "ip_port_selection enabled",
			val: []interface{}{map[string]interface{}{
				"ip_port_selection": []interface{}{map[string]interface{}{"enabled": true}},
			}},
			want: true,
		},
		{
			name: "forward_proxy disabled",
			val: []interface{}{map[string]interface{}{
				"forward_proxy": []interface{}{map[string]interface{}{"enabled": false, "proxy_mode": "CLOUD_RUN"}},
			}},
			want: false,
		},
		{
			name: "forward_proxy enabled",
			val: []interface{}{map[string]interface{}{
				"forward_proxy": []interface{}{map[string]interface{}{"enabled": true, "proxy_mode": "CLOUD_RUN"}},
			}},
			want: true,
		},
		{
			name: "ip_port_selection disabled and forward_proxy enabled",
			val: []interface{}{map[string]interface{}{
				"ip_port_selection": []interface{}{map[string]interface{}{"enabled": false}},
				"forward_proxy":     []interface{}{map[string]interface{}{"enabled": true, "proxy_mode": "CLOUD_RUN"}},
			}},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := isBackendServiceDynamicForwardingEnabled(tc.val); got != tc.want {
				t.Fatalf("isBackendServiceDynamicForwardingEnabled(%#v) = %v, want %v", tc.val, got, tc.want)
			}
		})
	}
}
