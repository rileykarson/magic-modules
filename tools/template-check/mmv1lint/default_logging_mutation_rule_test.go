package mmv1lint

import (
	"strings"
	"testing"
)

func TestDefaultLoggingMutationRule_SampleTemplates(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		after    string
		wantLine int // 0 expects no findings
		wantMsg  string
	}{
		{
			name: "flags _Default bucket_id without ephemeral project",
			path: "mmv1/templates/terraform/samples/services/logging/logging_log_view_basic.tf.tmpl",
			after: `resource "google_logging_project_bucket_config" "example" {
    project        = "{{index $.TestEnvVars "project"}}"
    location       = "global"
    retention_days = 30
    bucket_id      = "_Default"
}
`,
			wantLine: 5,
			wantMsg:  `reference "_Default" directly`,
		},
		{
			name: "flags _Required sink without ephemeral project",
			path: "mmv1/templates/terraform/samples/services/logging/bad_sink.tf.tmpl",
			after: `resource "google_logging_project_sink" "example" {
  name        = "_Required"
  destination = "storage.googleapis.com/my-bucket"
}
`,
			wantLine: 2,
		},
		{
			name: "flags single-line resource block",
			path: "mmv1/templates/terraform/samples/services/logging/oneline.tf.tmpl",
			after: `resource "google_logging_project_sink" "s" { name = "_Default" destination = "storage.googleapis.com/b" }
`,
			wantLine: 1,
		},
		{
			name: "flags _Default even when unrelated google_project exists in file",
			path: "mmv1/templates/terraform/samples/services/logging/unrelated_project.tf.tmpl",
			after: `resource "google_project" "destination" {
  project_id      = "tf-test-dest"
  name            = "tf-test-dest"
  deletion_policy = "DELETE"
}

resource "google_logging_project_sink" "shared" {
  name        = "_Default"
  destination = "logging.googleapis.com/projects/${google_project.destination.project_id}"
}
`,
			wantLine: 8,
		},
		{
			name: "flags project referencing data.google_project",
			path: "mmv1/templates/terraform/samples/services/logging/data_project.tf.tmpl",
			after: `data "google_project" "project" {}

resource "google_logging_project_bucket_config" "b" {
  project   = data.google_project.project.project_id
  location  = "global"
  bucket_id = "_Default"
}
`,
			wantLine: 6,
		},
		{
			name: "flags google_project_service tied to shared project",
			path: "mmv1/templates/terraform/samples/services/logging/shared_svc.tf.tmpl",
			after: `resource "google_project_service" "shared_logging" {
  project = "{{index $.TestEnvVars "project"}}"
  service = "logging.googleapis.com"
}

resource "google_logging_project_sink" "default" {
  name        = "_Default"
  project     = google_project_service.shared_logging.project
  destination = "storage.googleapis.com/my-bucket"
}
`,
			wantLine: 7,
		},
		{
			name: "allows custom bucket_id on shared project",
			path: "mmv1/templates/terraform/samples/services/logging/logging_log_view_basic.tf.tmpl",
			after: `resource "google_logging_project_bucket_config" "example" {
    project        = "{{index $.TestEnvVars "project"}}"
    location       = "global"
    retention_days = 30
    bucket_id      = "{{index $.ResourceIdVars "bucket_id"}}"
}
`,
		},
		{
			name: "allows _Default when project references ephemeral google_project",
			path: "mmv1/templates/terraform/samples/services/logging/isolated_sink.tf.tmpl",
			after: `resource "google_project" "project" {
  project_id      = "tf-test-proj"
  name            = "tf-test-proj"
  org_id          = "{{index $.TestEnvVars "org_id"}}"
  deletion_policy = "DELETE"
}

resource "google_logging_project_sink" "default" {
  name        = "_Default"
  project     = google_project.project.project_id
  destination = "storage.googleapis.com/my-bucket"
}
`,
		},
		{
			name: "allows nested exclusions named _Default inside custom sink",
			path: "mmv1/templates/terraform/samples/services/logging/nested_exclusion.tf.tmpl",
			after: `resource "google_logging_project_sink" "custom" {
  name        = "tf-test-sink"
  destination = "storage.googleapis.com/my-bucket"

  exclusions {
    name   = "_Default"
    filter = "severity < ERROR"
  }
}
`,
		},
		{
			name: "handles heredocs with braces and comments without losing block tracking",
			path: "mmv1/templates/terraform/samples/services/logging/heredoc.tf.tmpl",
			after: `resource "google_logging_project_sink" "heredoc" {
  filter = <<EOS
  jsonPayload.msg = "}" // not a comment
  name = "_Required"
EOS
  name        = "_Default"
  destination = "storage.googleapis.com/my-bucket"
}
`,
			wantLine: 6,
		},
		{
			name: "handles Go template inner quotes inside HCL strings",
			path: "mmv1/templates/terraform/samples/services/logging/template_quotes.tf.tmpl",
			after: `resource "google_logging_project_bucket_config" "example" {
  project     = "{{index $.TestEnvVars "project"}}"
  description = "{{index $.Vars "a{b"}}"
  location    = "global"
  bucket_id   = "_Default"
}
`,
			wantLine: 5,
		},
		{
			name: "ignores /* */ block comments and # comments",
			path: "mmv1/templates/terraform/samples/services/logging/commented.tf.tmpl",
			after: `resource "google_logging_project_bucket_config" "example" {
  project   = "{{index $.TestEnvVars "project"}}"
  location  = "global"
  /*
  bucket_id = "_Default"
  */
  # bucket_id = "_Required"
  bucket_id = "{{index $.ResourceIdVars "bucket_id"}}"
}
`,
		},
		{
			name: "allows non-bucket resource referencing _Default view path",
			path: "mmv1/templates/terraform/samples/services/logging/logging_log_scope_basic.tf.tmpl",
			after: `resource "google_logging_log_scope" "example" {
  resource_names = [
    "projects/{{index $.TestEnvVars "project"}}/locations/global/buckets/_Default/views/my-view"
  ]
}
`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			findings, err := defaultLoggingMutationRule.Check([]ChangedFile{{
				Path:  tc.path,
				After: []byte(tc.after),
			}})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantLine == 0 {
				if len(findings) != 0 {
					t.Fatalf("expected 0 findings, got %+v", findings)
				}
				return
			}
			if len(findings) != 1 {
				t.Fatalf("expected 1 finding, got %d: %+v", len(findings), findings)
			}
			if findings[0].LineNum != tc.wantLine {
				t.Errorf("LineNum = %d, want %d", findings[0].LineNum, tc.wantLine)
			}
			if tc.wantMsg != "" && !strings.Contains(findings[0].Message, tc.wantMsg) {
				t.Errorf("unexpected message: %s", findings[0].Message)
			}
		})
	}
}

