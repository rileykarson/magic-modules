---
name: unit-test-scope
description: When to write unit tests vs acceptance tests, and avoiding test bloat.
topics: [test]
task_types: [bug-fix, test-fix, field-add, new-resource]
source: authored
status: draft
last_verified: 2026-12-23
---

# Unit Test Scope & Bloat Prevention

Unit tests in `mmv1/third_party/terraform/services/*/*_test.go` and `*_internal_test.go` (as well as `mmv1/` and `.ci/magician/`) verify isolated Go logic. They should target reusable logic and systemic patterns, not one-off declarative schema definitions.

## When to Write Unit Tests

Write unit tests for custom functions with algorithmic logic, branching, or parsing:
- **Diff suppress functions** (`*DiffSuppress`): e.g. evaluating equivalent string encodings or ignoring default values.
- **Custom validation functions** (`ValidateFunc`): testing regex matches or domain-specific input rules.
- **State upgraders & parsers**: string parsing, URL parsing, or resource ID deconstruction.
- **Custom expanders/flatteners**: complex data transformations with branching.

**Why:** These functions contain custom execution logic that could regress if modified. For a reference implementation, see [Add unit tests (`docs/content/test/test.md`)](../../../docs/content/test/test.md#add-unit-tests).

## Use Existing Helpers First

Reuse helpers already in Magic Modules instead of writing bespoke mocks or harnesses.

| Helper | Location | Use for |
| --- | --- | --- |
| `tpgresource.ResourceDiffMock`, `tpgresource.ResourceDataMock`, `tpgresource.SetupTestResourceDataFromConfigMap` | [resource_test_utils.go](../../../mmv1/third_party/terraform/tpgresource/resource_test_utils.go) | Mocking `CustomizeDiff` (`ResourceDiffMock`), basic `ResourceData` interfaces (`ResourceDataMock`), or building a populated `*schema.ResourceData` from a schema and config map (wraps SDKv2 `schema.TestResourceDataRaw`, which can also be called directly). |
| `verify.TestStringValidationCases`, `verify.StringValidationTestCase` | [validation.go](../../../mmv1/third_party/terraform/verify/validation.go) | Table-driven tests for `schema.SchemaValidateFunc` string validators (e.g. `validateRecordNameTrailingDot`). |
| `cmp.Diff` | `github.com/google/go-cmp/cmp` | Structural equality assertions (already in `go.mod` for `mmv1/third_party/terraform/`, `mmv1/`, `.ci/magician/`, and `tools/`). Prefer over `reflect.DeepEqual` and manual field-by-field checks. |
| `yaml.Unmarshal` | `gopkg.in/yaml.v3` | Parsing compact YAML snippets in `mmv1/api/` tests (e.g. `mmv1/api/resource/step_test.go`) instead of massive nested struct literals. |
| `newSandbox(t)` | [sandbox_test.go](../../../.ci/magician/cmd/sandbox_test.go) | Isolated temp git repo and command-intercepting runner for git/CLI tests in `.ci/magician/cmd/`. |

**Why:** Reusing shared helpers keeps tests shorter, avoids subtly divergent mock behavior, and matches existing repository conventions.

## Do NOT Use Unit Tests For

- **Declarative Schema Properties**: Do NOT write unit tests that mock `r.Validate(c)` simply to check declarative schema properties (e.g. `Required`, `Optional`, `AtLeastOneOf`, `ConflictsWith`, `Default`).
  - **Why:** The Terraform SDK already tests its schema engine. Testing single declarative field permutations adds high-maintenance test bloat.
- **Redundant Mock-HTTP CRUD/LRO Tests**: Do NOT add large `httptest.NewServer` CRUD/LRO unit tests for standard create/read/update paths already covered by acceptance tests.
  - **Why:** Acceptance tests verify real request/response shapes via VCR. Reserve mock-HTTP unit tests for branches acceptance tests cannot practically exercise (e.g., `deletion_policy` modes, transient retry/error paths, custom error decoding).
- **Trivial 1:1 Expand/Flatten Pass-Throughs**: Do NOT unit-test expanders or flatteners that copy fields verbatim with no branching, defaulting, or normalization.
  - **Why:** Acceptance tests with `ImportStateVerify` already cover straight mapping without duplicating the field list in Go tests.
- **`unsafe.Pointer` / Reflection Hacks**: Do NOT use `unsafe.Pointer` or reflection to mutate unexported SDKv2 fields.
  - **Why:** These couple tests to private SDKv2 internals and break silently or panic on dependency upgrades. Use the helpers above or test via an acceptance test instead.
- **One-Off Typo Fixes**: Do NOT add persistent unit tests for one-off typos or copy-paste slice errors.
  - **Why:** These are covered by standard acceptance tests (`TestAcc*`) or verified ephemerally during triage reproduction.
- **Ephemeral Debug Tests**: Remove any ad-hoc unit tests created solely to reproduce an issue locally before finalizing a PR.

## Keep Unit Tests Small & Readable

- **Table-driven tests with small builders**: Prefer `[]struct{...}` or `map[string]struct{...}` loops over copy-pasted `t.Run` blocks; when cases share fixture boilerplate, add a small local builder closure so each case lists only the fields that vary.
- **Proportionality heuristic**: If the test harness is more complex than the production change, narrow the test to the branching logic or reuse an existing helper rather than building a bespoke mock.

**Why:** Concise, focused tests fail clearly and stay easy to maintain across schema and SDK updates.
