package breaking_changes

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func TestGetValueType(t *testing.T) {
	cases := []struct {
		name      string
		valueType schema.ValueType
		want      string
	}{
		{name: "TypeBool", valueType: schema.TypeBool, want: "TypeBool"},
		{name: "TypeInt", valueType: schema.TypeInt, want: "TypeInt"},
		{name: "TypeFloat", valueType: schema.TypeFloat, want: "TypeFloat"},
		{name: "TypeString", valueType: schema.TypeString, want: "TypeString"},
		{name: "TypeList", valueType: schema.TypeList, want: "TypeList"},
		{name: "TypeMap", valueType: schema.TypeMap, want: "TypeMap"},
		{name: "TypeSet", valueType: schema.TypeSet, want: "TypeSet"},
		{name: "TypeBoolWithPresence", valueType: schema.TypeBoolWithPresence, want: "TypeBoolWithPresence"},
		{name: "TypeIntWithPresence", valueType: schema.TypeIntWithPresence, want: "TypeIntWithPresence"},
		{name: "TypeInvalid", valueType: schema.TypeInvalid, want: "TypeUndefined"},
		{name: "unknown value", valueType: schema.ValueType(999), want: "TypeUndefined"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := getValueType(tc.valueType); got != tc.want {
				t.Errorf("getValueType(%v) = %q, want %q", tc.valueType, got, tc.want)
			}
		})
	}
}
