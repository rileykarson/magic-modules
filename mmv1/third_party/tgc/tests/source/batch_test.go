// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"text/template"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

const (
	batchTemplatesDir = "../testdata/templates"
	// Cap plain batch root directories at 2 (plus 1 random batch) to minimize
	// 185MB google-beta provider startup overhead on 4-vCPU CI runners and
	// avoid spawning dozens of tiny Terraform processes on high-core machines.
	maxPlainBatches = 2
)

var (
	batchPlannerOnce   sync.Once
	globalBatchPlanner *batchPlanner

	batchDirsMu sync.Mutex
	batchDirs   = map[string]struct{}{}
)

func TestMain(m *testing.M) {
	os.Exit(runTestsWithBatchCleanup(m))
}

func runTestsWithBatchCleanup(m *testing.M) int {
	defer cleanupBatchDirs()
	return m.Run()
}

func registerBatchDir(dir string) {
	batchDirsMu.Lock()
	batchDirs[dir] = struct{}{}
	batchDirsMu.Unlock()
}

func removeBatchDir(dir string) {
	_ = os.RemoveAll(dir)
	batchDirsMu.Lock()
	delete(batchDirs, dir)
	batchDirsMu.Unlock()
}

func cleanupBatchDirs() {
	batchDirsMu.Lock()
	dirs := make([]string, 0, len(batchDirs))
	for dir := range batchDirs {
		dirs = append(dirs, dir)
	}
	batchDirs = map[string]struct{}{}
	batchDirsMu.Unlock()

	for _, dir := range dirs {
		_ = os.RemoveAll(dir)
	}
}

type batchPlanner struct {
	entries map[string]*batchFixture
}

type batchFixture struct {
	name           string
	renderedTF     []byte
	childTF        []byte
	usesGoogle     bool
	usesGoogleBeta bool
	usesRandom     bool
	batch          *batchGroup
}

type batchGroup struct {
	id        string
	hasRandom bool
	members   []*batchFixture

	once  sync.Once
	plans map[string][]byte
	err   error
}

func getBatchPlanner() *batchPlanner {
	batchPlannerOnce.Do(func() {
		globalBatchPlanner = buildBatchPlanner(batchTemplatesDir, runtime.GOMAXPROCS(0))
	})
	return globalBatchPlanner
}

func buildBatchPlanner(templatesDir string, maxProcs int) *batchPlanner {
	planner := &batchPlanner{
		entries: map[string]*batchFixture{},
	}

	matches, err := filepath.Glob(filepath.Join(templatesDir, "*.tf"))
	if err != nil {
		return planner
	}
	sort.Strings(matches)

	var plainFixtures []*batchFixture
	var randomFixtures []*batchFixture

	for _, path := range matches {
		name := strings.TrimSuffix(filepath.Base(path), ".tf")
		if _, err := os.Stat(filepath.Join(templatesDir, name+".tfstate")); err == nil {
			continue
		}
		renderedTF, err := renderFixtureTemplate(path)
		if err != nil {
			continue
		}
		fixture, ok := inspectBatchFixture(name, renderedTF)
		if !ok {
			continue
		}
		if fixture.usesRandom {
			randomFixtures = append(randomFixtures, fixture)
		} else {
			plainFixtures = append(plainFixtures, fixture)
		}
	}

	if len(randomFixtures) > 0 {
		group := &batchGroup{
			id:        "random",
			hasRandom: true,
			members:   randomFixtures,
		}
		for _, f := range randomFixtures {
			f.batch = group
			planner.entries[f.name] = f
		}
	}

	numPlain := plainBatchCount(len(plainFixtures), maxProcs)
	for i, chunk := range partitionBatchFixtures(plainFixtures, numPlain) {
		group := &batchGroup{
			id:      fmt.Sprintf("plain-%d", i+1),
			members: chunk,
		}
		for _, f := range chunk {
			f.batch = group
			planner.entries[f.name] = f
		}
	}

	return planner
}

func plainBatchCount(fixtureCount, maxProcs int) int {
	if fixtureCount <= 0 {
		return 0
	}
	n := maxProcs
	if n < 1 {
		n = 1
	}
	if n > maxPlainBatches {
		n = maxPlainBatches
	}
	if fixtureCount < n {
		n = fixtureCount
	}
	return n
}

