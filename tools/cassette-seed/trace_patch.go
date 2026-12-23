package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	traceHelperFileName = "vcr_identity_trace.go"
	tracePatchMarker    = "wrapVcrTestForIdentityTrace"
)

type patchReplacement struct {
	name string
	old  string
	new  string
}

var vcrUtilsReplacements = []patchReplacement{
	{
		name: "VcrTest hook",
		old:  "\tc.Steps = steps\n\n\tresource.Test(t, c)\n",
		new:  "\tc.Steps = steps\n\tc = wrapVcrTestForIdentityTrace(t, c)\n\n\tresource.Test(t, c)\n",
	},
	{
		name: "HandleVCRConfiguration hook",
		old:  "\t// Defines how VCR will match requests to responses.\n\trec.SetMatcher(NewVcrMatcherFunc(ctx))\n\n\treturn pollInterval, sleepUnit, rec, diags\n",
		new: "\t// Defines how VCR will match requests to responses.\n" +
			"\tmatcher := NewVcrMatcherFunc(ctx)\n" +
			"\trec.SetMatcher(matcher)\n\n" +
			"\trt, err := wrapRoundTripperForIdentityTrace(testName, path, vcrMode, rec, matcher)\n" +
			"\tif err != nil {\n" +
			"\t\tdiags.AddError(\"error initializing VCR identity tracer\", err.Error())\n" +
			"\t\treturn pollInterval, sleepUnit, rndTripper, diags\n" +
			"\t}\n\n" +
			"\treturn pollInterval, sleepUnit, rt, diags\n",
	},
}

func runTracePatch(args []string) error {
	fs := flag.NewFlagSet("trace-patch", flag.ContinueOnError)
	providerDir := fs.String("provider-dir", "", "Path to downstream provider worktree (e.g. .../terraform-provider-google-beta) (required)")
	revert := fs.Bool("revert", false, "Revert the local trace hook cleanly via git checkout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("trace-patch: unexpected positional args: %v", fs.Args())
	}
	if *providerDir == "" {
		return fmt.Errorf("trace-patch: --provider-dir is required")
	}

	absDir, err := filepath.Abs(*providerDir)
	if err != nil {
		return err
	}
	// Safety guard: refuse to patch the shared primary downstream checkouts.
	if err := refusePrimaryCheckout(absDir); err != nil {
		return err
	}

	acctestRel, err := locateAcctestDir(absDir)
	if err != nil {
		return err
	}
	acctestDir := filepath.Join(absDir, acctestRel)
	vcrUtilsPath := filepath.Join(acctestDir, "vcr_utils.go")
	helperPath := filepath.Join(acctestDir, traceHelperFileName)

	if *revert {
		return revertTracePatch(absDir, acctestRel, helperPath)
	}
	return applyTracePatch(vcrUtilsPath, helperPath)
}

func refusePrimaryCheckout(absDir string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	primaryDirs := []string{
		filepath.Join(home, "magic-modules"),
		filepath.Join(home, "go", "src", "github.com", "hashicorp", "terraform-provider-google"),
		filepath.Join(home, "go", "src", "github.com", "hashicorp", "terraform-provider-google-beta"),
	}
	cleanDir := filepath.Clean(absDir)
	for _, p := range primaryDirs {
		if cleanDir == filepath.Clean(p) {
			return fmt.Errorf("refusing to modify primary checkout %s; use an isolated git worktree", absDir)
		}
	}
	return nil
}

func locateAcctestDir(providerDir string) (string, error) {
	candidates := []string{
		filepath.Join("google-beta", "acctest"),
		filepath.Join("google", "acctest"),
	}
	for _, rel := range candidates {
		p := filepath.Join(providerDir, rel, "vcr_utils.go")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return rel, nil
		}
	}
	return "", fmt.Errorf("could not find google-beta/acctest/vcr_utils.go or google/acctest/vcr_utils.go under %s", providerDir)
}

