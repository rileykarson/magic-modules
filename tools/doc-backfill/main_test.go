package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunCLI(t *testing.T) {
	tmp := t.TempDir()
	docsDir := filepath.Join(tmp, "docs")
	servicesDir := filepath.Join(tmp, "services")
	svcDir := filepath.Join(servicesDir, "demo")
	if err := os.MkdirAll(docsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(svcDir, 0755); err != nil {
		t.Fatal(err)
	}

	md := `---
subcategory: "Demo"
description: |-
  Demo resource.
---

# google_demo_item

## Argument Reference

* ` + "`title`" + ` - (Required) Human-readable title for the demo item.
`
	if err := os.WriteFile(filepath.Join(docsDir, "demo_item.html.markdown"), []byte(md), 0644); err != nil {
		t.Fatal(err)
	}

	src := `package demo

import (
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-provider-google/google/registry"
)

func init() {
	registry.Schema{
		Name:        "google_demo_item",
		ProductName: "demo",
		Type:        registry.SchemaTypeResource,
		Schema:      ResourceDemoItem(),
	}.Register()
}

func ResourceDemoItem() *schema.Resource {
	return &schema.Resource{
		Schema: map[string]*schema.Schema{
			"title": {
				Type:     schema.TypeString,
				Required: true,
			},
		},
	}
}
`
	if err := os.WriteFile(filepath.Join(svcDir, "resource_demo_item.go"), []byte(src), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. --check exits 1 when backfill diffs are pending.
	var out, errBuf bytes.Buffer
	code := runCLI([]string{"--docs-dir", docsDir, "--services-dir", servicesDir, "--check"}, &out, &errBuf)
	if code != 1 || !strings.Contains(errBuf.String(), "resource_demo_item.go") {
		t.Fatalf("expected exit code 1 from --check with pending diffs, got %d (stderr: %s)", code, errBuf.String())
	}

	// 2. --write exits 0 and writes global-sync backfill edits to disk.
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"--docs-dir", docsDir, "--services-dir", servicesDir, "--write"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit code 0 from --write, got %d (stderr: %s)", code, errBuf.String())
	}

	// 3. --check now exits 0!
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"--docs-dir", docsDir, "--services-dir", servicesDir, "--check"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit code 0 from --check after --write, got %d (stderr: %s)", code, errBuf.String())
	}

	// 4. Removed filtering/mode/optional flags, mutually exclusive --check+--write, and positional args exit 2.
	rejectedCases := []struct {
		name string
		args []string
	}{
		{name: "removed --service flag", args: []string{"--docs-dir", docsDir, "--services-dir", servicesDir, "--service", "demo"}},
		{name: "removed --resource flag", args: []string{"--docs-dir", docsDir, "--services-dir", servicesDir, "--resource", "google_demo_item"}},
		{name: "removed --mode flag", args: []string{"--docs-dir", docsDir, "--services-dir", servicesDir, "--mode", "sync"}},
		{name: "removed --include-iam flag", args: []string{"--docs-dir", docsDir, "--services-dir", servicesDir, "--include-iam=false"}},
		{name: "removed --include-resource-description flag", args: []string{"--docs-dir", docsDir, "--services-dir", servicesDir, "--include-resource-description=false"}},
		{name: "removed --report-json flag", args: []string{"--docs-dir", docsDir, "--services-dir", servicesDir, "--report-json", filepath.Join(tmp, "r.json")}},
		{name: "mutually exclusive --check and --write", args: []string{"--docs-dir", docsDir, "--services-dir", servicesDir, "--check", "--write"}},
		{name: "unexpected positional arg", args: []string{"--docs-dir", docsDir, "--services-dir", servicesDir, "extra"}},
	}
	for _, tc := range rejectedCases {
		t.Run(tc.name, func(t *testing.T) {
			out.Reset()
			errBuf.Reset()
			if got := runCLI(tc.args, &out, &errBuf); got != 2 {
				t.Fatalf("expected exit code 2 for %v, got %d (stderr: %s)", tc.args, got, errBuf.String())
			}
		})
	}
}
