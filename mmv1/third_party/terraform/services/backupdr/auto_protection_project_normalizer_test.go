package backupdr

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestNormalizeBackupDRAutoProtectionPolicyBindingScope(t *testing.T) {
	cases := []struct {
		name           string
		rawConfig      map[string]interface{}
		res            map[string]interface{}
		wantNumArg     string
		resolvedID     string
		resolveErr     error
		wantCalls      int
		wantScope      string
		wantErrContain string
	}{
		{
			name:      "rewrites verified project number back to configured project ID",
			rawConfig: map[string]interface{}{"project": "mgmt-project", "scope": "projects/target-project-a"},
			res: map[string]interface{}{
				"name":  "projects/mgmt-project/locations/us-central1/autoProtectionPolicies/p1/bindings/b1",
				"scope": "projects/123456789012",
			},
			wantNumArg: "123456789012",
			resolvedID: "target-project-a",
			wantCalls:  1,
			wantScope:  "projects/target-project-a",
		},
		{
			name:       "does not rewrite when resolved project ID differs from configured project ID",
			rawConfig:  map[string]interface{}{"scope": "projects/target-project-b"},
			res:        map[string]interface{}{"scope": "projects/123456789012"},
			resolvedID: "target-project-a",
			wantCalls:  1,
			wantScope:  "projects/123456789012",
		},
		{
			name:      "skips resolver when configured scope already matches numeric project number",
			rawConfig: map[string]interface{}{"scope": "projects/123456789012"},
			res:       map[string]interface{}{"scope": "projects/123456789012"},
			wantCalls: 0,
			wantScope: "projects/123456789012",
		},
		{
			name:      "skips resolver and keeps API value when numeric scopes differ",
			rawConfig: map[string]interface{}{"scope": "projects/999999999999"},
			res:       map[string]interface{}{"scope": "projects/123456789012"},
			wantCalls: 0,
			wantScope: "projects/123456789012",
		},
		{
			name:           "returns error when resolver fails for configured project ID",
			rawConfig:      map[string]interface{}{"scope": "projects/target-project-a"},
			res:            map[string]interface{}{"scope": "projects/123456789012"},
			resolveErr:     errors.New("403 permission denied"),
			wantCalls:      1,
			wantErrContain: "projects/123456789012",
		},
		{
			name:       "resolves to project ID on import",
			rawConfig:  map[string]interface{}{},
			res:        map[string]interface{}{"scope": "projects/123456789012"},
			wantNumArg: "123456789012",
			resolvedID: "target-project-a",
			wantCalls:  1,
			wantScope:  "projects/target-project-a",
		},
		{
			name:       "falls back to numeric scope on import when resolver fails",
			rawConfig:  map[string]interface{}{},
			res:        map[string]interface{}{"scope": "projects/123456789012"},
			resolveErr: errors.New("403 permission denied"),
			wantCalls:  1,
			wantScope:  "projects/123456789012",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := schema.TestResourceDataRaw(t, ResourceBackupDRAutoProtectionPolicyBinding().Schema, tc.rawConfig)
			calls := 0
			err := normalizeBackupDRAutoProtectionPolicyBindingScopeWithResolver(d, tc.res, func(projectNumber string) (string, error) {
				calls++
				if tc.wantNumArg != "" && projectNumber != tc.wantNumArg {
					t.Fatalf("unexpected projectNumber = %q, want %q", projectNumber, tc.wantNumArg)
				}
				return tc.resolvedID, tc.resolveErr
			})

			if tc.wantErrContain != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrContain)
				}
				if !strings.Contains(err.Error(), tc.wantErrContain) {
					t.Fatalf("error = %v, want substring %q", err, tc.wantErrContain)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if calls != tc.wantCalls {
				t.Fatalf("resolver calls = %d, want %d", calls, tc.wantCalls)
			}
			if tc.wantErrContain == "" {
				if got := tc.res["scope"]; got != tc.wantScope {
					t.Fatalf("scope = %q, want %q", got, tc.wantScope)
				}
			}
		})
	}
}

