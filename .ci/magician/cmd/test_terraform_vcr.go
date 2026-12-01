package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"text/template"

	"strconv"

	"github.com/spf13/cobra"

	"magician/cloudstorage"
	"magician/exec"
	"magician/github"
	"magician/provider"
	"magician/source"
	"magician/vcr"

	_ "embed"
)

var (
	//go:embed templates/vcr/post_replay.tmpl
	postReplayTmplText string
	//go:embed templates/vcr/record_replay.tmpl
	recordReplayTmplText string
	//go:embed templates/vcr/record_replay_rows.tmpl
	recordReplayRowsTmplText string
	//go:embed templates/vcr/direct_ga.tmpl
	directGATmplText string
	//go:embed templates/vcr/direct_ga_rows.tmpl
	directGARowsTmplText string
)

var ttvRequiredEnvironmentVariables = [...]string{
	"GOCACHE",
	"GOPATH",
	"GOOGLE_BILLING_ACCOUNT",
	"GOOGLE_CUST_ID",
	"GOOGLE_IDENTITY_USER",
	"GOOGLE_MASTER_BILLING_ACCOUNT",
	"GOOGLE_ORG",
	"GOOGLE_ORG_2",
	"GOOGLE_ORG_DOMAIN",
	"GOOGLE_PROJECT",
	"GOOGLE_PROJECT_NUMBER",
	"GOOGLE_REGION",
	"GOOGLE_SERVICE_ACCOUNT",
	"GOOGLE_PUBLIC_AVERTISED_PREFIX_DESCRIPTION",
	"GOOGLE_ZONE",
	"HOME",
	"PATH",
	"SA_KEY",
	"USER",
}

var ttvOptionalEnvironmentVariables = [...]string{
	"GOOGLE_CHRONICLE_INSTANCE_ID",
	"GOOGLE_VMWAREENGINE_PROJECT",
}

type postReplay struct {
	RunFullVCR       bool
	AffectedServices []string
	NotRunBetaTests  []string
	NotRunGATests    []string
	GAOnlyTests      []string
	ReplayingResult  vcr.Result
	ReplayingErr     error
	LogBucket        string
	Version          string
	Head             string
	BuildID          string
	BuildStepUrl     string
}

type directGA struct {
	IsStandalone         bool
	TestRows             []VCRTestTableRow
	DirectResult         vcr.Result
	HasTerminatedTests   bool
	DirectErr            error
	LogBucket            string
	Version              string
	Head                 string
	BuildID              string
	BuildStepUrl         string
	LogBaseUrl           string
	BrowseLogBaseUrl     string
	NotRunGATests        []string
	NightlyKnownFailures int
}

type VCRTestTableRow struct {
	DisplayName                     string
	RecordingStatus                 string
	ReplayingAfterRecordingStatus   string
	RecordingErrorUrl               string
	RecordingLogUrl                 string
	ReplayingAfterRecordingErrorUrl string
	ReplayingAfterRecordingLogUrl   string
	// NightlyStatus is set for tests that failed in recording when nightly history is available.
	NightlyStatus string
	// NightlyDetail is the short parenthetical shown next to NightlyStatus in the table.
	NightlyDetail string
	// NightlyTestUrl links the test name to its nightly history page in TeamCity.
	NightlyTestUrl string
}

type recordReplay struct {
	TestRows                      []VCRTestTableRow
	RecordingResult               vcr.Result
	ReplayingAfterRecordingResult vcr.Result
	HasTerminatedTests            bool
	RecordingErr                  error
	AllRecordingPassed            bool
	LogBucket                     string
	Version                       string
	Head                          string
	BuildID                       string
	BuildStepUrl                  string
	LogBaseUrl                    string
	BrowseLogBaseUrl              string
	NotRunBetaTests               []string
	NotRunGATests                 []string
	NightlyKnownFailures          int
}

var testTerraformVCRCmd = &cobra.Command{
	Use:   "test-terraform-vcr",
	Short: "Run vcr tests for affected packages",
	Long: `This command runs on new pull requests to replay VCR cassettes and re-record failing cassettes.

It expects the following arguments:
	1. PR number
	2. SHA of the latest magic-modules commit
	3. Build ID
	4. Project ID where Cloud Builds are located
	5. Build step number
	6. Enable async upload cassettes

The following environment variables are required:
` + listTTVRequiredEnvironmentVariables(),
	RunE: func(cmd *cobra.Command, args []string) error {
		env := make(map[string]string)
		for _, ev := range ttvRequiredEnvironmentVariables {
			val, ok := os.LookupEnv(ev)
			if !ok {
				return fmt.Errorf("did not provide %s environment variable", ev)
			}
			env[ev] = val
		}
		for _, ev := range ttvOptionalEnvironmentVariables {
			val, ok := os.LookupEnv(ev)
			if ok {
				env[ev] = val
			} else {
				fmt.Printf("🟡 Did not provide %s environment variable\n", ev)
			}
		}

		for _, tokenName := range []string{"GITHUB_TOKEN_DOWNSTREAMS", "GITHUB_TOKEN_MAGIC_MODULES"} {
			val, ok := lookupGithubTokenOrFallback(tokenName)
			if !ok {
				return fmt.Errorf("did not provide %s or GITHUB_TOKEN environment variable", tokenName)
			}
			env[tokenName] = val
		}

		baseBranch := os.Getenv("BASE_BRANCH")
		if baseBranch == "" {
			baseBranch = "main"
		}

		gh := github.NewClient(env["GITHUB_TOKEN_MAGIC_MODULES"])
		rnr, err := exec.NewRunner()
		if err != nil {
			return fmt.Errorf("error creating a runner: %w", err)
		}
		ctlr := source.NewController(env["GOPATH"], "modular-magician", env["GITHUB_TOKEN_DOWNSTREAMS"], rnr)

		if len(args) < 5 {
			return fmt.Errorf("wrong number of arguments %d, expected >=5", len(args))
		}
		enableAsyncUploadCassettes := false
		if len(args) > 5 {
			enableAsyncUploadCassettes = strings.ToLower(args[5]) == "true"
		}

		vt, err := vcr.NewTester(env, "ci-vcr-cassettes", "ci-vcr-logs", rnr, enableAsyncUploadCassettes)
		if err != nil {
			return fmt.Errorf("error creating VCR tester: %w", err)
		}

		gcs := cloudstorage.NewClient()

		return execTestTerraformVCR(args[0], args[1], args[2], args[3], args[4], baseBranch, "/workspace", gh, rnr, ctlr, vt, gcs)
	},
}

func listTTVRequiredEnvironmentVariables() string {
	var result string
	for i, ev := range ttvRequiredEnvironmentVariables {
		result += fmt.Sprintf("\t%2d. %s\n", i+1, ev)
	}
	return result
}

