# `cassette-seed`

Go CLI for MMv1 sample migrations. It seeds VCR cassettes for generated tests that add `ImportBlockWithResourceIdentity` steps (which emit extra read-only `GET` calls absent from `main` cassettes).

- Source: `tools/cassette-seed/`
- Build: `cd tools/cassette-seed && GOWORK=off go build -o /tmp/cassette-seed .`
- Unit tests: `cd tools/cassette-seed && GOWORK=off go test -v ./...`

## Security & Integrity Invariants

1. **Verbatim `.seed`**: Copied byte-for-byte (`SHA-256(old.seed) == SHA-256(new.seed)`).
2. **Verbatim `200 OK` `GET` clones only**: Uses `gopkg.in/yaml.v3` `yaml.Node` to parse, validate, and audit every interaction, inserting **only** exact verbatim clones of existing `request.method == "GET"` and `response.code == 200` (integer, `response.status` starting with `200` if present) interactions. On standard block-style `go-vcr` cassettes, `yaml.Node` line coordinates splice the exact raw byte ranges so every untouched line stays byte-for-byte identical (zero re-indentation or quoting drift; falls back to `yaml.Node` deep-copy encoding on non-standard layouts). When 0 clones are needed (`--strict` or empty trace), `.yaml` is copied byte-for-byte verbatim.
3. **Zero mutations**: Never adds, removes, reorders, or edits any `POST`, `PATCH`, `PUT`, `DELETE`, `HEAD`, `OPTIONS`, or non-`200` interaction (including `404`s), nor any URL, header, body, status code, or top-level metadata key.
4. **Immediate placement**: Every cloned `GET` is inserted immediately after the exact `200 OK` `GET` interaction it cloned (processed in descending index order so earlier indices never shift), keeping it before any subsequent `PATCH`/`DELETE`/`404`.
5. **Fail loud, never fake**: During an `ImportBlockWithResourceIdentity` step, the tracer fails immediately on any non-`GET` request or any `GET` `(stripStandardQueryParams(url), X-Goog-Api-Version)` that was not previously observed returning `200 OK` (and invalidates prior `200 OK` entries if a later `GET` to the same key returned non-`200`, so a clone can never shadow a `404`). It also fails if the `.yaml` cassette is missing (preventing `go-vcr`'s silent fallback to `ModeRecording`).
6. **Isolated worktrees only**: `trace-patch` refuses to touch `~/magic-modules` or the primary downstream checkouts. **Never** commit `vcr_identity_trace.go` or `vcr_utils.go` edits.

## Subcommands

```bash
BIN="/tmp/cassette-seed"
```

### 1. `trace-patch` (Migrators)

Applies or reverts a minimal, strictly-local hook in `<provider-dir>/google-beta/acctest/` (or `google/acctest/`): injects 2 hook calls into `vcr_utils.go` (`VcrTest` and `HandleVCRConfiguration`) and creates `vcr_identity_trace.go`.

When `VCR_IDENTITY_TRACE_DIR` is unset/empty, behavior is identical to stock `vcr_utils.go`.

When `VCR_IDENTITY_TRACE_DIR` is set and `VCR_MODE=REPLAYING`:
- Tracks `inIdentityImportStep` per `t.Name()` (safe for `t.Parallel()` and subtests) via `PreConfig` / `SkipFunc`, and clears it immediately after `terraform plan` + saved-plan inspection via `ImportPlanChecks.PreApply` (plus `ErrorCheck`, `CheckDestroy`, and `t.Failed()`), before `resource.Test`'s deferred post-test `Destroy` / `CheckDestroy` runs.
- On passing, non-skipped tests, writes `$VCR_IDENTITY_TRACE_DIR/<vcrFileName(t.Name())>.trace.json`:
  ```json
  {
    "test_name": "TestAccFoo_bar",
    "clone_indices": [5, 11],
    "total_extra_gets": 2
  }
  ```

```bash
# Apply (idempotent)
"$BIN" trace-patch --provider-dir "$BETA_WT"

# Run test(s) with unmodified baseline cassette(s) staged under NEW_TEST name
VCR_IDENTITY_TRACE_DIR="$TRACE_DIR" VCR_PATH="$TRACE_IN_DIR" VCR_MODE=REPLAYING \
  GOWORK=off TF_ACC=1 TF_ACC_REFRESH_AFTER_APPLY=1 TF_SCHEMA_PANIC_ON_ERROR=1 \
  GOOGLE_USE_DEFAULT_CREDENTIALS=true GOOGLE_OAUTH_ACCESS_TOKEN=dummy-vcr-replay-token \
  GOOGLE_PROJECT=ci-test-project-188019 GOOGLE_REGION=us-central1 GOOGLE_ZONE=us-central1-a \
  go test ./google-beta/services/<pkg> -v -run="^${NEW_TEST}\$" -timeout 10m -vet=off \
    -ldflags="-X=github.com/hashicorp/terraform-provider-google-beta/version.ProviderVersion=acc"

# Revert before final stock replay verification
"$BIN" trace-patch --provider-dir "$BETA_WT" --revert
git -C "$BETA_WT" status --short google-beta/acctest/   # must be empty
```

> **Note:** For `mode == "strict"` tests (cassettes that already pass with 0 extra `GET`s), do **not** set `VCR_IDENTITY_TRACE_DIR`.

### 2. `augment` (Migrators)

Copies `--old-seed` verbatim, inserts cloned `200 OK` `GET`s from `--trace`, independently runs `verify-audit` on the output **before** atomically writing `--out-seed` / `--out-yaml`, and writes `--audit-out` JSON.

```bash
# Identity-import clone mode
"$BIN" augment \
  --old-seed "$RAW_VCR/${OLD_TEST}.seed" \
  --old-yaml "$RAW_VCR/${OLD_TEST}.yaml" \
  --trace "$TRACE_DIR/${NEW_TEST}.trace.json" \
  --out-seed "$SEEDED_VCR/${NEW_TEST}.seed" \
  --out-yaml "$SEEDED_VCR/${NEW_TEST}.yaml" \
  --audit-out "$AUDIT_DIR/${NEW_TEST}.audit.json"

# Strict 1:1 mode (--trace optional; rejects non-empty trace if given)
"$BIN" augment --strict \
  --old-seed "$RAW_VCR/${OLD_TEST}.seed" \
  --old-yaml "$RAW_VCR/${OLD_TEST}.yaml" \
  --out-seed "$SEEDED_VCR/${NEW_TEST}.seed" \
  --out-yaml "$SEEDED_VCR/${NEW_TEST}.yaml" \
  --audit-out "$AUDIT_DIR/${NEW_TEST}.audit.json"
```

Optional flags: `--old-test <name>`, `--new-test <name>` (defaults derived from filenames / `trace.test_name`). Output paths must differ from input paths.

Audit JSON schema:
```json
{
  "old_test": "TestAccFoo_old",
  "new_test": "TestAccFoo_new",
  "seed_sha256": "...",
  "old_yaml_sha256": "...",
  "new_yaml_sha256": "...",
  "old_interaction_count": 12,
  "new_interaction_count": 14,
  "cloned_get_count": 2,
  "cloned_indices": [5, 11],
  "non_get_diffs": 0,
  "body_mutations": 0,
  "non_200_clones": 0,
  "verified": true
}
```

### 3. `verify-audit` (Migrators & Verifiers)

Independently proves by two-pointer `yaml.Node` sequence alignment that `--new-yaml` equals `--old-yaml` plus **only** exact verbatim duplicates of immediately-preceding `200 OK` `GET` interactions, and `SHA-256(old.seed) == SHA-256(new.seed)`. Exits non-zero on any discrepancy.

```bash
"$BIN" verify-audit \
  --old-seed "$RAW_VCR/${OLD_TEST}.seed" \
  --old-yaml "$RAW_VCR/${OLD_TEST}.yaml" \
  --new-seed "$SEEDED_VCR/${NEW_TEST}.seed" \
  --new-yaml "$SEEDED_VCR/${NEW_TEST}.yaml"
```

Optional flags: `--json` (print full audit JSON to stdout), `--audit-out <path>`, `--old-test`, `--new-test`.

After `verify-audit` passes, run `trace-patch --revert` and verify **stock, unmodified** `VCR_MODE=REPLAYING` against `$SEEDED_VCR`.

### 4. `upload` (PR Release Step)

Validates every test listed in `--manifest` (accepts flat `[{"new": ...}]`, `{"tests": [...]}`, or combined `{"resources": [{"tests": [...]}]}`), confirms `<vcrFileName(new)>.seed` and `.yaml` exist, are non-empty, have no filename collisions, and match optional `seed_sha256` / `yaml_sha256` / `new_yaml_sha256` fields. Uploads **only** those explicit paths via `gcloud storage cp --read-paths-from-stdin` (no shell globs, so stray files in `--cassettes-dir` are never uploaded).

Destination (matching `.ci/magician/provider/version.go` `BucketPath()` and `vcr_merge.go`):
- `--version beta` (default): `gs://<bucket>/beta/refs/heads/auto-pr-<PR>/fixtures/`
- `--version ga`: `gs://<bucket>/refs/heads/auto-pr-<PR>/fixtures/`

**Workflow after pushing the PR branch:**
1. Open the PR as a **Draft** first and note `<PR_NUM>`.
2. Dry-run first (checks files, total size, and active `gcloud` account; **zero GCS writes**):
   ```bash
   "$BIN" upload \
     --pr "<PR_NUM>" \
     --cassettes-dir "<CASSETTES_DIR>" \
     --manifest "<MANIFEST_JSON>" \
     --dry-run
   ```
3. Run the live upload:
   ```bash
   "$BIN" upload \
     --pr "<PR_NUM>" \
     --cassettes-dir "<CASSETTES_DIR>" \
     --manifest "<MANIFEST_JSON>"
   ```
   *(Optional: `--bucket ci-vcr-cassettes`, `--version beta`, `--batch-size 0` to split into multiple `gcloud storage cp -I` calls if desired.)*
4. Mark the PR **Ready for review** (and comment `/gcbrun` if CI does not trigger automatically). On merge, `vcr-merge` promotes `auto-pr-<PR_NUM>/fixtures/*` into `beta/fixtures/` and deletes `auto-pr-<PR_NUM>/`.
