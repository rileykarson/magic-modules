package vcr

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"magician/provider"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

type Result struct {
	PassedTests     []string
	SkippedTests    []string
	FailedTests     []string
	PassedSubtests  []string
	SkippedSubtests []string
	FailedSubtests  []string
	Panics          []string
	BuildFailures   []string
	// TestPackages maps each top-level test name to its Go package import path
	// when known (populated from `go test -json` events and targeted binary runs).
	TestPackages map[string]string
}

type Mode int

const (
	Replaying Mode = iota
	Recording
)

const numModes = 2

func (m Mode) Lower() string {
	switch m {
	case Replaying:
		return "replaying"
	case Recording:
		return "recording"
	}
	return "unknown"
}

func (m Mode) Upper() string {
	return strings.ToUpper(m.Lower())
}

type logKey struct {
	mode    Mode
	version provider.Version
}

type binaryKey struct {
	version provider.Version
	pkg     string
}

type compiledBinary struct {
	path        string
	noTestFiles bool
}

type Tester struct {
	env                 map[string]string            // shared environment variables for running tests
	rnr                 ExecRunner                   // for running commands and manipulating files
	cassetteBucket      string                       // name of GCS bucket to store cassettes
	logBucket           string                       // name of GCS bucket to store logs
	baseDir             string                       // the directory in which this tester was created
	saKeyPath           string                       // where sa_key.json is relative to baseDir
	cassettePaths       map[provider.Version]string  // where cassettes are relative to baseDir by version
	logPaths            map[logKey]string            // where logs are relative to baseDir by version and mode
	repoPaths           map[provider.Version]string  // paths of already cloned repos by version
	compiledBinariesDir string                       // directory holding compiled test binaries (removed in Cleanup)
	compiledBinaries    map[binaryKey]compiledBinary // cached compiled test binaries by version and package
	packageDirs         map[binaryKey]string         // cached on-disk directories by version and package

	// the following are for async upload cassettes
	enableAsyncUploadCassettes bool
	watcher                    *fsnotify.Watcher
	uploadFunc                 func(head string, version provider.Version, fileName string) error
}

const (
	accTestParallelism     = 32
	parallelJobs           = 16
	compileJobs            = 4
	replayingTimeout       = "360m"
	providerVersionLdflags = "-ldflags=-X=github.com/hashicorp/terraform-provider-google-beta/version.ProviderVersion=acc"
)

var featureBranchExpression = regexp.MustCompile(`^FEATURE-BRANCH-[a-zA-Z0-9._-]+$`)

var safeToLog = map[string]bool{
	"ACCTEST_PARALLELISM":                        true,
	"COMMIT_SHA":                                 true,
	"GITHUB_TOKEN":                               false,
	"GITHUB_TOKEN_CLASSIC":                       false,
	"GITHUB_TOKEN_DOWNSTREAMS":                   false,
	"GITHUB_TOKEN_MAGIC_MODULES":                 false,
	"GOCACHE":                                    true,
	"GOOGLE_APPLICATION_CREDENTIALS":             false,
	"GOOGLE_BILLING_ACCOUNT":                     false,
	"GOOGLE_CHRONICLE_INSTANCE_ID":               true,
	"GOOGLE_CREDENTIALS":                         false,
	"GOOGLE_CUST_ID":                             true,
	"GOOGLE_IDENTITY_USER":                       true,
	"GOOGLE_MASTER_BILLING_ACCOUNT":              false,
	"GOOGLE_ORG":                                 true,
	"GOOGLE_ORG_2":                               true,
	"GOOGLE_ORG_DOMAIN":                          true,
	"GOOGLE_PROJECT":                             true,
	"GOOGLE_PROJECT_NUMBER":                      true,
	"GOOGLE_PUBLIC_AVERTISED_PREFIX_DESCRIPTION": true,
	"GOOGLE_REGION":                              true,
	"GOOGLE_SERVICE_ACCOUNT":                     true,
	"GOOGLE_TEST_DIRECTORY":                      true,
	"GOOGLE_VMWAREENGINE_PROJECT":                true,
	"GOOGLE_ZONE":                                true,
	"GOPATH":                                     true,
	"HOME":                                       true,
	"PATH":                                       true,
	"SA_KEY":                                     false,
	"TF_ACC":                                     true,
	"TF_ACC_REFRESH_AFTER_APPLY":                 true,
	"TF_LOG":                                     true,
	"TF_LOG_CORE":                                true,
	"TF_LOG_PATH_MASK":                           true,
	"TF_LOG_SDK_FRAMEWORK":                       true,
	"TF_SCHEMA_PANIC_ON_ERROR":                   true,
	"USER":                                       true,
	"VCR_MODE":                                   true,
	"VCR_PATH":                                   true,
} // true if shown, false if hidden (default false)

// Create a new tester in the current working directory and write the service account key file.
func NewTester(env map[string]string, cassetteBucket, logBucket string, rnr ExecRunner, enableAsyncUpload bool) (*Tester, error) {
	var saKeyPath string
	if saKeyVal, ok := env["SA_KEY"]; ok {
		saKeyPath = "sa_key.json"
		if err := rnr.WriteFile(saKeyPath, saKeyVal); err != nil {
			return nil, err
		}
	}
	vt := &Tester{
		env:              env,
		rnr:              rnr,
		cassetteBucket:   cassetteBucket,
		logBucket:        logBucket,
		baseDir:          rnr.GetCWD(),
		saKeyPath:        saKeyPath,
		cassettePaths:    make(map[provider.Version]string, provider.NumVersions),
		logPaths:         make(map[logKey]string, provider.NumVersions*numModes),
		repoPaths:        make(map[provider.Version]string, provider.NumVersions),
		compiledBinaries: make(map[binaryKey]compiledBinary),
		packageDirs:      make(map[binaryKey]string),
	}

	if enableAsyncUpload {
		vt.enableAsyncUploadCassettes = true
		vt.uploadFunc = vt.uploadOneCassetteFile
	}
	return vt, nil
}

