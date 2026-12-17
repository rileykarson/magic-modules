package gkehub2

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestRolloutSequenceDurationDiffSuppress(t *testing.T) {
	cases := map[string]struct {
		Old, New           string
		ExpectDiffSuppress bool
	}{
		"different values, same units": {
			Old:                "60s",
			New:                "65s",
			ExpectDiffSuppress: false,
		},
		"different values, different units": {
			Old:                "65s",
			New:                "1d",
			ExpectDiffSuppress: false,
		},
		"same values, same units": {
			Old:                "60s",
			New:                "60s",
			ExpectDiffSuppress: true,
		},
		"same values, different units": {
			Old:                "60s",
			New:                "1m",
			ExpectDiffSuppress: true,
		},
	}

	for tn, tc := range cases {
		if rolloutSequenceDurationDiffSuppress("duration", tc.Old, tc.New, nil) != tc.ExpectDiffSuppress {
			t.Fatalf("bad: %s, '%s' => '%s' expect %t", tn, tc.Old, tc.New, tc.ExpectDiffSuppress)
		}
	}
}

func TestShouldUpgradeRolloutSequence(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		minCPVer  string
		targetVer string
		want      bool
		wantErr   bool
	}{
		{
			name:      "minor version bump, want upgrade",
			minCPVer:  "1.28.0-gke.0",
			targetVer: "1.27.10-gke.1200",
			want:      true,
			wantErr:   false,
		},
		{
			name:      "patch version bump, want upgrade",
			minCPVer:  "1.27.5-gke.0",
			targetVer: "1.27.3-gke.100",
			want:      true,
			wantErr:   false,
		},
		{
			name:      "GKE patch version bump, want upgrade",
			minCPVer:  "1.27.3-gke.200",
			targetVer: "1.27.3-gke.100",
			want:      true,
			wantErr:   false,
		},
		{
			name:      "patch version > GKE patch version, want upgrade",
			minCPVer:  "1.27.1",
			targetVer: "1.27.1-gke.100",
			want:      true,
			wantErr:   false,
		},
		{
			name:      "missing patch version implicitly padded with zero, want NO upgrade",
			minCPVer:  "1.27",
			targetVer: "1.27.1",
			want:      false,
			wantErr:   false,
		},
		{
			name:      "minor version drop, want NO upgrade",
			minCPVer:  "1.26.5-gke.100",
			targetVer: "1.27.3-gke.100",
			want:      false,
			wantErr:   false,
		},
		{
			name:      "patch version drop, want NO upgrade",
			minCPVer:  "1.27.2-gke.500",
			targetVer: "1.27.3-gke.100",
			want:      false,
			wantErr:   false,
		},
		{
			name:      "GKE patch version drop, want NO upgrade",
			minCPVer:  "1.27.3-gke.50",
			targetVer: "1.27.3-gke.100",
			want:      false,
			wantErr:   false,
		},
		{
			name:      "no version change, want NO upgrade",
			minCPVer:  "1.27.3-gke.100",
			targetVer: "1.27.3-gke.100",
			want:      false,
			wantErr:   false,
		},
		{
			name:      "empty target version, want upgrade",
			minCPVer:  "1.27.3-gke.100",
			targetVer: "",
			want:      true,
			wantErr:   false,
		},
		{
			name:      "empty min version, want NO upgrade",
			minCPVer:  "",
			targetVer: "1.27.3-gke.100",
			want:      false,
			wantErr:   false,
		},
		{
			name:      "malformed min version syntax, want error",
			minCPVer:  "invalid-semver",
			targetVer: "1.27.3-gke.100",
			want:      false,
			wantErr:   true,
		},
		{
			name:      "malformed target version syntax, want error",
			minCPVer:  "1.27.3-gke.100",
			targetVer: "invalid-gke-rev",
			want:      false,
			wantErr:   true,
		},
		{
			name:      "latest alias not supported, want error",
			minCPVer:  "latest",
			targetVer: "1.27.3-gke.100",
			want:      false,
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := shouldUpgradeRolloutSequence(tt.minCPVer, tt.targetVer)
			if (err != nil) != tt.wantErr {
				t.Errorf("shouldUpgradeRolloutSequence(%q, %q) error = %v, wantErr %v", tt.minCPVer, tt.targetVer, err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("shouldUpgradeRolloutSequence(%q, %q) = %v, want %v", tt.minCPVer, tt.targetVer, got, tt.want)
			}
		})
	}
}

