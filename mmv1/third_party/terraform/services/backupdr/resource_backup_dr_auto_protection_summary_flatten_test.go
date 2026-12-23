package backupdr

import (
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestBackupDRAutoProtectionSummaryZeroCountFlatteners(t *testing.T) {
	evalAllZero := []interface{}{
		map[string]interface{}{
			"matching_resource_count":  "0",
			"protected_resource_count": "0",
			"failed_resource_count":    "0",
		},
	}
	bindingZero := []interface{}{
		map[string]interface{}{"project_count": "0"},
	}

	cases := []struct {
		name  string
		fn    func(interface{}, *schema.ResourceData, *transport_tpg.Config) interface{}
		input interface{}
		want  interface{}
	}{
		{
			name:  "policy_evaluation_summary converts omitted and empty counts to 0",
			fn:    flattenBackupDRAutoProtectionPolicyPolicyEvaluationSummary,
			input: map[string]interface{}{"matchingResourceCount": "5", "protectedResourceCount": ""},
			want: []interface{}{
				map[string]interface{}{
					"matching_resource_count":  "5",
					"protected_resource_count": "0",
					"failed_resource_count":    "0",
				},
			},
		},
		{
			name:  "policy_evaluation_summary flattens empty object to zero counts",
			fn:    flattenBackupDRAutoProtectionPolicyPolicyEvaluationSummary,
			input: map[string]interface{}{},
			want:  evalAllZero,
		},
		{
			name:  "policy_evaluation_summary preserves nil",
			fn:    flattenBackupDRAutoProtectionPolicyPolicyEvaluationSummary,
			input: nil,
			want:  nil,
		},
		{
			name:  "binding_summary flattens empty object to zero count",
			fn:    flattenBackupDRAutoProtectionPolicyBindingSummary,
			input: map[string]interface{}{},
			want:  bindingZero,
		},
		{
			name:  "binding_summary flattens empty count string to zero",
			fn:    flattenBackupDRAutoProtectionPolicyBindingSummary,
			input: map[string]interface{}{"projectCount": ""},
			want:  bindingZero,
		},
		{
			name:  "binding_summary preserves non-zero count",
			fn:    flattenBackupDRAutoProtectionPolicyBindingSummary,
			input: map[string]interface{}{"projectCount": "3"},
			want:  []interface{}{map[string]interface{}{"project_count": "3"}},
		},
		{
			name:  "binding_summary preserves nil",
			fn:    flattenBackupDRAutoProtectionPolicyBindingSummary,
			input: nil,
			want:  nil,
		},
		{
			name:  "binding_evaluation_summary converts omitted and empty counts to 0",
			fn:    flattenBackupDRAutoProtectionPolicyBindingBindingEvaluationSummary,
			input: map[string]interface{}{"matchingResourceCount": "2", "failedResourceCount": ""},
			want: []interface{}{
				map[string]interface{}{
					"matching_resource_count":  "2",
					"protected_resource_count": "0",
					"failed_resource_count":    "0",
				},
			},
		},
		{
			name:  "binding_evaluation_summary flattens empty object to zero counts",
			fn:    flattenBackupDRAutoProtectionPolicyBindingBindingEvaluationSummary,
			input: map[string]interface{}{},
			want:  evalAllZero,
		},
		{
			name:  "binding_evaluation_summary preserves nil",
			fn:    flattenBackupDRAutoProtectionPolicyBindingBindingEvaluationSummary,
			input: nil,
			want:  nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.fn(tc.input, nil, nil); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}
