package resource_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/resource"
)

func TestSample_TestDependencies(t *testing.T) {
	cases := []struct {
		name                     string
		sample                   resource.Sample
		resourcePrefixServiceMap map[string]string
		want                     map[string]string
	}{
		{
			name: "empty",
			sample: resource.Sample{
				Steps: []*resource.Step{
					{
						TestContextVars: map[string]string{},
						TestHCLText:     "",
					},
				},
			},
			resourcePrefixServiceMap: map[string]string{},
			want:                     map[string]string{},
		},
		{
			name: "bootstrap iam",
			sample: resource.Sample{
				BootstrapIam: []resource.IamMember{
					{
						Member: "whatever",
						Role:   "role",
					},
				},
			},
			resourcePrefixServiceMap: map[string]string{},
			want: map[string]string{
				"services/resourcemanager": "",
			},
		},
		{
			name: "no conflict",
			sample: resource.Sample{
				Steps: []*resource.Step{
					{
						TestContextVars: map[string]string{
							"network": "compute.BootstrapSubnet",
						},
						TestHCLText: "",
					},
					{
						TestContextVars: map[string]string{
							"network": "compute.BootstrapSubnet",
						},
						TestHCLText: "",
					},
				},
			},
			resourcePrefixServiceMap: map[string]string{},
			want: map[string]string{
				"services/compute": "",
			},
		},
		{
			name: "underscore vs empty string conflict",
			sample: resource.Sample{
				Steps: []*resource.Step{
					{
						TestContextVars: map[string]string{
							"network": "compute.BootstrapSubnet",
						},
						TestHCLText: "",
					},
					{
						TestContextVars: map[string]string{},
						TestHCLText:     `resource "google_compute_instance"`,
					},
				},
			},
			resourcePrefixServiceMap: map[string]string{
				"google_compute_": "services/compute",
			},
			want: map[string]string{
				"services/compute": "",
			},
		},
		{
			name: "merge boostrapped iam",
			sample: resource.Sample{
				BootstrapIam: []resource.IamMember{
					{
						Member: "whatever",
						Role:   "role",
					},
				},
				Steps: []*resource.Step{
					{
						TestContextVars: map[string]string{},
						TestHCLText:     `resource "google_project"`,
					},
				},
			},
			resourcePrefixServiceMap: map[string]string{
				"google_project": "services/resourcemanager",
			},
			want: map[string]string{
				"services/resourcemanager": "",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.sample.TestDependencies(tc.resourcePrefixServiceMap)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("TestDependencies() mismatch (-want +got:\n%s", diff)
			}
		})
	}
}