func execTestTerraformVCR(prNumber, mmCommitSha, buildID, projectID, buildStep, baseBranch, workspace string, gh GithubClient, rnr ExecRunner, ctlr *source.Controller, vt *vcr.Tester, gcs CloudstorageClient) error {
	buildStepUrl := fmt.Sprintf("https://console.cloud.google.com/cloud-build/builds;region=global/%s;step=%s?project=%s", buildID, buildStep, projectID)

	if !hasVCRDiffs(workspace, gh, rnr) {
		fmt.Println("Skipping tests: No diffs generated")
		return nil
	}

	if isOutdated, headSha := isCommitOutdated(prNumber, mmCommitSha, gh); isOutdated {
		fmt.Printf("Skipping REPLAYING mode: commit %s is not the most recent commit (%s) on PR %s\n", mmCommitSha, headSha, prNumber)
		statusErr := gh.PostBuildStatus(prNumber, "VCR-test", "failure", buildStepUrl, mmCommitSha)
		comment := fmt.Sprintf("## Test report\n\n**Step 1: Replaying Mode**\n\nSkipped REPLAYING mode because a newer commit (%s) was pushed to the PR.", headSha)
		if err := appendVCRResultToDiffComment(prNumber, comment, workspace, gh, rnr); err != nil {
			fmt.Printf("Warning: failed to add outdated commit note to PR %s: %v\n", prNumber, err)
		}
		if statusErr != nil {
			return fmt.Errorf("error posting failure status: %w", statusErr)
		}
		return nil
	}

	newBranch := "auto-pr-" + prNumber
	oldBranch := newBranch + "-old"

	tpgRepo := &source.Repo{
		Name:    "terraform-provider-google",
		Owner:   "modular-magician",
		Branch:  newBranch,
		Version: provider.GA,
	}
	tpgbRepo := &source.Repo{
		Name:    "terraform-provider-google-beta",
		Owner:   "modular-magician",
		Branch:  newBranch,
		Version: provider.Beta,
	}
	// Initialize repos
	for _, repo := range []*source.Repo{tpgRepo, tpgbRepo} {
		if repoSHAsUnchanged(workspace, repo.Name, rnr) {
			fmt.Printf("Skipping clone of %s: new and old commit SHAs match\n", repo.Name)
			continue
		}
		ctlr.SetPath(repo)
		if err := ctlr.Clone(repo); err != nil {
			return fmt.Errorf("error cloning repo: %w", err)
		}
		if err := ctlr.Fetch(repo, oldBranch); err != nil {
			return fmt.Errorf("failed to fetch old branch: %w", err)
		}
		changedFiles, err := ctlr.DiffNameOnly(repo, oldBranch, newBranch)
		if err != nil {
			return fmt.Errorf("failed to compute name-only diff: %w", err)
		}
		repo.ChangedFiles = changedFiles
		repo.UnifiedZeroDiff, err = ctlr.DiffUnifiedZero(repo, oldBranch, newBranch)
		if err != nil {
			return fmt.Errorf("failed to compute unified=0 diff: %w", err)
		}
		vt.SetRepoPath(repo.Version, repo.Path)
	}

	services, runFullVCR := modifiedPackages(tpgbRepo.ChangedFiles, provider.Beta)
	hasBetaChanges := len(services) > 0 || runFullVCR

	gaOnlyTests, gaTestsByDir := gaOnlyAddedTests(tpgRepo.UnifiedZeroDiff, tpgbRepo.UnifiedZeroDiff)
	hasGAOnlyTests := len(gaOnlyTests) > 0

	if !hasBetaChanges && !hasGAOnlyTests {
		fmt.Println("Skipping tests: No go files or test fixtures changed")
		return nil
	}
	fmt.Println("Running tests: Go files or test fixtures changed")

	if hasBetaChanges {
		if err := vt.FetchCassettes(provider.Beta, baseBranch, newBranch); err != nil {
			return fmt.Errorf("error fetching cassettes: %w", err)
		}
	}

	if err := gh.PostBuildStatus(prNumber, "VCR-test", "pending", buildStepUrl, mmCommitSha); err != nil {
		return fmt.Errorf("error posting pending status: %w", err)
	}

	testState := "success"

	if hasBetaChanges {
		replayingResult, testDirs, replayingErr := runReplaying(runFullVCR, provider.Beta, services, vt)
		if replayingErr != nil {
			testState = "failure"
		}

		if err := vt.UploadLogs(vcr.UploadLogsOptions{
			Head:    newBranch,
			BuildID: buildID,
			Mode:    vcr.Replaying,
			Version: provider.Beta,
		}); err != nil {
			return fmt.Errorf("error uploading replaying logs: %w", err)
		}

		if hasPanics, err := handlePanics(prNumber, buildID, buildStepUrl, mmCommitSha, workspace, replayingResult, vcr.Replaying, provider.Beta, true, gh, rnr); err != nil {
			return fmt.Errorf("error handling panics: %w", err)
		} else if hasPanics {
			return nil
		}

		if hasBuildFailures, err := handleBuildFailures(prNumber, buildID, buildStepUrl, mmCommitSha, workspace, replayingResult, vcr.Replaying, provider.Beta, true, gh, rnr); err != nil {
			return fmt.Errorf("error handling build failures: %w", err)
		} else if hasBuildFailures {
			return nil
		}

		var servicesArr []string
		for s := range services {
			servicesArr = append(servicesArr, s)
		}

		notRunBeta := notRunBetaTests(tpgbRepo.UnifiedZeroDiff, replayingResult)
		postReplayData := postReplay{
			RunFullVCR:       runFullVCR,
			AffectedServices: sort.StringSlice(servicesArr),
			NotRunBetaTests:  notRunBeta,
			GAOnlyTests:      gaOnlyTests,
			ReplayingResult:  subtestResult(replayingResult),
			ReplayingErr:     replayingErr,
			LogBucket:        "ci-vcr-logs",
			Version:          provider.Beta.String(),
			Head:             newBranch,
			BuildID:          buildID,
			BuildStepUrl:     buildStepUrl,
		}

		comment, err := formatPostReplay(postReplayData, os.Stdout)
		if err != nil {
			return fmt.Errorf("error formatting post replay comment: %w", err)
		}
		if len(replayingResult.FailedTests) == 0 && !hasGAOnlyTests {
			mentionStr := getMentions(prNumber, gh)
			if mentionStr != "" {
				comment = fmt.Sprintf("%s\n\n%s VCR tests complete for %s!", comment, mentionStr, mmCommitSha)
			}
		}
		if err := appendVCRResultToDiffComment(prNumber, comment, workspace, gh, rnr); err != nil {
			return fmt.Errorf("error appending comment: %w", err)
		}
		if len(replayingResult.FailedTests) > 0 {
			if isOutdated, headSha := isCommitOutdated(prNumber, mmCommitSha, gh); isOutdated {
				fmt.Printf("Skipping RECORDING mode: commit %s is not the most recent commit (%s) on PR %s\n", mmCommitSha, headSha, prNumber)
				statusErr := gh.PostBuildStatus(prNumber, "VCR-test", "failure", buildStepUrl, mmCommitSha)
				comment := fmt.Sprintf("---\n\n**Step 2: Recording Mode**\n\nSkipped RECORDING mode because a newer commit (%s) was pushed to the PR.", headSha)
				if err := appendVCRResultToDiffComment(prNumber, comment, workspace, gh, rnr); err != nil {
					fmt.Printf("Warning: failed to add outdated commit note to PR %s: %v\n", prNumber, err)
				}
				if statusErr != nil {
					return fmt.Errorf("error posting failure status: %w", statusErr)
				}
				return nil
			}

			recordingResult, recordingErr := vt.RunParallel(vcr.RunOptions{
				Mode:             vcr.Recording,
				Version:          provider.Beta,
				TestDirs:         testDirs,
				Tests:            replayingResult.FailedTests,
				UploadBranchName: newBranch,
			})
			if recordingErr != nil {
				testState = "failure"
			} else {
				testState = "success"
			}

			if err := vt.UploadCassettes(newBranch, provider.Beta); err != nil {
				return fmt.Errorf("error uploading cassettes: %w", err)
			}

			if err := vt.UploadLogs(vcr.UploadLogsOptions{
				Head:     newBranch,
				BuildID:  buildID,
				Parallel: true,
				Mode:     vcr.Recording,
				Version:  provider.Beta,
			}); err != nil {
				return fmt.Errorf("error uploading recording logs: %w", err)
			}

			if hasPanics, err := handlePanics(prNumber, buildID, buildStepUrl, mmCommitSha, workspace, recordingResult, vcr.Recording, provider.Beta, false, gh, rnr); err != nil {
				return fmt.Errorf("error handling panics: %w", err)
			} else if hasPanics {
				return nil
			}

			if hasBuildFailures, err := handleBuildFailures(prNumber, buildID, buildStepUrl, mmCommitSha, workspace, recordingResult, vcr.Recording, provider.Beta, false, gh, rnr); err != nil {
				return fmt.Errorf("error handling build failures: %w", err)
			} else if hasBuildFailures {
				return nil
			}

			replayingAfterRecordingResult := vcr.Result{}
			var replayingAfterRecordingErr error
			if len(recordingResult.PassedTests) > 0 {
				replayingAfterRecordingResult, replayingAfterRecordingErr = vt.RunParallel(vcr.RunOptions{
					Mode:     vcr.Replaying,
					Version:  provider.Beta,
					TestDirs: testDirs,
					Tests:    recordingResult.PassedTests,
				})
				if replayingAfterRecordingErr != nil {
					testState = "failure"
				}

				if err := vt.UploadLogs(vcr.UploadLogsOptions{
					Head:           newBranch,
					BuildID:        buildID,
					AfterRecording: true,
					Parallel:       true,
					Mode:           vcr.Replaying,
					Version:        provider.Beta,
				}); err != nil {
					return fmt.Errorf("error uploading recording logs: %w", err)
				}

			}

			hasTerminatedTests := (len(recordingResult.PassedTests) + len(recordingResult.FailedTests)) < len(replayingResult.FailedTests)
			allRecordingPassed := len(recordingResult.FailedTests) == 0 && !hasTerminatedTests && recordingErr == nil

			// Expand compound tests to subtests for accurate status matching
			expandedRecordingResult := subtestResult(recordingResult)
			expandedReplayingAfterRecordingResult := subtestResult(replayingAfterRecordingResult)

			logBasePath := fmt.Sprintf("ci-vcr-logs/%s/refs/heads/%s/artifacts/%s", provider.Beta.String(), newBranch, buildID)
			if buildID == "" {
				logBasePath = fmt.Sprintf("ci-vcr-logs/%s/refs/heads/%s", provider.Beta.String(), newBranch)
			}
			logBaseUrl := fmt.Sprintf("https://storage.cloud.google.com/%s", logBasePath)

			// Nightly history is optional context; a failure to load it must not fail the VCR check.
			nightlyHistory, err := loadNightlyTestHistory(provider.Beta, gcs)
			if err != nil {
				fmt.Printf("🟡 Skipping nightly test history comparison: %v\n", err)
			}

			testRows := buildVCRTestRows(replayingResult, recordingResult, replayingAfterRecordingResult, logBaseUrl, nightlyHistory)
			nightlyKnownFailures := 0
			for _, row := range testRows {
				if row.NightlyStatus == NightlyStatusFailing || row.NightlyStatus == NightlyStatusFlaky {
					nightlyKnownFailures++
				}
			}

			recordReplayData := recordReplay{
				NightlyKnownFailures:          nightlyKnownFailures,
				TestRows:                      testRows,
				RecordingResult:               expandedRecordingResult,
				ReplayingAfterRecordingResult: expandedReplayingAfterRecordingResult,
				RecordingErr:                  recordingErr,
				HasTerminatedTests:            hasTerminatedTests,
				AllRecordingPassed:            allRecordingPassed,
				LogBucket:                     "ci-vcr-logs",
				Version:                       provider.Beta.String(),
				Head:                          newBranch,
				BuildID:                       buildID,
				BuildStepUrl:                  buildStepUrl,
				NotRunBetaTests:               notRunBeta,
			}
			recordReplayComment, err := formatRecordReplay(recordReplayData, os.Stdout)
			if err != nil {
				return fmt.Errorf("error formatting record replay comment: %w", err)
			}
			if !hasGAOnlyTests {
				mentionStr := getMentions(prNumber, gh)
				if mentionStr != "" {
					recordReplayComment = fmt.Sprintf("%s\n\n%s VCR tests complete for %s!", recordReplayComment, mentionStr, mmCommitSha)
				}
			}
			if err := appendVCRResultToDiffComment(prNumber, recordReplayComment, workspace, gh, rnr); err != nil {
				return fmt.Errorf("error appending comment: %w", err)
			}
		}
	}

	if hasGAOnlyTests {
		if hasBetaChanges {
			if isOutdated, headSha := isCommitOutdated(prNumber, mmCommitSha, gh); isOutdated {
				fmt.Printf("Skipping DIRECT mode: commit %s is not the most recent commit (%s) on PR %s\n", mmCommitSha, headSha, prNumber)
				statusErr := gh.PostBuildStatus(prNumber, "VCR-test", "failure", buildStepUrl, mmCommitSha)
				comment := fmt.Sprintf("---\n\n**GA Direct API Mode**\n\nSkipped DIRECT mode because a newer commit (%s) was pushed to the PR.", headSha)
				if err := appendVCRResultToDiffComment(prNumber, comment, workspace, gh, rnr); err != nil {
					fmt.Printf("Warning: failed to add outdated commit note to PR %s: %v\n", prNumber, err)
				}
				if statusErr != nil {
					return fmt.Errorf("error posting failure status: %w", statusErr)
				}
				return nil
			}
		}

		gaRunOpts := buildGADirectRunOptions(gaOnlyTests, gaTestsByDir, tpgRepo.ChangedFiles)
		gaDirectResult, gaDirectErr := vt.RunParallel(gaRunOpts)

		if err := vt.UploadLogs(vcr.UploadLogsOptions{
			Head:     newBranch,
			BuildID:  buildID,
			Parallel: true,
			Mode:     vcr.Direct,
			Version:  provider.GA,
		}); err != nil {
			return fmt.Errorf("error uploading GA direct API logs: %w", err)
		}

		isStandaloneGA := !hasBetaChanges
		if hasPanics, err := handlePanics(prNumber, buildID, buildStepUrl, mmCommitSha, workspace, gaDirectResult, vcr.Direct, provider.GA, isStandaloneGA, gh, rnr); err != nil {
			return fmt.Errorf("error handling panics: %w", err)
		} else if hasPanics {
			return nil
		}

		if hasBuildFailures, err := handleBuildFailures(prNumber, buildID, buildStepUrl, mmCommitSha, workspace, gaDirectResult, vcr.Direct, provider.GA, isStandaloneGA, gh, rnr); err != nil {
			return fmt.Errorf("error handling build failures: %w", err)
		} else if hasBuildFailures {
			return nil
		}

		gaHasTerminatedTests := hasTerminatedGATests(gaOnlyTests, gaDirectResult)
		notRunGa := notRunGATests(gaOnlyTests, gaDirectResult)
		if gaDirectErr != nil || len(gaDirectResult.FailedTests) > 0 || gaHasTerminatedTests {
			testState = "failure"
		}

		expandedDirectResult := subtestResult(gaDirectResult)

		logBasePath := fmt.Sprintf("ci-vcr-logs/%s/refs/heads/%s/artifacts/%s", provider.GA.String(), newBranch, buildID)
		if buildID == "" {
			logBasePath = fmt.Sprintf("ci-vcr-logs/%s/refs/heads/%s", provider.GA.String(), newBranch)
		}
		logBaseUrl := fmt.Sprintf("https://storage.cloud.google.com/%s", logBasePath)

		// Nightly history is optional context; a failure to load it must not fail the check.
		gaNightlyHistory, err := loadNightlyTestHistory(provider.GA, gcs)
		if err != nil {
			fmt.Printf("🟡 Skipping GA nightly test history comparison: %v\n", err)
		}

		gaTestRows := buildDirectGATestRows(gaOnlyTests, gaDirectResult, logBaseUrl, gaNightlyHistory)
		gaNightlyKnownFailures := 0
		for _, row := range gaTestRows {
			if row.NightlyStatus == NightlyStatusFailing || row.NightlyStatus == NightlyStatusFlaky {
				gaNightlyKnownFailures++
			}
		}

		directGAData := directGA{
			IsStandalone:         isStandaloneGA,
			TestRows:             gaTestRows,
			DirectResult:         expandedDirectResult,
			HasTerminatedTests:   gaHasTerminatedTests,
			DirectErr:            gaDirectErr,
			LogBucket:            "ci-vcr-logs",
			Version:              provider.GA.String(),
			Head:                 newBranch,
			BuildID:              buildID,
			BuildStepUrl:         buildStepUrl,
			NotRunGATests:        notRunGa,
			NightlyKnownFailures: gaNightlyKnownFailures,
		}
		directGAComment, err := formatDirectGA(directGAData, os.Stdout)
		if err != nil {
			return fmt.Errorf("error formatting GA direct API comment: %w", err)
		}
		mentionStr := getMentions(prNumber, gh)
		if mentionStr != "" {
			directGAComment = fmt.Sprintf("%s\n\n%s VCR tests complete for %s!", directGAComment, mentionStr, mmCommitSha)
		}
		if err := appendVCRResultToDiffComment(prNumber, directGAComment, workspace, gh, rnr); err != nil {
			return fmt.Errorf("error appending comment: %w", err)
		}
	}

	if err := gh.PostBuildStatus(prNumber, "VCR-test", testState, buildStepUrl, mmCommitSha); err != nil {
		return fmt.Errorf("error posting build status: %w", err)
	}
	return nil
}