func applyTracePatch(vcrUtilsPath, helperPath string) error {
	origBytes, err := os.ReadFile(vcrUtilsPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", vcrUtilsPath, err)
	}
	src := string(origBytes)

	alreadyPatched := true
	for _, rep := range vcrUtilsReplacements {
		if !strings.Contains(src, rep.new) {
			alreadyPatched = false
			break
		}
	}
	if alreadyPatched {
		// Refresh helper file in case cassette-seed was updated.
		if err := writeFileAtomic(helperPath, []byte(vcrIdentityTraceGoSource), 0o644); err != nil {
			return err
		}
		fmt.Printf("OK trace-patch already applied at %s (helper refreshed)\n", filepath.Dir(vcrUtilsPath))
		return nil
	}

	if strings.Contains(src, tracePatchMarker) || strings.Contains(src, "wrapRoundTripperForIdentityTrace") {
		return fmt.Errorf("%s appears partially patched; run with --revert first", vcrUtilsPath)
	}

	patched := src
	for _, rep := range vcrUtilsReplacements {
		count := strings.Count(patched, rep.old)
		if count != 1 {
			return fmt.Errorf("cannot apply %s to %s: expected 1 anchor match, found %d", rep.name, vcrUtilsPath, count)
		}
		patched = strings.Replace(patched, rep.old, rep.new, 1)
	}

	if err := writeFileAtomic(helperPath, []byte(vcrIdentityTraceGoSource), 0o644); err != nil {
		return err
	}
	if err := writeFileAtomic(vcrUtilsPath, []byte(patched), 0o644); err != nil {
		_ = os.Remove(helperPath)
		return err
	}

	fmt.Printf("OK trace-patch applied to %s\n", filepath.Dir(vcrUtilsPath))
	return nil
}

func revertTracePatch(providerDir, acctestRel, helperPath string) error {
	if err := os.Remove(helperPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", helperPath, err)
	}
	vcrUtilsRel := filepath.Join(acctestRel, "vcr_utils.go")
	cmd := exec.Command("git", "-C", providerDir, "checkout", "--", vcrUtilsRel)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git checkout -- %s failed: %w\n%s", vcrUtilsRel, err, strings.TrimSpace(out.String()))
	}
	fmt.Printf("OK trace-patch reverted in %s\n", filepath.Join(providerDir, acctestRel))
	return nil
}