func (vt *Tester) SetRepoPath(version provider.Version, repoPath string) {
	if !filepath.IsAbs(repoPath) && vt.baseDir != "" {
		repoPath = filepath.Join(vt.baseDir, repoPath)
	}
	vt.repoPaths[version] = repoPath
}

// Fetch the cassettes for the current version if not already fetched.
// Should be run from the base dir.
func (vt *Tester) FetchCassettes(version provider.Version, baseBranch, head string) error {
	if baseBranch != "main" && !featureBranchExpression.MatchString(baseBranch) {
		return fmt.Errorf("unsupported base branch %q", baseBranch)
	}
	if _, cassettesAlreadyFetched := vt.cassettePaths[version]; cassettesAlreadyFetched {
		return nil
	}
	cassettePath := filepath.Join(vt.baseDir, "cassettes", version.String())
	vt.rnr.Mkdir(cassettePath)
	if baseBranch != "FEATURE-BRANCH-major-release-6.0.0" {
		// pull main cassettes (major release uses branch specific casssettes as primary ones)
		bucketPath := fmt.Sprintf("gs://%s/%sfixtures/*", vt.cassetteBucket, version.BucketPath())
		if err := vt.fetchBucketPath(bucketPath, cassettePath); err != nil {
			fmt.Println("Error fetching cassettes: ", err)
		}
	}
	if featureBranchExpression.MatchString(baseBranch) {
		bucketPath := fmt.Sprintf("gs://%s/%srefs/branches/%s/fixtures/*", vt.cassetteBucket, version.BucketPath(), baseBranch)
		if err := vt.fetchBucketPath(bucketPath, cassettePath); err != nil {
			fmt.Println("Error fetching cassettes: ", err)
		}
	}
	if head != "" {
		bucketPath := fmt.Sprintf("gs://%s/%srefs/heads/%s/fixtures/*", vt.cassetteBucket, version.BucketPath(), head)
		if err := vt.fetchBucketPath(bucketPath, cassettePath); err != nil {
			fmt.Println("Error fetching cassettes: ", err)
		}
	}
	vt.cassettePaths[version] = cassettePath
	return nil
}

func (vt *Tester) fetchBucketPath(bucketPath, cassettePath string) error {
	// Fetch the cassettes.
	args := []string{"storage", "cp", bucketPath, cassettePath}
	fmt.Println("Fetching cassettes:\n", "gcloud", strings.Join(args, " "))
	if _, err := vt.rnr.Run("gcloud", args, nil); err != nil {
		return fmt.Errorf("error running gcloud: %v", err)
	}
	return nil
}

// CassettePath returns the local cassette path.
func (vt *Tester) CassettePath(version provider.Version) string {
	return vt.cassettePaths[version]
}

// LogPath returns the local log path.
func (vt *Tester) LogPath(mode Mode, version provider.Version) string {
	lgky := logKey{mode, version}
	return vt.logPaths[lgky]
}

type RunOptions struct {
	Mode     Mode
	Version  provider.Version
	TestDirs []string
	Tests    []string
	// TestPackages optionally maps each top-level test name to its owning Go
	// package so RunParallel compiles and executes only that package's test
	// binary instead of every package in TestDirs. Tests absent from
	// TestPackages fall back to TestDirs (or all provider packages).
	TestPackages     map[string]string
	UploadBranchName string
}