var addedTestsRegexp = regexp.MustCompile(`(?m)^\+func (TestAcc\w+)\(t \*testing.T\) {`)
var diffGitHeaderRegexp = regexp.MustCompile(`^diff --git a/\S+ b/(\S+)$`)

// gaOnlyAddedTests returns the sorted list of TestAcc* functions added in gaDiff
// that were not added in betaDiff, along with a map of package directory to sorted
// test names derived from diff file headers when available.
func gaOnlyAddedTests(gaDiff, betaDiff string) ([]string, map[string][]string) {
	addedBetaTests := addedTestsRegexp.FindAllStringSubmatch(betaDiff, -1)
	addedBetaTestsMap := make(map[string]struct{}, len(addedBetaTests))
	for _, t := range addedBetaTests {
		addedBetaTestsMap[t[1]] = struct{}{}
	}

	gaOnlySet := make(map[string]struct{})
	testsByDirSet := make(map[string]map[string]struct{})
	currentFile := ""
	inDeletedFile := false

	for _, rawLine := range strings.Split(gaDiff, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if m := diffGitHeaderRegexp.FindStringSubmatch(line); len(m) == 2 {
			currentFile = m[1]
			inDeletedFile = false
			continue
		}
		if strings.HasPrefix(line, "+++ b/") {
			currentFile = strings.TrimPrefix(line, "+++ b/")
			inDeletedFile = false
			continue
		}
		if line == "+++ /dev/null" {
			currentFile = ""
			inDeletedFile = true
			continue
		}
		if inDeletedFile {
			continue
		}
		if currentFile != "" && !strings.HasSuffix(currentFile, "_test.go") {
			continue
		}
		if m := addedTestsRegexp.FindStringSubmatch(line); len(m) == 2 {
			testName := m[1]
			if _, inBeta := addedBetaTestsMap[testName]; inBeta {
				continue
			}
			gaOnlySet[testName] = struct{}{}
			if currentFile != "" {
				dir := filepath.Dir(currentFile)
				if dir != "." {
					dir = "./" + dir
				}
				if _, ok := testsByDirSet[dir]; !ok {
					testsByDirSet[dir] = make(map[string]struct{})
				}
				testsByDirSet[dir][testName] = struct{}{}
			}
		}
	}

	gaOnly := make([]string, 0, len(gaOnlySet))
	for t := range gaOnlySet {
		gaOnly = append(gaOnly, t)
	}
	sort.Strings(gaOnly)

	testsByDir := make(map[string][]string, len(testsByDirSet))
	for dir, set := range testsByDirSet {
		tests := make([]string, 0, len(set))
		for t := range set {
			tests = append(tests, t)
		}
		sort.Strings(tests)
		testsByDir[dir] = tests
	}

	return gaOnly, testsByDir
}