func partitionBatchFixtures(fixtures []*batchFixture, numBatches int) [][]*batchFixture {
	if len(fixtures) == 0 || numBatches <= 0 {
		return nil
	}
	if numBatches > len(fixtures) {
		numBatches = len(fixtures)
	}
	chunks := make([][]*batchFixture, 0, numBatches)
	base := len(fixtures) / numBatches
	rem := len(fixtures) % numBatches
	start := 0
	for i := 0; i < numBatches; i++ {
		size := base
		if i < rem {
			size++
		}
		chunks = append(chunks, fixtures[start:start+size])
		start += size
	}
	return chunks
}

func renderFixtureTemplate(path string) ([]byte, error) {
	funcMap := template.FuncMap{
		"pastLastSlash": func(s string) string {
			split := strings.Split(s, "/")
			return split[len(split)-1]
		},
	}
	tmpl, err := template.New(filepath.Base(path)).Funcs(funcMap).ParseFiles(path)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// inspectBatchFixture verifies whether a rendered fixture .tf file can safely
// execute as a child module inside a shared batch Terraform root configuration
// and strips standard provider blocks so all child modules share the batch root's
// single provider process.
func inspectBatchFixture(name string, renderedTF []byte) (*batchFixture, bool) {
	if !hclsyntax.ValidIdentifier(name) {
		return nil, false
	}

	file, diags := hclsyntax.ParseConfig(renderedTF, name+".tf", hcl.Pos{Line: 1, Column: 1})
	if diags.HasErrors() || file == nil {
		return nil, false
	}
	body, ok := file.Body.(*hclsyntax.Body)
	if !ok || len(body.Attributes) > 0 {
		return nil, false
	}

	// Reject any path.* traversal (path.root, path.cwd, path.module) because
	// moving a fixture into a child module changes relative path semantics.
	hasPathRef := false
	_ = hclsyntax.VisitAll(body, func(node hclsyntax.Node) hcl.Diagnostics {
		if st, ok := node.(*hclsyntax.ScopeTraversalExpr); ok && st.Traversal.RootName() == "path" {
			hasPathRef = true
		}
		return nil
	})
	if hasPathRef {
		return nil, false
	}

	declaredGoogle := map[string]bool{}
	usedGoogle := map[string]bool{}
	usesRandom := false

	for _, block := range body.Blocks {
		switch block.Type {
		case "terraform":
			if len(block.Labels) != 0 || len(block.Body.Attributes) != 0 {
				return nil, false
			}
			for _, nested := range block.Body.Blocks {
				if nested.Type != "required_providers" || len(nested.Labels) != 0 || len(nested.Body.Blocks) != 0 {
					return nil, false
				}
				for localName, attr := range nested.Body.Attributes {
					val, vDiags := attr.Expr.Value(nil)
					if vDiags.HasErrors() || !val.IsKnown() || val.IsNull() || !val.Type().IsObjectType() {
						return nil, false
					}
					attrTypes := val.Type().AttributeTypes()
					switch localName {
					case "google", "google-beta":
						for k := range attrTypes {
							if k != "source" && k != "version" {
								return nil, false
							}
						}
						if _, hasSource := attrTypes["source"]; !hasSource {
							return nil, false
						}
						src := val.GetAttr("source")
						if !src.IsKnown() || src.IsNull() || src.Type() != cty.String || src.AsString() != "hashicorp/google-beta" {
							return nil, false
						}
						declaredGoogle[localName] = true
					case "random":
						for k := range attrTypes {
							if k != "source" {
								return nil, false
							}
						}
						if _, hasSource := attrTypes["source"]; hasSource {
							src := val.GetAttr("source")
							if !src.IsKnown() || src.IsNull() || src.Type() != cty.String {
								return nil, false
							}
							if src.AsString() != "" && src.AsString() != "hashicorp/random" {
								return nil, false
							}
						}
						usesRandom = true
					default:
						return nil, false
					}
				}
			}

		case "provider":
			if len(block.Labels) != 1 || len(block.Body.Blocks) != 0 {
				return nil, false
			}
			pName := block.Labels[0]
			if pName != "google" && pName != "google-beta" {
				return nil, false
			}
			for attrName, attr := range block.Body.Attributes {
				val, vDiags := attr.Expr.Value(nil)
				if vDiags.HasErrors() || !val.IsKnown() || val.IsNull() || val.Type() != cty.String {
					return nil, false
				}
				switch attrName {
				case "credentials":
					if val.AsString() != data.Provider["credentials"] {
						return nil, false
					}
				case "project":
					if val.AsString() != data.Provider["project"] {
						return nil, false
					}
				default:
					return nil, false
				}
			}
			usedGoogle[pName] = true

		case "resource", "data":
			if len(block.Labels) != 2 {
				return nil, false
			}
			resType := block.Labels[0]
			isGoogle := strings.HasPrefix(resType, "google_")
			isRandom := strings.HasPrefix(resType, "random_")
			if !isGoogle && !isRandom {
				return nil, false
			}
			if isRandom {
				usesRandom = true
			}
			if providerAttr, hasProvider := block.Body.Attributes["provider"]; hasProvider {
				st, ok := providerAttr.Expr.(*hclsyntax.ScopeTraversalExpr)
				if !ok || len(st.Traversal) != 1 {
					return nil, false
				}
				pName := st.Traversal.RootName()
				if isGoogle {
					if pName != "google" && pName != "google-beta" {
						return nil, false
					}
					usedGoogle[pName] = true
				} else if pName != "random" {
					return nil, false
				}
			} else if isGoogle {
				usedGoogle["google"] = true
			}

		case "locals":
			if len(block.Labels) != 0 || len(block.Body.Blocks) != 0 {
				return nil, false
			}

		default:
			return nil, false
		}
	}

	// An undeclared "google" local name defaults to hashicorp/google, so require
	// an explicit required_providers entry mapping it to hashicorp/google-beta.
	// By contrast, an undeclared "google-beta" implicitly resolves to hashicorp/google-beta.
	if usedGoogle["google"] && !declaredGoogle["google"] {
		return nil, false
	}

	childTF, ok := stripProviderBlocks(name, renderedTF)
	if !ok {
		return nil, false
	}

	return &batchFixture{
		name:           name,
		renderedTF:     renderedTF,
		childTF:        childTF,
		usesGoogle:     declaredGoogle["google"] || usedGoogle["google"],
		usesGoogleBeta: declaredGoogle["google-beta"] || usedGoogle["google-beta"],
		usesRandom:     usesRandom,
	}, true
}

func stripProviderBlocks(name string, renderedTF []byte) ([]byte, bool) {
	writeFile, diags := hclwrite.ParseConfig(renderedTF, name+".tf", hcl.Pos{Line: 1, Column: 1})
	if diags.HasErrors() || writeFile == nil {
		return nil, false
	}
	var toRemove []*hclwrite.Block
	for _, b := range writeFile.Body().Blocks() {
		if b.Type() == "provider" {
			toRemove = append(toRemove, b)
		}
	}
	for _, b := range toRemove {
		writeFile.Body().RemoveBlock(b)
	}
	return writeFile.Bytes(), true
}

func (g *batchGroup) planFor(name string) ([]byte, bool, error) {
	ran := false
	g.once.Do(func() {
		ran = true
		g.execute()
	})
	if g.err != nil {
		return nil, ran, g.err
	}
	plan, ok := g.plans[name]
	if !ok {
		return nil, ran, fmt.Errorf("missing split plan for fixture %q in batch %s", name, g.id)
	}
	return plan, ran, nil
}

func (g *batchGroup) execute() {
	rootDir, err := os.MkdirTemp(tmpDir, "terraform-batch-"+g.id+"-")
	if err != nil {
		g.err = fmt.Errorf("creating batch temp dir: %w", err)
		return
	}
	registerBatchDir(rootDir)
	defer removeBatchDir(rootDir)

	mainTF := renderBatchRootConfig(g.hasRandom, g.members)
	if err := os.WriteFile(filepath.Join(rootDir, "main.tf"), mainTF, 0644); err != nil {
		g.err = fmt.Errorf("writing batch main.tf: %w", err)
		return
	}

	memberNames := make([]string, 0, len(g.members))
	for _, f := range g.members {
		memberNames = append(memberNames, f.name)
		modDir := filepath.Join(rootDir, "modules", f.name)
		if err := os.MkdirAll(modDir, 0755); err != nil {
			g.err = fmt.Errorf("creating module dir for %s: %w", f.name, err)
			return
		}
		if err := os.WriteFile(filepath.Join(modDir, f.name+".tf"), f.childTF, 0644); err != nil {
			g.err = fmt.Errorf("writing module tf for %s: %w", f.name, err)
			return
		}
	}

	if _, err := execTerraformBatch(rootDir, "init", "-input=false"); err != nil {
		g.err = err
		return
	}
	if _, err := execTerraformBatch(rootDir, "plan", "-input=false", "-refresh=false", "-out", "batch.tfplan"); err != nil {
		g.err = err
		return
	}
	payload, err := execTerraformBatch(rootDir, "show", "--json", "batch.tfplan")
	if err != nil {
		g.err = err
		return
	}

	plans, err := splitBatchPlan(payload, memberNames)
	if err != nil {
		g.err = err
		return
	}
	g.plans = plans
}

func renderBatchRootConfig(hasRandom bool, members []*batchFixture) []byte {
	f := hclwrite.NewEmptyFile()
	rootBody := f.Body()

	tfBlock := rootBody.AppendNewBlock("terraform", nil)
	reqBlock := tfBlock.Body().AppendNewBlock("required_providers", nil)
	reqBlock.Body().SetAttributeValue("google", cty.ObjectVal(map[string]cty.Value{
		"source": cty.StringVal("hashicorp/google-beta"),
	}))
	if hasRandom {
		reqBlock.Body().SetAttributeValue("random", cty.ObjectVal(map[string]cty.Value{
			"source": cty.StringVal("hashicorp/random"),
		}))
	}

	rootBody.AppendNewline()
	providerBlock := rootBody.AppendNewBlock("provider", []string{"google"})
	if creds := data.Provider["credentials"]; creds != "" {
		providerBlock.Body().SetAttributeValue("credentials", cty.StringVal(creds))
	}

	for _, m := range members {
		rootBody.AppendNewline()
		modBlock := rootBody.AppendNewBlock("module", []string{m.name})
		modBlock.Body().SetAttributeValue("source", cty.StringVal("./modules/"+m.name))
		if m.usesGoogleBeta {
			var entries []hclwrite.ObjectAttrTokens
			if m.usesGoogle {
				entries = append(entries, hclwrite.ObjectAttrTokens{
					Name:  hclwrite.TokensForIdentifier("google"),
					Value: hclwrite.TokensForTraversal(hcl.Traversal{hcl.TraverseRoot{Name: "google"}}),
				})
			}
			entries = append(entries, hclwrite.ObjectAttrTokens{
				Name:  hclwrite.TokensForIdentifier("google-beta"),
				Value: hclwrite.TokensForTraversal(hcl.Traversal{hcl.TraverseRoot{Name: "google"}}),
			})
			if m.usesRandom {
				entries = append(entries, hclwrite.ObjectAttrTokens{
					Name:  hclwrite.TokensForIdentifier("random"),
					Value: hclwrite.TokensForTraversal(hcl.Traversal{hcl.TraverseRoot{Name: "random"}}),
				})
			}
			modBlock.Body().SetAttributeRaw("providers", hclwrite.TokensForObject(entries))
		}
	}

	return f.Bytes()
}

func execTerraformBatch(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("terraform", args...)
	cmd.Env = terraformEnv(dir)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("running %s: %w\nstderr=%s\nstdout=%s", cmdToString(cmd), err, stderr.String(), stdout.String())
	}
	return stdout.Bytes(), nil
}

