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

func TestCatalogMinWinsAndDataFallback(t *testing.T) {
	t.Parallel()

	c := NewCatalog()
	c.RecordType(KindResource, "google_example", "beta")
	c.RecordType(KindResource, "google_example", "ga")
	if got := c.TypeMinVersion(KindResource, "google_example"); got != "ga" {
		t.Errorf("TypeMinVersion = %q, want ga", got)
	}

	c.RecordField(KindResource, "google_example", "beta_field", "beta")
	c.RecordField(KindResource, "google_example", "dual_field", "beta")
	c.RecordField(KindResource, "google_example", "dual_field", "ga")
	if got := c.FieldMinVersion(KindResource, "google_example", "dual_field"); got != "ga" {
		t.Errorf("dual_field = %q, want ga", got)
	}
	if got := c.FieldMinVersion(KindData, "google_example", "beta_field"); got != "beta" {
		t.Errorf("data fallback beta_field = %q, want beta", got)
	}
	if MaxVersion("", "beta", "nightly") != "nightly" {
		t.Errorf("MaxVersion failed")
	}
	if !VersionAtLeast("beta", "ga") || VersionAtLeast("ga", "beta") {
		t.Errorf("VersionAtLeast failed")
	}
}

func TestAnalyzeHCL(t *testing.T) {
	t.Parallel()

	c := NewCatalog()
	c.RecordType(KindResource, "google_compute_network", "ga")
	c.RecordType(KindResource, "google_compute_service_attachment", "ga")
	c.RecordField(KindResource, "google_compute_service_attachment", "tunneling_config", "beta")
	c.RecordField(KindResource, "google_compute_service_attachment", "tunneling_config.routing_mode", "beta")
	c.RecordType(KindResource, "google_nightly_thing", "nightly")
	c.RecordType(KindList, "google_beta_list_thing", "beta")

	cases := []struct {
		name string
		hcl  string
		want string
	}{
		{
			name: "ga with nprintf placeholders and hcl directive",
			hcl: `resource "google_compute_network" "default" {
  name        = "tf-test-%{random_suffix}"
  description = "%{if true}enabled%{endif}"
}`,
			want: "ga",
		},
		{
			name: "beta nested field and standalone nprintf line",
			hcl: `resource "google_compute_service_attachment" "default" {
  name = "tf-test-%{random_suffix}"
  %{prober_test_run}
  tunneling_config {
    routing_mode = "REGIONAL"
  }
}`,
			want: "beta",
		},
		{
			name: "beta field set to null still requires beta",
			hcl: `resource "google_compute_service_attachment" "default" {
  name             = "my-sa"
  tunneling_config = null
}`,
			want: "beta",
		},
		{
			name: "beta field inside dynamic block",
			hcl: `resource "google_compute_service_attachment" "default" {
  dynamic "tunneling_config" {
    for_each = [1]
    content {
      routing_mode = "REGIONAL"
    }
  }
}`,
			want: "beta",
		},
		{
			name: "nightly resource takes precedence over beta",
			hcl: `resource "google_nightly_thing" "n" {
  name = "n"
}`,
			want: "nightly",
		},
		{
			name: "beta list block",
			hcl: `list "google_beta_list_thing" "all" {
  provider = google
  config {
    project = var.project
  }
}`,
			want: "beta",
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
			if got != tc.want {
				t.Errorf("AnalyzeHCL = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAnnotateProvider(t *testing.T) {
	t.Parallel()

	in := `# Leading comment
provider "google" {
  apigee_custom_endpoint = "https://eu-apigee.googleapis.com/v1/"
}

resource "google_compute_network" "net" {
    # Custom 4-space indent
    name = "tf-test-%{random_suffix}"
    %{prober_test_run}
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
`
	want := `# Leading comment
provider "google-beta" {
  apigee_custom_endpoint = "https://eu-apigee.googleapis.com/v1/"
}

resource "google_compute_network" "net" {
    provider = google-beta
    # Custom 4-space indent
    name = "tf-test-%{random_suffix}"
    %{prober_test_run}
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
`

	got, err := AnnotateProvider(in, "test.tf", "beta")
	if err != nil {
		t.Fatalf("AnnotateProvider failed: %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("AnnotateProvider mismatch (-want +got):\n%s", diff)
	}
	if unchanged, err := AnnotateProvider(in, "test.tf", "ga"); err != nil || unchanged != in {
		t.Errorf("AnnotateProvider(ga) modified input or erred: err=%v", err)
	}
}
