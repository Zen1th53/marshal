#!/usr/bin/env bash
# Run one shard of the Go test suite.
#
# Usage: tools/ci/test-shard.sh INDEX COUNT [go test flags...]
#
# Every top-level test is assigned to a shard by a hash of "package.Name", so
# the split is stable, needs no timing data and stays balanced as tests are
# added. All shards together run every test at least once (check with
# `python3 tools/ci/shard_plan.py --check COUNT LISTING`). Selected packages
# run in one `go test` invocation so packages still execute in parallel; a test
# name repeated in two packages may therefore run in a second shard as well,
# which costs time but never skips anything. Set GO_TEST_TAGS to test an
# edition (for example GO_TEST_TAGS=governed). Works with bash 3.2 and later.
set -euo pipefail

# Qualification must never enroll a test installation with the public service.
export MARSHAL_CLOUD_ENDPOINT=off

if [ "$#" -lt 2 ]; then
  echo "usage: $0 INDEX COUNT [go test flags...]" >&2
  exit 2
fi
index=$1
count=$2
shift 2
if ! [[ "$index" =~ ^[0-9]+$ && "$count" =~ ^[1-9][0-9]*$ ]] || [ "$index" -ge "$count" ]; then
  echo "invalid shard $index/$count" >&2
  exit 2
fi

tag_args=()
if [ -n "${GO_TEST_TAGS:-}" ]; then
  tag_args=(-tags "$GO_TEST_TAGS")
fi
# Listing compiles the test binaries with the same flags as the run, so the
# build cache is shared between the two.
build_args=()
for arg in "$@"; do
  case "$arg" in
    -race | -cover) build_args+=("$arg") ;;
  esac
done

listing=$(mktemp)
plan=$(mktemp)
output=$(mktemp)
trap 'rm -f "$listing" "$plan" "$output"' EXIT
go test ${tag_args[@]+"${tag_args[@]}"} ${build_args[@]+"${build_args[@]}"} -list '.*' ./... >"$listing"

planner="$(dirname "$0")/shard_plan.py"
# Prove on this runner's own listing that the shards together select every
# test exactly once and that every test runs; a shard refuses to run otherwise.
python3 "$planner" --check "$count" "$listing"

# The planner keeps the split above and packs the shard into as few `go test`
# invocations as the argument length allows (normally one), so slow packages
# run side by side instead of one invocation waiting for the next.
python3 "$planner" "$index" "$count" "$listing" >"$plan"
if [ ! -s "$plan" ]; then
  echo "shard $index/$count: no tests"
  exit 0
fi

status=0
while IFS=$'\t' read -r pattern pkgs; do
  # shellcheck disable=SC2086 # the package list is split on purpose
  if ! go test ${tag_args[@]+"${tag_args[@]}"} "$@" -run "$pattern" $pkgs </dev/null 2>&1 | tee -a "$output"; then
    status=1
  fi
done <"$plan"

# Name the failed tests and packages on the run's summary page, so deciding
# whether a failure is a known flake does not start with reading the log.
if [ "$status" -ne 0 ] && [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  {
    echo "### Shard $index/$count${GO_TEST_TAGS:+ ($GO_TEST_TAGS)}: failures"
    echo '```'
    grep -E -e '^[[:space:]]*--- FAIL: ' -e '^FAIL[[:space:]]' -e '^panic: ' "$output" | head -n 100 || true
    echo '```'
  } >>"$GITHUB_STEP_SUMMARY"
fi
exit "$status"
