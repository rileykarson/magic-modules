package acctest

import (
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

type noopRoundTripper struct{}

func (noopRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK}, nil
}

func TestMatchesServiceHost(t *testing.T) {
	t.Parallel()

	cases := []struct {
		reqHost     string
		serviceHost string
		want        bool
	}{
		{"compute.googleapis.com", "compute", true},
		{"us-central1-assuredworkloads.googleapis.com", "assuredworkloads", true},
		{"compute.us-central1.rep.googleapis.com", "compute", true},
		{"file.googleapis.com", "redis", false},
		{"storage.googleapis.com", "compute", false},
		{"www.googleapis.com", "compute", true},
		{"www.example.com", "compute", true},
		{"127.0.0.1", "compute", true},
		{"compute.my-universe.com", "compute", true},
		{"file.googleapis.com", "", true},
		{"", "compute", true},
	}

	for _, tc := range cases {
		if got := matchesServiceHost(tc.reqHost, tc.serviceHost); got != tc.want {
			t.Errorf("matchesServiceHost(%q, %q) = %v, want %v", tc.reqHost, tc.serviceHost, got, tc.want)
		}
	}
}

func TestExtractTestConfigResourceTypes(t *testing.T) {
	t.Parallel()

	config := `
# resource "google_compute_commented" "ignored" {}
// data "google_compute_line_commented" "ignored" {}
/*
resource "google_compute_block_commented" "ignored" {}
*/
resource "google_compute_url_map" "default" {
  name = "example"
}
resource "google_compute_url_map" "second" {
  name = "example2"
}
  data "google_compute_global_address" "addr" {
    name = "my-addr"
  }
list "google_compute_global_address" "list_query" {
  provider = google
}
`
	got := extractTestConfigResourceTypes(config)
	want := []string{"google_compute_url_map", "google_compute_global_address"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("extractTestConfigResourceTypes() = %v, want %v", got, want)
	}
}

func TestLookupResourceApiVersion(t *testing.T) {
	t.Parallel()

	spec, ok := lookupResourceApiVersion("google_compute_url_map")
	if !ok {
		t.Fatalf("expected google_compute_url_map to have an API version spec")
	}
	if spec.BaseUrl != "projects/{{project}}/global/urlMaps" || spec.ServiceHost != "compute" || spec.ApiVersion == "" {
		t.Errorf("unexpected spec for google_compute_url_map: %+v", spec)
	}

	iamSpec, ok := lookupResourceApiVersion("google_compute_backend_service_iam_member")
	if !ok {
		t.Fatalf("expected google_compute_backend_service_iam_member to resolve parent API version spec")
	}
	if iamSpec.BaseUrl != "projects/{{project}}/global/backendServices" || iamSpec.ApiVersion == "" {
		t.Errorf("unexpected spec for google_compute_backend_service_iam_member: %+v", iamSpec)
	}

	if _, ok := lookupResourceApiVersion("google_nonexistent_resource"); ok {
		t.Errorf("expected google_nonexistent_resource not to have an API version spec")
	}
}

