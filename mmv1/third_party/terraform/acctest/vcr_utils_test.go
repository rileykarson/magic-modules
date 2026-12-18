package acctest_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/dnaeon/go-vcr/cassette"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-google/google/acctest"
)

func TestNewVcrMatcherFunc_canDetectMatches(t *testing.T) {

	// Everything should be determined as a match in this test
	cases := map[string]struct {
		httpRequest     requestDescription
		cassetteRequest requestDescription
	}{
		"matches POST requests with empty bodies": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				body:   "{}",
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				body:   "{}",
			},
		},
		"matches POST requests with exact matching bodies": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				body:   "{\"field\":\"value\"}",
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				body:   "{\"field\":\"value\"}",
			},
		},
		"matches GET requests when SendRequest adds alt=json but cassette has alt=json&prettyPrint=false": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/v1/projects/my-project/zones/us-central1-a/instances/my-instance",
				query:  "alt=json",
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/v1/projects/my-project/zones/us-central1-a/instances/my-instance",
				query:  "alt=json&prettyPrint=false",
			},
		},
		"matches GET requests when both have alt and prettyPrint in different order": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/v1/projects/my-project/zones/us-central1-a/instances/my-instance",
				query:  "prettyPrint=false&alt=json",
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/v1/projects/my-project/zones/us-central1-a/instances/my-instance",
				query:  "alt=json&prettyPrint=false",
			},
		},
		"matches POST requests with matching but re-ordered bodies, but only if Content-Type contains 'application/json'": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				headers: map[string]string{
					"Content-Type": "application/json",
				},
				body: "{\"field1\":\"value1\",\"field2\":\"value2\"}", // 1 before 2
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				headers: map[string]string{
					"Content-Type": "application/json",
				},
				body: "{\"field2\":\"value2\",\"field1\":\"value1\"}", // 2 before 1
			},
		},
		"matches requests with identical X-Goog-Api-Version headers": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/beta/projects/my-project/global/urlMaps/my-url-map",
				headers: map[string]string{
					"X-Goog-Api-Version": "2026-11-01",
				},
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/beta/projects/my-project/global/urlMaps/my-url-map",
				headers: map[string]string{
					"X-Goog-Api-Version": "2026-11-01",
				},
			},
		},
	}

	for tn, tc := range cases {
		t.Run(tn, func(t *testing.T) {
			// Make matcher
			ctx := context.Background()
			req := prepareHttpRequest(tc.httpRequest)
			cassetteReq := prepareCassetteRequest(tc.cassetteRequest)
			matcher := acctest.NewVcrMatcherFunc(ctx)

			// Act - use matcher
			matchDetected := matcher(req, cassetteReq)

			// Assert match
			if !matchDetected {
				t.Fatalf("expected matcher to match the requests")
			}
		})
	}
}