func splitBatchPlan(payload []byte, members []string) (map[string][]byte, error) {
	var batchPlan tfjson.Plan
	batchPlan.UseJSONNumber(true)
	if err := batchPlan.UnmarshalJSON(payload); err != nil {
		return nil, fmt.Errorf("unmarshaling batch plan: %w", err)
	}

	grouped := make(map[string][]*tfjson.ResourceChange, len(members))
	for _, name := range members {
		grouped[name] = []*tfjson.ResourceChange{}
	}

	for _, rc := range batchPlan.ResourceChanges {
		if rc == nil {
			continue
		}
		moduleName, ok := extractBatchModuleName(rc.ModuleAddress)
		if !ok {
			return nil, fmt.Errorf("unexpected resource change outside batch module: address=%q module_address=%q", rc.Address, rc.ModuleAddress)
		}
		if _, known := grouped[moduleName]; !known {
			return nil, fmt.Errorf("unexpected batch module %q in resource change %q", moduleName, rc.Address)
		}

		prefix := "module." + moduleName
		if !strings.HasPrefix(rc.Address, prefix+".") {
			return nil, fmt.Errorf("resource change address %q does not start with %q", rc.Address, prefix+".")
		}

		cloned := *rc
		cloned.Address = strings.TrimPrefix(cloned.Address, prefix+".")
		if cloned.PreviousAddress != "" {
			cloned.PreviousAddress = strings.TrimPrefix(cloned.PreviousAddress, prefix+".")
		}
		if cloned.ModuleAddress == prefix {
			cloned.ModuleAddress = ""
		} else {
			cloned.ModuleAddress = strings.TrimPrefix(cloned.ModuleAddress, prefix+".")
		}
		grouped[moduleName] = append(grouped[moduleName], &cloned)
	}

	plans := make(map[string][]byte, len(members))
	for _, name := range members {
		subPlan := tfjson.Plan{
			FormatVersion:    batchPlan.FormatVersion,
			TerraformVersion: batchPlan.TerraformVersion,
			ResourceChanges:  grouped[name],
		}
		encoded, err := json.Marshal(subPlan)
		if err != nil {
			return nil, fmt.Errorf("marshaling split plan for %s: %w", name, err)
		}
		plans[name] = encoded
	}
	return plans, nil
}