func buildGADirectRunOptions(gaOnlyTests []string, gaTestsByDir map[string][]string, gaChangedFiles []string) vcr.RunOptions {
	mappedTests := make(map[string]struct{}, len(gaOnlyTests))
	for _, tests := range gaTestsByDir {
		for _, t := range tests {
			mappedTests[t] = struct{}{}
		}
	}
	if len(gaTestsByDir) > 0 && len(mappedTests) == len(gaOnlyTests) {
		return vcr.RunOptions{
			Mode:       vcr.Direct,
			Version:    provider.GA,
			TestsByDir: gaTestsByDir,
		}
	}
	gaServices, gaRunFull := modifiedPackages(gaChangedFiles, provider.GA)
	var gaTestDirs []string
	if !gaRunFull {
		for service := range gaServices {
			gaTestDirs = append(gaTestDirs, "./"+filepath.Join(provider.GA.ProviderName(), "services", service))
		}
		sort.Strings(gaTestDirs)
	}
	return vcr.RunOptions{
		Mode:     vcr.Direct,
		Version:  provider.GA,
		TestDirs: gaTestDirs,
		Tests:    gaOnlyTests,
	}
}

func notRunBetaTests(betaDiff string, result vcr.Result) []string {
	fmt.Println("Checking for new beta acceptance tests that were not run")
	addedBetaTests := addedTestsRegexp.FindAllStringSubmatch(betaDiff, -1)
	if len(addedBetaTests) == 0 {
		return []string{}
	}

	// Consider tests "run" only if they passed or failed.
	runTests := map[string]struct{}{}
	for _, t := range result.PassedTests {
		runTests[t] = struct{}{}
	}
	for _, t := range result.FailedTests {
		runTests[t] = struct{}{}
	}

	notRunSet := map[string]struct{}{}
	for _, t := range addedBetaTests {
		if _, ok := runTests[t[1]]; !ok {
			notRunSet[t[1]] = struct{}{}
		}
	}
	notRunBeta := make([]string, 0, len(notRunSet))
	for t := range notRunSet {
		notRunBeta = append(notRunBeta, t)
	}
	sort.Strings(notRunBeta)
	return notRunBeta
}