func TestNewVcrMatcherFunc_canDetectMismatches(t *testing.T) {

	// All these cases are expected to end with no match detected
	cases := map[string]struct {
		httpRequest     requestDescription
		cassetteRequest requestDescription
	}{
		"requests using different schemes": {
			httpRequest: requestDescription{
				scheme: "http",
				method: "GET",
				host:   "example.com",
				path:   "foobar",
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "example.com",
				path:   "foobar",
			},
		},
		"requests using different hosts": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "example.com",
				path:   "foobar",
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "google.com",
				path:   "foobar",
			},
		},
		"requests using different paths": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "example.com",
				path:   "foobar1",
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "example.com",
				path:   "foobar2",
			},
		},
		"requests with different methods": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				body:   "{}",
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "PUT",
				host:   "example.com",
				path:   "foobar",
				body:   "{}",
			},
		},
		"POST requests with different bodies": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				body:   "{\"field\":\"value is ABCDEFG\"}",
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				body:   "{\"field\":\"value is MNLOP\"}",
			},
		},
		"requests with different non-standard query params do not match": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/v1/projects/my-project/zones/us-central1-a/instances/my-instance/detachDisk",
				query:  "deviceName=disk-1&alt=json",
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/v1/projects/my-project/zones/us-central1-a/instances/my-instance/detachDisk",
				query:  "deviceName=disk-2&alt=json&prettyPrint=false",
			},
		},
		"POST requests with matching but re-ordered bodies aren't matching if Content-Type header is not 'application/json'": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				headers: map[string]string{
					"Content-Type": "foobar",
				},
				body: "{\"field1\":\"value1\",\"field2\":\"value2\"}", // 1 before 2
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				headers: map[string]string{
					"Content-Type": "foobar",
				},
				body: "{\"field2\":\"value2\",\"field1\":\"value1\"}", // 2 before 1
			},
		},
		"requests where HTTP request has X-Goog-Api-Version header and cassette does not": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/beta/projects/my-project/global/urlMaps/my-url-map",
				headers: map[string]string{
					"X-Goog-Api-Version": "2026-11-01",
				},
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/beta/projects/my-project/global/urlMaps/my-url-map",
			},
		},
		"requests where cassette has X-Goog-Api-Version header and HTTP request does not": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/beta/projects/my-project/global/urlMaps/my-url-map",
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/beta/projects/my-project/global/urlMaps/my-url-map",
				headers: map[string]string{
					"X-Goog-Api-Version": "2026-11-01",
				},
			},
		},
		"requests with different X-Goog-Api-Version headers": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/beta/projects/my-project/global/urlMaps/my-url-map",
				headers: map[string]string{
					"X-Goog-Api-Version": "2026-11-01",
				},
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "compute.googleapis.com",
				path:   "compute/beta/projects/my-project/global/urlMaps/my-url-map",
				headers: map[string]string{
					"X-Goog-Api-Version": "2026-05-01",
				},
			},
		},
	}

	for tn, tc := range cases {
		t.Run(tn, func(t *testing.T) {
			// Make matcher
			ctx := context.Background()
			req := prepareHttpRequest(tc.httpRequest)
			cassetteReq := prepareCassetteRequest(tc.cassetteRequest)
			matcher := acctest.NewVcrMatcherFunc(ctx)

			// Act - use matcher
			matchDetected := matcher(req, cassetteReq)

			// Assert match
			if matchDetected {
				t.Fatalf("expected matcher to not match the requests")
			}
		})
	}
}

// Currently there is no code to actively force the matcher to overlook differing User-Agent values.
// It isn't checked at any point in the matcher logic.
func TestNewVcrMatcherFunc_ignoresDifferentUserAgents(t *testing.T) {

	cases := map[string]struct {
		httpRequest     requestDescription
		cassetteRequest requestDescription
	}{
		"GET requests with different useragents are matched": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "example.com",
				path:   "foobar",
				headers: map[string]string{
					"User-Agent": "user-agent-HTTP",
				},
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "GET",
				host:   "example.com",
				path:   "foobar",
				headers: map[string]string{
					"User-Agent": "user-agent-CASSETTE",
				},
			},
		},
		"POST requests with identical bodies and different useragents are matched": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				body:   "{\"field\":\"value\"}",
				headers: map[string]string{
					"User-Agent": "user-agent-HTTP",
				},
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				body:   "{\"field\":\"value\"}",
				headers: map[string]string{
					"User-Agent": "user-agent-CASSETTE",
				},
			},
		},
		"POST requests with reordered but matching bodies and different useragents are matched if Content-Type contains 'application/json'": {
			httpRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				body:   "{\"field1\":\"value1\",\"field2\":\"value2\"}",
				headers: map[string]string{
					"User-Agent":   "user-agent-HTTP",
					"Content-Type": "application/json",
				},
			},
			cassetteRequest: requestDescription{
				scheme: "https",
				method: "POST",
				host:   "example.com",
				path:   "foobar",
				body:   "{\"field2\":\"value2\",\"field1\":\"value1\"}",
				headers: map[string]string{
					"User-Agent":   "user-agent-CASSETTE",
					"Content-Type": "application/json",
				},
			},
		},
	}

	for tn, tc := range cases {
		t.Run(tn, func(t *testing.T) {
			// Make matcher
			ctx := context.Background()
			req := prepareHttpRequest(tc.httpRequest)
			cassetteReq := prepareCassetteRequest(tc.cassetteRequest)
			matcher := acctest.NewVcrMatcherFunc(ctx)

			// Act - use matcher
			matchDetected := matcher(req, cassetteReq)

			// Assert match
			if !matchDetected {
				t.Fatalf("expected matcher to match the requests")
			}
		})
	}
}

