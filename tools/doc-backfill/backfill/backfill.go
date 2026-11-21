package backfill

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/GoogleCloudPlatform/magic-modules/tools/doc-backfill/gopatcher"
	"github.com/GoogleCloudPlatform/magic-modules/tools/doc-backfill/markdown"
)

// Options configures a global-sync documentation backfill run.
type Options struct {
	RepoRoot    string
	DocsDir     string
	ServicesDir string
	Write       bool
	Check       bool
}

// ModifiedFileSummary summarizes pending or applied edits per file in sorted path order.
type ModifiedFileSummary struct {
	FilePath     string
	AppliedCount int
}

// Result holds summary counters, modified file summaries, and (when !Check) FileDiffs.
type Result struct {
	DocsParsed                  int
	ResourcesIndexed            int
	ResourcesMatched            int
	FieldsEvaluated             int
	FieldsPopulated             int
	FieldsUpdated               int
	FieldsUnchanged             int
	SkippedNonLiteral           int
	ResourceDescriptionsPatched int
	FilesModified               int
	TotalEdits                  int
	ModifiedFiles               []ModifiedFileSummary
	FileDiffs                   []gopatcher.FileDiff
}

// HasPendingChanges reports whether any file has pending backfill edits.
func (r *Result) HasPendingChanges() bool {
	return r != nil && r.TotalEdits > 0
}

// docReference mirrors tools/diff-processor/detector/detector.go cross-resource
// Markdown documentation delegations.
type docReference struct {
	Prefix    string
	Resource  string
	DocPrefix string
}

var resourceDocReferences = map[string][]docReference{
	"google_compute_instance_from_machine_image": {{Resource: "google_compute_instance"}},
	"google_compute_instance_from_template":      {{Resource: "google_compute_instance"}},
	"google_container_cluster":                   {{Prefix: "node_pool.", Resource: "google_container_node_pool"}},
	"google_container_node_pool":                 {{Prefix: "node_config.", Resource: "google_container_cluster", DocPrefix: "node_config."}},
}

const maxDocReferenceDepth = 2

// DetectRepoRoot locates the magic-modules root directory by walking upward
// from the current working directory and (as fallback) the executable path.
func DetectRepoRoot() (string, error) {
	var starts []string
	if wd, err := os.Getwd(); err == nil && wd != "" {
		starts = append(starts, wd)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		starts = append(starts, filepath.Dir(exe))
	}
	for _, start := range starts {
		if root, ok := walkUpForRepoRoot(start); ok {
			return root, nil
		}
	}
	return "", errors.New("could not auto-detect magic-modules repository root; pass --repo-root or both --docs-dir and --services-dir")
}