func TestBackupDRAutoProtectionPolicyBindingScopeForceNewIfChanged(t *testing.T) {
	baseState := func(scope string) *terraform.InstanceState {
		return &terraform.InstanceState{
			ID: "projects/mgmt-project/locations/us-central1/autoProtectionPolicies/p1/bindings/b1",
			Attributes: map[string]string{
				"project":                           "mgmt-project",
				"location":                          "us-central1",
				"auto_protection_policy_id":         "p1",
				"auto_protection_policy_binding_id": "b1",
				"scope":                             scope,
				"wait_for_delete":                   "false",
				"deletion_policy":                   "DELETE",
			},
		}
	}

	baseConfig := func(scope string, waitForDelete bool) *terraform.ResourceConfig {
		return terraform.NewResourceConfigRaw(map[string]interface{}{
			"project":                           "mgmt-project",
			"location":                          "us-central1",
			"auto_protection_policy_id":         "p1",
			"auto_protection_policy_binding_id": "b1",
			"scope":                             scope,
			"wait_for_delete":                   waitForDelete,
			"deletion_policy":                   "DELETE",
		})
	}

	cases := []struct {
		name                 string
		noState              bool
		stateScope           string
		configScope          string
		waitForDelete        bool
		wantNumArg           string
		resolvedIDFromNum    string
		resolveIDFromNumErr  error
		wantIDFromNumCalls   int
		wantIDArg            string
		resolvedNumFromID    string
		wantNumFromIDCalls   int
		wantErrContain       string
		wantRequiresNew      bool
		wantScopeOld         string
		wantScopeNew         string
		wantScopeRequiresNew bool
		wantNoScopeDiff      bool
	}{
		{
			name:               "upgrade path: numeric state to matching project ID updates in-place without ForceNew",
			stateScope:         "projects/123456789012",
			configScope:        "projects/target-project-a",
			wantNumArg:         "123456789012",
			resolvedIDFromNum:  "target-project-a",
			wantIDFromNumCalls: 1,
			wantScopeOld:       "projects/123456789012",
			wantScopeNew:       "projects/target-project-a",
		},
		{
			name:                 "numeric state to different project ID forces replacement",
			stateScope:           "projects/123456789012",
			configScope:          "projects/other-project",
			resolvedIDFromNum:    "target-project-a",
			wantIDFromNumCalls:   1,
			wantRequiresNew:      true,
			wantScopeRequiresNew: true,
		},
		{
			name:               "project ID state to matching numeric project updates in-place without ForceNew",
			stateScope:         "projects/target-project-a",
			configScope:        "projects/123456789012",
			wantIDArg:          "target-project-a",
			resolvedNumFromID:  "123456789012",
			wantNumFromIDCalls: 1,
		},
		{
			name:               "project ID state to different numeric project resolves existing state project and forces replacement",
			stateScope:         "projects/target-project-a",
			configScope:        "projects/999999999999",
			wantIDArg:          "target-project-a",
			resolvedNumFromID:  "123456789012",
			wantNumFromIDCalls: 1,
			wantRequiresNew:    true,
		},
		{
			name:            "different project IDs force replacement without CRM calls",
			stateScope:      "projects/target-project-a",
			configScope:     "projects/target-project-b",
			wantRequiresNew: true,
		},
		{
			name:            "different numeric project numbers force replacement without CRM calls",
			stateScope:      "projects/111111111111",
			configScope:     "projects/222222222222",
			wantRequiresNew: true,
		},
		{
			name:                "CRM lookup error fails diff instead of forcing destructive replacement",
			stateScope:          "projects/123456789012",
			configScope:         "projects/target-project-a",
			resolveIDFromNumErr: errors.New("403 permission denied"),
			wantIDFromNumCalls:  1,
			wantErrContain:      "projects/123456789012",
		},
		{
			name:            "unchanged scope with other field update skips CRM and does not ForceNew",
			stateScope:      "projects/target-project-a",
			configScope:     "projects/target-project-a",
			waitForDelete:   true,
			wantNoScopeDiff: true,
		},
		{
			name:        "new resource skips CRM and does not error",
			noState:     true,
			configScope: "projects/target-project-a",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var state *terraform.InstanceState
			if !tc.noState {
				state = baseState(tc.stateScope)
			}

			numCalls := 0
			idCalls := 0
			res := ResourceBackupDRAutoProtectionPolicyBinding()
			res.CustomizeDiff = func(_ context.Context, diff *schema.ResourceDiff, _ interface{}) error {
				return backupDRAutoProtectionPolicyBindingScopeForceNewIfChangedWithResolvers(
					diff,
					func(projectNumber string) (string, error) {
						numCalls++
						if tc.wantIDFromNumCalls == 0 {
							t.Fatalf("resolveIDFromNumber unexpectedly called with %q", projectNumber)
						}
						if tc.wantNumArg != "" && projectNumber != tc.wantNumArg {
							t.Fatalf("unexpected projectNumber = %q, want %q", projectNumber, tc.wantNumArg)
						}
						return tc.resolvedIDFromNum, tc.resolveIDFromNumErr
					},
					func(projectID string) (string, error) {
						idCalls++
						if tc.wantNumFromIDCalls == 0 {
							t.Fatalf("resolveNumberFromID unexpectedly called with %q", projectID)
						}
						if tc.wantIDArg != "" && projectID != tc.wantIDArg {
							t.Fatalf("unexpected projectID = %q, want %q", projectID, tc.wantIDArg)
						}
						return tc.resolvedNumFromID, nil
					},
				)
			}

			diff, err := res.Diff(context.Background(), state, baseConfig(tc.configScope, tc.waitForDelete), nil)
			if tc.wantErrContain != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrContain)
				}
				if !strings.Contains(err.Error(), tc.wantErrContain) {
					t.Fatalf("error = %v, want substring %q", err, tc.wantErrContain)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if numCalls != tc.wantIDFromNumCalls {
				t.Fatalf("resolveIDFromNumber calls = %d, want %d", numCalls, tc.wantIDFromNumCalls)
			}
			if idCalls != tc.wantNumFromIDCalls {
				t.Fatalf("resolveNumberFromID calls = %d, want %d", idCalls, tc.wantNumFromIDCalls)
			}
			if tc.wantErrContain != "" {
				return
			}
			if diff == nil {
				t.Fatal("expected non-nil diff")
			}
			if !tc.noState && diff.RequiresNew() != tc.wantRequiresNew {
				t.Fatalf("RequiresNew = %v, want %v (scope attr: %#v)", diff.RequiresNew(), tc.wantRequiresNew, diff.Attributes["scope"])
			}
			if tc.wantScopeOld != "" || tc.wantScopeNew != "" {
				if attr := diff.Attributes["scope"]; attr == nil || attr.Old != tc.wantScopeOld || attr.New != tc.wantScopeNew {
					t.Fatalf("unexpected scope diff attr: %#v (want Old=%q New=%q)", attr, tc.wantScopeOld, tc.wantScopeNew)
				}
			}
			if tc.wantScopeRequiresNew {
				if attr := diff.Attributes["scope"]; attr == nil || !attr.RequiresNew {
					t.Fatalf("expected scope.RequiresNew == true, got %#v", attr)
				}
			}
			if tc.wantNoScopeDiff {
				if attr, hasScope := diff.Attributes["scope"]; hasScope {
					t.Fatalf("expected no diff on scope, got %#v", attr)
				}
			}
		})
	}
}