func newRolloutSequenceTestHarness(t *testing.T, handler http.HandlerFunc) (*schema.Resource, *transport_tpg.Config) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	res := ResourceGKEHub2RolloutSequence()
	cfg := &transport_tpg.Config{
		Client:       srv.Client(),
		Project:      "test-project",
		UserAgent:    "test-ua",
		SleepUnit:    2 * time.Millisecond,
		PollInterval: 2 * time.Millisecond,
		CustomEndpoints: map[string]string{
			Product.CustomEndpointField: srv.URL + "/",
		},
	}
	return res, cfg
}

func writeJSONResponse(w http.ResponseWriter, payload interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func TestPollSequenceInitialization_HonorsTimeout(t *testing.T) {
	t.Parallel()

	res, cfg := newRolloutSequenceTestHarness(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSONResponse(w, map[string]interface{}{
			"name": "projects/test-project/locations/global/rolloutSequences/test-rs",
			"operationalState": map[string]interface{}{
				"state": "INITIALIZING",
			},
		})
	})

	d := res.Data(nil)
	_ = d.Set("project", "test-project")
	_ = d.Set("rollout_sequence_id", "test-rs")

	done := make(chan error, 1)
	go func() {
		done <- pollSequenceInitialization(d, cfg, 150*time.Millisecond)
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("expected timeout error when RolloutSequence stays INITIALIZING, got nil")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("pollSequenceInitialization did not honor 150ms timeout within 3s")
	}
}

func TestPollSequenceInitialization_SucceedsWhenActive(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	res, cfg := newRolloutSequenceTestHarness(t, func(w http.ResponseWriter, r *http.Request) {
		state := "INITIALIZING"
		if calls.Add(1) >= 3 {
			state = "ACTIVE"
		}
		writeJSONResponse(w, map[string]interface{}{
			"name": "projects/test-project/locations/global/rolloutSequences/test-rs",
			"operationalState": map[string]interface{}{
				"state": state,
			},
		})
	})

	d := res.Data(nil)
	_ = d.Set("project", "test-project")
	_ = d.Set("rollout_sequence_id", "test-rs")

	if err := pollSequenceInitialization(d, cfg, 5*time.Second); err != nil {
		t.Fatalf("expected pollSequenceInitialization to succeed once ACTIVE, got: %v", err)
	}
	if calls.Load() < 3 {
		t.Fatalf("expected at least 3 polls before ACTIVE, got %d", calls.Load())
	}
}

func TestRolloutSequenceCreate_HonorsCreateTimeout(t *testing.T) {
	t.Parallel()

	var deleteCalled atomic.Bool
	res, cfg := newRolloutSequenceTestHarness(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/rolloutSequences"):
			writeJSONResponse(w, map[string]interface{}{
				"name": "projects/test-project/locations/global/operations/op-create",
				"done": true,
			})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/rolloutSequences/test-rs"):
			writeJSONResponse(w, map[string]interface{}{
				"name": "projects/test-project/locations/global/rolloutSequences/test-rs",
				"operationalState": map[string]interface{}{
					"state": "INITIALIZING",
				},
			})
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/rolloutSequences/test-rs"):
			deleteCalled.Store(true)
			writeJSONResponse(w, map[string]interface{}{
				"name": "projects/test-project/locations/global/operations/op-delete",
				"done": true,
			})
		default:
			writeJSONResponse(w, map[string]interface{}{"done": true})
		}
	})

	res.Timeouts.Create = schema.DefaultTimeout(250 * time.Millisecond)
	res.Timeouts.Update = schema.DefaultTimeout(20 * time.Minute)

	diff := &terraform.InstanceDiff{
		Attributes: map[string]*terraform.ResourceAttrDiff{
			"project":                   {New: "test-project"},
			"rollout_sequence_id":       {New: "test-rs"},
			"min_control_plane_version": {New: "1.28.0-gke.0"},
			"stages.#":                  {New: "1"},
			"stages.0.fleet_projects.#": {New: "1"},
			"stages.0.fleet_projects.0": {New: "projects/test-project"},
		},
	}
	if err := res.Timeouts.DiffEncode(diff); err != nil {
		t.Fatal(err)
	}

	type applyResult struct {
		state *terraform.InstanceState
		diags bool
	}
	done := make(chan applyResult, 1)
	go func() {
		st, diags := res.Apply(context.Background(), nil, diff, cfg)
		done <- applyResult{state: st, diags: diags.HasError()}
	}()

	select {
	case got := <-done:
		if !got.diags {
			t.Fatalf("expected Create to fail with timeout error")
		}
		if got.state != nil && got.state.ID != "" {
			t.Fatalf("expected post_create_failure cleanup to clear state ID, got %q", got.state.ID)
		}
		if !deleteCalled.Load() {
			t.Fatalf("expected post_create_failure cleanup to call DELETE on RolloutSequence")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Create did not honor 250ms TimeoutCreate within 3s")
	}
}

