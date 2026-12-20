#!/usr/bin/env bash
#
# lint-yaml.sh
#
# Runs yamllint with size-balanced, bounded parallelism (1 process per worker
# instead of spawning a new Python interpreter every N files).
#
# Usage:
#   scripts/lint-yaml.sh [--yamllint <bin>] [--config <path>] [--jobs <n>] --all
#   scripts/lint-yaml.sh [--yamllint <bin>] [--config <path>] [--jobs <n>] --file-list <path>
#   scripts/lint-yaml.sh [--yamllint <bin>] [--config <path>] [--jobs <n>] <file> [<file> ...]
#

set -euo pipefail

YAMLLINT_BIN="${YAMLLINT:-yamllint}"
CONFIG=".yamllint"
FILE_LIST=""
JOBS="${YAMLLINT_JOBS:-}"
RUN_ALL=0
FILES=()

while [ $# -gt 0 ]; do
  case "$1" in
    --yamllint)
      YAMLLINT_BIN="$2"
      shift 2
      ;;
    --config|-c)
      CONFIG="$2"
      shift 2
      ;;
    --file-list)
      FILE_LIST="$2"
      shift 2
      ;;
    --jobs|-j)
      JOBS="$2"
      shift 2
      ;;
    --all)
      RUN_ALL=1
      shift
      ;;
    --)
      shift
      FILES+=("$@")
      break
      ;;
    -*)
      echo "Unknown option: $1" >&2
      exit 2
      ;;
    *)
      FILES+=("$1")
      shift
      ;;
  esac
done

if ! command -v "$YAMLLINT_BIN" >/dev/null 2>&1; then
  echo "Error: yamllint binary '${YAMLLINT_BIN}' not found in PATH." >&2
  exit 1
fi

if [ "$RUN_ALL" -eq 1 ]; then
  while IFS= read -r f; do
    [ -n "$f" ] && FILES+=("$f")
  done < <(find mmv1/products \( -name '*.yaml' -o -name '*.yml' \))
elif [ -n "$FILE_LIST" ]; then
  while IFS= read -r f || [ -n "$f" ]; do
    [ -n "$f" ] && [ -f "$f" ] && FILES+=("$f")
  done < "$FILE_LIST"
fi

count="${#FILES[@]}"
if [ "$count" -eq 0 ]; then
  exit 0
fi

# Single file: invoke directly with zero worker/temp-dir overhead.
if [ "$count" -eq 1 ]; then
  exec "$YAMLLINT_BIN" -c "$CONFIG" "${FILES[0]}"
fi

if [ -n "$JOBS" ]; then
  workers="$JOBS"
else
  workers="$(nproc 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 1)"
  if ! [[ "$workers" =~ ^[0-9]+$ ]] || [ "$workers" -lt 1 ]; then
    workers=1
  fi
  if [ "$workers" -gt 32 ]; then
    workers=32
  fi
fi

if [ "$workers" -gt "$count" ]; then
  workers="$count"
fi

# Sort files largest-first so heavy files (e.g. UrlMap.yaml) are spread evenly
# across workers via round-robin sharding, and sum byte sizes in the same pass.
if stat -c '%s %n' /dev/null >/dev/null 2>&1; then
  stat_cmd=(stat -c '%s %n')
else
  stat_cmd=(stat -f '%z %N')
fi

SORTED_FILES=()
total_bytes=0
while IFS= read -r line; do
  sz="${line%% *}"
  path="${line#* }"
  SORTED_FILES+=("$path")
  total_bytes=$((total_bytes + sz))
done < <(printf '%s\0' "${FILES[@]}" | xargs -0 "${stat_cmd[@]}" | sort -rn)

# For small total input (< 64 KB), a single yamllint process is faster than
# paying multiple Python interpreter startups.
if [ "$total_bytes" -lt 65536 ] || [ "$workers" -le 1 ]; then
  exec "$YAMLLINT_BIN" -c "$CONFIG" "${SORTED_FILES[@]}"
fi

tmpdir="$(mktemp -d)"
trap 'rm -rf "$tmpdir"' EXIT

# Distribute sorted files round-robin (NUL-delimited) across worker shards.
idx=0
for f in "${SORTED_FILES[@]}"; do
  shard=$((idx % workers))
  printf '%s\0' "$f" >> "${tmpdir}/shard_${shard}.list"
  idx=$((idx + 1))
done

pids=()
for ((w = 0; w < workers; w++)); do
  shard_file="${tmpdir}/shard_${w}.list"
  [ -s "$shard_file" ] || continue
  (
    xargs -0 "$YAMLLINT_BIN" -c "$CONFIG" < "$shard_file"
  ) > "${tmpdir}/out_${w}.log" 2>&1 &
  pids+=("$!")
done

status=0
for pid in "${pids[@]}"; do
  if ! wait "$pid"; then
    status=1
  fi
done

for ((w = 0; w < workers; w++)); do
  log_file="${tmpdir}/out_${w}.log"
  if [ -s "$log_file" ]; then
    cat "$log_file"
  fi
done

exit "$status"