type requestDescription struct {
	scheme  string
	method  string
	host    string
	path    string
	body    string
	query   string
	headers map[string]string
}

func prepareHttpRequest(d requestDescription) *http.Request {
	url := &url.URL{
		Scheme:   d.scheme,
		Host:     d.host,
		Path:     d.path,
		RawQuery: d.query,
	}

	req := &http.Request{
		Method: d.method,
		URL:    url,
	}

	// Conditionally set a body
	if d.body != "" {
		body := io.NopCloser(bytes.NewBufferString(d.body))
		req.Body = body
	}
	// Conditionally set headers
	if len(d.headers) > 0 {
		req.Header = http.Header{}
		for k, v := range d.headers {
			req.Header.Set(k, v)
		}
	}

	return req
}

func prepareCassetteRequest(d requestDescription) cassette.Request {
	fullUrl := fmt.Sprintf("%s://%s/%s", d.scheme, d.host, d.path)
	if d.query != "" {
		fullUrl = fmt.Sprintf("%s?%s", fullUrl, d.query)
	}

	req := cassette.Request{
		Method: d.method,
		URL:    fullUrl,
	}

	// Conditionally set a body
	if d.body != "" {
		req.Body = d.body
	}
	// Conditionally set headers
	if len(d.headers) > 0 {
		req.Headers = http.Header{}
		for k, v := range d.headers {
			req.Headers.Add(k, v)
		}
	}

	return req
}

func TestIsVcrReplaying(t *testing.T) {
	cases := []struct {
		name     string
		vcrPath  string
		vcrMode  string
		expected bool
	}{
		{"empty", "", "", false},
		{"path only", "/tmp", "", false},
		{"mode recording", "/tmp", "RECORDING", false},
		{"mode replaying no path", "", "REPLAYING", false},
		{"mode replaying with path", "/tmp", "REPLAYING", true},
		{"mode other", "/tmp", "OTHER", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("VCR_PATH", tc.vcrPath)
			t.Setenv("VCR_MODE", tc.vcrMode)
			if got := acctest.IsVcrReplaying(); got != tc.expected {
				t.Errorf("IsVcrReplaying() = %v, expected %v", got, tc.expected)
			}
		})
	}
}

func TestRunVcrSubtest(t *testing.T) {
	origPath := os.Getenv("VCR_PATH")
	origMode := os.Getenv("VCR_MODE")
	defer func() {
		os.Setenv("VCR_PATH", origPath)
		os.Setenv("VCR_MODE", origMode)
	}()

	os.Setenv("VCR_PATH", "")
	os.Setenv("VCR_MODE", "")
	acctest.RunVcrSubtest(t, "disabled when not replaying", func(t *testing.T) {
		// Calling t.Parallel() here should not panic since RunVcrSubtest didn't call it
		t.Parallel()
	})

	os.Setenv("VCR_PATH", "/tmp")
	os.Setenv("VCR_MODE", "REPLAYING")
	acctest.RunVcrSubtest(t, "enabled when replaying", func(t *testing.T) {
		// In Go testing, calling t.Parallel() a second time on the same testing.T panics
		defer func() {
			r := recover()
			if r == nil {
				t.Errorf("expected panic when calling t.Parallel() a second time, but did not panic")
			}
		}()
		t.Parallel()
	})
}