func TestDefaultLoggingMutationRule_GoTests(t *testing.T) {
	const legacyGoTest = `package logging_test

func testAccLegacy() string {
	return ` + "`" + `
resource "google_logging_project_bucket_config" "b" {
  project   = "%{project}"
  location  = "global"
  bucket_id = "_Default"
}
` + "`" + `
}
`

	tests := []struct {
		name     string
		path     string
		before   string
		after    string
		wantLine int // 0 expects no findings
	}{
		{
			name: "flags newly added _Default bucket in handwritten Go test",
			path: "mmv1/third_party/terraform/services/logging/resource_logging_log_view_test.go",
			after: `package logging_test

func testAccBad() string {
	return ` + "`" + `
resource "google_logging_project_bucket_config" "b" {
  project   = "%{project}"
  location  = "global"
  bucket_id = "_Default"
}
` + "`" + `
}
`,
			wantLine: 8,
		},
		{
			name: "handles string concatenation splitting a resource block",
			path: "mmv1/third_party/terraform/services/logging/resource_logging_project_sink_test.go",
			after: `package logging_test

func testAccConcat() string {
	return ` + "`" + `
resource "google_logging_project_sink" "s" {
` + "`" + ` + ` + "`" + `
  name        = "_Default"
  destination = "storage.googleapis.com/b"
}
` + "`" + `
}
`,
			wantLine: 7,
		},
		{
			name: "allows _Default when project references google_project_service from helper",
			path: "mmv1/third_party/terraform/services/logging/resource_logging_project_sink_test.go",
			after: `package logging_test

func testAccIsolated() string {
	return testAccProjectHelper() + ` + "`" + `
resource "google_logging_project_sink" "default" {
  name        = "_Default"
  project     = google_project_service.logging.project
  destination = "storage.googleapis.com/my-bucket"
}
` + "`" + `
}
`,
		},
		{
			name: "allows interpolated google_project project_id reference",
			path: "mmv1/third_party/terraform/services/logging/resource_logging_bucket_config_test.go",
			after: `package logging_test

func testAccInterpolated() string {
	return ` + "`" + `
resource "google_project" "p" {
  project_id = "tf-test-p"
}
resource "google_logging_project_bucket_config" "b" {
  project   = "${google_project.p.project_id}"
  location  = "global"
  bucket_id = "_Default"
}
` + "`" + `
}
`,
		},
		{
			name: "allows _Default on folder or org bucket configs",
			path: "mmv1/third_party/terraform/services/logging/resource_logging_bucket_config_test.go",
			after: `package logging_test

func testAccFolderBucket() string {
	return ` + "`" + `
resource "google_logging_folder_bucket_config" "basic" {
  folder    = google_folder.default.name
  location  = "global"
  bucket_id = "_Default"
}
` + "`" + `
}
`,
		},
		{
			name:   "ignores pre-existing violations when unrelated lines change",
			path:   "mmv1/third_party/terraform/services/logging/resource_logging_metric_test.go",
			before: legacyGoTest,
			after:  legacyGoTest + "\n// unrelated comment\n",
		},
		{
			name: "handles .go.tmpl files with version guards",
			path: "mmv1/third_party/terraform/services/logging/resource_logging_sink_test.go.tmpl",
			after: `package logging_test

{{ if ne $.TargetVersionName "ga" }}
func testAccBetaBad() string {
	return ` + "`" + `
resource "google_logging_project_sink" "s" {
  name        = "_Default"
  destination = "storage.googleapis.com/my-bucket"
}
` + "`" + `
}
{{ end }}
`,
			wantLine: 7,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var before []byte
			if tc.before != "" {
				before = []byte(tc.before)
			}
			findings, err := defaultLoggingMutationRule.Check([]ChangedFile{{
				Path:   tc.path,
				Before: before,
				After:  []byte(tc.after),
			}})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantLine == 0 {
				if len(findings) != 0 {
					t.Fatalf("expected 0 findings, got %+v", findings)
				}
				return
			}
			if len(findings) != 1 {
				t.Fatalf("expected 1 finding, got %d: %+v", len(findings), findings)
			}
			if findings[0].LineNum != tc.wantLine {
				t.Errorf("LineNum = %d, want %d", findings[0].LineNum, tc.wantLine)
			}
		})
	}
}