func walkUpForRepoRoot(start string) (string, bool) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", false
	}
	for {
		docsCheck := filepath.Join(dir, "mmv1", "third_party", "terraform", "website", "docs", "r")
		svcsCheck := filepath.Join(dir, "mmv1", "third_party", "terraform", "services")
		if isDir(docsCheck) && isDir(svcsCheck) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

type resolvedFieldDoc struct {
	CleanDesc string
	Delegated bool
}

type candidateProposal struct {
	Tier         int
	ResourceName string
	FieldPath    string
	Target       *gopatcher.FieldTarget
	CleanDesc    string
}

func (c candidateProposal) beats(other candidateProposal) bool {
	return cmp.Or(
		cmp.Compare(c.Tier, other.Tier),
		cmp.Compare(c.ResourceName, other.ResourceName),
		cmp.Compare(c.FieldPath, other.FieldPath),
	) < 0
}

// Run executes global Registry Markdown -> Go schema sync across all handwritten resources.
func Run(opts Options) (*Result, error) {
	if opts.Check && opts.Write {
		return nil, errors.New("--check and --write cannot be used together")
	}
	repoRoot, docsDir, servicesDir, err := resolveDirs(opts)
	if err != nil {
		return nil, err
	}

	// 1. Parse Registry Markdown docs and index Go service schemas concurrently.
	var (
		docsByRes    map[string]*markdown.ResourceDoc
		targetsByRes map[string]*gopatcher.ResourceTarget
		docsErr      error
		svcsErr      error
		wg           sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		docsByRes, docsErr = markdown.ParseDir(docsDir)
	}()
	go func() {
		defer wg.Done()
		targetsByRes, svcsErr = gopatcher.IndexServicesRoot(servicesDir)
	}()
	wg.Wait()

	if docsErr != nil {
		return nil, fmt.Errorf("parse markdown docs in %s: %w", docsDir, docsErr)
	}
	if svcsErr != nil {
		return nil, fmt.Errorf("index services in %s: %w", servicesDir, svcsErr)
	}

	// 2. Match all indexed resources deterministically in sorted ResourceName order.
	resourcesMatched, skippedNonLiteral := 0, 0
	var resPatches []gopatcher.ResourceDescPatch
	winnersByTargetID := make(map[string]candidateProposal)

	for _, resName := range slices.Sorted(maps.Keys(targetsByRes)) {
		rt := targetsByRes[resName]
		doc := docsByRes[resName]
		if doc == nil {
			continue
		}
		resourcesMatched++

		if desired := strings.TrimSpace(doc.Overview); rt.CanPatchResDesc && desired != "" && (!rt.HasResDescription || rt.CurrentResDesc != desired) {
			resPatches = append(resPatches, gopatcher.ResourceDescPatch{Resource: rt, NewDescription: desired})
		}

		_, hasRefs := resourceDocReferences[resName]
		var delegatedDocs map[string]resolvedFieldDoc
		if hasRefs {
			delegatedDocs = resolveEffectiveFieldDocs(resName, docsByRes, 0)
		}

		baseTier := 0
		if rt.Kind == gopatcher.IAM || doc.IsIAM {
			baseTier = 1
		}
		for fp, targets := range rt.Fields {
			cleanDesc := ""
			tier := baseTier
			if hasRefs {
				rfd, ok := delegatedDocs[fp]
				if !ok {
					continue
				}
				cleanDesc = rfd.CleanDesc
				if rfd.Delegated {
					tier = 2
				}
			} else if fd := doc.Fields[fp]; fd != nil && strings.TrimSpace(fd.CleanDescription) != "" {
				cleanDesc = fd.CleanDescription
			} else {
				continue
			}

			for _, ft := range targets {
				if ft == nil {
					continue
				}
				if !ft.IsLiteralOrMissing {
					skippedNonLiteral++
					continue
				}
				cand := candidateProposal{Tier: tier, ResourceName: resName, FieldPath: fp, Target: ft, CleanDesc: cleanDesc}
				if prev, exists := winnersByTargetID[ft.TargetID]; !exists || cand.beats(prev) {
					winnersByTargetID[ft.TargetID] = cand
				}
			}
		}
	}

	// 3. Emit deduplicated patches in deterministic TargetID order.
	var patches []gopatcher.PatchRequest
	fieldsPopulated, fieldsUpdated, fieldsUnchanged := 0, 0, 0

	for _, tid := range slices.Sorted(maps.Keys(winnersByTargetID)) {
		winner := winnersByTargetID[tid]
		if !winner.Target.HasDescription || winner.Target.CurrentDescription == "" {
			patches = append(patches, gopatcher.PatchRequest{Target: winner.Target, NewDescription: winner.CleanDesc})
			fieldsPopulated++
		} else if winner.Target.CurrentDescription != winner.CleanDesc {
			patches = append(patches, gopatcher.PatchRequest{Target: winner.Target, NewDescription: winner.CleanDesc})
			fieldsUpdated++
		} else {
			fieldsUnchanged++
		}
	}

	// 4. Fast --check path skips byte-splicing and gofmt; otherwise apply patches.
	var activeDiffs []gopatcher.FileDiff
	var modifiedSummaries []ModifiedFileSummary
	totalEdits := 0

	if opts.Check {
		countsByFile := make(map[string]int)
		for _, req := range patches {
			countsByFile[req.Target.FilePath]++
		}
		for _, rp := range resPatches {
			countsByFile[rp.Resource.ResDescFilePath()]++
		}
		for _, fp := range slices.Sorted(maps.Keys(countsByFile)) {
			cnt := countsByFile[fp]
			modifiedSummaries = append(modifiedSummaries, ModifiedFileSummary{FilePath: displayPath(repoRoot, fp), AppliedCount: cnt})
			totalEdits += cnt
		}
	} else if len(patches) > 0 || len(resPatches) > 0 {
		activeDiffs, err = gopatcher.ApplyPatches(patches, resPatches)
		if err != nil {
			return nil, fmt.Errorf("apply patches: %w", err)
		}
		for _, d := range activeDiffs {
			if opts.Write {
				perm := os.FileMode(0644)
				if st, err := os.Stat(d.FilePath); err == nil {
					perm = st.Mode().Perm()
				}
				if err := os.WriteFile(d.FilePath, d.UpdatedBytes, perm); err != nil {
					return nil, fmt.Errorf("write %s: %w", d.FilePath, err)
				}
			}
			modifiedSummaries = append(modifiedSummaries, ModifiedFileSummary{FilePath: displayPath(repoRoot, d.FilePath), AppliedCount: d.AppliedCount})
			totalEdits += d.AppliedCount
		}
	}

	return &Result{
		DocsParsed:                  len(docsByRes),
		ResourcesIndexed:            len(targetsByRes),
		ResourcesMatched:            resourcesMatched,
		FieldsEvaluated:             len(winnersByTargetID) + skippedNonLiteral,
		FieldsPopulated:             fieldsPopulated,
		FieldsUpdated:               fieldsUpdated,
		FieldsUnchanged:             fieldsUnchanged,
		SkippedNonLiteral:           skippedNonLiteral,
		ResourceDescriptionsPatched: len(resPatches),
		FilesModified:               len(modifiedSummaries),
		TotalEdits:                  totalEdits,
		ModifiedFiles:               modifiedSummaries,
		FileDiffs:                   activeDiffs,
	}, nil
}

func resolveEffectiveFieldDocs(resName string, docsByRes map[string]*markdown.ResourceDoc, depth int) map[string]resolvedFieldDoc {
	out := make(map[string]resolvedFieldDoc)
	if doc := docsByRes[resName]; doc != nil {
		for p, fd := range doc.Fields {
			if fd != nil && strings.TrimSpace(fd.CleanDescription) != "" {
				out[p] = resolvedFieldDoc{CleanDesc: fd.CleanDescription}
			}
		}
	}
	if refs, ok := resourceDocReferences[resName]; ok && depth < maxDocReferenceDepth {
		for _, ref := range refs {
			for refPath, rfd := range resolveEffectiveFieldDocs(ref.Resource, docsByRes, depth+1) {
				var mappedPath string
				if ref.DocPrefix == "" {
					mappedPath = ref.Prefix + refPath
				} else if suffix, ok := strings.CutPrefix(refPath, ref.DocPrefix); ok {
					mappedPath = ref.Prefix + suffix
				} else {
					continue
				}
				if _, exists := out[mappedPath]; !exists {
					out[mappedPath] = resolvedFieldDoc{CleanDesc: rfd.CleanDesc, Delegated: true}
				}
			}
		}
	}
	return out
}

func resolveDirs(opts Options) (repoRoot, docsDir, servicesDir string, err error) {
	repoRoot = strings.TrimSpace(opts.RepoRoot)
	docsDir = strings.TrimSpace(opts.DocsDir)
	servicesDir = strings.TrimSpace(opts.ServicesDir)
	if docsDir == "" || servicesDir == "" {
		if repoRoot == "" {
			if repoRoot, err = DetectRepoRoot(); err != nil {
				return "", "", "", err
			}
		} else if repoRoot, err = filepath.Abs(repoRoot); err != nil {
			return "", "", "", fmt.Errorf("resolve --repo-root: %w", err)
		}
		if docsDir == "" {
			docsDir = filepath.Join(repoRoot, "mmv1", "third_party", "terraform", "website", "docs", "r")
		}
		if servicesDir == "" {
			servicesDir = filepath.Join(repoRoot, "mmv1", "third_party", "terraform", "services")
		}
	} else if repoRoot != "" {
		if absRoot, absErr := filepath.Abs(repoRoot); absErr == nil {
			repoRoot = absRoot
		}
	}
	if docsDir, err = filepath.Abs(docsDir); err != nil {
		return "", "", "", fmt.Errorf("resolve docs-dir: %w", err)
	}
	if servicesDir, err = filepath.Abs(servicesDir); err != nil {
		return "", "", "", fmt.Errorf("resolve services-dir: %w", err)
	}
	return repoRoot, docsDir, servicesDir, nil
}

func displayPath(repoRoot, p string) string {
	if repoRoot != "" {
		if rel, err := filepath.Rel(repoRoot, p); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(p)
}