const vcrIdentityTraceGoSource = `// Code injected locally by cassette-seed trace-patch. DO NOT COMMIT.
package acctest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/dnaeon/go-vcr/cassette"
	"github.com/dnaeon/go-vcr/recorder"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const vcrIdentityTraceDirEnv = "VCR_IDENTITY_TRACE_DIR"

type vcrIdentityTracePayload struct {
	TestName       string ` + "`json:\"test_name\"`" + `
	CloneIndices   []int  ` + "`json:\"clone_indices\"`" + `
	TotalExtraGETs int    ` + "`json:\"total_extra_gets\"`" + `
}

type vcrIdentityTraceState struct {
	mu                   sync.Mutex
	t                    *testing.T
	testName             string
	traceDir             string
	inIdentityImportStep bool
	cassetteLoaded       bool
	interactions         []*cassette.Interaction
	used                 []bool
	last200GET           map[string]int
	cloneIndices         []int
	matcher              cassette.Matcher
	base                 http.RoundTripper
}

var (
	vcrIdentityTracesLock sync.Mutex
	vcrIdentityTraces     = make(map[string]*vcrIdentityTraceState)
)

func getOrCreateVcrIdentityTraceState(testName, traceDir string) *vcrIdentityTraceState {
	vcrIdentityTracesLock.Lock()
	defer vcrIdentityTracesLock.Unlock()
	if s, ok := vcrIdentityTraces[testName]; ok {
		return s
	}
	s := &vcrIdentityTraceState{
		testName:     testName,
		traceDir:     traceDir,
		last200GET:   make(map[string]int),
		cloneIndices: make([]int, 0),
	}
	vcrIdentityTraces[testName] = s
	return s
}

func (s *vcrIdentityTraceState) setInIdentityImportStep(v bool) {
	s.mu.Lock()
	s.inIdentityImportStep = v
	s.mu.Unlock()
}

type vcrIdentityTraceClearPlanCheck struct {
	state *vcrIdentityTraceState
}

func (c vcrIdentityTraceClearPlanCheck) CheckPlan(_ context.Context, _ plancheck.CheckPlanRequest, _ *plancheck.CheckPlanResponse) {
	c.state.setInIdentityImportStep(false)
}

func wrapVcrTestForIdentityTrace(t *testing.T, c resource.TestCase) resource.TestCase {
	traceDir := os.Getenv(vcrIdentityTraceDirEnv)
	if traceDir == "" || !IsVcrReplaying() {
		return c
	}

	testName := t.Name()
	state := getOrCreateVcrIdentityTraceState(testName, traceDir)
	state.mu.Lock()
	state.t = t
	state.traceDir = traceDir
	state.inIdentityImportStep = false
	state.mu.Unlock()

	t.Cleanup(func() {
		state.mu.Lock()
		state.inIdentityImportStep = false
		loaded := state.cassetteLoaded
		indices := append([]int(nil), state.cloneIndices...)
		dir := state.traceDir
		state.mu.Unlock()

		vcrIdentityTracesLock.Lock()
		if vcrIdentityTraces[testName] == state {
			delete(vcrIdentityTraces, testName)
		}
		vcrIdentityTracesLock.Unlock()

		if t.Failed() || t.Skipped() || !loaded {
			return
		}
		if indices == nil {
			indices = make([]int, 0)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Errorf("cassette-seed trace: mkdir %s: %v", dir, err)
			return
		}
		payload := vcrIdentityTracePayload{
			TestName:       testName,
			CloneIndices:   indices,
			TotalExtraGETs: len(indices),
		}
		data, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			t.Errorf("cassette-seed trace: marshal: %v", err)
			return
		}
		data = append(data, '\n')
		outPath := filepath.Join(dir, fmt.Sprintf("%s.trace.json", vcrFileName(testName)))
		if err := os.WriteFile(outPath, data, 0o644); err != nil {
			t.Errorf("cassette-seed trace: write %s: %v", outPath, err)
		}
	})

	wrappedSteps := make([]resource.TestStep, len(c.Steps))
	for i, s := range c.Steps {
		isIdentityImport := s.ImportState && s.ImportStateKind == resource.ImportBlockWithResourceIdentity
		origPreConfig := s.PreConfig
		if isIdentityImport {
			s.PreConfig = func() {
				// Keep tracing off during any user PreConfig setup, then enable right before ImportState executes.
				state.setInIdentityImportStep(false)
				if origPreConfig != nil {
					origPreConfig()
				}
				state.setInIdentityImportStep(true)
			}
			if origSkipFunc := s.SkipFunc; origSkipFunc != nil {
				s.SkipFunc = func() (bool, error) {
					skip, err := origSkipFunc()
					if skip || err != nil {
						state.setInIdentityImportStep(false)
					}
					return skip, err
				}
			}
			// Clear immediately after terraform plan + saved-plan show complete inside testImportBlock,
			// BEFORE runNewTest's deferred post-test destroy (wd.Destroy / CheckDestroy) runs.
			s.ImportPlanChecks.PreApply = append(
				[]plancheck.PlanCheck{vcrIdentityTraceClearPlanCheck{state: state}},
				s.ImportPlanChecks.PreApply...,
			)
		} else {
			s.PreConfig = func() {
				state.setInIdentityImportStep(false)
				if origPreConfig != nil {
					origPreConfig()
				}
			}
		}
		wrappedSteps[i] = s
	}
	c.Steps = wrappedSteps

	origErrorCheck := c.ErrorCheck
	c.ErrorCheck = func(err error) error {
		state.setInIdentityImportStep(false)
		if origErrorCheck != nil {
			return origErrorCheck(err)
		}
		return err
	}

	if origCheckDestroy := c.CheckDestroy; origCheckDestroy != nil {
		c.CheckDestroy = func(s *terraform.State) error {
			state.setInIdentityImportStep(false)
			return origCheckDestroy(s)
		}
	}

	return c
}

type vcrIdentityTraceRoundTripper struct {
	state *vcrIdentityTraceState
}

func wrapRoundTripperForIdentityTrace(
	testName string,
	cassettePath string,
	vcrMode recorder.Mode,
	rec *recorder.Recorder,
	matcher cassette.Matcher,
) (http.RoundTripper, error) {
	traceDir := os.Getenv(vcrIdentityTraceDirEnv)
	if traceDir == "" || vcrMode != recorder.ModeReplaying {
		return rec, nil
	}
	// Guard against go-vcr's silent fallback to ModeRecording when the .yaml file is absent.
	if rec.Mode() != recorder.ModeReplaying {
		return nil, fmt.Errorf("VCR recorder for %s is not in REPLAYING mode (missing cassette %s.yaml?)", testName, cassettePath)
	}
	loaded, err := cassette.Load(cassettePath)
	if err != nil {
		return nil, fmt.Errorf("load cassette %s.yaml: %w", cassettePath, err)
	}

	state := getOrCreateVcrIdentityTraceState(testName, traceDir)
	state.mu.Lock()
	state.cassetteLoaded = true
	state.interactions = loaded.Interactions
	state.used = make([]bool, len(loaded.Interactions))
	state.matcher = matcher
	state.base = rec
	state.mu.Unlock()

	return &vcrIdentityTraceRoundTripper{state: state}, nil
}

func vcrIdentityRequestKey(req *http.Request) string {
	return stripStandardQueryParams(req.URL.String()) + "\x00" + req.Header.Get("X-Goog-Api-Version")
}

func (rt *vcrIdentityTraceRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}

	s := rt.state
	s.mu.Lock()
	defer s.mu.Unlock()

	inImport := s.inIdentityImportStep && (s.t == nil || !s.t.Failed())
	if inImport {
		if req.Method != http.MethodGet {
			return nil, fmt.Errorf("unexpected non-GET during ImportBlockWithResourceIdentity: %s %s", req.Method, req.URL.String())
		}
		key := vcrIdentityRequestKey(req)
		idx, ok := s.last200GET[key]
		if !ok {
			return nil, fmt.Errorf("no prior 200 OK GET to clone for %s (X-Goog-Api-Version=%q) during ImportBlockWithResourceIdentity", req.URL.String(), req.Header.Get("X-Goog-Api-Version"))
		}
		inter := s.interactions[idx]
		if inter.Request.Method != http.MethodGet || inter.Response.Code != http.StatusOK {
			return nil, fmt.Errorf("internal error: candidate clone index %d is %s %d, not 200 OK GET", idx, inter.Request.Method, inter.Response.Code)
		}
		if !s.matcher(req, inter.Request) {
			return nil, fmt.Errorf("prior 200 OK GET at index %d failed NewVcrMatcherFunc for %s", idx, req.URL.String())
		}
		s.cloneIndices = append(s.cloneIndices, idx)
		buf := bytes.NewBufferString(inter.Response.Body)
		return &http.Response{
			Status:        inter.Response.Status,
			StatusCode:    inter.Response.Code,
			Proto:         "HTTP/1.0",
			ProtoMajor:    1,
			ProtoMinor:    0,
			Request:       req,
			Header:        inter.Response.Headers.Clone(),
			Close:         true,
			ContentLength: int64(buf.Len()),
			Body:          io.NopCloser(buf),
		}, nil
	}

	// Non-identity step: mirror go-vcr's Cassette.GetInteraction to track exact 0-based index.
	matchedIdx := -1
	for i, inter := range s.interactions {
		if !s.used[i] && s.matcher(req, inter.Request) {
			matchedIdx = i
			break
		}
	}

	resp, err := s.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if matchedIdx < 0 {
		return nil, fmt.Errorf("vcr identity tracer desync: recorder matched %s %s but local tracker found no match", req.Method, req.URL.String())
	}
	if resp.StatusCode != s.interactions[matchedIdx].Response.Code {
		return nil, fmt.Errorf("vcr identity tracer desync: recorder returned %d for %s %s, tracker matched index %d with code %d",
			resp.StatusCode, req.Method, req.URL.String(), matchedIdx, s.interactions[matchedIdx].Response.Code)
	}
	s.used[matchedIdx] = true
	if req.Method == http.MethodGet {
		key := vcrIdentityRequestKey(req)
		if resp.StatusCode == http.StatusOK && s.interactions[matchedIdx].Request.Method == http.MethodGet {
			s.last200GET[key] = matchedIdx
		} else {
			// Invalidate prior 200 GET for this key so we never insert a 200 clone that shadows a later non-200 GET (e.g. 404).
			delete(s.last200GET, key)
		}
	}
	return resp, nil
}
`
