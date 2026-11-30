package provider

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/product"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/resource"
	"github.com/GoogleCloudPlatform/magic-modules/mmv1/google"
	"github.com/google/go-cmp/cmp"
)

func TestTerraformVerboseLogging(t *testing.T) {
	res := &api.Resource{Name: "Instance"}
	p := &api.Product{
		Name:        "Compute",
		Versions:    []*product.Version{{Name: "ga"}},
		Objects:     []*api.Resource{res},
		PackagePath: "products/compute",
	}
	p.Version = p.Versions[0]
	res.SetDefault(p)

	testCases := []struct {
		name         string
		verbose      bool
		expectLogged bool
	}{
		{
			name:         "Default non-verbose suppresses Generating resource log",
			verbose:      false,
			expectLogged: false,
		},
		{
			name:         "Verbose flag enables Generating resource log",
			verbose:      true,
			expectLogged: true,
		},
	}

	fsys := os.DirFS("..")
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			google.VerboseLogging = tc.verbose
			t.Cleanup(func() {
				google.VerboseLogging = false
			})

			var buf bytes.Buffer
			origLogOutput := log.Writer()
			log.SetOutput(&buf)
			t.Cleanup(func() {
				log.SetOutput(origLogOutput)
			})

			providerObj := NewTerraform(p, "ga", time.Now(), fsys)
			// GenerateObjects will call GenerateObject which logs "Generating Instance resource" if google.VerboseLogging is true
			providerObj.GenerateObjects(t.TempDir(), "", false, false)

			output := buf.String()
			containsLog := strings.Contains(output, "Generating Instance resource")
			if containsLog != tc.expectLogged {
				t.Errorf("expected logged=%v, got output: %q", tc.expectLogged, output)
			}
		})
	}
}

func TestCopyDir(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	// Create nested source structure with distinct permissions
	if err := os.MkdirAll(filepath.Join(srcDir, "nested", "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcDir, "services", "compute"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "root.txt"), []byte("new-root-content"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "nested", "sub", "script.sh"), []byte("#!/bin/sh\necho hi\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "nested", "skip.txt"), []byte("should-skip"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "services", "compute", "svc.go"), []byte("package compute"), 0644); err != nil {
		t.Fatal(err)
	}

	// Pre-populate destination file to verify overwriting
	if err := os.WriteFile(filepath.Join(dstDir, "root.txt"), []byte("old-content"), 0644); err != nil {
		t.Fatal(err)
	}

	err := copyDir(srcDir, dstDir, func(src string) bool {
		return strings.Contains(src, "/services/") || strings.HasSuffix(src, "skip.txt")
	})
	if err != nil {
		t.Fatalf("copyDir failed: %v", err)
	}

	// Verify overwritten root.txt
	gotRoot, err := os.ReadFile(filepath.Join(dstDir, "root.txt"))
	if err != nil {
		t.Fatalf("reading root.txt: %v", err)
	}
	if string(gotRoot) != "new-root-content" {
		t.Errorf("root.txt = %q, want %q", string(gotRoot), "new-root-content")
	}

	// Verify nested file and permissions
	scriptPath := filepath.Join(dstDir, "nested", "sub", "script.sh")
	gotScript, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("reading script.sh: %v", err)
	}
	if string(gotScript) != "#!/bin/sh\necho hi\n" {
		t.Errorf("script.sh = %q, want %q", string(gotScript), "#!/bin/sh\necho hi\n")
	}
	info, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatalf("stat script.sh: %v", err)
	}
	if info.Mode().Perm() != 0755 {
		t.Errorf("script.sh mode = %o, want 0755", info.Mode().Perm())
	}

	// Verify skipped file and skipped directory
	if _, err := os.Stat(filepath.Join(dstDir, "nested", "skip.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected skip.txt to be skipped, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "services", "compute", "svc.go")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected services/compute/svc.go to be skipped, stat err = %v", err)
	}

	// Verify non-existent source returns os.ErrNotExist
	if err := copyDir(filepath.Join(srcDir, "does-not-exist"), dstDir, nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected os.ErrNotExist for missing srcDir, got %v", err)
	}
}

