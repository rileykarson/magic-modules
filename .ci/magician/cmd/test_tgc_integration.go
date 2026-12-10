package cmd

import (
	"fmt"
	"magician/exec"
	"magician/github"
	"magician/source"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

var (
	tgcPhase      string
	tgcStatusFile string
)

var testTGCIntegrationCmd = &cobra.Command{
	Use:   "test-tgc-integration",
	Short: "Run tgc integration tests via workflow dispatch",
	Long: `This command runs tgc integration tests and reports build status.

	The following PR details are expected as environment variables:
	1. GOPATH (required for --phase=all or --phase=run)
	2. GITHUB_TOKEN_MAGIC_MODULES (required for --phase=all or --phase=post)
	`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) < 6 {
			return fmt.Errorf("wrong number of arguments %d, expected >=6", len(args))
		}

		rnr, err := exec.NewRunner()
		if err != nil {
			return fmt.Errorf("error creating runner: %w", err)
		}

		switch tgcPhase {
		case "run":
			goPath, ok := os.LookupEnv("GOPATH")
			if !ok {
				return fmt.Errorf("did not provide GOPATH environment variable")
			}
			ctlr := source.NewController(goPath, "modular-magician", "", rnr)
			state, err := runTGCIntegrationTests(args[0], args[5], "modular-magician", rnr, ctlr)
			if err != nil {
				return err
			}
			if err := rnr.WriteFile(tgcStatusFile, state); err != nil {
				return fmt.Errorf("error writing TGC status file %s: %w", tgcStatusFile, err)
			}
			return nil
		case "post":
			githubToken, ok := lookupGithubTokenOrFallback("GITHUB_TOKEN_MAGIC_MODULES")
			if !ok {
				return fmt.Errorf("did not provide GITHUB_TOKEN_MAGIC_MODULES or GITHUB_TOKEN environment variables")
			}
			rawState, err := rnr.ReadFile(tgcStatusFile)
			if err != nil {
				if os.IsNotExist(err) {
					fmt.Printf("No TGC integration status file at %s; skipping status update\n", tgcStatusFile)
					return nil
				}
				return fmt.Errorf("error reading TGC status file %s: %w", tgcStatusFile, err)
			}
			gh := github.NewClient(githubToken)
			return postTGCIntegrationStatus(args[0], args[1], args[2], args[3], args[4], args[5], strings.TrimSpace(rawState), gh)
		case "all":
			goPath, ok := os.LookupEnv("GOPATH")
			if !ok {
				return fmt.Errorf("did not provide GOPATH environment variable")
			}
			githubToken, ok := lookupGithubTokenOrFallback("GITHUB_TOKEN_MAGIC_MODULES")
			if !ok {
				return fmt.Errorf("did not provide GITHUB_TOKEN_MAGIC_MODULES or GITHUB_TOKEN environment variables")
			}
			ctlr := source.NewController(goPath, "modular-magician", "", rnr)
			gh := github.NewClient(githubToken)
			return execTestTGCIntegration(args[0], args[1], args[2], args[3], args[4], args[5], "modular-magician", rnr, ctlr, gh)
		default:
			return fmt.Errorf("invalid --phase %q: must be one of all, run, post", tgcPhase)
		}
	},
}

func execTestTGCIntegration(prNumber, mmCommit, buildID, projectID, buildStep, ghRepo, githubUsername string, rnr ExecRunner, ctlr *source.Controller, gh GithubClient) error {
	repo, shouldRun, err := prepareTGCIntegrationRepo(prNumber, ghRepo, githubUsername, rnr, ctlr)
	if err != nil || !shouldRun {
		return err
	}

	targetURL := fmt.Sprintf("https://console.cloud.google.com/cloud-build/builds;region=global/%s;step=%s?project=%s", buildID, buildStep, projectID)
	if err := gh.PostBuildStatus(prNumber, ghRepo+"-test-integration", "pending", targetURL, mmCommit); err != nil {
		return fmt.Errorf("error posting build status: %w", err)
	}

	state, err := executeTGCIntegrationCommands(repo, githubUsername, "auto-pr-"+prNumber, rnr)
	if err != nil {
		return err
	}

	return postTGCIntegrationStatus(prNumber, mmCommit, buildID, projectID, buildStep, ghRepo, state, gh)
}

func runTGCIntegrationTests(prNumber, ghRepo, githubUsername string, rnr ExecRunner, ctlr *source.Controller) (string, error) {
	repo, shouldRun, err := prepareTGCIntegrationRepo(prNumber, ghRepo, githubUsername, rnr, ctlr)
	if err != nil {
		return "", err
	}
	if !shouldRun {
		return "skipped", nil
	}
	return executeTGCIntegrationCommands(repo, githubUsername, "auto-pr-"+prNumber, rnr)
}

