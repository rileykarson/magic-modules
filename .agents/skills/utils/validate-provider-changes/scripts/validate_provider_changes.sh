#!/usr/bin/env bash
set -euo pipefail
root="$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)"
exec env GOWORK=off go -C "$root/tools/diff-processor" run -trimpath ./cmd/validate --repo-root "$root" "$@"