func TestSample_InheritFromSample(t *testing.T) {
	t.Parallel()

	sysfs := fstest.MapFS{
		"templates/default.tf.tmpl": &fstest.MapFile{
			Data: []byte(`resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  project = "{{index $.TestEnvVars "project"}}"
  name    = "{{index $.ResourceIdVars "topic_id"}}"
  env     = "{{index $.Vars "env"}}"
}
`),
		},
		"templates/override.tf.tmpl": &fstest.MapFile{
			Data: []byte(`resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  project = "{{index $.TestEnvVars "project"}}"
  name    = "{{index $.ResourceIdVars "topic_id"}}"
  env     = "{{index $.Vars "env"}}"
  extra   = "step1"
}
`),
		},
	}

	s := &resource.Sample{
		Name:              "topic_inherit",
		PrimaryResourceId: "primary",
		ConfigPath:        "templates/default.tf.tmpl",
		ResourceIdVars:    map[string]string{"topic_id": "my-topic"},
		Vars:              resource.StepVars{"env": "v1"},
		TestEnvVars:       map[string]string{"project": "PROJECT_NAME"},
		TestVarsOverrides: map[string]string{"topic_id": `"custom-topic"`},
		OicsVarsOverrides: map[string]string{"env": "oics-v1"},
		IgnoreReadExtra:   []string{"etag", "secret"},
		Steps: []*resource.Step{
			{},
			{
				ConfigPath:      "templates/override.tf.tmpl",
				Vars:            resource.StepVars{"env": "v2"},
				IgnoreReadExtra: []string{"secret", "step_extra"},
			},
		},
	}

	for _, st := range s.Steps {
		st.Name = s.Name
		st.PrimaryResourceId = s.PrimaryResourceId
		st.InheritFromSample(s)
		st.SetHCLText(sysfs)
		st.SetOiCSHCLText(sysfs)
	}

	if errs := s.Validate("Topic"); len(errs) != 0 {
		t.Fatalf("Sample.Validate() unexpected errors: %v", errs)
	}
	if got := s.Steps[0].ConfigPath; got != "templates/default.tf.tmpl" {
		t.Errorf("step 0 ConfigPath = %q, want %q", got, "templates/default.tf.tmpl")
	}
	if got := s.Steps[1].ConfigPath; got != "templates/override.tf.tmpl" {
		t.Errorf("step 1 ConfigPath = %q, want %q", got, "templates/override.tf.tmpl")
	}
	if got := s.Steps[0].TestContextVars["topic_id"]; got != `"custom-topic"` {
		t.Errorf("step 0 topic_id TestContextVars = %q, want %q", got, `"custom-topic"`)
	}
	if got := s.Steps[1].TestContextVars["env"]; got != `"v2"` {
		t.Errorf("step 1 env TestContextVars = %q, want %q", got, `"v2"`)
	}
	if !strings.Contains(s.Steps[0].OicsHCLText, `env     = "oics-v1"`) {
		t.Errorf("step 0 OicsHCLText missing inherited oics_vars_overrides:\n%s", s.Steps[0].OicsHCLText)
	}
	wantIgnore := []string{"etag", "secret", "step_extra"}
	if diff := cmp.Diff(wantIgnore, s.Steps[1].IgnoreReadExtra); diff != "" {
		t.Errorf("step 1 IgnoreReadExtra mismatch (-want +got):\n%s", diff)
	}

	// Verify an unused sample-level variable is caught by Sample.Validate.
	sUnused := &resource.Sample{
		Name:              "topic_unused_sample_var",
		PrimaryResourceId: "primary",
		ConfigPath:        "templates/default.tf.tmpl",
		ResourceIdVars:    map[string]string{"topic_id": "my-topic"},
		Vars:              resource.StepVars{"env": "v1", "never_used_anywhere": "dead"},
		TestEnvVars:       map[string]string{"project": "PROJECT_NAME"},
		Steps:             []*resource.Step{{Name: "topic_unused_sample_var"}},
	}
	sUnused.Steps[0].PrimaryResourceId = "primary"
	sUnused.Steps[0].InheritFromSample(sUnused)
	sUnused.Steps[0].SetHCLText(sysfs)
	sUnused.Steps[0].PruneUnusedInheritedVars()
	errs := sUnused.Validate("Topic")
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), `unused variable "never_used_anywhere"`) {
		t.Errorf("Validate() = %v, want unused never_used_anywhere error", errs)
	}

	// Verify cross-level vars vs resource_id_vars collision is caught by Step.Validate.
	sCollision := &resource.Sample{
		Name:              "topic_collision",
		PrimaryResourceId: "primary",
		ResourceIdVars:    map[string]string{"topic_id": "my-topic"},
		Steps: []*resource.Step{
			{
				Name: "topic_collision",
				Vars: resource.StepVars{"topic_id": "override-in-wrong-map"},
			},
		},
	}
	sCollision.Steps[0].InheritFromSample(sCollision)
	errs = sCollision.Validate("Topic")
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "cannot exist in both 'vars' and 'resource_id_vars'") {
		t.Errorf("Validate() = %v, want cross-level vars/resource_id_vars collision error", errs)
	}
}

func TestSample_PruneUnusedInheritedVars(t *testing.T) {
	t.Parallel()

	sysfs := fstest.MapFS{
		"templates/step0.tf.tmpl": &fstest.MapFile{
			Data: []byte(`resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  name = "{{index $.ResourceIdVars "topic_id"}}"
  env  = "{{index $.Vars "env"}}"
  opt  = "{{index $.Vars "opt_only_step0"}}"
}
`),
		},
		"templates/step1.tf.tmpl": &fstest.MapFile{
			Data: []byte(`resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  name = "{{index $.ResourceIdVars "topic_id"}}"
  env  = "{{index $.Vars "env"}}"
}
`),
		},
	}

	s := &resource.Sample{
		Name:              "topic_prune",
		PrimaryResourceId: "primary",
		ConfigPath:        "templates/step0.tf.tmpl",
		ResourceIdVars:    map[string]string{"topic_id": "my-topic"},
		Vars:              resource.StepVars{"env": "v1", "opt_only_step0": "present"},
		Steps: []*resource.Step{
			{},
			{
				ConfigPath: "templates/step1.tf.tmpl",
				Vars:       resource.StepVars{"env": "v2"},
			},
		},
	}

	for _, st := range s.Steps {
		st.Name = s.Name
		st.PrimaryResourceId = s.PrimaryResourceId
		st.InheritFromSample(s)
		st.SetHCLText(sysfs)
		st.PruneUnusedInheritedVars()
	}

	if errs := s.Validate("Topic"); len(errs) != 0 {
		t.Fatalf("Sample.Validate() unexpected errors: %v", errs)
	}
	if _, ok := s.Steps[0].TestContextVars["opt_only_step0"]; !ok {
		t.Errorf("expected opt_only_step0 to remain in step 0 TestContextVars, got %v", s.Steps[0].TestContextVars)
	}
	if _, ok := s.Steps[1].TestContextVars["opt_only_step0"]; ok {
		t.Errorf("expected opt_only_step0 to be pruned from step 1 TestContextVars, got %v", s.Steps[1].TestContextVars)
	}
}