// Run the vcr tests in the given mode and provider version and return the result.
// This will overwrite any existing logs for the given mode and version.
func (vt *Tester) Run(opt RunOptions) (Result, error) {
	logPath, err := vt.makeLogPath(opt.Mode, opt.Version)
	if err != nil {
		return Result{}, err
	}

	repoPath, ok := vt.repoPaths[opt.Version]
	if !ok {
		return Result{}, fmt.Errorf("no repo cloned for version %s in %v", opt.Version, vt.repoPaths)
	}
	if len(opt.TestDirs) == 0 {
		var err error
		opt.TestDirs, err = vt.googleTestDirectory(repoPath)
		if err != nil {
			return Result{}, err
		}
	}

	cassettePath := filepath.Join(vt.baseDir, "cassettes", opt.Version.String())
	switch opt.Mode {
	case Replaying:
		cassettePath, ok = vt.cassettePaths[opt.Version]
		if !ok {
			return Result{}, fmt.Errorf("cassettes not fetched for version %s", opt.Version)
		}
	case Recording:
		if err := vt.rnr.RemoveAll(cassettePath); err != nil {
			return Result{}, fmt.Errorf("error removing cassettes: %v", err)
		}
		if err := vt.rnr.Mkdir(cassettePath); err != nil {
			return Result{}, fmt.Errorf("error creating cassette dir: %v", err)
		}
		vt.cassettePaths[opt.Version] = cassettePath
	}

	args := []string{"test"}
	args = append(args, opt.TestDirs...)
	// explicitly set -p to 16 (package parallelism)
	// otherwise, it will set to 32 by default based on CPU, and will cause OOM issue
	args = append(args,
		"-p",
		"16",
		"-parallel",
		strconv.Itoa(accTestParallelism),
		"-json",
		"-run=TestAcc",
		"-timeout",
		replayingTimeout,
		providerVersionLdflags,
		"-vet=off",
	)
	env := map[string]string{
		"VCR_PATH":                   cassettePath,
		"VCR_MODE":                   opt.Mode.Upper(),
		"ACCTEST_PARALLELISM":        strconv.Itoa(accTestParallelism),
		"GOOGLE_CREDENTIALS":         vt.env["SA_KEY"],
		"GOOGLE_TEST_DIRECTORY":      strings.Join(opt.TestDirs, " "),
		"TF_LOG":                     "DEBUG",
		"TF_LOG_CORE":                "WARN",
		"TF_LOG_SDK_FRAMEWORK":       "INFO",
		"TF_LOG_PATH_MASK":           filepath.Join(logPath, "%s.log"),
		"TF_ACC":                     "1",
		"TF_ACC_REFRESH_AFTER_APPLY": "1",
		"TF_SCHEMA_PANIC_ON_ERROR":   "1",
	}
	if vt.saKeyPath != "" {
		env["GOOGLE_APPLICATION_CREDENTIALS"] = filepath.Join(vt.baseDir, vt.saKeyPath)
	}
	for ev, val := range vt.env {
		env[ev] = val
	}
	var printedEnv string
	for ev, val := range env {
		if !safeToLog[ev] {
			val = "{hidden}"
		}
		printedEnv += fmt.Sprintf("%s=%s\n", ev, val)
	}
	fmt.Printf(`Running go:
	env:
%v
	args:
%s
`, printedEnv, strings.Join(args, " "))
	output, testErr := vt.rnr.RunInDir(repoPath, "go", args, env)

	res, humanLog := parseTestJSON(output)
	logOutput := humanLog
	if testErr != nil {
		stderr := extractStderr(output, testErr)
		if logOutput == "" {
			logOutput = fmt.Sprintf("Error %s tests:\n%v", opt.Mode.Lower(), testErr)
		} else if strings.TrimSpace(stderr) != "" {
			if !strings.HasSuffix(logOutput, "\n") {
				logOutput += "\n"
			}
			logOutput += "stderr:\n" + stderr
		}
	}

	logFileName := filepath.Join(vt.baseDir, "testlogs", fmt.Sprintf("%s_test.log", opt.Mode.Lower()))
	// Write output (or error) to test log.
	// Append to existing log file.
	allOutput, _ := vt.rnr.ReadFile(logFileName)
	if allOutput != "" {
		allOutput += "\n"
	}
	allOutput += logOutput
	if err := vt.rnr.WriteFile(logFileName, allOutput); err != nil {
		return Result{}, fmt.Errorf("error writing log: %v, test output: %v", err, allOutput)
	}
	return res, testErr
}

type testJob struct {
	pkg  string
	test string
}

type compileFailure struct {
	output string
	err    error
}

type jobResult struct {
	pkg        string
	stdout     string
	stderr     string
	logOutput  string
	err        error
	noTestsRun bool
}