func TestTerraformOiCS_GatesOnShouldGenerateDoc(t *testing.T) {
	// Use stub templates instead of the real template tree so the test doesn't
	// depend on the directory it runs from.
	const stepConfigPath = "templates/terraform/samples/services/pubsub/oics_step.tf.tmpl"
	fsys := fstest.MapFS{
		stepConfigPath: &fstest.MapFile{
			Data: []byte(`resource "google_pubsub_topic" "primary" {}` + "\n"),
		},
		// Like the real template, this renders the step's OiCS HCL. Its output
		// must be non-empty, or main.tf isn't written.
		"templates/terraform/samples/base_configs/oics_example_file.tf.tmpl": &fstest.MapFile{
			Data: []byte("{{ $.OicsHCLText -}}\n"),
		},
		"templates/terraform/samples/base_configs/tutorial.md.tmpl": &fstest.MapFile{
			Data: []byte("tutorial\n"),
		},
		"templates/terraform/samples/base_configs/example_backing_file.tf.tmpl": &fstest.MapFile{
			Data: []byte("# backing file\n"),
		},
		"templates/terraform/samples/static/motd.tmpl": &fstest.MapFile{
			Data: []byte("motd\n"),
		},
	}
	stepBasic := &resource.Step{
		Name:       "oics_basic",
		ConfigPath: stepConfigPath,
	}
	stepUpdateUndocumented := &resource.Step{
		Name:       "oics_update_undoc",
		ConfigPath: stepConfigPath,
	}
	stepUpdateDocumented := &resource.Step{
		Name:           "oics_update_doc",
		ConfigPath:     stepConfigPath,
		IncludeStepDoc: true,
	}
	stepExcludedSample := &resource.Step{
		Name:       "oics_excluded_basic_doc",
		ConfigPath: stepConfigPath,
	}
	stepBetaOnly := &resource.Step{
		Name:           "oics_beta_step",
		ConfigPath:     stepConfigPath,
		MinVersion:     "beta",
		IncludeStepDoc: true,
	}

	res := &api.Resource{
		Name:              "Topic",
		TargetVersionName: "ga",
		Samples: []*resource.Sample{
			{
				Name:              "sample_main",
				PrimaryResourceId: "primary",
				TargetVersionName: "ga",
				Steps:             []*resource.Step{stepBasic, stepUpdateUndocumented, stepUpdateDocumented, stepBetaOnly},
			},
			{
				Name:              "sample_no_doc",
				PrimaryResourceId: "primary",
				ExcludeBasicDoc:   true,
				TargetVersionName: "ga",
				Steps:             []*resource.Step{stepExcludedSample},
			},
		},
	}
	p := &api.Product{
		Name:        "Pubsub",
		Versions:    []*product.Version{{Name: "ga"}, {Name: "beta"}},
		Objects:     []*api.Resource{res},
		PackagePath: "products/pubsub",
	}
	p.Version = p.Versions[0]
	res.SetDefault(p)
	res.TestSampleSetUp(fsys)

	outDir := t.TempDir()
	toics := NewTerraformOiCS(p, "ga", time.Now(), fsys)
	toics.Generate(outDir, "", false, true)

	for _, wantPresent := range []string{"oics_basic", "oics_update_doc"} {
		if _, err := os.Stat(filepath.Join(outDir, wantPresent, "main.tf")); err != nil {
			t.Errorf("expected OiCS dir %q to be generated, stat err: %v", wantPresent, err)
		}
	}
	for _, wantAbsent := range []string{"oics_update_undoc", "oics_excluded_basic_doc", "oics_beta_step"} {
		if _, err := os.Stat(filepath.Join(outDir, wantAbsent)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected OiCS dir %q NOT to be generated, stat err: %v", wantAbsent, err)
		}
	}
}

