// Copyright 2026 Google Inc.
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package schemaversion

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestHandwrittenManifestRoundTripAndMerge(t *testing.T) {
	t.Parallel()

	m := &HandwrittenManifest{
		Resources: CategoryManifest{
			BetaOnlyTypes: []string{"google_project_service_identity", "google_folder_service_identity", "google_project_service_identity"},
			BetaOnlyFields: map[string][]string{
				"google_compute_instance":         {"network_interface.beta_field", "beta_top", "beta_top"},
				"google_project_service_identity": {"service"}, // redundant with BetaOnlyTypes; should be pruned
			},
		},
		DataSources: CategoryManifest{
			BetaOnlyTypes: []string{"google_firebase_apple_app_config"},
		},
	}

	formatted, err := FormatHandwrittenManifest(m)
	if err != nil {
		t.Fatalf("FormatHandwrittenManifest failed: %v", err)
	}

	parsed, err := ParseHandwrittenManifest(formatted)
	if err != nil {
		t.Fatalf("ParseHandwrittenManifest failed: %v", err)
	}

	want := &HandwrittenManifest{
		Resources: CategoryManifest{
			BetaOnlyTypes: []string{"google_folder_service_identity", "google_project_service_identity"},
			BetaOnlyFields: map[string][]string{
				"google_compute_instance": {"beta_top", "network_interface.beta_field"},
			},
		},
		DataSources: CategoryManifest{
			BetaOnlyTypes: []string{"google_firebase_apple_app_config"},
		},
	}
	if diff := cmp.Diff(want, parsed); diff != "" {
		t.Errorf("manifest round-trip mismatch (-want +got):\n%s", diff)
	}

	overlay := &HandwrittenManifest{
		Resources: CategoryManifest{
			BetaOnlyFields: map[string][]string{
				"google_compute_instance": {"extra_beta_field"},
			},
		},
	}
	parsed.Merge(overlay)
	wantFields := []string{"beta_top", "extra_beta_field", "network_interface.beta_field"}
	if diff := cmp.Diff(wantFields, parsed.Resources.BetaOnlyFields["google_compute_instance"]); diff != "" {
		t.Errorf("merged fields mismatch (-want +got):\n%s", diff)
	}
}

func TestCatalogMinWinsAndHandwrittenOverlay(t *testing.T) {
	t.Parallel()

	c := NewCatalog()
	c.RecordType(KindResource, "google_example", "beta")
	c.RecordType(KindResource, "google_example", "ga")
	if got := c.TypeMinVersion(KindResource, "google_example"); got != "ga" {
		t.Errorf("TypeMinVersion(google_example) = %q, want %q", got, "ga")
	}

	// Dual-defined property (exact_version: ga + min_version: beta) must resolve to ga.
	c.RecordField(KindResource, "google_example", "dual_field", "beta")
	c.RecordField(KindResource, "google_example", "dual_field", "ga")
	if got := c.FieldMinVersion(KindResource, "google_example", "dual_field"); got != "ga" {
		t.Errorf("FieldMinVersion(dual_field) = %q, want %q", got, "ga")
	}

	c.RecordField(KindResource, "google_example", "beta_field", "beta")
	c.RecordField(KindResource, "google_example", "nightly_field", "nightly")

	c.ApplyHandwrittenManifest(&HandwrittenManifest{
		Resources: CategoryManifest{
			BetaOnlyTypes: []string{"google_project_service_identity", "google_example"},
			BetaOnlyFields: map[string][]string{
				"google_compute_instance": {"scheduling.beta_flag"},
			},
		},
	})

	// Existing GA entry for google_example must not be overwritten by handwritten manifest.
	if got := c.TypeMinVersion(KindResource, "google_example"); got != "ga" {
		t.Errorf("TypeMinVersion(google_example) after manifest = %q, want %q", got, "ga")
	}
	if got := c.TypeMinVersion(KindResource, "google_project_service_identity"); got != "beta" {
		t.Errorf("TypeMinVersion(google_project_service_identity) = %q, want %q", got, "beta")
	}
	if got := c.FieldMinVersion(KindResource, "google_compute_instance", "scheduling.beta_flag"); got != "beta" {
		t.Errorf("FieldMinVersion(scheduling.beta_flag) = %q, want %q", got, "beta")
	}
}