func (vt *Tester) RunParallel(opt RunOptions) (Result, error) {
	logPath, err := vt.makeLogPath(opt.Mode, opt.Version)
	if err != nil {
		return Result{}, err
	}
	if err := vt.rnr.Mkdir(filepath.Join(vt.baseDir, "testlogs", opt.Mode.Lower()+"_build")); err != nil {
		return Result{}, err
	}
	repoPath, ok := vt.repoPaths[opt.Version]
	if !ok {
		return Result{}, fmt.Errorf("no repo cloned for version %s in %v", opt.Version, vt.repoPaths)
	}
	cassettePath := filepath.Join(vt.baseDir, "cassettes", opt.Version.String())
	if opt.Mode == Replaying {
		cassettePath, ok = vt.cassettePaths[opt.Version]
		if !ok {
			return Result{}, fmt.Errorf("cassettes not fetched for version %s", opt.Version)
		}
	}

	var jobs []testJob
	var fallbackDirs []string
	fallbackLoaded := false
	for _, test := range opt.Tests {
		if pkg := opt.TestPackages[test]; pkg != "" {
			jobs = append(jobs, testJob{pkg: pkg, test: test})
			continue
		}
		if !fallbackLoaded {
			fallbackLoaded = true
			if len(opt.TestDirs) > 0 {
				fallbackDirs = opt.TestDirs
			} else {
				var err error
				fallbackDirs, err = vt.googleTestDirectory(repoPath)
				if err != nil {
					return Result{}, err
				}
			}
		}
		for _, testDir := range fallbackDirs {
			jobs = append(jobs, testJob{pkg: testDir, test: test})
		}
	}

	neededPkgSet := make(map[string]struct{})
	for _, job := range jobs {
		neededPkgSet[job.pkg] = struct{}{}
	}
	neededPkgs := make([]string, 0, len(neededPkgSet))
	for pkg := range neededPkgSet {
		neededPkgs = append(neededPkgs, pkg)
	}
	sort.Strings(neededPkgs)

	vt.resolvePackageDirs(opt.Version, repoPath, neededPkgs)

	compileFailures, err := vt.compileTestBinaries(opt.Version, repoPath, neededPkgs)
	if err != nil {
		return Result{}, err
	}

	if opt.Mode == Recording {
		if err := vt.rnr.RemoveAll(cassettePath); err != nil {
			return Result{}, fmt.Errorf("error removing cassettes: %v", err)
		}
		if err := vt.rnr.Mkdir(cassettePath); err != nil {
			return Result{}, fmt.Errorf("error creating cassette dir: %v", err)
		}
		vt.cassettePaths[opt.Version] = cassettePath

		if vt.enableAsyncUploadCassettes {
			w, err := fsnotify.NewWatcher()
			if err != nil {
				return Result{}, fmt.Errorf("failed to create watcher")
			}
			defer w.Close()
			if err := w.Add(cassettePath); err != nil {
				return Result{}, fmt.Errorf("failed to add cassette path into watcher")
			}
			vt.watcher = w
			go vt.asyncUploadCassettes(opt.Version, opt.UploadBranchName, w)
		}
	}

	running := make(chan struct{}, parallelJobs)
	jobResults := make([]jobResult, len(jobs))
	var wg sync.WaitGroup
	var logMu sync.Mutex

	for i, job := range jobs {
		if cf, failed := compileFailures[job.pkg]; failed {
			logMsg := fmt.Sprintf("Error %s tests:\n%v", opt.Mode.Lower(), cf.err)
			if err := vt.appendPerTestBuildLog(opt.Mode, job.test, logMsg, &logMu); err != nil {
				jobResults[i].err = err
			}
			continue
		}
		bin := vt.compiledBinaries[binaryKey{version: opt.Version, pkg: job.pkg}]
		if bin.noTestFiles {
			jobResults[i].noTestsRun = true
			continue
		}
		pkgDir := vt.packageDirFor(opt.Version, job.pkg, repoPath)
		running <- struct{}{}
		wg.Add(1)
		go func(idx int, j testJob, dir, binPath string) {
			defer func() {
				<-running
				wg.Done()
			}()
			jobResults[idx] = vt.runCompiledTest(opt.Mode, j.pkg, dir, binPath, j.test, logPath, cassettePath, &logMu)
		}(i, job, pkgDir, bin.path)
	}

	wg.Wait()

	var (
		combinedLog  strings.Builder
		endsWithNL   bool
		testErr      error
		parsedChunks []Result
	)
	appendCombinedLog := func(chunk string) {
		if chunk == "" {
			return
		}
		if combinedLog.Len() > 0 && !endsWithNL {
			combinedLog.WriteByte('\n')
		}
		combinedLog.WriteString(chunk)
		endsWithNL = strings.HasSuffix(chunk, "\n")
	}

	if len(compileFailures) > 0 {
		failedPkgs := make([]string, 0, len(compileFailures))
		for pkg := range compileFailures {
			failedPkgs = append(failedPkgs, pkg)
		}
		sort.Strings(failedPkgs)
		var buildFailures []string
		for _, pkg := range failedPkgs {
			cf := compileFailures[pkg]
			buildFailures = append(buildFailures, filepath.Base(pkg))
			if cf.err != nil {
				appendCombinedLog(fmt.Sprintf("Error compiling %s:\n%v", pkg, cf.err))
			} else if cf.output != "" {
				appendCombinedLog(cf.output)
			}
			if testErr == nil && cf.err != nil {
				testErr = cf.err
			}
		}
		parsedChunks = append(parsedChunks, Result{BuildFailures: buildFailures})
	}

	for _, jr := range jobResults {
		if jr.err != nil && testErr == nil {
			testErr = jr.err
		}
		if jr.noTestsRun {
			continue
		}
		appendCombinedLog(jr.logOutput)
		if jr.pkg != "" {
			parsedChunks = append(parsedChunks, parseTestBinaryOutput(jr.pkg, jr.stdout, jr.stderr))
		}
	}

	logFileName := filepath.Join(vt.baseDir, "testlogs", fmt.Sprintf("%s_test.log", opt.Mode.Lower()))
	if err := vt.rnr.WriteFile(logFileName, combinedLog.String()); err != nil {
		return Result{}, err
	}
	return mergeResults(parsedChunks...), testErr
}

func (vt *Tester) runCompiledTest(mode Mode, pkg, pkgDir, binPath, test, logPath, cassettePath string, logMu *sync.Mutex) jobResult {
	args := []string{
		"-test.v",
		"-test.run=^" + regexp.QuoteMeta(test) + "$",
		"-test.parallel=1",
		"-test.timeout=" + replayingTimeout,
	}
	env := map[string]string{
		"VCR_PATH":                   cassettePath,
		"VCR_MODE":                   mode.Upper(),
		"ACCTEST_PARALLELISM":        "1",
		"GOOGLE_CREDENTIALS":         vt.env["SA_KEY"],
		"GOOGLE_TEST_DIRECTORY":      pkg,
		"TF_LOG":                     "DEBUG",
		"TF_LOG_CORE":                "WARN",
		"TF_LOG_SDK_FRAMEWORK":       "INFO",
		"TF_LOG_PATH_MASK":           filepath.Join(logPath, "%s.log"),
		"TF_ACC":                     "1",
		"TF_ACC_REFRESH_AFTER_APPLY": "1",
		"TF_SCHEMA_PANIC_ON_ERROR":   "1",
	}
	if vt.saKeyPath != "" {
		env["GOOGLE_APPLICATION_CREDENTIALS"] = filepath.Join(vt.baseDir, vt.saKeyPath)
	}
	for ev, val := range vt.env {
		env[ev] = val
	}
	stdout, testErr := vt.rnr.RunInDir(pkgDir, binPath, args, env)
	if testErr == nil && (strings.Contains(stdout, "testing: warning: no tests to run") || strings.TrimSpace(stdout) == "PASS") {
		return jobResult{pkg: pkg, noTestsRun: true}
	}
	stderr := extractStderr(stdout, testErr)
	logOutput := stdout
	if testErr != nil {
		logOutput = fmt.Sprintf("Error %s tests:\n%v", mode.Lower(), testErr)
	}
	writeErr := vt.appendPerTestBuildLog(mode, test, logOutput, logMu)
	if testErr == nil && writeErr != nil {
		testErr = writeErr
	}
	return jobResult{
		pkg:       pkg,
		stdout:    stdout,
		stderr:    stderr,
		logOutput: logOutput,
		err:       testErr,
	}
}