func TestServiceHostFromBaseUrl(t *testing.T) {
	t.Parallel()

	cases := []struct {
		baseUrl string
		want    string
	}{
		{"https://compute.googleapis.com/compute/v1/", "compute"},
		{"https://{{location}}-assuredworkloads.googleapis.com/v1/", "assuredworkloads"},
		{"https://{{location}}-aiplatform.googleapis.com/v1beta1/", "aiplatform"},
		{"https://www.googleapis.com/compute/v1/", ""},
		{"https://custom.example.com/v1/", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := serviceHostFromBaseUrl(tc.baseUrl); got != tc.want {
			t.Errorf("serviceHostFromBaseUrl(%q) = %q, want %q", tc.baseUrl, got, tc.want)
		}
	}
}

func TestResourceApiVersions(t *testing.T) {
	t.Parallel()

	makeProduct := func(name, baseUrl string, targetVersion string, objects []*api.Resource) *api.Product {
		p := &api.Product{
			Name: name,
			Versions: []*product.Version{
				{Name: "ga", BaseUrl: baseUrl},
				{Name: "beta", BaseUrl: baseUrl},
			},
			Objects: objects,
		}
		p.Version = p.VersionObjOrClosest(targetVersion)
		for _, obj := range objects {
			obj.TargetVersionName = targetVersion
			obj.SetDefault(p)
		}
		return p
	}

	gaCompute := makeProduct("Compute", "https://compute.googleapis.com/compute/v1/", "ga", []*api.Resource{
		{
			Name:        "UrlMap",
			BaseUrl:     "projects/{{project}}/global/urlMaps",
			ApiVersions: map[string]string{"ga": "2026-11-01"},
		},
		{
			Name:        "BackendService",
			BaseUrl:     "projects/{{project}}/global/backendServices",
			ApiVersions: map[string]string{"ga": "2026-11-01", "beta": "2026-11-01-beta"},
		},
		{
			Name:        "BetaOnly",
			MinVersion:  "beta",
			BaseUrl:     "projects/{{project}}/global/betaOnly",
			ApiVersions: map[string]string{"beta": "2026-11-01"},
		},
		{
			Name:        "ExcludedRes",
			Exclude:     true,
			BaseUrl:     "projects/{{project}}/global/excluded",
			ApiVersions: map[string]string{"ga": "2026-11-01"},
		},
		{
			Name:            "ExcludeResourceOnly",
			ExcludeResource: true,
			BaseUrl:         "projects/{{project}}/global/excludedRes",
			ApiVersions:     map[string]string{"ga": "2026-11-01"},
		},
		{
			Name:    "NoApiVersion",
			BaseUrl: "projects/{{project}}/global/plain",
		},
	})
	gaRegional := makeProduct("AssuredWorkloads", "https://{{location}}-assuredworkloads.googleapis.com/v1/", "ga", []*api.Resource{
		{
			Name:        "Workload",
			BaseUrl:     "organizations/{{organization}}/locations/{{location}}/workloads",
			ApiVersions: map[string]string{"ga": "2026-11-01"},
		},
	})

	gaProvider := ProviderWithProducts{
		Terraform: Terraform{TargetVersionName: "ga"},
		Products:  []*api.Product{gaCompute, gaRegional},
	}
	wantGA := []ResourceApiVersion{
		{
			TerraformName: "google_assured_workloads_workload",
			BaseUrl:       "organizations/{{organization}}/locations/{{location}}/workloads",
			ServiceHost:   "assuredworkloads",
			ApiVersion:    "2026-11-01",
		},
		{
			TerraformName: "google_compute_backend_service",
			BaseUrl:       "projects/{{project}}/global/backendServices",
			ServiceHost:   "compute",
			ApiVersion:    "2026-11-01",
		},
		{
			TerraformName: "google_compute_url_map",
			BaseUrl:       "projects/{{project}}/global/urlMaps",
			ServiceHost:   "compute",
			ApiVersion:    "2026-11-01",
		},
	}
	if diff := cmp.Diff(wantGA, gaProvider.ResourceApiVersions()); diff != "" {
		t.Errorf("GA ResourceApiVersions() mismatch (-want +got):\n%s", diff)
	}

	betaCompute := makeProduct("Compute", "https://compute.googleapis.com/compute/beta/", "beta", []*api.Resource{
		{
			Name:        "UrlMap",
			BaseUrl:     "projects/{{project}}/global/urlMaps",
			ApiVersions: map[string]string{"ga": "2026-11-01"},
		},
		{
			Name:        "BackendService",
			BaseUrl:     "projects/{{project}}/global/backendServices",
			ApiVersions: map[string]string{"ga": "2026-11-01", "beta": "2026-11-01-beta"},
		},
		{
			Name:        "BetaOnly",
			MinVersion:  "beta",
			BaseUrl:     "projects/{{project}}/global/betaOnly",
			ApiVersions: map[string]string{"beta": "2026-11-01"},
		},
	})
	betaProvider := ProviderWithProducts{
		Terraform: Terraform{TargetVersionName: "beta"},
		Products:  []*api.Product{betaCompute},
	}
	wantBeta := []ResourceApiVersion{
		{
			TerraformName: "google_compute_backend_service",
			BaseUrl:       "projects/{{project}}/global/backendServices",
			ServiceHost:   "compute",
			ApiVersion:    "2026-11-01-beta",
		},
		{
			TerraformName: "google_compute_beta_only",
			BaseUrl:       "projects/{{project}}/global/betaOnly",
			ServiceHost:   "compute",
			ApiVersion:    "2026-11-01",
		},
		{
			TerraformName: "google_compute_url_map",
			BaseUrl:       "projects/{{project}}/global/urlMaps",
			ServiceHost:   "compute",
			ApiVersion:    "2026-11-01",
		},
	}
	if diff := cmp.Diff(wantBeta, betaProvider.ResourceApiVersions()); diff != "" {
		t.Errorf("Beta ResourceApiVersions() mismatch (-want +got):\n%s", diff)
	}
}