func extractBatchModuleName(moduleAddress string) (string, bool) {
	if !strings.HasPrefix(moduleAddress, "module.") {
		return "", false
	}
	rest := strings.TrimPrefix(moduleAddress, "module.")
	name, _, _ := strings.Cut(rest, ".")
	if name == "" {
		return "", false
	}
	return name, true
}

func dirHasUnexpectedTerraformInputs(dir, name string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return true
	}
	expectedTF := name + ".tf"
	for _, entry := range entries {
		en := entry.Name()
		if en == expectedTF {
			continue
		}
		if en == "terraform.tfstate" ||
			strings.HasSuffix(en, ".tf") ||
			strings.HasSuffix(en, ".tf.json") ||
			strings.HasSuffix(en, ".tfvars") ||
			strings.HasSuffix(en, ".tfvars.json") {
			return true
		}
	}
	return false
}

func tryBatchedTerraformWorkflow(t *testing.T, dir, name string, tfBytes []byte) bool {
	t.Helper()
	// Batching requires dev_overrides (TF_CLI_CONFIG_FILE) so Terraform ignores
	// incompatible google-beta version constraints across child modules.
	if os.Getenv("TF_CLI_CONFIG_FILE") == "" {
		return false
	}
	if dirHasUnexpectedTerraformInputs(dir, name) {
		return false
	}
	entry, ok := getBatchPlanner().entries[name]
	if !ok {
		return false
	}
	if !bytes.Equal(tfBytes, entry.renderedTF) {
		return false
	}
	planJSON, ran, err := entry.batch.planFor(name)
	if err != nil {
		t.Logf("batched terraform plan (%s) failed, falling back to per-fixture workflow for %s: %v", entry.batch.id, name, err)
		return false
	}
	if ran {
		t.Logf("executed terraform batch %s (%d fixtures)", entry.batch.id, len(entry.batch.members))
	}
	saveFile(t, dir, name+".tfplan.json", planJSON)
	return true
}