func TestSample_PruneUnusedInheritedTestEnvVars(t *testing.T) {
	t.Parallel()

	sysfs := fstest.MapFS{
		"templates/with_org.tf.tmpl": &fstest.MapFile{
			Data: []byte(`resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  name    = "{{index $.ResourceIdVars "topic_id"}}"
  project = "{{index $.TestEnvVars "project"}}"
  labels = {
    org = "{{index $.TestEnvVars "org_id"}}"
  }
}
`),
		},
		"templates/with_org_and_billing.tf.tmpl": &fstest.MapFile{
			Data: []byte(`resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  name    = "{{index $.ResourceIdVars "topic_id"}}"
  project = "{{index $.TestEnvVars "project"}}"
  labels = {
    org     = "{{index $.TestEnvVars "org_id"}}"
    billing = "{{index $.TestEnvVars "billing_account"}}"
  }
}
`),
		},
		"templates/project_only.tf.tmpl": &fstest.MapFile{
			Data: []byte(`resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  name    = "{{index $.ResourceIdVars "topic_id"}}"
  project = "{{index $.TestEnvVars "project"}}"
}
`),
		},
		"templates/no_env.tf.tmpl": &fstest.MapFile{
			Data: []byte(`resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  name = "{{index $.ResourceIdVars "topic_id"}}"
}
`),
		},
	}

	t.Run("prunes unused inherited env vars per step without mutating sample or siblings", func(t *testing.T) {
		t.Parallel()

		s := &resource.Sample{
			Name:              "topic_env_prune",
			PrimaryResourceId: "primary",
			ConfigPath:        "templates/with_org.tf.tmpl",
			ResourceIdVars:    map[string]string{"topic_id": "my-topic"},
			TestEnvVars: map[string]string{
				"project":     "PROJECT_NAME",
				"org_id":      "ORG_ID",
				"iam_project": "PROJECT_NAME",
			},
			Steps: []*resource.Step{
				{},
				{ConfigPath: "templates/project_only.tf.tmpl"},
				{ConfigPath: "templates/no_env.tf.tmpl"},
			},
		}

		for i, st := range s.Steps {
			st.Name = s.Name
			st.PrimaryResourceId = s.PrimaryResourceId
			st.InheritFromSample(s)
			st.SetHCLText(sysfs)
			if i == 0 {
				st.IamHCLText = `consumer_project = "%{iam_project}"`
			}
			st.PruneUnusedInheritedVars()
		}

		if errs := s.Validate("Topic"); len(errs) != 0 {
			t.Fatalf("Sample.Validate() unexpected errors: %v", errs)
		}

		wantSampleEnv := map[string]string{
			"project":     "PROJECT_NAME",
			"org_id":      "ORG_ID",
			"iam_project": "PROJECT_NAME",
		}
		if diff := cmp.Diff(wantSampleEnv, s.TestEnvVars); diff != "" {
			t.Errorf("Sample.TestEnvVars mutated (-want +got):\n%s", diff)
		}

		wantStep0Env := map[string]string{
			"project":     "PROJECT_NAME",
			"org_id":      "ORG_ID",
			"iam_project": "PROJECT_NAME",
		}
		if diff := cmp.Diff(wantStep0Env, s.Steps[0].TestEnvVars); diff != "" {
			t.Errorf("step 0 TestEnvVars mismatch (-want +got):\n%s", diff)
		}

		wantStep1Env := map[string]string{
			"project": "PROJECT_NAME",
		}
		if diff := cmp.Diff(wantStep1Env, s.Steps[1].TestEnvVars); diff != "" {
			t.Errorf("step 1 TestEnvVars mismatch (-want +got):\n%s", diff)
		}

		if len(s.Steps[2].TestEnvVars) != 0 {
			t.Errorf("step 2 TestEnvVars = %v, want empty map", s.Steps[2].TestEnvVars)
		}

		// Step 2 has no remaining TestEnvVars and must render cleanly for OiCS.
		s.Steps[2].SetOiCSHCLText(sysfs)
		if !strings.Contains(s.Steps[2].OicsHCLText, `name = "my-topic-${local.name_suffix}"`) {
			t.Errorf("step 2 OicsHCLText unexpected:\n%s", s.Steps[2].OicsHCLText)
		}
	})

	t.Run("explicit step-level unused test_env_vars are preserved for Step.Validate", func(t *testing.T) {
		t.Parallel()

		s := &resource.Sample{
			Name:              "topic_explicit_env",
			PrimaryResourceId: "primary",
			ConfigPath:        "templates/with_org_and_billing.tf.tmpl",
			ResourceIdVars:    map[string]string{"topic_id": "my-topic"},
			TestEnvVars: map[string]string{
				"project":         "PROJECT_NAME",
				"org_id":          "ORG_ID",
				"billing_account": "BILLING_ACCT",
			},
			Steps: []*resource.Step{
				{},
				{
					Name:       "topic_explicit_env_step1",
					ConfigPath: "templates/project_only.tf.tmpl",
					TestEnvVars: map[string]string{
						"org_id":            "ORG_TARGET",
						"step_only_billing": "BILLING_ACCT",
					},
				},
			},
		}

		for _, st := range s.Steps {
			if st.Name == "" {
				st.Name = s.Name
			}
			st.PrimaryResourceId = s.PrimaryResourceId
			st.InheritFromSample(s)
			st.SetHCLText(sysfs)
			st.PruneUnusedInheritedVars()
		}

		wantStep1Env := map[string]string{
			"project":           "PROJECT_NAME",
			"org_id":            "ORG_TARGET",
			"step_only_billing": "BILLING_ACCT",
		}
		if diff := cmp.Diff(wantStep1Env, s.Steps[1].TestEnvVars); diff != "" {
			t.Errorf("step 1 TestEnvVars mismatch (-want +got):\n%s", diff)
		}

		errs := s.Validate("Topic")
		got := make([]string, len(errs))
		for i, err := range errs {
			got[i] = err.Error()
		}
		want := []string{
			`unused variable "org_id" in 'test_env_vars' for step "topic_explicit_env_step1" in sample "topic_explicit_env" of resource "Topic"`,
			`unused variable "step_only_billing" in 'test_env_vars' for step "topic_explicit_env_step1" in sample "topic_explicit_env" of resource "Topic"`,
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("Sample.Validate() errors mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("unused sample-level test_env_vars still fail Sample.Validate after pruning", func(t *testing.T) {
		t.Parallel()

		s := &resource.Sample{
			Name:              "topic_unused_sample_env",
			PrimaryResourceId: "primary",
			ConfigPath:        "templates/project_only.tf.tmpl",
			ResourceIdVars:    map[string]string{"topic_id": "my-topic"},
			TestEnvVars: map[string]string{
				"project":        "PROJECT_NAME",
				"never_used_env": "ORG_ID",
			},
			Steps: []*resource.Step{
				{},
				{ConfigPath: "templates/no_env.tf.tmpl"},
			},
		}

		for _, st := range s.Steps {
			st.Name = s.Name
			st.PrimaryResourceId = s.PrimaryResourceId
			st.InheritFromSample(s)
			st.SetHCLText(sysfs)
			st.PruneUnusedInheritedVars()
		}

		if _, ok := s.Steps[0].TestEnvVars["never_used_env"]; ok {
			t.Errorf("expected never_used_env to be pruned from step 0 TestEnvVars, got %v", s.Steps[0].TestEnvVars)
		}
		if len(s.Steps[1].TestEnvVars) != 0 {
			t.Errorf("expected step 1 TestEnvVars to be empty, got %v", s.Steps[1].TestEnvVars)
		}
		if _, ok := s.TestEnvVars["never_used_env"]; !ok {
			t.Errorf("expected Sample.TestEnvVars to retain never_used_env, got %v", s.TestEnvVars)
		}

		errs := s.Validate("Topic")
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), `unused variable "never_used_env" in 'test_env_vars' for sample "topic_unused_sample_env"`) {
			t.Errorf("Sample.Validate() = %v, want single unused never_used_env sample error", errs)
		}
	})

	t.Run("unloaded step does not prune inherited test_env_vars", func(t *testing.T) {
		t.Parallel()

		s := &resource.Sample{
			Name:              "topic_unloaded",
			PrimaryResourceId: "primary",
			TestEnvVars:       map[string]string{"org_id": "ORG_ID"},
			Steps:             []*resource.Step{{Name: "beta_step", MinVersion: "beta"}},
		}

		st := s.Steps[0]
		st.InheritFromSample(s)
		st.PruneUnusedInheritedVars()

		wantEnv := map[string]string{"org_id": "ORG_ID"}
		if diff := cmp.Diff(wantEnv, st.TestEnvVars); diff != "" {
			t.Errorf("unloaded step TestEnvVars mismatch (-want +got):\n%s", diff)
		}
	})
}