func notRunGATests(gaOnlyTests []string, result vcr.Result) []string {
	if len(gaOnlyTests) == 0 {
		return []string{}
	}
	notRunSet := map[string]struct{}{}
	for _, t := range gaOnlyTests {
		prefix := t + "__"
		hasSubtests := false
		for _, st := range result.PassedSubtests {
			if strings.HasPrefix(st, prefix) {
				hasSubtests = true
				break
			}
		}
		if !hasSubtests {
			for _, st := range result.FailedSubtests {
				if strings.HasPrefix(st, prefix) {
					hasSubtests = true
					break
				}
			}
		}
		for _, st := range result.SkippedSubtests {
			if strings.HasPrefix(st, prefix) {
				hasSubtests = true
				notRunSet[strings.ReplaceAll(st, "__", "/")] = struct{}{}
			}
		}
		if !hasSubtests && contains(result.SkippedTests, t) {
			notRunSet[t] = struct{}{}
		}
	}
	notRunGa := make([]string, 0, len(notRunSet))
	for t := range notRunSet {
		notRunGa = append(notRunGa, t)
	}
	sort.Strings(notRunGa)
	return notRunGa
}

func hasTerminatedGATests(gaOnlyTests []string, result vcr.Result) bool {
	for _, t := range gaOnlyTests {
		if !contains(result.PassedTests, t) && !contains(result.FailedTests, t) && !contains(result.SkippedTests, t) {
			return true
		}
	}
	return false
}

func subtestResult(original vcr.Result) vcr.Result {
	return vcr.Result{
		PassedTests:   excludeCompoundTests(original.PassedTests, original.PassedSubtests),
		FailedTests:   excludeCompoundTests(original.FailedTests, original.FailedSubtests),
		SkippedTests:  excludeCompoundTests(original.SkippedTests, original.SkippedSubtests),
		Panics:        original.Panics,
		BuildFailures: original.BuildFailures,
	}
}

// Returns the name of the compound test that the given subtest belongs to.
func compoundTest(subtest string) string {
	parts := strings.Split(subtest, "__")
	if len(parts) != 2 {
		return subtest
	}
	return parts[0]
}

// Returns subtests and tests that are not compound tests.
func excludeCompoundTests(allTests, subtests []string) []string {
	res := make([]string, 0, len(allTests)+len(subtests))
	compoundTests := make(map[string]struct{}, len(subtests))
	for _, subtest := range subtests {
		if compound := compoundTest(subtest); compound != subtest {
			compoundTests[compound] = struct{}{}
			res = append(res, subtest)
		}
	}
	for _, test := range allTests {
		if _, ok := compoundTests[test]; !ok {
			res = append(res, test)
		}
	}
	sort.Strings(res)
	return res
}

func modifiedPackages(changedFiles []string, version provider.Version) (map[string]struct{}, bool) {
	var goFiles []string
	for _, line := range changedFiles {
		if strings.HasSuffix(line, ".go") || strings.Contains(line, "test-fixtures") || strings.HasSuffix(line, "go.mod") || strings.HasSuffix(line, "go.sum") {
			goFiles = append(goFiles, line)
		}
	}
	services := make(map[string]struct{})
	runFullVCR := false
	for _, file := range goFiles {
		if strings.HasPrefix(file, version.ProviderName()+"/services/") {
			fileParts := strings.Split(file, "/")
			services[fileParts[2]] = struct{}{}
		} else if file == version.ProviderName()+"/provider/provider_mmv1_resources.go" || file == version.ProviderName()+"/provider/provider_dcl_resources.go" || file == version.ProviderName()+"/provider/provider_register_services.go" {
			fmt.Println("ignore changes in ", file)
		} else {
			fmt.Println("run full tests ", file)
			runFullVCR = true
			break
		}
	}
	return services, runFullVCR
}

func runReplaying(runFullVCR bool, version provider.Version, services map[string]struct{}, vt *vcr.Tester) (vcr.Result, []string, error) {
	result := vcr.Result{}
	var testDirs []string
	var replayingErr error
	if runFullVCR {
		fmt.Println("runReplaying: full VCR tests")
		result, replayingErr = vt.Run(vcr.RunOptions{
			Mode:    vcr.Replaying,
			Version: version,
		})
	} else if len(services) > 0 {
		fmt.Printf("runReplaying: %d specific services: %v\n", len(services), services)
		for service := range services {
			servicePath := "./" + filepath.Join(version.ProviderName(), "services", service)
			testDirs = append(testDirs, servicePath)
		}

		fmt.Printf("run VCR tests in %v\n", testDirs)
		serviceResult, serviceReplayingErr := vt.Run(vcr.RunOptions{
			Mode:     vcr.Replaying,
			Version:  version,
			TestDirs: testDirs,
		})

		replayingErr = errors.Join(replayingErr, serviceReplayingErr)
		result.PassedTests = append(result.PassedTests, serviceResult.PassedTests...)
		result.SkippedTests = append(result.SkippedTests, serviceResult.SkippedTests...)
		result.FailedTests = append(result.FailedTests, serviceResult.FailedTests...)
		result.Panics = append(result.Panics, serviceResult.Panics...)
		result.BuildFailures = append(result.BuildFailures, serviceResult.BuildFailures...)
	} else {
		fmt.Println("runReplaying: no impacted services")
	}

	return result, testDirs, replayingErr
}

// isCommitOutdated reports whether a newer commit than mmCommitSha has been pushed to the PR,
// returning the PR's current HEAD SHA when outdated. If the PR can't be fetched, the commit is
// treated as current so that VCR still runs.
func isCommitOutdated(prNumber, mmCommitSha string, gh GithubClient) (bool, string) {
	pr, err := gh.GetPullRequest(prNumber)
	if err != nil {
		fmt.Printf("Warning: failed to get pull request %s to check for outdated commit: %v\n", prNumber, err)
		return false, ""
	}
	if pr.HeadSha != "" && mmCommitSha != "" && pr.HeadSha != mmCommitSha {
		return true, pr.HeadSha
	}
	return false, ""
}

