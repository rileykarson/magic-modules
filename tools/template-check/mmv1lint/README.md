# `mmv1lint`

Diff-scoped lint checks for Magic Modules product YAMLs, Go template fragments, and handwritten Terraform provider tests. Invoked via `tools/template-check mmv1-lint` (run in CI `template-checks` and locally via `make check`).

## Layout

- `diff.go` — unified diff parser (`FileDiff`, `Hunk`, `Line` with 1-based post-change line numbers)
- `lint.go` — public entry point (`Rule`, `Finding`, `Pathspecs`, `CheckDiff`, `CheckParsedDiff`) and rule registry (`allRules`)
- `<rule>.go` / `<rule>_test.go` — one self-contained file and unit test file per rule

## Rules

- `unjustified-skip` (`unjustified_skip.go`) — requires a justification comment for `skip_vcr: true` / `exclude_test: true` in product YAMLs and bare `t.Skip` / `t.SkipNow` / `acctest.SkipIfVcr` calls in Go tests.
- `unspecified-enum` (`unspecified_enum.go`) — disallows adding `*_UNSPECIFIED` values under `enum_values` in product YAMLs.
- `unguarded-beta-test` (`unguarded_beta_test_rule.go`) — rejects `google-beta` provider / `ProtoV5ProviderBetaFactories` references in plain `services/*_test.go` files (must use `*_test.go.tmpl` with a version guard).
- `time-sleep-in-test` (`time_sleep_in_test_rule.go`) — rejects raw `time.Sleep(...)` in handwritten service tests and test-only template fragments (use `acctest.Sleep` / `acctest.SleepTestCheckFunc`).
- `test-func-naming` (`test_func_naming.go`) — enforces `TestAcc...` naming for acceptance tests invoking `VcrTest`/`resource.Test` and rejects `TestAcc` prefix on pure unit tests.
- `fragment-package-decl` (`fragment_package_decl.go`) — rejects `package` declarations inside injected Go template fragments under `mmv1/templates/terraform/<subdir>/`.
- `duplicate-constant-func` (`duplicate_constant_func.go`) — flags top-level helper functions added to both `constants/` or `custom_code/` templates and handwritten `*_test.go{,.tmpl}` files in the same diff.

## Adding a rule

1. Add `<rule>.go` defining a `Rule` value (name, git pathspecs, and `Check([]FileDiff, fs.FS) []Finding` function) and `<rule>_test.go` with unit tests.
2. Register the rule in `allRules` in `lint.go` (`Pathspecs()` is derived automatically from registered rules).
3. Document the rule in the list above.