func TestRolloutSequenceCreate_UsesCreateTimeoutForUpgrade(t *testing.T) {
	t.Parallel()

	var upgradeCalled atomic.Bool
	res, cfg := newRolloutSequenceTestHarness(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, ":upgrade"):
			upgradeCalled.Store(true)
			writeJSONResponse(w, map[string]interface{}{
				"name": "projects/test-project/locations/global/operations/op-upgrade",
				"done": false,
			})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/operations/op-upgrade"):
			writeJSONResponse(w, map[string]interface{}{
				"name": "projects/test-project/locations/global/operations/op-upgrade",
				"done": false,
			})
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/rolloutSequences"):
			writeJSONResponse(w, map[string]interface{}{
				"name": "projects/test-project/locations/global/operations/op-create",
				"done": true,
			})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/rolloutSequences/test-rs"):
			writeJSONResponse(w, map[string]interface{}{
				"name": "projects/test-project/locations/global/rolloutSequences/test-rs",
				"operationalState": map[string]interface{}{
					"state": "ACTIVE",
				},
			})
		default:
			writeJSONResponse(w, map[string]interface{}{"done": true})
		}
	})
	cfg.SleepUnit = 1 * time.Millisecond

	res.Timeouts.Create = schema.DefaultTimeout(350 * time.Millisecond)
	res.Timeouts.Update = schema.DefaultTimeout(20 * time.Minute)

	diff := &terraform.InstanceDiff{
		Attributes: map[string]*terraform.ResourceAttrDiff{
			"project":                   {New: "test-project"},
			"rollout_sequence_id":       {New: "test-rs"},
			"min_control_plane_version": {New: "1.28.0-gke.0"},
			"stages.#":                  {New: "1"},
			"stages.0.fleet_projects.#": {New: "1"},
			"stages.0.fleet_projects.0": {New: "projects/test-project"},
		},
	}
	if err := res.Timeouts.DiffEncode(diff); err != nil {
		t.Fatal(err)
	}

	done := make(chan bool, 1)
	go func() {
		_, diags := res.Apply(context.Background(), nil, diff, cfg)
		done <- diags.HasError()
	}()

	select {
	case hasErr := <-done:
		if !hasErr {
			t.Fatalf("expected Create to fail when upgrade LRO exceeds create timeout")
		}
		if !upgradeCalled.Load() {
			t.Fatalf("expected :upgrade endpoint to be called before timeout")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Create :upgrade step did not honor TimeoutCreate within 3s")
	}
}

func TestRolloutSequenceUpdate_HonorsUpdateTimeout(t *testing.T) {
	t.Parallel()

	res, cfg := newRolloutSequenceTestHarness(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/rolloutSequences/test-rs"):
			writeJSONResponse(w, map[string]interface{}{
				"name": "projects/test-project/locations/global/rolloutSequences/test-rs",
				"operationalState": map[string]interface{}{
					"state": "INITIALIZING",
				},
			})
		default:
			writeJSONResponse(w, map[string]interface{}{"done": true})
		}
	})

	res.Timeouts.Create = schema.DefaultTimeout(20 * time.Minute)
	res.Timeouts.Update = schema.DefaultTimeout(200 * time.Millisecond)

	state := &terraform.InstanceState{
		ID: "projects/test-project/locations/global/rolloutSequences/test-rs",
		Attributes: map[string]string{
			"id":                        "projects/test-project/locations/global/rolloutSequences/test-rs",
			"project":                   "test-project",
			"rollout_sequence_id":       "test-rs",
			"min_control_plane_version": "1.27.0-gke.0",
			"stages.#":                  "1",
			"stages.0.fleet_projects.#": "1",
			"stages.0.fleet_projects.0": "projects/test-project",
		},
	}
	diff := &terraform.InstanceDiff{
		Attributes: map[string]*terraform.ResourceAttrDiff{
			"min_control_plane_version": {
				Old: "1.27.0-gke.0",
				New: "1.28.0-gke.0",
			},
		},
	}
	if err := res.Timeouts.DiffEncode(diff); err != nil {
		t.Fatal(err)
	}

	done := make(chan bool, 1)
	go func() {
		_, diags := res.Apply(context.Background(), state, diff, cfg)
		done <- diags.HasError()
	}()

	select {
	case hasErr := <-done:
		if !hasErr {
			t.Fatalf("expected Update to fail with timeout error")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Update did not honor 200ms TimeoutUpdate within 3s")
	}
}