// hasVCRDiffs reports whether the commit generated downstream diffs in either
// terraform-provider-google-beta or terraform-provider-google, based on the
// workspace SHA files written by generate-downstream and the diff report
// comment posted by generate-comment.
func hasVCRDiffs(workspace string, gh GithubClient, rnr ExecRunner) bool {
	if workspace == "" {
		workspace = "/workspace"
	}

	if repoSHAsUnchanged(workspace, "terraform-provider-google-beta", rnr) &&
		repoSHAsUnchanged(workspace, "terraform-provider-google", rnr) {
		return false
	}

	if idStr, err := rnr.ReadFile(filepath.Join(workspace, "diff_comment_id.txt")); err == nil {
		if id, err := strconv.Atoi(strings.TrimSpace(idStr)); err == nil {
			if comment, err := gh.GetPullRequestComment(id); err == nil {
				if strings.Contains(comment.Body, "Your PR hasn't generated any diffs") {
					return false
				}
			}
		}
	}

	return true
}

func repoSHAsUnchanged(workspace, repoName string, rnr ExecRunner) bool {
	if workspace == "" {
		workspace = "/workspace"
	}
	newSha, newErr := rnr.ReadFile(filepath.Join(workspace, fmt.Sprintf("commitSHA_modular-magician_%s.txt", repoName)))
	oldSha, oldErr := rnr.ReadFile(filepath.Join(workspace, fmt.Sprintf("commitSHA_modular-magician_%s-old.txt", repoName)))
	if newErr != nil || oldErr != nil {
		return false
	}
	trimmedNew := strings.TrimSpace(newSha)
	return trimmedNew != "" && trimmedNew == strings.TrimSpace(oldSha)
}

func modeReportHeader(mode vcr.Mode, isStandalone bool) string {
	switch mode {
	case vcr.Recording:
		return "---\n\n**Step 2: Recording Mode**\n\n"
	case vcr.Replaying:
		return "**Step 1: Replaying Mode**\n\n"
	case vcr.Direct:
		if isStandalone {
			return "## Test report\n\n**GA Direct API Mode**\n\n"
		}
		return "---\n\n**GA Direct API Mode**\n\n"
	default:
		return ""
	}
}

func handlePanics(prNumber, buildID, buildStepUrl, mmCommitSha, workspace string, result vcr.Result, mode vcr.Mode, version provider.Version, isStandalone bool, gh GithubClient, rnr ExecRunner) (bool, error) {
	if len(result.Panics) > 0 {
		testSuiteName := "VCR tests"
		if mode == vcr.Direct {
			testSuiteName = "GA direct API tests"
		}
		comment := "> [!CAUTION]\n"
		comment += fmt.Sprintf("> **Panic occurred during %s**\n>\n", testSuiteName)
		comment += fmt.Sprintf("> %s\n", color("red", fmt.Sprintf("**%s mode**: The provider crashed with a panic. Please check the build log for details.", mode.Upper())))
		comment += ">\n> Please fix the issue to complete your PR."

		comment += fmt.Sprintf("\n\nView the [build log](https://storage.cloud.google.com/ci-vcr-logs/%s/refs/heads/auto-pr-%s/artifacts/%s/build-log/%s_test.log)", version.String(), prNumber, buildID, mode.Lower())

		mentionStr := getMentions(prNumber, gh)
		if mentionStr != "" {
			comment = fmt.Sprintf("%s\n\n%s VCR tests complete for %s!", comment, mentionStr, mmCommitSha)
		}

		comment = modeReportHeader(mode, isStandalone) + comment

		if err := appendVCRResultToDiffComment(prNumber, comment, workspace, gh, rnr); err != nil {
			return true, fmt.Errorf("error appending comment: %v", err)
		}
		if err := gh.PostBuildStatus(prNumber, "VCR-test", "failure", buildStepUrl, mmCommitSha); err != nil {
			return true, fmt.Errorf("error posting failure status: %v", err)
		}
		return true, nil
	}
	return false, nil
}

func handleBuildFailures(prNumber, buildID, buildStepUrl, mmCommitSha, workspace string, result vcr.Result, mode vcr.Mode, version provider.Version, isStandalone bool, gh GithubClient, rnr ExecRunner) (bool, error) {
	if len(result.BuildFailures) > 0 {
		testSuiteName := "VCR tests"
		if mode == vcr.Direct {
			testSuiteName = "GA direct API tests"
		}
		comment := "> [!CAUTION]\n"
		comment += fmt.Sprintf("> **Build Failure during %s**\n>\n", testSuiteName)
		comment += fmt.Sprintf("> %s\n", color("red", fmt.Sprintf("**%s mode**: The following packages failed to build:", mode.Upper())))
		for _, pkg := range result.BuildFailures {
			comment += fmt.Sprintf("> - `%s`\n", pkg)
		}
		comment += ">\n> Please fix the compilation errors to complete your PR."

		comment += fmt.Sprintf("\n\nView the [build log](https://storage.cloud.google.com/ci-vcr-logs/%s/refs/heads/auto-pr-%s/artifacts/%s/build-log/%s_test.log)", version.String(), prNumber, buildID, mode.Lower())

		mentionStr := getMentions(prNumber, gh)
		if mentionStr != "" {
			comment = fmt.Sprintf("%s\n\n%s VCR tests complete for %s!", comment, mentionStr, mmCommitSha)
		}

		comment = modeReportHeader(mode, isStandalone) + comment

		if err := appendVCRResultToDiffComment(prNumber, comment, workspace, gh, rnr); err != nil {
			return true, fmt.Errorf("error appending comment: %v", err)
		}
		if err := gh.PostBuildStatus(prNumber, "VCR-test", "failure", buildStepUrl, mmCommitSha); err != nil {
			return true, fmt.Errorf("error posting failure status: %v", err)
		}
		return true, nil
	}
	return false, nil
}

func getMentions(prNumber string, gh GithubClient) string {
	author := ""
	reviewerMentions := ""
	if authorName, err := gh.GetPullRequestAuthor(prNumber); err == nil {
		author = "@" + authorName
	}
	if reviewers, err := gh.GetPullRequestRequestedReviewers(prNumber); err == nil {
		var mentions []string
		for _, r := range reviewers {
			mentions = append(mentions, "@"+r.Login)
		}
		if len(mentions) > 0 {
			reviewerMentions = strings.Join(mentions, ", ")
		}
	}

	mentionStr := ""
	if author != "" {
		mentionStr += author
	}
	if reviewerMentions != "" {
		if mentionStr != "" {
			mentionStr += ", "
		}
		mentionStr += reviewerMentions
	}
	return mentionStr
}

// appendVCRResultToDiffComment appends content to the existing diff report comment
// identified by the ID in /workspace/diff_comment_id.txt.
// If the file is missing or the comment cannot be fetched, it falls back to posting a new comment.
func appendVCRResultToDiffComment(prNumber string, content string, workspace string, gh GithubClient, rnr ExecRunner) error {
	var diffComment *github.PullRequestComment

	if workspace == "" {
		workspace = "/workspace"
	}

	// Try to find by ID from file
	if idStr, err := rnr.ReadFile(filepath.Join(workspace, "diff_comment_id.txt")); err == nil {
		if id, err := strconv.Atoi(strings.TrimSpace(idStr)); err == nil {
			if comment, err := gh.GetPullRequestComment(id); err == nil {
				diffComment = &comment
			} else {
				fmt.Printf("Warning: failed to fetch comment %d by ID: %v\n", id, err)
			}
		}
	}

	if diffComment != nil {
		newBody := diffComment.Body + "\n\n" + content
		return gh.UpdateComment(prNumber, newBody, diffComment.ID)
	}

	// Fallback to posting a new comment if diff report not found
	_, err := gh.PostComment(prNumber, content)
	return err
}

