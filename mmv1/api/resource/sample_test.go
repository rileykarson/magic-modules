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

func TestSample_Validate_TemplateVarRefs(t *testing.T) {
	t.Parallel()

	t.Run("plain HCL attributes, strings, comments, and non-index strings do not mask unused sample vars", func(t *testing.T) {
		t.Parallel()

		sysfs := fstest.MapFS{
			"templates/hcl_masking.tf.tmpl": &fstest.MapFile{
				Data: []byte(`{{/* {{index $.Vars "commented_idx"}} $.Vars.commented_dot */}}
{{- /* $.Vars.trimmed_comment */ -}}
resource "google_compute_network" "default" {
  name = "default"
}

resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  name        = "{{index $.ResourceIdVars "topic_id"}}"
  project     = "{{index $.TestEnvVars "project_id"}}"
  prefix      = "{{$.Vars.topic_prefix}}"
  network     = google_compute_network.default.network
  net_id      = google_compute_network.default.id
  net_name    = google_compute_network.default.name
  net_link    = google_compute_network.default.self_link
  net_project = google_compute_network.default.project
  region      = "region"
  zone        = "zone"
  extra       = "unused_override"
  escaped     = "{{"{{"}}.escaped_env{{"}}"}}"
{{- if eq (index $.Vars "mode") "full" }}
  mode_label  = "enabled"
{{- end }}
}
`),
			},
		}

		s := &resource.Sample{
			Name:              "topic_hcl_masking",
			PrimaryResourceId: "primary",
			ConfigPath:        "templates/hcl_masking.tf.tmpl",
			ResourceIdVars: map[string]string{
				"topic_id": "my-topic",
				"network":  "unused-net",
			},
			Vars: resource.StepVars{
				"mode":              "basic",
				"topic_prefix":      "pfx",
				"id":                "unused",
				"name":              "unused",
				"default":           "unused",
				"project":           "unused",
				"region":            "unused",
				"self_link":         "unused",
				"escaped_env":       "unused",
				"commented_idx":     "unused",
				"commented_dot":     "unused",
				"trimmed_comment":   "unused",
				"full":              "unused",
				"topic":             "unused",
				"PrimaryResourceId": "unused",
			},
			TestEnvVars: map[string]string{
				"project_id": "PROJECT_NAME",
				"zone":       "REGION",
			},
			TestVarsOverrides: map[string]string{
				"unused_override": `"val"`,
			},
			OicsVarsOverrides: map[string]string{
				"default": "oics-default",
			},
			Steps: []*resource.Step{{Name: "topic_hcl_masking"}},
		}
		s.Steps[0].PrimaryResourceId = s.PrimaryResourceId
		s.Steps[0].InheritFromSample(s)
		s.Steps[0].SetHCLText(sysfs)
		s.Steps[0].PruneUnusedInheritedVars()

		errs := s.Validate("Topic")
		got := make([]string, len(errs))
		for i, err := range errs {
			got[i] = err.Error()
		}
		want := []string{
			`unused variable "PrimaryResourceId" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "commented_dot" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "commented_idx" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "default" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "escaped_env" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "full" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "id" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "name" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "project" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "region" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "self_link" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "topic" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "trimmed_comment" in 'vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "network" in 'resource_id_vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "zone" in 'test_env_vars' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "unused_override" in 'test_vars_overrides' for sample "topic_hcl_masking" of resource "Topic"`,
			`unused variable "default" in 'oics_vars_overrides' for sample "topic_hcl_masking" of resource "Topic"`,
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("Validate() errors mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("legitimate Go template action references count as used", func(t *testing.T) {
		t.Parallel()

		sysfs := fstest.MapFS{
			"templates/actions.tf.tmpl": &fstest.MapFile{
				Data: []byte(`{{- define "step_helper" -}}{{- if index .Vars "defined_tpl_var" -}}# sub{{- end -}}{{- end -}}
{{- define "map_helper" -}}{{- if .sub_map_var -}}# sub{{- end -}}{{- if index $ "sub_map_idx" -}}# sub{{- end -}}{{- end -}}
resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  name = "{{index $.ResourceIdVars "topic_id"}}"
{{- if eq (index $.Vars "idx_dollar_var") "match" }}
  a = "1"
{{- else if $.Vars.else_if_var }}
  a = "2"
{{- end }}
{{- if eq (index .Vars "idx_dot_var") "match" }}
  b = "1"
{{- end }}
{{- if $.Vars.field_dollar_var }}
  c = "1"
{{- end }}
{{- if .Vars.field_dot_var }}
  d = "1"
{{- end }}
{{- if eq (index $.ResourceIdVars "idx_res_id") "match" }}
  e = "1"
{{- end }}
{{- if .ResourceIdVars.field_res_id }}
  f = "1"
{{- end }}
{{- if eq (index $.TestEnvVars "idx_env") "match" }}
  g = "1"
{{- end }}
{{- if $.TestEnvVars.field_env }}
  h = "1"
{{- end }}
{{- if $.TestVarsOverrides.field_override }}
  i = "1"
{{- end }}
{{- if index $.OicsVarsOverrides "idx_oics" }}
  j = "1"
{{- end }}
{{- with $.Vars }}
  {{- if .with_field }}
  k = "1"
  {{- end }}
  {{- if index . "with_idx" }}
  l = "1"
  {{- end }}
{{- end }}
{{- $v := $.Vars }}
{{- if $v.local_field }}
  m = "1"
{{- end }}
{{- if index $v "local_idx" }}
  n = "1"
{{- end }}
{{- if index $.Vars ` + "`raw_string_key`" + ` }}
  o = "1"
{{- end }}
{{- if "piped_key" | index $.Vars }}
  p = "1"
{{- end }}
{{- if ($.Vars).chain_key }}
  q = "1"
{{- end }}
{{- if false }}
  r = "{{index $.Vars "untaken_branch_var"}}"
{{- end }}
{{ template "step_helper" $ }}
{{ template "map_helper" $.Vars }}
}
`),
			},
		}

		controlFlowKeys := []string{
			"idx_dollar_var",
			"else_if_var",
			"idx_dot_var",
			"field_dollar_var",
			"field_dot_var",
			"idx_res_id",
			"field_res_id",
			"idx_env",
			"field_env",
			"field_override",
			"idx_oics",
			"with_field",
			"with_idx",
			"local_field",
			"local_idx",
			"raw_string_key",
			"piped_key",
			"chain_key",
			"untaken_branch_var",
			"defined_tpl_var",
			"sub_map_var",
			"sub_map_idx",
		}

		s := &resource.Sample{
			Name:              "topic_actions",
			PrimaryResourceId: "primary",
			ConfigPath:        "templates/actions.tf.tmpl",
			ResourceIdVars: map[string]string{
				"topic_id":     "my-topic",
				"idx_res_id":   "other-id",
				"field_res_id": "another-id",
			},
			Vars: resource.StepVars{
				"idx_dollar_var":     "val",
				"else_if_var":        "true",
				"idx_dot_var":        "val",
				"field_dollar_var":   "true",
				"field_dot_var":      "true",
				"idx_oics":           "val",
				"with_field":         "true",
				"with_idx":           "true",
				"local_field":        "true",
				"local_idx":          "true",
				"raw_string_key":     "true",
				"piped_key":          "true",
				"chain_key":          "true",
				"untaken_branch_var": "val",
				"defined_tpl_var":    "true",
				"sub_map_var":        "true",
				"sub_map_idx":        "true",
			},
			TestEnvVars: map[string]string{
				"idx_env":   "PROJECT_NAME",
				"field_env": "REGION",
			},
			TestVarsOverrides: map[string]string{
				"field_override": `"custom"`,
			},
			OicsVarsOverrides: map[string]string{
				"idx_oics": "oics-val",
			},
			Steps: []*resource.Step{{Name: "topic_actions"}},
		}
		s.Steps[0].PrimaryResourceId = s.PrimaryResourceId
		s.Steps[0].InheritFromSample(s)
		s.Steps[0].SetHCLText(sysfs)
		s.Steps[0].PruneUnusedInheritedVars()

		// Confirm none of the control-flow keys survived into TestHCLText as %{...}
		// placeholders, verifying that templateRefsVarKey itself recognized them.
		for _, k := range controlFlowKeys {
			if strings.Contains(s.Steps[0].TestHCLText, "%{"+k+"}") {
				t.Fatalf("expected %q not to appear as placeholder in TestHCLText:\n%s", k, s.Steps[0].TestHCLText)
			}
		}

		if errs := s.Validate("Topic"); len(errs) != 0 {
			t.Errorf("Sample.Validate() unexpected errors: %v", errs)
		}
	})

	t.Run("with-root and else-branch preserve step field scope", func(t *testing.T) {
		t.Parallel()

		sysfs := fstest.MapFS{
			"templates/with_scope.tf.tmpl": &fstest.MapFile{
				Data: []byte(`{{- with $ }}
resource "google_pubsub_topic" "{{.PrimaryResourceId}}" {
{{- end }}
{{- with $.Vars }}
  {{- if .used_in_with }}
  name = "ok"
  {{- end }}
{{- else }}
  fallback = "{{.PrimaryResourceId}}"
{{- end }}
}
`),
			},
		}

		s := &resource.Sample{
			Name:              "topic_with_scope",
			PrimaryResourceId: "primary",
			ConfigPath:        "templates/with_scope.tf.tmpl",
			Vars: resource.StepVars{
				"used_in_with":      "true",
				"PrimaryResourceId": "unused",
			},
			Steps: []*resource.Step{{Name: "topic_with_scope"}},
		}
		s.Steps[0].PrimaryResourceId = s.PrimaryResourceId
		s.Steps[0].InheritFromSample(s)
		s.Steps[0].SetHCLText(sysfs)
		s.Steps[0].PruneUnusedInheritedVars()

		errs := s.Validate("Topic")
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), `unused variable "PrimaryResourceId"`) {
			t.Errorf("Validate() = %v, want single unused PrimaryResourceId error", errs)
		}
	})

	t.Run("multi-step sample validates template refs across steps without HCL masking", func(t *testing.T) {
		t.Parallel()

		sysfs := fstest.MapFS{
			"templates/step0.tf.tmpl": &fstest.MapFile{
				Data: []byte(`resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  name = "{{index $.ResourceIdVars "topic_id"}}"
{{- if eq (index $.Vars "step0_flag") "yes" }}
  extra = "on"
{{- end }}
}
`),
			},
			"templates/step1.tf.tmpl": &fstest.MapFile{
				Data: []byte(`resource "google_pubsub_topic" "{{$.PrimaryResourceId}}" {
  name   = "{{index $.ResourceIdVars "topic_id"}}"
  ref    = google_compute_network.default.id
  label  = "default"
}
`),
			},
		}

		s := &resource.Sample{
			Name:              "topic_multistep",
			PrimaryResourceId: "primary",
			ResourceIdVars:    map[string]string{"topic_id": "my-topic"},
			Vars: resource.StepVars{
				"step0_flag": "no",
				"id":         "unused",
				"default":    "unused",
			},
			Steps: []*resource.Step{
				{Name: "step0", ConfigPath: "templates/step0.tf.tmpl"},
				{Name: "step1", ConfigPath: "templates/step1.tf.tmpl"},
			},
		}
		for _, st := range s.Steps {
			st.PrimaryResourceId = s.PrimaryResourceId
			st.InheritFromSample(s)
			st.SetHCLText(sysfs)
			st.PruneUnusedInheritedVars()
		}

		errs := s.Validate("Topic")
		got := make([]string, len(errs))
		for i, err := range errs {
			got[i] = err.Error()
		}
		want := []string{
			`unused variable "default" in 'vars' for sample "topic_multistep" of resource "Topic"`,
			`unused variable "id" in 'vars' for sample "topic_multistep" of resource "Topic"`,
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("Validate() errors mismatch (-want +got):\n%s", diff)
		}
	})
}
