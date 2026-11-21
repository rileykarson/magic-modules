package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/GoogleCloudPlatform/magic-modules/tools/doc-backfill/backfill"
)

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
}

func runCLI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doc-backfill", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var opts backfill.Options
	fs.StringVar(&opts.RepoRoot, "repo-root", "", "Path to magic-modules repository root (auto-detected if omitted)")
	fs.StringVar(&opts.DocsDir, "docs-dir", "", "Override path to Registry Markdown resource docs (defaults to <repo-root>/mmv1/third_party/terraform/website/docs/r)")
	fs.StringVar(&opts.ServicesDir, "services-dir", "", "Override path to handwritten Go services root (defaults to <repo-root>/mmv1/third_party/terraform/services)")
	fs.BoolVar(&opts.Write, "write", false, "Write patched .go and .go.tmpl files to disk (default: dry-run)")
	fs.BoolVar(&opts.Check, "check", false, "Exit with code 1 if any file has pending backfill diffs (merge-check enforcement)")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected positional arguments: %v\n", fs.Args())
		return 2
	}

	res, err := backfill.Run(opts)
	if err != nil {
		fmt.Fprintf(stderr, "doc-backfill error: %v\n", err)
		return 2
	}

	actionLabel := "dry-run"
	if opts.Write {
		actionLabel = "written"
	} else if opts.Check {
		actionLabel = "check"
	}

	fmt.Fprintf(
		stdout,
		"doc-backfill (%s): docs=%d resources_indexed=%d resources_matched=%d fields_populated=%d fields_updated=%d fields_unchanged=%d res_descriptions=%d skipped_non_literal=%d files_modified=%d total_edits=%d\n",
		actionLabel,
		res.DocsParsed,
		res.ResourcesIndexed,
		res.ResourcesMatched,
		res.FieldsPopulated,
		res.FieldsUpdated,
		res.FieldsUnchanged,
		res.ResourceDescriptionsPatched,
		res.SkippedNonLiteral,
		res.FilesModified,
		res.TotalEdits,
	)

	if opts.Check && res.HasPendingChanges() {
		fmt.Fprintf(stderr, "doc-backfill --check failed: %d file(s) have %d pending documentation backfill edit(s)\n", res.FilesModified, res.TotalEdits)
		for _, mf := range res.ModifiedFiles {
			fmt.Fprintf(stderr, "  - %s (%d edit(s))\n", mf.FilePath, mf.AppliedCount)
		}
		return 1
	}

	return 0
}
