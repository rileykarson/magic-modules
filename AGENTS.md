# Agent Instructions

Magic Modules generates `terraform-provider-google` (GA) and `terraform-provider-google-beta` (beta).
Edit upstream sources only (`mmv1/products/`, `mmv1/third_party/terraform/`, `mmv1/templates/terraform/`).

- Run `make check` before finishing.
- Generate with `make provider VERSION=<ga|beta> OUTPUT_PATH=<path>` when a downstream checkout is available.
- Do not weaken test coverage or add uncommented skips/`ignore_read`/`ImportStateVerifyIgnore`.
- Do not run live `TF_ACC` acceptance tests unless asked.
- Keep internal tracker IDs, internal links, and unannounced dates out of GA changes.