func init() {
	rootCmd.AddCommand(testTerraformVCRCmd)
}

func parseTemplate(filename string, tmplText string) *template.Template {
	funcs := template.FuncMap{
		"join":         strings.Join,
		"add":          func(i, j int) int { return i + j },
		"color":        color,
		"compoundTest": compoundTest,
		"replace":      strings.ReplaceAll,
		"symbol":       symbol,
		"contains":     contains,
		"findings":     findingsCell,
	}
	tmpl, err := template.New(filename).Funcs(funcs).Parse(tmplText)
	if err != nil {
		panic(fmt.Sprintf("Unable to parse %s: %s", filename, err))
	}
	return tmpl
}

func formatComment(filename string, tmplText string, data any) (string, error) {
	tmpl := parseTemplate(filename, tmplText)
	sb := new(strings.Builder)
	err := tmpl.Execute(sb, data)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(sb.String()), nil
}

func formatPostReplay(data postReplay, w io.Writer) (string, error) {
	if len(data.ReplayingResult.FailedTests) > 100 {
		fmt.Fprintln(w, "Failed replaying tests:")
		for _, t := range data.ReplayingResult.FailedTests {
			fmt.Fprintln(w, "* "+t)
		}
	}
	return formatComment("post_replay.tmpl", postReplayTmplText, data)
}

func formatRecordReplay(data recordReplay, w io.Writer) (string, error) {
	if len(data.TestRows) > 100 {
		tmpl := parseTemplate("record_replay_rows.tmpl", recordReplayRowsTmplText+`{{ template "RecordReplayRows" . }}`)
		sb := new(strings.Builder)
		err := tmpl.Execute(sb, data)
		if err != nil {
			return "", err
		}
		fmt.Fprintln(w, strings.TrimSpace(sb.String()))
	}
	logBasePath := fmt.Sprintf("%s/%s/refs/heads/%s/artifacts/%s", data.LogBucket, data.Version, data.Head, data.BuildID)
	if data.BuildID == "" {
		logBasePath = fmt.Sprintf("%s/%s/refs/heads/%s", data.LogBucket, data.Version, data.Head)
	}
	data.LogBaseUrl = fmt.Sprintf("https://storage.cloud.google.com/%s", logBasePath)
	data.BrowseLogBaseUrl = fmt.Sprintf("https://console.cloud.google.com/storage/browser/%s", logBasePath)
	return formatComment("record_replay.tmpl", recordReplayRowsTmplText+recordReplayTmplText, data)
}

func formatDirectGA(data directGA, w io.Writer) (string, error) {
	if len(data.TestRows) > 100 {
		tmpl := parseTemplate("direct_ga_rows.tmpl", directGARowsTmplText+`{{ template "DirectGARows" . }}`)
		sb := new(strings.Builder)
		err := tmpl.Execute(sb, data)
		if err != nil {
			return "", err
		}
		fmt.Fprintln(w, strings.TrimSpace(sb.String()))
	}
	logBasePath := fmt.Sprintf("%s/%s/refs/heads/%s/artifacts/%s", data.LogBucket, data.Version, data.Head, data.BuildID)
	if data.BuildID == "" {
		logBasePath = fmt.Sprintf("%s/%s/refs/heads/%s", data.LogBucket, data.Version, data.Head)
	}
	data.LogBaseUrl = fmt.Sprintf("https://storage.cloud.google.com/%s", logBasePath)
	data.BrowseLogBaseUrl = fmt.Sprintf("https://console.cloud.google.com/storage/browser/%s", logBasePath)
	return formatComment("direct_ga.tmpl", directGARowsTmplText+directGATmplText, data)
}

func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

// findingsCell collects the extra signals that help decide whether a test result needs addressing,
// one per line. Only notable signals are shown, so most passing rows render as "-" and new sources
// can be added later without widening the table.
func findingsCell(row VCRTestTableRow) string {
	var findings []string
	if row.ReplayingAfterRecordingStatus == "Failed" {
		// Only the label is code-styled; links inside backticks would not render.
		f := "`❌ Replay rerun failed`"
		var links []string
		if row.ReplayingAfterRecordingErrorUrl != "" {
			links = append(links, fmt.Sprintf("[Error](%s)", row.ReplayingAfterRecordingErrorUrl))
		}
		if row.ReplayingAfterRecordingLogUrl != "" {
			links = append(links, fmt.Sprintf("[Log](%s)", row.ReplayingAfterRecordingLogUrl))
		}
		if len(links) > 0 {
			f += "&nbsp;" + strings.Join(links, "&nbsp;·&nbsp;")
		}
		findings = append(findings, f)
	}
	if row.RecordingStatus == "Skipped" {
		findings = append(findings, "`Skipped`")
	}
	if f := nightlyFinding(row); f != "" {
		findings = append(findings, f)
	}
	if len(findings) == 0 {
		return "-"
	}
	return strings.Join(findings, "<br>")
}

func createTableRow(t string, logBaseUrl string, recordingResult, replayingResult vcr.Result) VCRTestTableRow {
	row := VCRTestTableRow{
		DisplayName: strings.ReplaceAll(t, "__", "/"),
	}

	if contains(recordingResult.PassedTests, t) {
		row.RecordingStatus = "Passed"
		row.RecordingLogUrl = fmt.Sprintf("%s/recording/%s.log", logBaseUrl, t)
	} else if contains(recordingResult.FailedTests, t) {
		row.RecordingStatus = "Failed"
		row.RecordingErrorUrl = fmt.Sprintf("%s/build-log/recording_build/%s_recording_test.log", logBaseUrl, compoundTest(t))
		row.RecordingLogUrl = fmt.Sprintf("%s/recording/%s.log", logBaseUrl, t)
	} else {
		row.RecordingStatus = "Terminated"
	}

	if contains(replayingResult.PassedTests, t) {
		row.ReplayingAfterRecordingStatus = "Passed"
	} else if contains(replayingResult.FailedTests, t) {
		row.ReplayingAfterRecordingStatus = "Failed"
		row.ReplayingAfterRecordingErrorUrl = fmt.Sprintf("%s/build-log/replaying_build_after_recording/%s_replaying_test.log", logBaseUrl, compoundTest(t))
		row.ReplayingAfterRecordingLogUrl = fmt.Sprintf("%s/replaying_after_recording/%s.log", logBaseUrl, t)
	} else {
		row.ReplayingAfterRecordingStatus = "-"
	}

	return row
}

