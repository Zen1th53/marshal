#!/usr/bin/env bash
set -euo pipefail

# Qualification must never enroll a test installation with the public service.
export MARSHAL_CLOUD_ENDPOINT=off

gate_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
gate_logs=$(mktemp -d)
trap 'rm -rf "$gate_logs"' EXIT
cd "$gate_root"

printf '%s\n' \
  "=========================================================" \
  "       Marshal Production Release Gate        " \
  "========================================================="

gate_failures=0

run_check() {
  local name=$1
  shift
  local log="$gate_logs/${name//[^A-Za-z0-9]/_}.log"
  printf "%-26s ... " "$name"
  if "$@" >"$log" 2>&1; then
    printf "PASS\n"
  else
    printf "FAIL\n"
    sed 's/^/  [LOG] /' "$log"
    gate_failures=$((gate_failures + 1))
  fi
}

run_optional_e2e() {
  local name=$1
  local variable=$2
  local pattern=$3
  local log="$gate_logs/${name//[^A-Za-z0-9]/_}.log"
  if [[ ${!variable:-0} != 1 ]]; then
    printf "%-26s ... NOT_RUN (%s is not 1)\n" "$name" "$variable"
    return
  fi
  printf "%-26s ... " "$name"
  if go test -count=1 -v ./internal/integration -run "$pattern" >"$log" 2>&1; then
    printf "PASS\n"
  else
    printf "FAIL\n"
    sed 's/^/  [LOG] /' "$log"
    gate_failures=$((gate_failures + 1))
  fi
}

# The release workflow sets MARSHAL_RELEASE_SUITE_FROM_CI=1 only after it has
# required a successful CI run on this exact commit. That run already passed
# every check reported below as "CI run on this commit" (both editions' test
# shards, tools/tests, the conformance suite and tools/tests_v6), so the
# release runner does not repeat them. The builds, vet, vulnerability scan and
# manifest check still run here. Run the gate without the variable for a full
# local qualification. A rehearsal of the release sets it to "rehearsal": those
# checks are left out too, and reported as not run.
suite_from_ci=0
suite_result="PASS (CI run on this commit)"
case "${MARSHAL_RELEASE_SUITE_FROM_CI:-}" in
  1) suite_from_ci=1 ;;
  rehearsal)
    suite_from_ci=1
    suite_result="NOT_RUN (rehearsal)"
    ;;
esac

# run_or_ci NAME COMMAND...: run the check, or report it as covered by the
# commit's CI run when the suite comes from CI.
run_or_ci() {
  if [[ $suite_from_ci == 1 ]]; then
    printf "%-26s ... %s\n" "$1" "$suite_result"
    return
  fi
  run_check "$@"
}

printf '%s\n' "Mandatory automated verification" "---------------------------------------------------------"

run_check "BUILD" go build -buildvcs=false ./...
run_check "GO VET" go vet ./...
run_check "BUILD GOVERNED" go build -tags governed -buildvcs=false ./...
if [[ $suite_from_ci == 1 ]]; then
  # The full suite, sharded per edition, passed in the commit's CI run.
  printf "%-26s ... %s\n" "GO TEST" "$suite_result"
  printf "%-26s ... NOT_RUN (weekly race workflow)\n" "GO TEST RACE"
else
  run_check "GO TEST" go test -count=1 -p 6 -timeout=60m ./...
  # The race suite drives the full SQLite migration chain and outlasts Go's
  # 10-minute per-package default in internal/store; CI allows the same window.
  run_check "GO TEST RACE" go test -race -count=1 -timeout=45m ./...
fi
run_check "VULNERABILITY" bash -c '
  if command -v govulncheck >/dev/null 2>&1; then
    exec govulncheck ./...
  fi
  scanner="$(go env GOPATH)/bin/govulncheck"
  if [[ -x "$scanner" ]]; then
    exec "$scanner" ./...
  fi
  echo "govulncheck not found" >&2
  exit 1
'
run_or_ci "SANDBOX SECURITY" go test -count=1 ./internal/sandbox/... ./internal/cell/...
run_or_ci "POLICY AND AUTHZ" go test -count=1 ./internal/netpolicy/... ./internal/auth/... ./internal/authz/... ./internal/capability/... ./internal/policy/...
run_or_ci "MEMORY AND MIGRATIONS" go test -count=1 ./internal/memory/... ./internal/store/...
run_or_ci "RESOURCE AWARENESS" go test -count=1 ./internal/resources/... ./internal/doctor/...
run_or_ci "PROVIDER ADAPTERS" go test -count=1 ./internal/adapter/... ./internal/integration/...
run_or_ci "BACKUP AND RECOVERY" go test -count=1 ./internal/store/... -run 'Backup|Restore|Recovery'
run_or_ci "RELEASE TOOLING" python3 -m unittest \
  tools/tests/test_build_release.py \
  tools/tests/test_release_trust.py
run_or_ci "PACK CONFORMANCE" bash -c '
  python3 conformance/runner.py validate-pack
  python3 -m unittest discover -s conformance/tests -p "test_*.py"
'
run_or_ci "LEGACY TOOLING" python3 -m unittest discover -s tools/tests_v6 -p 'test_*.py'
run_or_ci "CLEAN INSTALL" python3 -m unittest tools/tests/test_clean_install.py
run_check "DOCS AND MANIFEST" bash -c '
  python3 tools/release_verify.py . distribution/PACK-MANIFEST.json
'

printf '%s\n' "---------------------------------------------------------" "Opt-in external provider qualification"
run_optional_e2e "CODEX E2E" MARSHAL_TEST_REAL_CODEX 'TestRealCodex'
run_optional_e2e "OPENCODE ADAPTER E2E" MARSHAL_TEST_REAL_OPENCODE '^TestRealOpenCodeAdapter$'
printf "%-26s ... NOT_RUN (endpoint-enforcing provider runtime egress is unavailable)\n" "OPENCODE RUNTIME E2E"
run_optional_e2e "AGY E2E" MARSHAL_TEST_REAL_AGY 'TestRealAgy'
run_optional_e2e "CLAUDE E2E" MARSHAL_TEST_REAL_CLAUDE 'TestRealClaude'
run_optional_e2e "CODEX+CLAUDE PARALLEL" MARSHAL_TEST_REAL_PARALLEL_CODEX_CLAUDE 'TestRealParallelProviderAgentsSharedMemory'
run_optional_e2e "TWO-CODEX PARALLEL" MARSHAL_TEST_REAL_PARALLEL_CODEX_AGENTS 'TestRealParallelProviderAgentsSharedMemory'

printf '%s\n' "========================================================="
if [[ $gate_failures -eq 0 ]]; then
  printf '%s\n' ">> Marshal Release Gate: PASSED"
  exit 0
fi
printf '%s\n' ">> Marshal Release Gate: FAILED ($gate_failures failures)"
exit 1
