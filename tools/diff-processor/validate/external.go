package validate

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/GoogleCloudPlatform/magic-modules/tools/diff-processor/runner"
	"github.com/GoogleCloudPlatform/magic-modules/tools/diff-processor/snapshot"
)

// ExternalSchemaDiffBackend builds a small external dumper against the old and
// new generated providers using their canonical module paths (-mod=readonly
// -trimpath, maximizing GOCACHE reuse without rewriting imports or running
// go mod tidy) and executes all 5 checks in-process via tools/diff-processor/runner.
type ExternalSchemaDiffBackend struct{}

// Run dumps old/new provider schemas (skipped when only non-schema files such
// as website/ or *_test.go changed) and runs all 5 validation checks in one pass.
func (b *ExternalSchemaDiffBackend) Run(ctx context.Context, req BackendRequest) (VersionResult, error) {
	repoName, pkgDir := ProviderNaming(req.Version)
	servicesDir := filepath.Join(req.NewDir, pkgDir, "services")

	var oldSnap, newSnap snapshot.ProviderSnapshot
	if req.SchemaChanged {
		realPkg := "github.com/hashicorp/" + repoName
		dumpSrc := filepath.Join(req.RunDir, fmt.Sprintf("dump-%s.go", req.Version))
		if err := os.WriteFile(dumpSrc, []byte(snapshot.DumperSource(realPkg, pkgDir)), 0o644); err != nil {
			return VersionResult{}, fmt.Errorf("write schema dumper: %w", err)
		}

		binDir := filepath.Join(req.RunDir, "bin")
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			return VersionResult{}, err
		}
		oldBin := filepath.Join(binDir, "dump-"+req.Version+"-old")
		newBin := filepath.Join(binDir, "dump-"+req.Version+"-new")

		// Build old first so its unchanged packages populate GOCACHE for new
		// under the identical canonical module path.
		if err := buildDumper(ctx, req.OldDir, oldBin, dumpSrc); err != nil {
			return VersionResult{}, fmt.Errorf("build base %s schema dumper: %w", req.Version, err)
		}

		var oldDumpErr, newBuildErr error
		if req.Serial {
			oldSnap, oldDumpErr = runDumper(ctx, oldBin)
			if oldDumpErr == nil {
				newBuildErr = buildDumper(ctx, req.NewDir, newBin, dumpSrc)
			}
		} else {
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				oldSnap, oldDumpErr = runDumper(ctx, oldBin)
			}()
			go func() {
				defer wg.Done()
				newBuildErr = buildDumper(ctx, req.NewDir, newBin, dumpSrc)
			}()
			wg.Wait()
		}
		if oldDumpErr != nil {
			return VersionResult{}, fmt.Errorf("dump base %s schema: %w", req.Version, oldDumpErr)
		}
		if newBuildErr != nil {
			return VersionResult{}, fmt.Errorf("build current %s schema dumper: %w", req.Version, newBuildErr)
		}

		var newDumpErr error
		newSnap, newDumpErr = runDumper(ctx, newBin)
		if newDumpErr != nil {
			return VersionResult{}, fmt.Errorf("dump current %s schema: %w", req.Version, newDumpErr)
		}
	}

	outputs, err := runner.RunAll(runner.Options{
		Old:             oldSnap,
		New:             newSnap,
		NewProviderDir:  req.NewDir,
		ServicesDir:     servicesDir,
		ChangedServices: req.ChangedServices,
		Exhaustive:      req.Exhaustive,
	})
	if err != nil {
		return VersionResult{}, err
	}

	checks := make([]CheckResult, len(outputs))
	for i, o := range outputs {
		checks[i] = CheckResult{
			Name:    o.Name,
			Status:  o.Status,
			RawJSON: o.RawJSON,
			Error:   o.Error,
		}
	}
	return VersionResult{
		Version:         req.Version,
		ChangedServices: req.ChangedServices,
		Checks:          checks,
	}, nil
}

func buildDumper(ctx context.Context, providerDir, outBin, dumpSrc string) error {
	_, stderr, err := RunCmd(ctx, providerDir, []string{"GOWORK=off"}, "go", "build", "-mod=readonly", "-trimpath", "-o", outBin, dumpSrc)
	if err != nil {
		return fmt.Errorf("%v\n%s", err, strings.TrimSpace(string(stderr)))
	}
	return nil
}

func runDumper(ctx context.Context, binPath string) (snapshot.ProviderSnapshot, error) {
	stdout, stderr, err := RunCmd(ctx, "", nil, binPath)
	if err != nil {
		return snapshot.ProviderSnapshot{}, fmt.Errorf("%v\n%s", err, strings.TrimSpace(string(stderr)))
	}
	snap, err := snapshot.ReadJSON(bytes.NewReader(stdout))
	if err != nil {
		return snapshot.ProviderSnapshot{}, fmt.Errorf("decode snapshot JSON: %w", err)
	}
	return snap, nil
}
