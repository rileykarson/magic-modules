package mmv1lint

import (
	"testing"
)

func TestSampleProviderVersionRule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		file      ChangedFile
		wantCount int
	}{
		{
			name: "clean sample template",
			file: ChangedFile{
				Path: "mmv1/templates/terraform/samples/services/compute/example.tf.tmpl",
				After: []byte(`resource "google_compute_network" "default" {
  name = "net"
}
`),
			},
			wantCount: 0,
		},
		{
			name: "rejects provider = google-beta",
			file: ChangedFile{
				Path: "mmv1/templates/terraform/samples/services/compute/example.tf.tmpl",
				After: []byte(`resource "google_compute_network" "default" {
  provider = google-beta
  name     = "net"
}
`),
			},
			wantCount: 1,
		},
		{
			name: "rejects quoted and aliased provider = google-nightly",
			file: ChangedFile{
				Path: "mmv1/templates/terraform/samples/services/compute/example.tf.tmpl",
				After: []byte(`resource "google_compute_network" "a" {
  provider = "google-beta"
}
resource "google_compute_network" "b" {
  provider = google-nightly.custom
}
`),
			},
			wantCount: 2,
		},
		{
			name: "rejects provider google-beta block",
			file: ChangedFile{
				Path: "mmv1/templates/terraform/samples/services/apigee/example.tf.tmpl",
				After: []byte(`provider "google-beta" {
  apigee_custom_endpoint = "https://eu-apigee.googleapis.com/v1/"
}
`),
			},
			wantCount: 1,
		},
		{
			name: "allows provider google block and string values mentioning terraform-provider-google-beta",
			file: ChangedFile{
				Path: "mmv1/templates/terraform/samples/services/apigee/example.tf.tmpl",
				After: []byte(`provider "google" {
  apigee_custom_endpoint = "https://eu-apigee.googleapis.com/v1/"
}
resource "google_cloudbuild_trigger" "t" {
  name = "terraform-provider-google-beta"
}
`),
			},
			wantCount: 0,
		},
		{
			name: "ignores pre-existing line when untouched",
			file: ChangedFile{
				Path: "mmv1/templates/terraform/samples/services/compute/example.tf.tmpl",
				Before: []byte(`resource "google_compute_network" "default" {
  provider = google-beta
}
`),
				After: []byte(`resource "google_compute_network" "default" {
  provider = google-beta
  name     = "updated"
}
`),
			},
			wantCount: 0,
		},
		{
			name: "ignores non-sample files",
			file: ChangedFile{
				Path: "mmv1/templates/terraform/resource.html.markdown.tmpl",
				After: []byte(`  provider = google-beta
`),
			},
			wantCount: 0,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			findings, err := sampleProviderVersionRule.Check([]ChangedFile{tc.file})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(findings) != tc.wantCount {
				t.Fatalf("got %d findings (%+v), want %d", len(findings), findings, tc.wantCount)
			}
		})
	}
}