func TestInspectBatchFixture(t *testing.T) {
	t.Parallel()

	stdHeader := `
terraform {
  required_providers {
    google = {
      source  = "hashicorp/google-beta"
      version = "~> 7.5.0"
    }
  }
}
`
	cases := []struct {
		name           string
		fixtureName    string
		tf             string
		wantOK         bool
		wantGoogle     bool
		wantGoogleBeta bool
		wantRandom     bool
	}{
		{
			name:        "plain google fixture",
			fixtureName: "example_compute_address",
			tf: stdHeader + `
provider "google" {
}
resource "google_compute_address" "default" {
  name = "test"
}
`,
			wantOK:     true,
			wantGoogle: true,
		},
		{
			name:        "google-beta fixture",
			fixtureName: "google_vmwareengine_cluster",
			tf: `
terraform {
  required_providers {
    google-beta = {
      source  = "hashicorp/google-beta"
      version = "~> 7.5.0"
    }
  }
}
resource "google_vmwareengine_cluster" "main" {
  provider = google-beta
  name     = "test"
}
`,
			wantOK:         true,
			wantGoogleBeta: true,
		},
		{
			name:        "implicit google-beta alongside declared google",
			fixtureName: "example_google_firebase_project",
			tf: stdHeader + `
provider "google" {
}
resource "google_firebase_project" "default" {
  provider = google-beta
  project  = "foobar"
}
`,
			wantOK:         true,
			wantGoogle:     true,
			wantGoogleBeta: true,
		},
		{
			name:        "random fixture",
			fixtureName: "example_random_bucket",
			tf: stdHeader + `
resource "random_string" "suffix" {
  length = 4
}
resource "google_storage_bucket" "b" {
  name = random_string.suffix.result
}
`,
			wantOK:     true,
			wantGoogle: true,
			wantRandom: true,
		},
		{
			name:        "custom provider attribute rejected",
			fixtureName: "example_custom_region",
			tf: stdHeader + `
provider "google" {
  region = "us-east1"
}
resource "google_compute_address" "default" {
  name = "test"
}
`,
			wantOK: false,
		},
		{
			name:        "aliased provider rejected",
			fixtureName: "example_aliased",
			tf: stdHeader + `
resource "google_compute_address" "default" {
  provider = google.west
  name     = "test"
}
`,
			wantOK: false,
		},
		{
			name:        "variable block rejected",
			fixtureName: "example_var",
			tf: stdHeader + `
variable "foo" {}
resource "google_compute_address" "default" {
  name = var.foo
}
`,
			wantOK: false,
		},
		{
			name:        "module block rejected",
			fixtureName: "example_mod",
			tf: stdHeader + `
module "child" {
  source = "./child"
}
`,
			wantOK: false,
		},
		{
			name:        "moved block rejected",
			fixtureName: "example_moved",
			tf: stdHeader + `
moved {
  from = google_compute_address.a
  to   = google_compute_address.b
}
`,
			wantOK: false,
		},
		{
			name:        "path.root reference rejected",
			fixtureName: "example_path_root",
			tf: stdHeader + `
resource "google_storage_bucket" "b" {
  name = "${path.root}/foo"
}
`,
			wantOK: false,
		},
		{
			name:        "path.cwd reference rejected",
			fixtureName: "example_path_cwd",
			tf: stdHeader + `
resource "google_storage_bucket" "b" {
  name = path.cwd
}
`,
			wantOK: false,
		},
		{
			name:        "non-google provider rejected",
			fixtureName: "example_null",
			tf: stdHeader + `
resource "null_resource" "test" {}
`,
			wantOK: false,
		},
		{
			name:        "invalid HCL rejected",
			fixtureName: "example_broken",
			tf:          `resource "google_compute_address" {`,
			wantOK:      false,
		},
		{
			name:        "undeclared google provider rejected",
			fixtureName: "example_no_req_providers",
			tf: `
resource "google_compute_address" "default" {
  name = "test"
}
`,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := inspectBatchFixture(tc.fixtureName, []byte(tc.tf))
			if ok != tc.wantOK {
				t.Fatalf("inspectBatchFixture(%s) ok = %v, want %v", tc.fixtureName, ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if got.usesGoogle != tc.wantGoogle || got.usesGoogleBeta != tc.wantGoogleBeta || got.usesRandom != tc.wantRandom {
				t.Fatalf("flags = (google=%v, googleBeta=%v, random=%v), want (%v, %v, %v)",
					got.usesGoogle, got.usesGoogleBeta, got.usesRandom,
					tc.wantGoogle, tc.wantGoogleBeta, tc.wantRandom)
			}
			if bytes.Contains(got.childTF, []byte(`provider "google"`)) {
				t.Fatalf("expected provider block to be stripped from childTF:\n%s", string(got.childTF))
			}
		})
	}
}

func TestSplitBatchPlan(t *testing.T) {
	t.Parallel()

	raw := `{
		"format_version": "1.2",
		"terraform_version": "1.14.3",
		"resource_changes": [
			{
				"address": "module.fix_a.google_compute_address.default",
				"previous_address": "module.fix_a.google_compute_address.old",
				"module_address": "module.fix_a",
				"mode": "managed",
				"type": "google_compute_address",
				"name": "default",
				"change": {
					"actions": ["create"],
					"before": null,
					"after": {"id": 9007199254740993}
				}
			},
			{
				"address": "module.fix_a.module.nested.google_storage_bucket.b",
				"module_address": "module.fix_a.module.nested",
				"mode": "managed",
				"type": "google_storage_bucket",
				"name": "b",
				"change": {
					"actions": ["create"],
					"before": null,
					"after": {"name": "b"}
				}
			}
		]
	}`

	plans, err := splitBatchPlan([]byte(raw), []string{"fix_a", "fix_empty"})
	if err != nil {
		t.Fatalf("splitBatchPlan failed: %v", err)
	}

	var planA tfjson.Plan
	planA.UseJSONNumber(true)
	if err := planA.UnmarshalJSON(plans["fix_a"]); err != nil {
		t.Fatalf("unmarshaling fix_a plan: %v", err)
	}
	if len(planA.ResourceChanges) != 2 {
		t.Fatalf("len(fix_a.ResourceChanges) = %d, want 2", len(planA.ResourceChanges))
	}
	rc0 := planA.ResourceChanges[0]
	if rc0.Address != "google_compute_address.default" || rc0.PreviousAddress != "google_compute_address.old" || rc0.ModuleAddress != "" {
		t.Fatalf("unexpected rewritten rc0: address=%q prev=%q mod=%q", rc0.Address, rc0.PreviousAddress, rc0.ModuleAddress)
	}
	afterMap, _ := rc0.Change.After.(map[string]interface{})
	if gotID := fmt.Sprint(afterMap["id"]); gotID != "9007199254740993" {
		t.Fatalf("large integer precision lost: got %q, want 9007199254740993", gotID)
	}
	rc1 := planA.ResourceChanges[1]
	if rc1.Address != "module.nested.google_storage_bucket.b" || rc1.ModuleAddress != "module.nested" {
		t.Fatalf("unexpected rewritten rc1: address=%q mod=%q", rc1.Address, rc1.ModuleAddress)
	}

	var planEmpty tfjson.Plan
	if err := planEmpty.UnmarshalJSON(plans["fix_empty"]); err != nil {
		t.Fatalf("unmarshaling fix_empty plan: %v", err)
	}
	if len(planEmpty.ResourceChanges) != 0 {
		t.Fatalf("len(fix_empty.ResourceChanges) = %d, want 0", len(planEmpty.ResourceChanges))
	}
}

func TestPartitionBatchFixtures(t *testing.T) {
	t.Parallel()

	fixtures := make([]*batchFixture, 10)
	for i := range fixtures {
		fixtures[i] = &batchFixture{name: fmt.Sprintf("f%02d", i)}
	}
	chunks := partitionBatchFixtures(fixtures, 3)
	if len(chunks) != 3 {
		t.Fatalf("len(chunks) = %d, want 3", len(chunks))
	}
	if len(chunks[0]) != 4 || len(chunks[1]) != 3 || len(chunks[2]) != 3 {
		t.Fatalf("chunk sizes = [%d, %d, %d], want [4, 3, 3]", len(chunks[0]), len(chunks[1]), len(chunks[2]))
	}
	if got := plainBatchCount(157, 64); got != maxPlainBatches {
		t.Fatalf("plainBatchCount(157, 64) = %d, want %d", got, maxPlainBatches)
	}
	if got := plainBatchCount(157, 1); got != 1 {
		t.Fatalf("plainBatchCount(157, 1) = %d, want 1", got)
	}
}