func TestAnalyzeHCL(t *testing.T) {
	t.Parallel()

	c := NewCatalog()
	c.RecordType(KindResource, "google_compute_network", "ga")
	c.RecordType(KindResource, "google_compute_service_attachment", "ga")
	c.RecordField(KindResource, "google_compute_service_attachment", "tunneling_config", "beta")
	c.RecordField(KindResource, "google_compute_service_attachment", "tunneling_config.routing_mode", "beta")
	c.RecordType(KindResource, "google_project_service_identity", "beta")
	c.RecordType(KindResource, "google_nightly_thing", "nightly")
	c.RecordType(KindData, "google_firebase_apple_app_config", "beta")
	c.RecordType(KindList, "google_beta_list_thing", "beta")

	cases := []struct {
		name        string
		hcl         string
		wantVersion string
		wantReasons []string
	}{
		{
			name: "ga only with nprintf placeholders and hcl directive",
			hcl: `
resource "google_compute_network" "default" {
  name        = "tf-test-%{random_suffix}"
  description = "%{if true}enabled%{endif}"
}
resource "time_sleep" "wait" {
  create_duration = "30s"
}
`,
			wantVersion: "ga",
		},
		{
			name: "beta field on ga resource",
			hcl: `
resource "google_compute_service_attachment" "default" {
  name = "my-sa"
  tunneling_config {
    routing_mode = "REGIONAL"
  }
}
`,
			wantVersion: "beta",
			wantReasons: []string{
				"field:resource:google_compute_service_attachment.tunneling_config (beta)",
				"field:resource:google_compute_service_attachment.tunneling_config.routing_mode (beta)",
			},
		},
		{
			name: "beta field set to null in test config still requires beta",
			hcl: `
resource "google_compute_service_attachment" "default" {
  name             = "my-sa"
  tunneling_config = null
}
`,
			wantVersion: "beta",
			wantReasons: []string{
				"field:resource:google_compute_service_attachment.tunneling_config (beta)",
			},
		},
		{
			name: "beta field inside dynamic block",
			hcl: `
resource "google_compute_service_attachment" "default" {
  name = "my-sa"
  dynamic "tunneling_config" {
    for_each = [1]
    content {
      routing_mode = "REGIONAL"
    }
  }
}
`,
			wantVersion: "beta",
			wantReasons: []string{
				"field:resource:google_compute_service_attachment.tunneling_config (beta)",
				"field:resource:google_compute_service_attachment.tunneling_config.routing_mode (beta)",
			},
		},
		{
			name: "beta handwritten dependency resource",
			hcl: `
resource "google_compute_network" "default" {
  name = "net"
}
resource "google_project_service_identity" "sa" {
  service = "apigee.googleapis.com"
}
`,
			wantVersion: "beta",
			wantReasons: []string{
				"resource:google_project_service_identity (beta)",
			},
		},
		{
			name: "beta data source",
			hcl: `
data "google_firebase_apple_app_config" "cfg" {
  app_id = "1:234:ios:abc"
}
`,
			wantVersion: "beta",
			wantReasons: []string{
				"data:google_firebase_apple_app_config (beta)",
			},
		},
		{
			name: "nightly takes precedence over beta",
			hcl: `
resource "google_project_service_identity" "sa" {
  service = "apigee.googleapis.com"
}
resource "google_nightly_thing" "n" {
  name = "n"
}
`,
			wantVersion: "nightly",
			wantReasons: []string{
				"resource:google_nightly_thing (nightly)",
				"resource:google_project_service_identity (beta)",
			},
		},
		{
			name: "beta list resource",
			hcl: `
list "google_beta_list_thing" "all" {
  provider = google
  config {
    project = var.project
  }
}
`,
			wantVersion: "beta",
			wantReasons: []string{
				"list:google_beta_list_thing (beta)",
			},
		},
		{
			name: "standalone nprintf placeholder lines",
			hcl: `
resource "google_compute_service_attachment" "default" {
  name = "tf-test-%{random_suffix}"
  %{prober_test_run}
  tunneling_config {
    %{extra_block}
    routing_mode = "REGIONAL"
  }
}
`,
			wantVersion: "beta",
			wantReasons: []string{
				"field:resource:google_compute_service_attachment.tunneling_config (beta)",
				"field:resource:google_compute_service_attachment.tunneling_config.routing_mode (beta)",
			},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := AnalyzeHCL(tc.hcl, "test.tf", c)
			if err != nil {
				t.Fatalf("AnalyzeHCL failed: %v", err)
			}
			if got.MinVersion != tc.wantVersion {
				t.Errorf("MinVersion = %q, want %q (reasons=%v)", got.MinVersion, tc.wantVersion, got.Reasons)
			}
			if diff := cmp.Diff(tc.wantReasons, got.Reasons); diff != "" {
				t.Errorf("Reasons mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestAnnotateProvider(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		version string
		in      string
		want    string
	}{
		{
			name:    "ga is no-op",
			version: "ga",
			in: `resource "google_compute_network" "net" {
  name = "my-net"
}
`,
			want: `resource "google_compute_network" "net" {
  name = "my-net"
}
`,
		},
		{
			name:    "beta annotates all google blocks preserving comments, indent, placeholders, and non-google blocks",
			version: "beta",
			in: `# Leading comment
provider "google" {
  apigee_custom_endpoint = "https://eu-apigee.googleapis.com/v1/"
}

resource "google_compute_network" "net" {
    # Custom 4-space indent
    name = "tf-test-%{random_suffix}"
}

data "google_client_config" "current" {}

resource "time_sleep" "wait" {
  create_duration = "30s"
}

resource "google_compute_autoscaler" "aliased" {
  provider = google.us_central1
  name     = "as"
}

list "google_compute_instance" "all" {
  provider = google
  config {
    zone = "us-central1-a"
  }
}
`,
			want: `# Leading comment
provider "google-beta" {
  apigee_custom_endpoint = "https://eu-apigee.googleapis.com/v1/"
}

resource "google_compute_network" "net" {
    provider = google-beta
    # Custom 4-space indent
    name = "tf-test-%{random_suffix}"
}

data "google_client_config" "current" {
  provider = google-beta
}

resource "time_sleep" "wait" {
  create_duration = "30s"
}

resource "google_compute_autoscaler" "aliased" {
  provider = google-beta.us_central1
  name     = "as"
}

list "google_compute_instance" "all" {
  provider = google-beta
  config {
    zone = "us-central1-a"
  }
}
`,
		},
		{
			name:    "nightly version",
			version: "nightly",
			in: `resource "google_example" "default" {
  name = "ex"
}
`,
			want: `resource "google_example" "default" {
  provider = google-nightly
  name = "ex"
}
`,
		},
		{
			name:    "standalone nprintf placeholder line preserved",
			version: "beta",
			in: `resource "google_data_fusion_instance" "basic" {
  name = "tf-test-%{random_suffix}"
  %{prober_test_run}
}
`,
			want: `resource "google_data_fusion_instance" "basic" {
  provider = google-beta
  name = "tf-test-%{random_suffix}"
  %{prober_test_run}
}
`,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := AnnotateProvider(tc.in, "test.tf", tc.version)
			if err != nil {
				t.Fatalf("AnnotateProvider failed: %v", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("AnnotateProvider mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