func TestSkipCheckDestroy(t *testing.T) {
	t.Parallel()

	if fn := acctest.SkipCheckDestroy(""); fn != nil {
		t.Errorf("SkipCheckDestroy(\"\") = non-nil, want nil")
	}
	if fn := acctest.SkipCheckDestroy("   \t\n"); fn != nil {
		t.Errorf("SkipCheckDestroy(whitespace) = non-nil, want nil")
	}

	fn := acctest.SkipCheckDestroy("resource does not support deletion")
	if fn == nil {
		t.Fatalf("SkipCheckDestroy(valid reason) = nil, want non-nil")
	}
	if err := fn(nil); err != nil {
		t.Errorf("SkipCheckDestroy(valid reason)(nil) = %v, want nil", err)
	}
	if err := fn(&terraform.State{}); err != nil {
		t.Errorf("SkipCheckDestroy(valid reason)(empty state) = %v, want nil", err)
	}
}

func TestValidateVcrTestCase(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		tc      resource.TestCase
		wantErr bool
	}{
		{
			name:    "nil CheckDestroy is rejected",
			tc:      resource.TestCase{},
			wantErr: true,
		},
		{
			name: "empty SkipCheckDestroy reason is rejected",
			tc: resource.TestCase{
				CheckDestroy: acctest.SkipCheckDestroy(""),
			},
			wantErr: true,
		},
		{
			name: "whitespace SkipCheckDestroy reason is rejected",
			tc: resource.TestCase{
				CheckDestroy: acctest.SkipCheckDestroy("   \t"),
			},
			wantErr: true,
		},
		{
			name: "SkipCheckDestroy with valid reason passes",
			tc: resource.TestCase{
				CheckDestroy: acctest.SkipCheckDestroy("data source test"),
			},
			wantErr: false,
		},
		{
			name: "explicit CheckDestroy function passes",
			tc: resource.TestCase{
				CheckDestroy: func(*terraform.State) error { return nil },
			},
			wantErr: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := acctest.ValidateVcrTestCase(tc.tc)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ValidateVcrTestCase() = nil, want error")
				}
				if !strings.Contains(err.Error(), "acctest.SkipCheckDestroy") {
					t.Errorf("ValidateVcrTestCase() error = %q, want mention of acctest.SkipCheckDestroy", err.Error())
				}
				return
			}
			if err != nil {
				t.Errorf("ValidateVcrTestCase() = %v, want nil", err)
			}
		})
	}
}

func invokeVcrTestForUnitTest(t *testing.T, tc resource.TestCase) {
	t.Helper()
	acctest.VcrTest(t, tc)
}

func TestVcrTest_requiresCheckDestroy(t *testing.T) {
	switch mode := os.Getenv("TPG_TEST_VCR_CHECK_DESTROY_MODE"); mode {
	case "nil":
		invokeVcrTestForUnitTest(t, resource.TestCase{})
		return
	case "empty_skip":
		invokeVcrTestForUnitTest(t, resource.TestCase{
			CheckDestroy: acctest.SkipCheckDestroy(""),
		})
		return
	case "whitespace_skip":
		invokeVcrTestForUnitTest(t, resource.TestCase{
			CheckDestroy: acctest.SkipCheckDestroy("   "),
		})
		return
	}

	for _, mode := range []string{"nil", "empty_skip", "whitespace_skip"} {
		t.Run("rejects_"+mode, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestVcrTest_requiresCheckDestroy$")
			cmd.Env = append(os.Environ(), "TPG_TEST_VCR_CHECK_DESTROY_MODE="+mode, "TF_ACC=", "RELEASE_DIFF=")
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("expected VcrTest to fail for mode %q, but succeeded; output:\n%s", mode, out)
			}
			if !strings.Contains(string(out), "TestCase.CheckDestroy must be set") {
				t.Errorf("expected failure output to mention missing CheckDestroy, got:\n%s", out)
			}
		})
	}

	t.Run("accepts_valid_check_destroy", func(t *testing.T) {
		t.Setenv("TF_ACC", "")
		t.Setenv("VCR_PATH", "")
		t.Setenv("VCR_MODE", "")
		t.Setenv("RELEASE_DIFF", "")
		invokeVcrTestForUnitTest(t, resource.TestCase{
			ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
			CheckDestroy:             acctest.SkipCheckDestroy("unit test"),
			Steps: []resource.TestStep{
				{Config: "# empty"},
			},
		})
	})
}