func (vt *Tester) appendPerTestBuildLog(mode Mode, test, output string, logMu *sync.Mutex) error {
	logFileName := filepath.Join(vt.baseDir, "testlogs", mode.Lower()+"_build", fmt.Sprintf("%s_%s_test.log", test, mode.Lower()))
	logMu.Lock()
	previousLog, _ := vt.rnr.ReadFile(logFileName)
	if previousLog != "" {
		output = previousLog + "\n" + output
	}
	writeErr := vt.rnr.WriteFile(logFileName, output)
	logMu.Unlock()
	if writeErr != nil {
		return fmt.Errorf("error writing log: %v, test output: %v", writeErr, output)
	}
	return nil
}

func (vt *Tester) resolvePackageDirs(version provider.Version, repoPath string, pkgs []string) {
	if len(pkgs) == 0 {
		return
	}
	if vt.packageDirs == nil {
		vt.packageDirs = make(map[binaryKey]string)
	}
	var missing []string
	for _, pkg := range pkgs {
		if _, ok := vt.packageDirs[binaryKey{version: version, pkg: pkg}]; !ok {
			missing = append(missing, pkg)
		}
	}
	if len(missing) == 0 {
		return
	}
	args := append([]string{"list", "-e", "-f", "{{.ImportPath}}\t{{.Dir}}"}, missing...)
	out, err := vt.rnr.RunInDir(repoPath, "go", args, nil)
	if err != nil && strings.TrimSpace(out) == "" {
		return
	}
	type pkgDirPair struct {
		importPath string
		dir        string
	}
	var parsed []pkgDirPair
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		importPath, dir, ok := strings.Cut(line, "\t")
		if !ok || importPath == "" || dir == "" {
			continue
		}
		vt.packageDirs[binaryKey{version: version, pkg: importPath}] = dir
		parsed = append(parsed, pkgDirPair{importPath: importPath, dir: dir})
	}
	// Also map relative package specs (e.g., "./google-beta/services/compute") when
	// go list returns a 1:1 list matching missing.
	if len(parsed) == len(missing) {
		for i, pkg := range missing {
			vt.packageDirs[binaryKey{version: version, pkg: pkg}] = parsed[i].dir
		}
	}
}

func (vt *Tester) packageDirFor(version provider.Version, pkg, fallback string) string {
	if dir, ok := vt.packageDirs[binaryKey{version: version, pkg: pkg}]; ok && dir != "" {
		return dir
	}
	return fallback
}

func (vt *Tester) compileTestBinaries(version provider.Version, repoPath string, pkgs []string) (map[string]compileFailure, error) {
	if vt.compiledBinaries == nil {
		vt.compiledBinaries = make(map[binaryKey]compiledBinary)
	}
	var toCompile []string
	for _, pkg := range pkgs {
		if _, ok := vt.compiledBinaries[binaryKey{version: version, pkg: pkg}]; !ok {
			toCompile = append(toCompile, pkg)
		}
	}
	if len(toCompile) == 0 {
		return nil, nil
	}
	if vt.compiledBinariesDir == "" {
		vt.compiledBinariesDir = filepath.Join(vt.baseDir, "testbins")
	}
	if err := vt.rnr.Mkdir(vt.compiledBinariesDir); err != nil {
		return nil, fmt.Errorf("error creating test binary dir: %v", err)
	}

	type compileOutcome struct {
		pkg         string
		binPath     string
		noTestFiles bool
		output      string
		err         error
	}
	outcomes := make([]compileOutcome, len(toCompile))
	sem := make(chan struct{}, compileJobs)
	var wg sync.WaitGroup
	for i, pkg := range toCompile {
		binPath := filepath.Join(vt.compiledBinariesDir, testBinaryFilename(version, pkg))
		sem <- struct{}{}
		wg.Add(1)
		go func(idx int, p, outPath string) {
			defer func() {
				<-sem
				wg.Done()
			}()
			args := []string{
				"test",
				"-c",
				"-o", outPath,
				providerVersionLdflags,
				"-vet=off",
				p,
			}
			out, err := vt.rnr.RunInDir(repoPath, "go", args, nil)
			outcomes[idx] = compileOutcome{
				pkg:         p,
				binPath:     outPath,
				noTestFiles: err == nil && strings.Contains(out, "[no test files]"),
				output:      out,
				err:         err,
			}
		}(i, pkg, binPath)
	}
	wg.Wait()

	var failures map[string]compileFailure
	for _, oc := range outcomes {
		if oc.err != nil {
			if failures == nil {
				failures = make(map[string]compileFailure)
			}
			failures[oc.pkg] = compileFailure{output: oc.output, err: oc.err}
			continue
		}
		key := binaryKey{version: version, pkg: oc.pkg}
		if oc.noTestFiles {
			vt.compiledBinaries[key] = compiledBinary{noTestFiles: true}
		} else {
			vt.compiledBinaries[key] = compiledBinary{path: oc.binPath}
		}
	}
	return failures, nil
}

func testBinaryFilename(version provider.Version, pkg string) string {
	base := filepath.Base(pkg)
	var safe strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			safe.WriteRune(r)
		}
	}
	name := safe.String()
	if name == "" {
		name = "pkg"
	}
	sum := sha256.Sum256([]byte(version.String() + "\x00" + pkg))
	return fmt.Sprintf("%s-%s-%x.test", version.String(), name, sum[:6])
}

func (vt *Tester) makeLogPath(mode Mode, version provider.Version) (string, error) {
	lgky := logKey{mode, version}
	logPath, ok := vt.logPaths[lgky]
	if !ok {
		// We've never run this mode and version.
		logPath = filepath.Join(vt.baseDir, "testlogs", mode.Lower(), version.String())
		if err := vt.rnr.Mkdir(logPath); err != nil {
			return "", err
		}
		vt.logPaths[lgky] = logPath
	}
	return logPath, nil
}