func prepareTGCIntegrationRepo(prNumber, ghRepo, githubUsername string, rnr ExecRunner, ctlr *source.Controller) (*source.Repo, bool, error) {
	newBranch := "auto-pr-" + prNumber
	oldBranch := newBranch + "-old"

	newSHA, newErr := rnr.ReadFile(fmt.Sprintf("/workspace/commitSHA_%s_%s.txt", githubUsername, ghRepo))
	oldSHA, oldErr := rnr.ReadFile(fmt.Sprintf("/workspace/commitSHA_%s_%s-old.txt", githubUsername, ghRepo))
	if newErr == nil && oldErr == nil {
		if trimmedNew := strings.TrimSpace(newSHA); trimmedNew != "" && trimmedNew == strings.TrimSpace(oldSHA) {
			fmt.Println("Skipping tests: No diffs generated")
			return nil, false, nil
		}
	}

	repo := &source.Repo{
		Name:   ghRepo,
		Branch: newBranch,
	}
	ctlr.SetPath(repo)
	if err := ctlr.Clone(repo); err != nil {
		return nil, false, fmt.Errorf("error cloning repo: %w", err)
	}
	if err := ctlr.Fetch(repo, oldBranch); err != nil {
		return nil, false, fmt.Errorf("error fetching old branch: %w", err)
	}
	changedFiles, err := ctlr.DiffNameOnly(repo, oldBranch, newBranch)
	if err != nil {
		return nil, false, fmt.Errorf("error diffing repo: %w", err)
	}
	// DiffNameOnly splits empty git diff output into []string{""}; drop blank
	// entries so empty diffs don't log a blank "current file:" line.
	changedFiles = slices.DeleteFunc(changedFiles, func(f string) bool { return f == "" })

	if !shouldRunTests(changedFiles) {
		fmt.Println("Skipping tests: No relevant go files changed")
		return nil, false, nil
	}

	fmt.Println("Running tests: Relevant go files changed!")
	return repo, true, nil
}

func executeTGCIntegrationCommands(repo *source.Repo, githubUsername, newBranch string, rnr ExecRunner) (string, error) {
	if err := rnr.PushDir(repo.Path); err != nil {
		return "", fmt.Errorf("error changing to repo dir: %w", err)
	}
	defer rnr.PopDir()

	if _, err := rnr.Run("go", []string{"mod", "edit", "-replace", fmt.Sprintf("github.com/hashicorp/terraform-provider-google-beta=github.com/%s/terraform-provider-google-beta@%s", githubUsername, newBranch)}, nil); err != nil {
		fmt.Println("Error running go mod edit: ", err)
	}
	if _, err := rnr.Run("go", []string{"mod", "tidy"}, nil); err != nil {
		fmt.Println("Error running go mod tidy: ", err)
	}

	if _, err := rnr.Run("make", []string{"build"}, nil); err != nil {
		fmt.Println("Error running make build: ", err)
	}
	state := "success"
	if _, err := rnr.Run("make", []string{"test-integration"}, nil); err != nil {
		fmt.Println("Error running make test-integration: ", err)
		state = "failure"
	}
	return state, nil
}

func postTGCIntegrationStatus(prNumber, mmCommit, buildID, projectID, buildStep, ghRepo, state string, gh GithubClient) error {
	if state == "skipped" {
		fmt.Println("TGC integration tests were skipped; not posting build status")
		return nil
	}
	if state != "success" && state != "failure" {
		return fmt.Errorf("unexpected TGC integration test state %q", state)
	}
	targetURL := fmt.Sprintf("https://console.cloud.google.com/cloud-build/builds;region=global/%s;step=%s?project=%s", buildID, buildStep, projectID)
	if err := gh.PostBuildStatus(prNumber, ghRepo+"-test-integration", state, targetURL, mmCommit); err != nil {
		return fmt.Errorf("error posting build status: %w", err)
	}
	return nil
}

func shouldRunTests(changedFiles []string) bool {
	for _, file := range changedFiles {
		fmt.Println("current file:", file)
		if !strings.HasSuffix(file, ".go") {
			continue
		}

		// Handle pkg/services/ and its exceptions
		if strings.HasPrefix(file, "pkg/") {
			if strings.HasPrefix(file, "pkg/cai2hcl/") || strings.HasPrefix(file, "pkg/tfplan2cai/") || strings.HasPrefix(file, "pkg/caiasset/") {
				return true
			}
			continue
		}

		// Skip the fully ignored directories
		if strings.HasPrefix(file, "cai2hcl/") || strings.HasPrefix(file, "caiasset/") || strings.HasPrefix(file, "tfplan2cai/") {
			continue
		}

		// If a .go file makes it this far, it needs testing
		return true
	}

	return false
}

func init() {
	testTGCIntegrationCmd.Flags().StringVar(&tgcPhase, "phase", "all", "Execution phase: all, run (no GitHub token), or post (GitHub status only)")
	testTGCIntegrationCmd.Flags().StringVar(&tgcStatusFile, "status-file", "/workspace/tgc_integration_status.txt", "Path to intermediate TGC integration test status file used between run and post phases")
	rootCmd.AddCommand(testTGCIntegrationCmd)
}