func TestRegisterAutoApiVersionAssertions(t *testing.T) {
	t.Run("registers watcher and validates header for matching resource", func(t *testing.T) {
		spec, ok := lookupResourceApiVersion("google_compute_url_map")
		if !ok {
			t.Fatal("expected google_compute_url_map in resourceApiVersions")
		}

		registerAutoApiVersionAssertions(t, resource.TestCase{
			Steps: []resource.TestStep{
				{
					Config: `resource "google_compute_url_map" "default" { name = "test" }`,
				},
			},
		})

		rt := wrapWithRequestWatcher(t.Name(), noopRoundTripper{})
		// Cross-service request with same path shape on a different GCP host should be ignored.
		_, _ = rt.RoundTrip(&http.Request{
			Method: "GET",
			URL:    &url.URL{Scheme: "https", Host: "other.googleapis.com", Path: "/v1/projects/p/global/urlMaps/u"},
			Header: http.Header{},
		})
		// Matching compute request with the expected X-Goog-Api-Version header should count and pass.
		_, _ = rt.RoundTrip(&http.Request{
			Method: "GET",
			URL:    &url.URL{Scheme: "https", Host: "compute.googleapis.com", Path: "/compute/v1/projects/p/global/urlMaps/u"},
			Header: http.Header{"X-Goog-Api-Version": []string{spec.ApiVersion}},
		})

		apiVersionAssertionsLock.Lock()
		state := apiVersionAssertions[t.Name()][apiVersionAssertionKey{urlPattern: spec.BaseUrl, expectedApiVersion: spec.ApiVersion}]
		apiVersionAssertionsLock.Unlock()
		if state == nil {
			t.Fatal("expected assertion state to be registered")
		}
		state.mu.Lock()
		gotCount, gotRequired := state.matchCount, state.requireMatch
		state.mu.Unlock()
		if gotCount != 1 || !gotRequired {
			t.Errorf("got matchCount=%d, requireMatch=%v; want 1, true", gotCount, gotRequired)
		}
	})

	t.Run("requires match when only non-google ExternalProviders are set", func(t *testing.T) {
		spec, ok := lookupResourceApiVersion("google_compute_url_map")
		if !ok {
			t.Fatal("expected google_compute_url_map in resourceApiVersions")
		}

		registerAutoApiVersionAssertions(t, resource.TestCase{
			ExternalProviders: map[string]resource.ExternalProvider{
				"time": {},
			},
			Steps: []resource.TestStep{
				{
					Config: `resource "google_compute_url_map" "default" { name = "test" }`,
				},
			},
		})

		apiVersionAssertionsLock.Lock()
		state := apiVersionAssertions[t.Name()][apiVersionAssertionKey{urlPattern: spec.BaseUrl, expectedApiVersion: spec.ApiVersion}]
		apiVersionAssertionsLock.Unlock()
		if state == nil {
			t.Fatal("expected assertion state to be registered")
		}
		state.mu.Lock()
		gotRequired := state.requireMatch
		state.mu.Unlock()
		if !gotRequired {
			t.Errorf("expected requireMatch=true when only non-google ExternalProviders are configured")
		}

		rt := wrapWithRequestWatcher(t.Name(), noopRoundTripper{})
		_, _ = rt.RoundTrip(&http.Request{
			Method: "GET",
			URL:    &url.URL{Scheme: "https", Host: "compute.googleapis.com", Path: "/compute/v1/projects/p/global/urlMaps/u"},
			Header: http.Header{"X-Goog-Api-Version": []string{spec.ApiVersion}},
		})
	})

	t.Run("deduplicates explicit AssertRequestApiVersion with auto injection", func(t *testing.T) {
		spec, ok := lookupResourceApiVersion("google_compute_url_map")
		if !ok {
			t.Fatal("expected google_compute_url_map in resourceApiVersions")
		}

		AssertRequestApiVersion(t, spec.BaseUrl, spec.ApiVersion)
		registerAutoApiVersionAssertions(t, resource.TestCase{
			Steps: []resource.TestStep{
				{
					Config: `resource "google_compute_url_map" "default" { name = "test" }`,
				},
			},
		})

		requestWatchersLock.RLock()
		watcherCount := len(requestWatchers[t.Name()])
		requestWatchersLock.RUnlock()
		if watcherCount != 1 {
			t.Errorf("expected 1 deduplicated watcher, got %d", watcherCount)
		}

		rt := wrapWithRequestWatcher(t.Name(), noopRoundTripper{})
		_, _ = rt.RoundTrip(&http.Request{
			Method: "GET",
			URL:    &url.URL{Scheme: "https", Host: "compute.googleapis.com", Path: "/compute/v1/projects/p/global/urlMaps/u"},
			Header: http.Header{"X-Goog-Api-Version": []string{spec.ApiVersion}},
		})
	})

	t.Run("does not require a matching request for PlanOnly, ExpectError, or external google provider steps", func(t *testing.T) {
		registerAutoApiVersionAssertions(t, resource.TestCase{
			Steps: []resource.TestStep{
				{
					Config:   `resource "google_compute_url_map" "plan_only" { name = "test" }`,
					PlanOnly: true,
				},
				{
					Config:      `resource "google_compute_global_address" "err_step" { name = "test" }`,
					ExpectError: regexp.MustCompile("validation error"),
				},
				{
					Config: `resource "google_compute_backend_service" "ext_step" { name = "test" }`,
					ExternalProviders: map[string]resource.ExternalProvider{
						"google": {VersionConstraint: "5.0.0"},
					},
				},
			},
		})
		// Intentionally send 0 requests; t.Cleanup should pass without failing.
	})
}
