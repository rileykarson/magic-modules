package compute

import (
	"reflect"
	"testing"
)

func TestHasTerminationTimeChanged(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		Old, New map[string]interface{}
		Expect   bool
	}{
		"empty": {
			Old:    map[string]interface{}{"termination_time": ""},
			New:    map[string]interface{}{"termination_time": ""},
			Expect: false,
		},
		"new": {
			Old:    map[string]interface{}{"termination_time": ""},
			New:    map[string]interface{}{"termination_time": "2025-01-31T15:04:05Z"},
			Expect: true,
		},
		"changed": {
			Old:    map[string]interface{}{"termination_time": "2025-01-30T15:04:05Z"},
			New:    map[string]interface{}{"termination_time": "2025-01-31T15:04:05Z"},
			Expect: true,
		},
		"same": {
			Old:    map[string]interface{}{"termination_time": "2025-01-30T15:04:05Z"},
			New:    map[string]interface{}{"termination_time": "2025-01-30T15:04:05Z"},
			Expect: false,
		},
	}
	for tn, tc := range cases {
		if hasTerminationTimeChanged(tc.Old, tc.New) != tc.Expect {
			t.Errorf("%s: expected %t for whether termination time matched for old = %q, new = %q", tn, tc.Expect, tc.Old, tc.New)
		}
	}
}

func TestExpandAccessConfigs(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		input       []interface{}
		includeName bool
		expect      []interface{}
	}{
		"with name included": {
			input: []interface{}{
				map[string]interface{}{
					"name":         "Custom NAT",
					"nat_ip":       "1.2.3.4",
					"network_tier": "STANDARD",
				},
			},
			includeName: true,
			expect: []interface{}{
				map[string]interface{}{
					"type":        "ONE_TO_ONE_NAT",
					"name":        "Custom NAT",
					"natIP":       "1.2.3.4",
					"networkTier": "STANDARD",
				},
			},
		},
		"with name omitted by default": {
			input: []interface{}{
				map[string]interface{}{
					"name":         "External NAT",
					"nat_ip":       "1.2.3.4",
					"network_tier": "PREMIUM",
				},
			},
			includeName: false,
			expect: []interface{}{
				map[string]interface{}{
					"type":        "ONE_TO_ONE_NAT",
					"natIP":       "1.2.3.4",
					"networkTier": "PREMIUM",
				},
			},
		},
		"without name key": {
			input: []interface{}{
				map[string]interface{}{
					"nat_ip":       "",
					"network_tier": "PREMIUM",
				},
			},
			includeName: true,
			expect: []interface{}{
				map[string]interface{}{
					"type":        "ONE_TO_ONE_NAT",
					"networkTier": "PREMIUM",
				},
			},
		},
		"empty name": {
			input: []interface{}{
				map[string]interface{}{
					"name":         "",
					"nat_ip":       "",
					"network_tier": "",
				},
			},
			includeName: true,
			expect: []interface{}{
				map[string]interface{}{
					"type": "ONE_TO_ONE_NAT",
				},
			},
		},
	}
	for tn, tc := range cases {
		t.Run(tn, func(t *testing.T) {
			var got []interface{}
			if tc.includeName {
				got = expandAccessConfigsInternal(tc.input, true)
			} else {
				got = expandAccessConfigs(tc.input)
			}
			if !reflect.DeepEqual(got, tc.expect) {
				t.Errorf("got %#v, want %#v", got, tc.expect)
			}
		})
	}
}