func TestNormalizeBackupDRAutoProtectionPolicyProjectNumbers(t *testing.T) {
	type planEntry struct {
		resourceType string
		backupPlan   string
	}
	makeConfig := func(entries []planEntry) map[string]interface{} {
		if len(entries) == 0 {
			return map[string]interface{}{}
		}
		details := make([]interface{}, len(entries))
		for i, e := range entries {
			details[i] = map[string]interface{}{
				"resource_type": e.resourceType,
				"backup_plan":   e.backupPlan,
			}
		}
		return map[string]interface{}{"backup_plan_details": details}
	}
	makeRes := func(name string, entries []planEntry) map[string]interface{} {
		details := make([]interface{}, len(entries))
		for i, e := range entries {
			details[i] = map[string]interface{}{
				"resourceType": e.resourceType,
				"backupPlan":   e.backupPlan,
			}
		}
		res := map[string]interface{}{"backupPlanDetails": details}
		if name != "" {
			res["name"] = name
		}
		return res
	}

	const (
		resTypeInstance = "compute.googleapis.com/Instance"
		resTypeDisk     = "compute.googleapis.com/Disk"
		bp1Policy       = "projects/policy-project/locations/us-central1/backupPlans/bp-1"
		bp1Other        = "projects/other-project/locations/us-central1/backupPlans/bp-1"
		bp1Numeric      = "projects/123456789012/locations/us-central1/backupPlans/bp-1"
		bp2Policy       = "projects/policy-project/locations/us-central1/backupPlans/bp-2"
		bp2Numeric      = "projects/123456789012/locations/us-central1/backupPlans/bp-2"
	)

	cases := []struct {
		name           string
		resName        string
		cfgPlans       []planEntry
		resPlans       []planEntry
		wantNumArg     string
		resolvedID     string
		resolveErr     error
		wantCalls      int
		wantPlans      []string
		wantErrContain string
	}{
		{
			name:       "rewrites verified backup_plan project number back to configured project ID",
			resName:    "projects/policy-project/locations/us-central1/autoProtectionPolicies/p1",
			cfgPlans:   []planEntry{{resTypeInstance, bp1Policy}},
			resPlans:   []planEntry{{resTypeInstance, bp1Numeric}},
			wantNumArg: "123456789012",
			resolvedID: "policy-project",
			wantCalls:  1,
			wantPlans:  []string{bp1Policy},
		},
		{
			name:       "does not rewrite when resolved project ID differs from configured project ID",
			cfgPlans:   []planEntry{{resTypeInstance, bp1Other}},
			resPlans:   []planEntry{{resTypeInstance, bp1Numeric}},
			resolvedID: "policy-project",
			wantCalls:  1,
			wantPlans:  []string{bp1Numeric},
		},
		{
			name:      "skips resolver when configured backup_plan already matches numeric project number",
			cfgPlans:  []planEntry{{resTypeInstance, bp1Numeric}},
			resPlans:  []planEntry{{resTypeInstance, bp1Numeric}},
			wantCalls: 0,
			wantPlans: []string{bp1Numeric},
		},
		{
			name:           "returns error when resolver fails for configured project ID",
			cfgPlans:       []planEntry{{resTypeInstance, bp1Policy}},
			resPlans:       []planEntry{{resTypeInstance, bp1Numeric}},
			resolveErr:     errors.New("403 permission denied"),
			wantCalls:      1,
			wantErrContain: bp1Numeric,
		},
		{
			name:       "resolves to project ID on import",
			resPlans:   []planEntry{{resTypeInstance, bp1Numeric}},
			resolvedID: "policy-project",
			wantCalls:  1,
			wantPlans:  []string{bp1Policy},
		},
		{
			name:       "falls back to numeric backup_plan on import when resolver fails",
			resPlans:   []planEntry{{resTypeInstance, bp1Numeric}},
			resolveErr: errors.New("403 permission denied"),
			wantCalls:  1,
			wantPlans:  []string{bp1Numeric},
		},
		{
			name: "memoizes multiple backup_plan entries within a single Read call only",
			cfgPlans: []planEntry{
				{resTypeInstance, bp1Policy},
				{resTypeDisk, bp2Policy},
			},
			resPlans: []planEntry{
				{resTypeInstance, bp1Numeric},
				{resTypeDisk, bp2Numeric},
			},
			resolvedID: "policy-project",
			wantCalls:  1,
			wantPlans:  []string{bp1Policy, bp2Policy},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := schema.TestResourceDataRaw(t, ResourceBackupDRAutoProtectionPolicy().Schema, makeConfig(tc.cfgPlans))
			res := makeRes(tc.resName, tc.resPlans)

			calls := 0
			err := normalizeBackupDRAutoProtectionPolicyProjectNumbersWithResolver(d, res, func(projectNumber string) (string, error) {
				calls++
				if tc.wantNumArg != "" && projectNumber != tc.wantNumArg {
					t.Fatalf("unexpected projectNumber = %q, want %q", projectNumber, tc.wantNumArg)
				}
				return tc.resolvedID, tc.resolveErr
			})

			if tc.wantErrContain != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrContain)
				}
				if !strings.Contains(err.Error(), tc.wantErrContain) {
					t.Fatalf("error = %v, want substring %q", err, tc.wantErrContain)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if calls != tc.wantCalls {
				t.Fatalf("resolver calls = %d, want %d", calls, tc.wantCalls)
			}
			if tc.wantErrContain == "" {
				details := res["backupPlanDetails"].([]interface{})
				for i, want := range tc.wantPlans {
					if got := details[i].(map[string]interface{})["backupPlan"]; got != want {
						t.Fatalf("backupPlan[%d] = %q, want %q", i, got, want)
					}
				}
			}
		})
	}
}

func TestBackupDRResourceManagerBillingProject(t *testing.T) {
	d := schema.TestResourceDataRaw(t, ResourceBackupDRAutoProtectionPolicyBinding().Schema, map[string]interface{}{
		"project": "resource-project",
	})

	if got := backupDRResourceManagerBillingProject(d, &transport_tpg.Config{}); got != "resource-project" {
		t.Fatalf("billing project = %q, want %q", got, "resource-project")
	}

	if got := backupDRResourceManagerBillingProject(d, &transport_tpg.Config{
		UserProjectOverride: true,
		BillingProject:      "explicit-billing-project",
	}); got != "explicit-billing-project" {
		t.Fatalf("billing project = %q, want %q", got, "explicit-billing-project")
	}
}