// buildVCRTestRows builds the recording table rows. If nightlyHistory is non-nil, tests that
// failed in recording are annotated with their nightly status.
func buildVCRTestRows(replayingResult, recordingResult, replayingAfterRecordingResult vcr.Result, logBaseUrl string, nightlyHistory *NightlyTestHistoryReport) []VCRTestTableRow {
	// Expand compound tests to subtests for accurate status matching
	expandedRecordingResult := subtestResult(recordingResult)
	expandedReplayingAfterRecordingResult := subtestResult(replayingAfterRecordingResult)

	var attemptedTests []string
	for _, t := range replayingResult.FailedTests {
		prefix := t + "__"
		hasSubtests := false
		for _, st := range recordingResult.PassedSubtests {
			if strings.HasPrefix(st, prefix) {
				attemptedTests = append(attemptedTests, st)
				hasSubtests = true
			}
		}
		for _, st := range recordingResult.FailedSubtests {
			if strings.HasPrefix(st, prefix) {
				attemptedTests = append(attemptedTests, st)
				hasSubtests = true
			}
		}
		if !hasSubtests {
			attemptedTests = append(attemptedTests, t)
		}
	}

	// Group tests by status to list them in order:
	// 1. Passed in both Recording and Re-replaying
	// 2. Passed in Recording but Failing in Re-replaying
	// 3. Failing in Recording
	// 4. Terminated
	var passedInBoth, failingInReplayingAfterRecording, failingInRecording, terminated []string

	for _, t := range attemptedTests {
		if !contains(expandedRecordingResult.PassedTests, t) && !contains(expandedRecordingResult.FailedTests, t) {
			terminated = append(terminated, t)
		} else if contains(expandedRecordingResult.FailedTests, t) {
			failingInRecording = append(failingInRecording, t)
		} else if contains(expandedReplayingAfterRecordingResult.FailedTests, t) {
			failingInReplayingAfterRecording = append(failingInReplayingAfterRecording, t)
		} else {
			passedInBoth = append(passedInBoth, t)
		}
	}

	sort.Strings(passedInBoth)
	sort.Strings(failingInReplayingAfterRecording)
	sort.Strings(failingInRecording)
	sort.Strings(terminated)

	var testRows []VCRTestTableRow
	for _, t := range passedInBoth {
		testRows = append(testRows, createTableRow(t, logBaseUrl, expandedRecordingResult, expandedReplayingAfterRecordingResult))
	}
	for _, t := range failingInReplayingAfterRecording {
		testRows = append(testRows, createTableRow(t, logBaseUrl, expandedRecordingResult, expandedReplayingAfterRecordingResult))
	}
	for _, t := range failingInRecording {
		row := createTableRow(t, logBaseUrl, expandedRecordingResult, expandedReplayingAfterRecordingResult)
		if nightlyHistory != nil {
			h := lookupNightlyHistory(t, nightlyHistory.Tests)
			row.NightlyStatus = classifyNightlyStatus(h, nightlyHistory.EndDate)
			row.NightlyDetail = nightlyDetail(h, row.NightlyStatus)
			if h != nil {
				row.NightlyTestUrl = nightlyTestUrl(h.TestNameId, provider.Beta)
			}
		}
		testRows = append(testRows, row)
	}
	for _, t := range terminated {
		testRows = append(testRows, createTableRow(t, logBaseUrl, expandedRecordingResult, expandedReplayingAfterRecordingResult))
	}

	return testRows
}

func createDirectTableRow(t string, logBaseUrl string, directResult vcr.Result) VCRTestTableRow {
	row := VCRTestTableRow{
		DisplayName:                   strings.ReplaceAll(t, "__", "/"),
		ReplayingAfterRecordingStatus: "-",
	}

	if contains(directResult.PassedTests, t) {
		row.RecordingStatus = "Passed"
		row.RecordingLogUrl = fmt.Sprintf("%s/direct/%s.log", logBaseUrl, t)
	} else if contains(directResult.FailedTests, t) {
		row.RecordingStatus = "Failed"
		row.RecordingErrorUrl = fmt.Sprintf("%s/build-log/direct_build/%s_direct_test.log", logBaseUrl, compoundTest(t))
		row.RecordingLogUrl = fmt.Sprintf("%s/direct/%s.log", logBaseUrl, t)
	} else if contains(directResult.SkippedTests, t) {
		row.RecordingStatus = "Skipped"
		row.RecordingLogUrl = fmt.Sprintf("%s/build-log/direct_build/%s_direct_test.log", logBaseUrl, compoundTest(t))
	} else {
		row.RecordingStatus = "Terminated"
	}

	return row
}

// buildDirectGATestRows builds the GA direct API table rows. If nightlyHistory is non-nil,
// tests that failed are annotated with their GA nightly status.
func buildDirectGATestRows(gaOnlyTests []string, directResult vcr.Result, logBaseUrl string, nightlyHistory *NightlyTestHistoryReport) []VCRTestTableRow {
	expandedDirectResult := subtestResult(directResult)

	var attemptedTests []string
	for _, t := range gaOnlyTests {
		prefix := t + "__"
		hasSubtests := false
		for _, st := range directResult.PassedSubtests {
			if strings.HasPrefix(st, prefix) {
				attemptedTests = append(attemptedTests, st)
				hasSubtests = true
			}
		}
		for _, st := range directResult.FailedSubtests {
			if strings.HasPrefix(st, prefix) {
				attemptedTests = append(attemptedTests, st)
				hasSubtests = true
			}
		}
		for _, st := range directResult.SkippedSubtests {
			if strings.HasPrefix(st, prefix) {
				attemptedTests = append(attemptedTests, st)
				hasSubtests = true
			}
		}
		if !hasSubtests {
			attemptedTests = append(attemptedTests, t)
		}
	}

	// Group tests by status:
	// 1. Passed
	// 2. Failed
	// 3. Skipped
	// 4. Terminated
	var passed, failed, skipped, terminated []string
	for _, t := range attemptedTests {
		if contains(expandedDirectResult.PassedTests, t) {
			passed = append(passed, t)
		} else if contains(expandedDirectResult.FailedTests, t) {
			failed = append(failed, t)
		} else if contains(expandedDirectResult.SkippedTests, t) {
			skipped = append(skipped, t)
		} else {
			terminated = append(terminated, t)
		}
	}

	sort.Strings(passed)
	sort.Strings(failed)
	sort.Strings(skipped)
	sort.Strings(terminated)

	var testRows []VCRTestTableRow
	for _, t := range passed {
		testRows = append(testRows, createDirectTableRow(t, logBaseUrl, expandedDirectResult))
	}
	for _, t := range failed {
		row := createDirectTableRow(t, logBaseUrl, expandedDirectResult)
		if nightlyHistory != nil {
			h := lookupNightlyHistory(t, nightlyHistory.Tests)
			row.NightlyStatus = classifyNightlyStatus(h, nightlyHistory.EndDate)
			row.NightlyDetail = nightlyDetail(h, row.NightlyStatus)
			if h != nil {
				row.NightlyTestUrl = nightlyTestUrl(h.TestNameId, provider.GA)
			}
		}
		testRows = append(testRows, row)
	}
	for _, t := range skipped {
		testRows = append(testRows, createDirectTableRow(t, logBaseUrl, expandedDirectResult))
	}
	for _, t := range terminated {
		testRows = append(testRows, createDirectTableRow(t, logBaseUrl, expandedDirectResult))
	}

	return testRows
}