type UploadLogsOptions struct {
	Head           string
	BuildID        string
	Parallel       bool
	AfterRecording bool
	Mode           Mode
	Version        provider.Version
}

func (vt *Tester) UploadLogs(opts UploadLogsOptions) error {
	bucketPath := fmt.Sprintf("gs://%s/%s/", vt.logBucket, opts.Version)
	if opts.Head != "" {
		bucketPath += fmt.Sprintf("refs/heads/%s/", opts.Head)
	}
	if opts.BuildID != "" {
		bucketPath += fmt.Sprintf("artifacts/%s/", opts.BuildID)
	}
	lgky := logKey{opts.Mode, opts.Version}
	logPath, ok := vt.logPaths[lgky]
	if !ok {
		return fmt.Errorf("no log path found for mode %s and version %s", opts.Mode.Lower(), opts.Version)
	}
	var suffix string
	if opts.AfterRecording {
		suffix = "_after_recording"
	}
	args := []string{
		"storage",
		"cp",
		"--recursive",
		"--content-type=text/plain",
		filepath.Join(vt.baseDir, "testlogs", fmt.Sprintf("%s_test.log", opts.Mode.Lower())),
		fmt.Sprintf("%sbuild-log/%s_test%s.log", bucketPath, opts.Mode.Lower(), suffix),
	}
	fmt.Println("Uploading build log:\n", "gcloud", strings.Join(args, " "))
	if out, err := vt.rnr.Run("gcloud", args, nil); err != nil {
		fmt.Println("Error uploading build log: ", err)
	} else {
		fmt.Println("gcloud output: ", out)
	}
	if opts.Parallel {
		args := []string{
			"storage",
			"cp",
			"--recursive",
			"--content-type=text/plain",
			filepath.Join(vt.baseDir, "testlogs", opts.Mode.Lower()+"_build", "*"),
			fmt.Sprintf("%sbuild-log/%s_build%s/", bucketPath, opts.Mode.Lower(), suffix),
		}
		fmt.Println("Uploading build logs:\n", "gcloud", strings.Join(args, " "))
		if _, err := vt.rnr.Run("gcloud", args, nil); err != nil {
			fmt.Println("Error uploading build logs: ", err)
		}
	}
	args = []string{
		"storage",
		"cp",
		"--recursive",
		"--content-type=text/plain",
		filepath.Join(logPath, "*"),
		fmt.Sprintf("%s%s%s/", bucketPath, opts.Mode.Lower(), suffix),
	}
	fmt.Println("Uploading logs:\n", "gcloud", strings.Join(args, " "))
	if out, err := vt.rnr.Run("gcloud", args, nil); err != nil {
		fmt.Println("Error uploading logs: ", err)
		vt.printLogs(logPath)
	} else {
		fmt.Println("gcloud output: ", out)
	}
	return nil
}

func (vt *Tester) asyncUploadCassettes(version provider.Version, branch string, w *fsnotify.Watcher) error {
	var (
		waitFor = 100 * time.Millisecond
		mu      sync.Mutex
		timers  = make(map[string]*time.Timer)

		// Callback we run.
		cb = func(e fsnotify.Event) {
			err := vt.uploadFunc(branch, version, e.Name)
			if err != nil {
				fmt.Println("upload failed: ", err)
			}
			mu.Lock()
			delete(timers, e.Name)
			mu.Unlock()
		}
	)

	for {
		select {
		case err, ok := <-w.Errors:
			if !ok { // Channel was closed (i.e. Watcher.Close() was called).
				return nil
			}
			fmt.Println(err)
		case e, ok := <-w.Events:
			if !ok { // Channel was closed (i.e. Watcher.Close() was called).
				return nil
			}
			// ignore everything outside of Create and Write.
			if !e.Has(fsnotify.Create) && !e.Has(fsnotify.Write) {
				continue
			}

			// Get timer.
			mu.Lock()
			t, ok := timers[e.Name]
			mu.Unlock()

			// No timer yet, so create one.
			if !ok {
				t = time.AfterFunc(math.MaxInt64, func() { cb(e) })
				t.Stop()

				mu.Lock()
				timers[e.Name] = t
				mu.Unlock()
			}

			// Reset the timer for this path, so it will start from 100ms again.
			t.Reset(waitFor)
		}
	}
}

func (vt *Tester) asyncCassetteUploadPath(head string, version provider.Version) string {
	if head == "main" {
		return fmt.Sprintf("gs://%s/%s/fixtures/", vt.cassetteBucket, version)
	}
	return fmt.Sprintf("gs://%s/%s/refs/heads/%s/fixtures/", vt.cassetteBucket, version, head)
}

func (vt *Tester) uploadOneCassetteFile(head string, version provider.Version, fileName string) error {
	uploadPath := vt.asyncCassetteUploadPath(head, version)
	args := []string{
		"storage",
		"cp",
		fileName,
		uploadPath,
	}
	fmt.Printf("Uploading %s to %s: %v\n", fileName, uploadPath, "gcloud "+strings.Join(args, " "))
	if _, err := vt.rnr.Run("gcloud", args, nil); err != nil {
		return fmt.Errorf("error uploading file %s: %s", fileName, err)
	}
	return nil
}

