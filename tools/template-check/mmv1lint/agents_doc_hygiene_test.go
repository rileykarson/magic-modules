package mmv1lint

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestAgentsDocHygiene(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	mustWrite("docs/existing.md", "# Existing\n")
	mustWrite(".agents/knowledge/index.md", "# Index\n")

	tests := []struct {
		name         string
		repoRoot     string
		files        []ChangedFile
		wantFindings []Finding
	}{
		{
			name:     "flags placeholders, wrong org, and broken relative links",
			repoRoot: root,
			files: []ChangedFile{
				{
					Path: ".agents/skills/my-skill/SKILL.md",
					After: []byte(`# My Skill
Provide the exact bash commands the agent should run to verify things.
Instructions on how the agent should verify the command succeeded.
See https://github.com/googleapis/magic-modules for details.
Read [missing](missing.md#section) and [` + "`code-label`" + `](../../knowledge/nope.md?x=1).
Escape [root](../../../../../etc/passwd).
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "agents-doc-hygiene",
					File:    ".agents/skills/my-skill/SKILL.md",
					LineNum: 2,
					Line:    "Provide the exact bash commands the agent should run to verify things.",
					Message: "remove verbatim `SKILL_TEMPLATE.md` placeholder text \"Provide the exact bash commands the agent should run\"",
				},
				{
					Rule:    "agents-doc-hygiene",
					File:    ".agents/skills/my-skill/SKILL.md",
					LineNum: 3,
					Line:    "Instructions on how the agent should verify the command succeeded.",
					Message: "remove verbatim `SKILL_TEMPLATE.md` placeholder text \"Instructions on how the agent should verify the command succeeded\"",
				},
				{
					Rule:    "agents-doc-hygiene",
					File:    ".agents/skills/my-skill/SKILL.md",
					LineNum: 4,
					Line:    "See https://github.com/googleapis/magic-modules for details.",
					Message: "use `GoogleCloudPlatform/magic-modules` instead of `googleapis/magic-modules`",
				},
				{
					Rule:    "agents-doc-hygiene",
					File:    ".agents/skills/my-skill/SKILL.md",
					LineNum: 5,
					Line:    "Read [missing](missing.md#section) and [`code-label`](../../knowledge/nope.md?x=1).",
					Message: "broken relative markdown link \"missing.md#section\" (resolved to \".agents/skills/my-skill/missing.md\")",
				},
				{
					Rule:    "agents-doc-hygiene",
					File:    ".agents/skills/my-skill/SKILL.md",
					LineNum: 5,
					Line:    "Read [missing](missing.md#section) and [`code-label`](../../knowledge/nope.md?x=1).",
					Message: "broken relative markdown link \"../../knowledge/nope.md?x=1\" (resolved to \".agents/knowledge/nope.md\")",
				},
				{
					Rule:    "agents-doc-hygiene",
					File:    ".agents/skills/my-skill/SKILL.md",
					LineNum: 6,
					Line:    "Escape [root](../../../../../etc/passwd).",
					Message: "broken relative markdown link \"../../../../../etc/passwd\" (resolved to \"../../etc/passwd\")",
				},
			},
		},
		{
			name:     "allows valid links, in-memory files, external schemes, placeholders, and code spans/fences",
			repoRoot: root,
			files: []ChangedFile{
				{
					Path:  ".agents/new_doc.md",
					After: []byte("# New doc\n"),
				},
				{
					Path: "AGENTS.md",
					After: []byte("# Agents\n" +
						"See GoogleCloudPlatform/magic-modules.\n" +
						"Valid: [doc](docs/existing.md#top) and [dir](.agents/knowledge/) and [angle](<docs/existing.md>).\n" +
						"Titled: [doc](docs/existing.md \"Title\") and [`index`](.agents/knowledge/index.md).\n" +
						"In-memory: [new](.agents/new_doc.md).\n" +
						"Skipped: [anchor](#sec) [http](http://x) [https](https://x) [mail](mailto:a@b) [file](file:///tmp/x) [abs](/etc/hosts).\n" +
						"Templates: [a](docs/<svc>/README.md) [b](docs/{svc}.md) [c](docs/[svc].md) [d](docs/*.md) [e](<https://example.com>).\n" +
						"Inline code: `googleapis/magic-modules` `[bad](missing.md)` ``[bad2](missing2.md)`` ```googleapis/magic-modules```.\n" +
						"```markdown\n" +
						"Provide the exact bash commands the agent should run\n" +
						"googleapis/magic-modules\n" +
						"[bad](missing.md)\n" +
						"```\n" +
						"~~~\n" +
						"Instructions on how the agent should verify the command succeeded\n" +
						"~~~\n"),
				},
			},
		},
		{
			name:     "skips SKILL_TEMPLATE.md placeholders, archive docs, deleted files, and non-agent docs",
			repoRoot: root,
			files: []ChangedFile{
				{
					Path: ".agents/skills/SKILL_TEMPLATE.md",
					After: []byte(`Provide the exact bash commands the agent should run
Instructions on how the agent should verify the command succeeded
`),
				},
				{
					Path:  ".agents/archive/old.md",
					After: []byte("googleapis/magic-modules [bad](missing.md)\n"),
				},
				{
					Path:   ".agents/deleted.md",
					Before: []byte("googleapis/magic-modules\n"),
					After:  nil,
				},
				{
					Path:  "docs/README.md",
					After: []byte("googleapis/magic-modules\n"),
				},
			},
		},
		{
			name:     "still checks wrong org in SKILL_TEMPLATE.md",
			repoRoot: root,
			files: []ChangedFile{
				{
					Path:  ".agents/skills/SKILL_TEMPLATE.md",
					After: []byte("See googleapis/magic-modules\n"),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "agents-doc-hygiene",
					File:    ".agents/skills/SKILL_TEMPLATE.md",
					LineNum: 1,
					Line:    "See googleapis/magic-modules",
					Message: "use `GoogleCloudPlatform/magic-modules` instead of `googleapis/magic-modules`",
				},
			},
		},
		{
			name:     "diff-scoped ignores pre-existing violations",
			repoRoot: root,
			files: []ChangedFile{
				{
					Path: "AGENTS.md",
					Before: []byte(`googleapis/magic-modules
[old](missing.md)
`),
					After: []byte(`googleapis/magic-modules
[old](missing.md)
[new](also_missing.md)
`),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "agents-doc-hygiene",
					File:    "AGENTS.md",
					LineNum: 3,
					Line:    "[new](also_missing.md)",
					Message: "broken relative markdown link \"also_missing.md\" (resolved to \"also_missing.md\")",
				},
			},
		},
		{
			name:     "empty repoRoot skips link existence checks but still checks text rules",
			repoRoot: "",
			files: []ChangedFile{
				{
					Path:  "AGENTS.md",
					After: []byte("[unknown](missing.md)\ngoogleapis/magic-modules\n"),
				},
			},
			wantFindings: []Finding{
				{
					Rule:    "agents-doc-hygiene",
					File:    "AGENTS.md",
					LineNum: 2,
					Line:    "googleapis/magic-modules",
					Message: "use `GoogleCloudPlatform/magic-modules` instead of `googleapis/magic-modules`",
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := checkAgentsDocHygiene(tc.files, tc.repoRoot)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.wantFindings, got); diff != "" {
				t.Errorf("findings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
