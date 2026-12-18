# `mmv1lint`

Change-scoped lint checks for Magic Modules conventions. Invoked via `tools/template-check mmv1-lint` (run in CI `template-checks` and locally via `make check`), passing each modified or added file's `Before` and `After` contents so rules can parse and compare structure directly.

## Layout

- `lint.go` — public entry point (`ChangedFile`, `Finding`, `Rule`, `Pathspecs`, `CheckFiles`) and rule registry (`allRules`)
- `<rule>.go` / `<rule>_test.go` — one self-contained file and unit test file per rule

## Rules

- `unspecified-enum` (`unspecified_enum.go`) — disallows adding `*_UNSPECIFIED` values under `enum_values` in `mmv1/products/*.yaml`.
- `unjustified-skip` (`unjustified_skip_yaml.go`) — requires a justification comment for `skip_vcr: true` / `exclude_test: true` / `skip_func` in `mmv1/products/*.yaml`, and validates `YYYY-MM-DD` date literals in `SkipTestUntil(...)` calls within `skip_func`.
- `unjustified-ignore-read` (`unjustified_ignore_read.go`) — requires a justification comment for `ignore_read: true` and non-standard `ignore_read_extra` entries in `mmv1/products/*.yaml` / `*.yml`.
- `yaml-anchor` (`yaml_anchor.go`) — disallows adding YAML anchors (`&...`) and aliases (`*...`) in `mmv1/products/*.yaml` / `*.yml`.
- `exact-version-beta` (`exact_version_beta.go`) — disallows adding `exact_version: beta` in `mmv1/products/*.yaml` / `*.yml` (silently excludes the field from nightly/private/internal providers; use `min_version: beta` instead).
- `redundant-beta-min-version` (`redundant_beta_min_version.go`) — disallows redundant `min_version: beta` on fields inside an already beta-only resource or ancestor field in `mmv1/products/*.yaml` / `*.yml`.
- `ignore-read-in-array` (`ignore_read_in_array.go`) — disallows `ignore_read: true` inside an `Array` of `NestedObject` in `mmv1/products/*.yaml` / `*.yml` (tpg#23630).
- `immutable-update-timeout` (`immutable_update_timeout.go`) — disallows `timeouts.update_minutes` and `async.operation.timeouts.update_minutes` on `immutable: true` resources without `update_url`, top-level `KeyValueLabels`, or `virtual_fields`.
- `redundant-behavior-prefix` (`redundant_behavior_prefix.go`) — disallows redundant leading API/proto field-behavior prefixes (`Optional.`, `Required.`, `Output only.`, `Input only.`, `Immutable.`, `Non-empty default.`, `Unordered list.`, `Deprecated.`, `Response only.`, and bracketed/colon variants; `Identifier.` is allowed) in field `description` values in `mmv1/products/*.yaml`.
- `unguarded-beta-test` (`unguarded_beta_test_rule.go`) — rejects `google-beta` provider / `ProtoV5ProviderBetaFactories` references in plain `services/*_test.go` files (must use `*_test.go.tmpl` with a version guard).
- `time-sleep-in-test` (`time_sleep_in_test_rule.go`) — rejects raw `time.Sleep(...)` in handwritten service tests and test-only template fragments (use `acctest.Sleep` / `acctest.SleepTestCheckFunc`).
- `unjustified-skip` (`unjustified_skip_go.go`) — requires a justification comment for bare `t.Skip` / `t.Skipf` / `t.SkipNow` / `acctest.SkipIfVcr` / `acctest.SkipTestUntil` calls in Go tests, and validates `YYYY-MM-DD` date string literals in `acctest.SkipTestUntil`.
- `unjustified-import-ignore` (`unjustified_import_ignore.go`) — requires a justification comment for non-standard string literal entries in `ImportStateVerifyIgnore` in Go tests.
- `missing-update-plancheck` (`missing_update_plancheck_rule.go`) — requires `ConfigPlanChecks` on newly added non-initial `Config` steps in `[]resource.TestStep` in service Go tests (skipping `ImportState`, `RefreshState`, `PlanOnly`, `Destroy`, `ExpectError`, `ExpectNonEmptyPlan`, and `SkipFunc` steps).
- `inline-pem-in-test` (`inline_pem_in_test_rule.go`) — rejects inline or split PEM key/certificate headers in service Go tests and sample `.tf.tmpl` files (excluding `test-fixtures/`).
- `sample-primary-resource-id` (`sample_primary_resource_id.go`) — rejects unqualified `{{.PrimaryResourceId}}` in `mmv1/templates/terraform/samples/services/*.tf.tmpl` (use `{{$.PrimaryResourceId}}`).
- `default-logging-mutation` (`default_logging_mutation_rule.go`) — rejects mutating `_Default`/`_Required` via `google_logging_project_sink` or `google_logging_project_bucket_config` in tests and samples without an ephemeral `google_project`.
- `test-func-naming` (`test_func_naming.go`) — enforces `TestAcc...` naming for acceptance tests invoking `VcrTest`/`resource.Test` and rejects the `TestAcc` prefix on pure unit tests.
- `fragment-package-decl` (`fragment_package_decl.go`) — rejects `package` declarations inside injected Go template fragments under `mmv1/templates/terraform/<subdir>/`.
- `duplicate-constant-func` (`duplicate_constant_func.go`) — flags top-level helper functions added to both `constants/` or `custom_code/` templates and handwritten `*_test.go{,.tmpl}` files in the same diff.
- `bundled-ci-infra` (`bundled_ci_infra.go`) — rejects bundling `.ci/infra/terraform/main.tf` edits with `mmv1/` changes in the same diff.
- `agents-doc-hygiene` (`agents_doc_hygiene.go`) — checks `AGENTS.md` and `.agents/*.md` (excluding `.agents/archive/`) for verbatim `SKILL_TEMPLATE.md` placeholders, `googleapis/magic-modules` typos, and broken relative markdown links outside code blocks/spans.

## Adding a rule

1. Add `<rule>.go` defining a `Rule` value (name, git pathspecs, and `Check([]ChangedFile) ([]Finding, error)` function) and `<rule>_test.go` with unit tests.
2. Register the rule in `allRules` in `lint.go` (`Pathspecs()` is derived automatically from registered rules).
3. Document the rule in the list above.