func (vt *Tester) UploadCassettes(head string, version provider.Version) error {
	cassettePath, ok := vt.cassettePaths[version]
	if !ok {
		return fmt.Errorf("no cassettes found for version %s", version)
	}
	args := []string{
		"storage",
		"cp",
		filepath.Join(cassettePath, "*"),
		fmt.Sprintf("gs://%s/%s/refs/heads/%s/fixtures/", vt.cassetteBucket, version, head),
	}
	fmt.Println("Uploading cassettes:\n", "gcloud", strings.Join(args, " "))
	if _, err := vt.rnr.Run("gcloud", args, nil); err != nil {
		fmt.Println("Error uploading cassettes: ", err)
	}
	return nil
}

// Deletes the service account key and any compiled test binaries.
func (vt *Tester) Cleanup() error {
	var errs []error
	if vt.saKeyPath != "" {
		saKeyPath := vt.saKeyPath
		if !filepath.IsAbs(saKeyPath) && vt.baseDir != "" {
			saKeyPath = filepath.Join(vt.baseDir, saKeyPath)
		}
		if err := vt.rnr.RemoveAll(saKeyPath); err != nil {
			errs = append(errs, err)
		}
	}
	if vt.compiledBinariesDir != "" {
		if err := vt.rnr.RemoveAll(vt.compiledBinariesDir); err != nil {
			errs = append(errs, err)
		} else {
			vt.compiledBinariesDir = ""
			vt.compiledBinaries = make(map[binaryKey]compiledBinary)
		}
	}
	return errors.Join(errs...)
}

// Returns a list of all directories to run tests in.
func (vt *Tester) googleTestDirectory(repoPath string) ([]string, error) {
	var testDirs []string
	allPackages, err := vt.rnr.RunInDir(repoPath, "go", []string{"list", "./..."}, nil)
	if err != nil {
		return nil, err
	}
	for dir := range strings.SplitSeq(allPackages, "\n") {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if !strings.Contains(dir, "github.com/hashicorp/terraform-provider-google-beta/scripts") {
			testDirs = append(testDirs, dir)
		}
	}
	return testDirs, nil
}

// Print all log file names and contents, except for all_tests.log.
// Must be called after running tests.
func (vt *Tester) printLogs(logPath string) {
	vt.rnr.Walk(logPath, func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.Name() == "all_tests.log" {
			return nil
		}
		if info.IsDir() {
			return nil
		}
		fmt.Println("======= ", info.Name(), " =======")
		if logContent, err := vt.rnr.ReadFile(path); err == nil {
			fmt.Println(logContent)
		}
		return nil
	})
}

type goTestEvent struct {
	Time        time.Time `json:"Time"`
	Action      string    `json:"Action"`
	Package     string    `json:"Package"`
	ImportPath  string    `json:"ImportPath"`
	Test        string    `json:"Test"`
	Elapsed     float64   `json:"Elapsed"`
	Output      string    `json:"Output"`
	FailedBuild string    `json:"FailedBuild"`
}

// parseTestJSON parses NDJSON output from `go test -json`, returning the
// structured Result (including exact TestPackages mappings) and an
// un-interleaved human-readable log reconstructed per package.
func parseTestJSON(output string) (Result, string) {
	resultSets := make(map[string]map[string]struct{}, 3)
	subtestResultSets := make(map[string]map[string]struct{}, 3)
	buildFailureSet := make(map[string]struct{})
	var testPackages map[string]string
	var panics []string

	pkgLogs := make(map[string]*strings.Builder)
	buildLogs := make(map[string]*strings.Builder)
	var humanLog strings.Builder

	flushBuilder := func(m map[string]*strings.Builder, key string) {
		if sb, ok := m[key]; ok {
			humanLog.WriteString(sb.String())
			delete(m, key)
		}
	}

	for rawLine := range strings.SplitSeq(output, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev goTestEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil || ev.Action == "" {
			humanLog.WriteString(line)
			humanLog.WriteByte('\n')
			if strings.HasPrefix(line, "panic: ") {
				panics = append(panics, line)
			}
			continue
		}

		switch ev.Action {
		case "build-output":
			sb := buildLogs[ev.ImportPath]
			if sb == nil {
				sb = &strings.Builder{}
				buildLogs[ev.ImportPath] = sb
			}
			sb.WriteString(ev.Output)
		case "build-fail":
			flushBuilder(buildLogs, ev.ImportPath)
		case "output":
			if ev.Package != "" {
				sb := pkgLogs[ev.Package]
				if sb == nil {
					sb = &strings.Builder{}
					pkgLogs[ev.Package] = sb
				}
				sb.WriteString(ev.Output)
			} else {
				humanLog.WriteString(ev.Output)
			}
			for outLine := range strings.SplitSeq(ev.Output, "\n") {
				outLine = strings.TrimRight(outLine, "\r")
				if strings.HasPrefix(outLine, "panic: ") {
					panics = append(panics, outLine)
				}
			}
		case "pass", "fail", "skip":
			if ev.Test != "" {
				root, sub, isSub := strings.Cut(ev.Test, "/")
				if !strings.HasPrefix(root, "TestAcc") {
					continue
				}
				kind := strings.ToUpper(ev.Action)
				if !isSub {
					if resultSets[kind] == nil {
						resultSets[kind] = make(map[string]struct{})
					}
					resultSets[kind][ev.Test] = struct{}{}
					if ev.Package != "" {
						if testPackages == nil {
							testPackages = make(map[string]string)
						}
						testPackages[ev.Test] = ev.Package
					}
				} else if !strings.Contains(sub, "/") {
					if subtestResultSets[kind] == nil {
						subtestResultSets[kind] = make(map[string]struct{})
					}
					subtestResultSets[kind][fmt.Sprintf("%s__%s", root, sub)] = struct{}{}
				}
			} else {
				if ev.Action == "fail" && ev.FailedBuild != "" && ev.Package != "" {
					buildFailureSet[filepath.Base(ev.Package)] = struct{}{}
				}
				flushBuilder(pkgLogs, ev.Package)
			}
		}
	}

	// Flush any remaining buffered output (e.g., if `go test` exited mid-package)
	// in deterministic key order.
	for _, m := range []map[string]*strings.Builder{buildLogs, pkgLogs} {
		if len(m) == 0 {
			continue
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			flushBuilder(m, k)
		}
	}

	return buildResult(resultSets, subtestResultSets, panics, buildFailureSet, testPackages), humanLog.String()
}

// parseTestBinaryOutput parses verbose (`-test.v`) stdout and stderr from a
// single compiled test binary invocation for package pkg.
func parseTestBinaryOutput(pkg, stdout, stderr string) Result {
	resultSets := make(map[string]map[string]struct{}, 3)
	subtestResultSets := make(map[string]map[string]struct{}, 3)
	var testPackages map[string]string
	var panics []string

	for rawLine := range strings.SplitSeq(stdout, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if strings.HasPrefix(line, "panic: ") {
			panics = append(panics, line)
			continue
		}
		if kind, name, ok := parseOutcomeLine(line); ok && !strings.Contains(name, "/") && strings.HasPrefix(name, "TestAcc") {
			if resultSets[kind] == nil {
				resultSets[kind] = make(map[string]struct{})
			}
			resultSets[kind][name] = struct{}{}
			if pkg != "" {
				if testPackages == nil {
					testPackages = make(map[string]string)
				}
				testPackages[name] = pkg
			}
			continue
		}
		if rest, ok := strings.CutPrefix(line, "    "); ok {
			if kind, fullName, ok := parseOutcomeLine(rest); ok {
				if root, sub, isSub := strings.Cut(fullName, "/"); isSub && !strings.Contains(sub, "/") && strings.HasPrefix(root, "TestAcc") {
					if subtestResultSets[kind] == nil {
						subtestResultSets[kind] = make(map[string]struct{})
					}
					subtestResultSets[kind][fmt.Sprintf("%s__%s", root, sub)] = struct{}{}
				}
			}
		}
	}

	for rawLine := range strings.SplitSeq(stderr, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if strings.HasPrefix(line, "panic: ") {
			panics = append(panics, line)
		}
	}

	return buildResult(resultSets, subtestResultSets, panics, nil, testPackages)
}

func parseOutcomeLine(line string) (kind, name string, ok bool) {
	for _, k := range []string{"PASS", "FAIL", "SKIP"} {
		if rest, found := strings.CutPrefix(line, "--- "+k+": "); found {
			name, _, _ = strings.Cut(rest, " ")
			if name != "" {
				return k, name, true
			}
		}
	}
	return "", "", false
}

func extractStderr(stdout string, err error) string {
	if err == nil {
		return ""
	}
	if _, stderr, ok := strings.Cut(err.Error(), "stdout:\n"+stdout+"stderr:\n"); ok {
		return stderr
	}
	return ""
}

func buildResult(resultSets, subtestResultSets map[string]map[string]struct{}, panics []string, buildFailureSet map[string]struct{}, testPackages map[string]string) Result {
	sort.Strings(panics)
	var buildFailures []string
	for pkg := range buildFailureSet {
		buildFailures = append(buildFailures, pkg)
	}
	sort.Strings(buildFailures)

	results := make(map[string][]string, 3)
	subtestResults := make(map[string][]string, 3)
	for _, kind := range []string{"FAIL", "PASS", "SKIP"} {
		for test := range resultSets[kind] {
			results[kind] = append(results[kind], test)
		}
		sort.Strings(results[kind])
		for subtest := range subtestResultSets[kind] {
			subtestResults[kind] = append(subtestResults[kind], subtest)
		}
		sort.Strings(subtestResults[kind])
	}
	return Result{
		FailedTests:     results["FAIL"],
		PassedTests:     results["PASS"],
		SkippedTests:    results["SKIP"],
		FailedSubtests:  subtestResults["FAIL"],
		PassedSubtests:  subtestResults["PASS"],
		SkippedSubtests: subtestResults["SKIP"],
		Panics:          panics,
		BuildFailures:   buildFailures,
		TestPackages:    testPackages,
	}
}

func mergeResults(parts ...Result) Result {
	resultSets := make(map[string]map[string]struct{}, 3)
	subtestResultSets := make(map[string]map[string]struct{}, 3)
	buildFailureSet := make(map[string]struct{})
	var testPackages map[string]string
	var panics []string

	addAll := func(dst map[string]map[string]struct{}, kind string, items []string) {
		if len(items) == 0 {
			return
		}
		if dst[kind] == nil {
			dst[kind] = make(map[string]struct{}, len(items))
		}
		for _, item := range items {
			dst[kind][item] = struct{}{}
		}
	}

	for _, part := range parts {
		addAll(resultSets, "PASS", part.PassedTests)
		addAll(resultSets, "FAIL", part.FailedTests)
		addAll(resultSets, "SKIP", part.SkippedTests)
		addAll(subtestResultSets, "PASS", part.PassedSubtests)
		addAll(subtestResultSets, "FAIL", part.FailedSubtests)
		addAll(subtestResultSets, "SKIP", part.SkippedSubtests)
		panics = append(panics, part.Panics...)
		for _, bf := range part.BuildFailures {
			buildFailureSet[bf] = struct{}{}
		}
		for test, pkg := range part.TestPackages {
			if testPackages == nil {
				testPackages = make(map[string]string)
			}
			testPackages[test] = pkg
		}
	}
	return buildResult(resultSets, subtestResultSets, panics, buildFailureSet, testPackages)
}
