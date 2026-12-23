#!/usr/bin/env bash
# Marshal end-to-end qualification.
#
# Exercises a fresh Marshal build in fresh scratch projects: the offline CLI
# (A) and Marshal on terminals of its own (B, through host_walk.py). Prints
# PASS/FAIL/SKIP/INFO per check, writes results.tsv and a summary, and exits
# non-zero on any FAIL. It gives no work to a provider.
#
# Marshal runs with a HOME of its own below the work area, so it sees no
# provider sign-in and shares nothing with the Marshal you use. It never touches
# ~/.local/bin/marshal or the source checkout's working tree.
set -uo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$SCRIPT_DIR/../.." && pwd)

E2E_HOME=${E2E_HOME:-$HOME/.cache/marshal-e2e}
BIN=""
DO_BUILD=0
EXPECT_VERSION=${EXPECT_VERSION:-v0.2.0}
TEMPLATE=""
SKIP_TUI=0
SKIP_CLI=0
EDITION=""

usage() {
	cat <<'EOF'
Usage: tools/e2e/extreme-e2e.sh [options]

  --bin PATH            marshal binary to test (default $E2E_HOME/bin/marshal)
  --build               build the Marshal binary from this checkout into --bin first
  --edition NAME        the edition under test, default or governed (default: what the
                        binary was built with, read with the go command)
  --expect-version V    version string --version must contain (default v0.2.0)
  --e2e-home DIR        private work area (default ~/.cache/marshal-e2e); keep it short:
                        <project>/.marshal/runtime.sock must stay under 108 bytes
  --template DIR        copy scratch projects from this committed git repo instead of
                        running `git init` (for sandboxes that forbid git outside a tree)
  --skip-tui            skip B (terminal)
  --skip-cli            skip A (offline CLI)
  -h, --help
EOF
}

while [ $# -gt 0 ]; do
	case "$1" in
	--bin) BIN=$2; shift ;;
	--build) DO_BUILD=1 ;;
	--edition) EDITION=$2; shift ;;
	--expect-version) EXPECT_VERSION=$2; shift ;;
	--e2e-home) E2E_HOME=$2; shift ;;
	--template) TEMPLATE=$2; shift ;;
	--skip-tui) SKIP_TUI=1 ;;
	--skip-cli) SKIP_CLI=1 ;;
	-h | --help) usage; exit 0 ;;
	*) echo "unknown option $1" >&2; usage >&2; exit 2 ;;
	esac
	shift
done

BIN=${BIN:-$E2E_HOME/bin/marshal}
RUN_ID=$(date +%Y%m%d-%H%M%S)
OUT=$E2E_HOME/runs/$RUN_ID
mkdir -p "$OUT"
RESULTS=$OUT/results.tsv
LOG=$OUT/commands.log
: >"$RESULTS"

export MARSHAL_NO_UPDATE_CHECK=1
BIN_DIR=$(dirname "$BIN")
export PATH="$BIN_DIR:$PATH"

# ---------------------------------------------------------------- reporting
FAILS=0
PASSES=0
SKIPS=0
c_red=$'\e[31m' c_grn=$'\e[32m' c_ylw=$'\e[33m' c_off=$'\e[0m'
[ -t 1 ] || { c_red='' c_grn='' c_ylw='' c_off=''; }

# record ID STATUS SECONDS EVIDENCE
record() {
	local id=$1 status=$2 secs=$3 evidence=$4
	evidence=$(printf '%s' "$evidence" | tr '\n\t' '  ' | cut -c1-400)
	printf '%s\t%s\t%s\t%s\n' "$id" "$status" "$secs" "$evidence" >>"$RESULTS"
	local colour=$c_ylw
	case "$status" in
	PASS) colour=$c_grn; PASSES=$((PASSES + 1)) ;;
	FAIL) colour=$c_red; FAILS=$((FAILS + 1)) ;;
	SKIP) SKIPS=$((SKIPS + 1)) ;;
	esac
	printf '%s%-5s%s %-38s %6ss  %s\n' "$colour" "$status" "$c_off" "$id" "$secs" "$evidence"
}

now() { date +%s.%N; }
elapsed() { awk -v a="$1" -v b="$(now)" 'BEGIN { printf "%.1f", b - a }'; }

# mx DIR ARGS... : run marshal in DIR, capture combined output in $MX_OUT, rc in $MX_RC
MX_OUT="" MX_RC=0
mx() {
	local dir=$1
	shift
	MX_OUT=$(cd "$dir" && timeout "${MX_TIMEOUT:-90}" "$BIN" "$@" </dev/null 2>&1)
	MX_RC=$?
	printf '### [%s] marshal %s (rc=%s)\n%s\n' "$dir" "$*" "$MX_RC" "$MX_OUT" >>"$LOG"
}

# check ID DIR PATTERN ARGS... : PASS when rc=0 and output matches the ERE PATTERN
check() {
	local id=$1 dir=$2 pattern=$3
	shift 3
	local t
	t=$(now)
	mx "$dir" "$@"
	if [ "$MX_RC" -eq 0 ] && printf '%s' "$MX_OUT" | grep -Eq -- "$pattern"; then
		record "$id" PASS "$(elapsed "$t")" "$(printf '%s' "$MX_OUT" | head -3)"
	else
		record "$id" FAIL "$(elapsed "$t")" "rc=$MX_RC: $(printf '%s' "$MX_OUT" | head -4)"
	fi
}

# check_no_cli ID RC PATTERN PROBLEM ARGS... : on a machine without a coding CLI,
# PASS when the command ends with RC, the output matches PATTERN, and the one line
# that matches PROBLEM says that no coding CLI is installed.
check_no_cli() {
	local id=$1 rc=$2 pattern=$3 problem=$4 t problems
	shift 4
	t=$(now)
	mx "$CLI_PROJ" "$@"
	problems=$(printf '%s\n' "$MX_OUT" | grep -E -- "$problem")
	if [ "$MX_RC" -eq "$rc" ] && printf '%s' "$MX_OUT" | grep -Eq -- "$pattern" &&
		[ "$(printf '%s\n' "$problems" | wc -l)" -eq 1 ] && [[ $problems == *"No coding CLI is installed"* ]]; then
		record "$id" PASS "$(elapsed "$t")" "no coding CLI here, and nothing else is missing: $problems"
	else
		record "$id" FAIL "$(elapsed "$t")" "rc=$MX_RC: ${problems:-$(printf '%s' "$MX_OUT" | head -4)}"
	fi
}

# ----------------------------------------------------------- local runtime
# start_daemon DIR LOG : the runtime of the project in DIR, in the background;
# its process ID is in $DAEMON until stop_daemon ends it.
DAEMON=""
start_daemon() {
	(cd "$1" && exec "$BIN" daemon) </dev/null >"$2" 2>&1 &
	DAEMON=$!
}
stop_daemon() {
	[ -n "$DAEMON" ] || return 0
	kill "$DAEMON" 2>/dev/null
	wait "$DAEMON" 2>/dev/null
	DAEMON=""
}

# ----------------------------------------------------------------- setup
make_project() { # DIR : fresh repo with the calc fixture (failing test)
	local dir=$1
	mkdir -p "$dir"
	if [ -n "$TEMPLATE" ]; then
		cp -a "$TEMPLATE/." "$dir/"
		return
	fi
	(
		cd "$dir" || exit 1
		git init -q -b main
		printf 'def add(a, b):\n    return a - b\n' >calc.py
		printf 'import unittest\nfrom calc import add\n\n\nclass T(unittest.TestCase):\n    def test_add(self):\n        self.assertEqual(add(2, 3), 5)\n\n\nif __name__ == "__main__":\n    unittest.main()\n' >test_calc.py
		printf '# calc\n\nTiny calculator.\n' >README.md
		# A real Python project ignores interpreter caches; without it every
		# check that imports calc leaves an out-of-scope __pycache__ file.
		printf '__pycache__/\n*.pyc\n' >.gitignore
		git add -A
		git -c user.name=e2e -c user.email=e2e@localhost commit -qm "init scratch project"
	)
}

build_binary() {
	local sha bd tags="" pkg=github.com/Zen1th53/marshal/internal/cli
	[ "$EDITION" = governed ] && tags=-tags=governed
	sha=$(git -C "$REPO" rev-parse --short HEAD)
	bd=$(date -u +%Y-%m-%dT%H:%M:%SZ)
	mkdir -p "$(dirname "$BIN")"
	(cd "$REPO" && GOTOOLCHAIN=${GOTOOLCHAIN:-go1.26.12} go build -buildvcs=false $tags \
		-ldflags "-X $pkg.Version=$EXPECT_VERSION -X $pkg.Commit=$sha -X $pkg.BuildDate=$bd" \
		-o "$BIN" ./cmd/marshal)
}

echo "Marshal E2E  run=$RUN_ID  out=$OUT"
echo "binary=$BIN"
if [ "$DO_BUILD" = 1 ]; then
	t=$(now)
	if build_binary >>"$LOG" 2>&1; then record build PASS "$(elapsed "$t")" "$BIN"; else record build FAIL "$(elapsed "$t")" "see $LOG"; fi
fi
if [ ! -x "$BIN" ]; then
	echo "binary $BIN not found; use --build or --bin" >&2
	exit 2
fi
case "$(readlink -f "$BIN")" in "$(readlink -f "$HOME/.local/bin/marshal" 2>/dev/null)")
	echo "refusing to test the installed ~/.local/bin/marshal; point --bin at a private build" >&2
	exit 2
	;;
esac

if [ -z "$EDITION" ]; then
	EDITION=default
	go version -m "$BIN" 2>/dev/null | grep -Eq -- '-tags=(.*,)?governed(,|$)' && EDITION=governed
fi
echo "edition=$EDITION"

# From here on HOME is the run's own. The Go caches and the installed provider
# CLIs stay where they are.
if command -v go >/dev/null 2>&1; then
	GOPATH=$(go env GOPATH) GOCACHE=$(go env GOCACHE) GOMODCACHE=$(go env GOMODCACHE)
	export GOPATH GOCACHE GOMODCACHE
fi
export PATH="$PATH:$HOME/.local/bin"
unset XDG_CONFIG_HOME XDG_DATA_HOME XDG_STATE_HOME XDG_CACHE_HOME XDG_RUNTIME_DIR CODEX_HOME CLAUDE_CONFIG_DIR
export HOME=$E2E_HOME/home MARSHAL_ISOLATE_BY_HOME=1
mkdir -p "$HOME"
git config --global user.name e2e
git config --global user.email e2e@localhost

CLI_PROJ=$E2E_HOME/cli-$RUN_ID
TUI_PROJ=$E2E_HOME/proj-$RUN_ID
NOID_PROJ=$E2E_HOME/noid-$RUN_ID
make_project "$CLI_PROJ"
make_project "$NOID_PROJ"
echo "projects: cli=$CLI_PROJ tui=$TUI_PROJ noid=$NOID_PROJ"

# ===================================================================== A
section_a() {
	echo "== A. CLI (offline)"
	local t
	check A01-version "$CLI_PROJ" "Marshal.*$EXPECT_VERSION" --version

	check A02-init-fresh "$CLI_PROJ" "initialized" init

	# A git identity must not be needed: empty HOME, no system config.
	t=$(now)
	local eh=$E2E_HOME/emptyhome-$RUN_ID
	mkdir -p "$eh"
	local out rc
	out=$(cd "$NOID_PROJ" && env -i PATH=/usr/bin:/bin HOME="$eh" XDG_CONFIG_HOME="$eh/.config" GIT_CONFIG_NOSYSTEM=1 \
		MARSHAL_NO_UPDATE_CHECK=1 timeout 90 "$BIN" init 2>&1)
	rc=$?
	if [ $rc -eq 0 ] && echo "$out" | grep -q initialized; then
		record A03-init-no-git-identity PASS "$(elapsed "$t")" "$out"
	else
		record A03-init-no-git-identity FAIL "$(elapsed "$t")" "rc=$rc $out"
	fi

	# A long project path must give a clear error, not a raw socket errno.
	t=$(now)
	local long=$E2E_HOME/long-$RUN_ID/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
	make_project "$long"
	mx "$long" init
	# A real daemon on the long path must serve CLI clients through the short
	# fallback socket (no "invalid argument", and agents, which only it answers).
	start_daemon "$long" "$OUT/long-daemon.log"
	sleep 2
	mx "$long" agents
	if printf '%s' "$MX_OUT" | grep -q 'invalid argument'; then
		record A04-long-path-runtime-socket FAIL "$(elapsed "$t")" "path ${#long} chars: $MX_OUT"
	elif [ "$MX_RC" = 0 ] && printf '%s' "$MX_OUT" | grep -q 'agents'; then
		record A04-long-path-runtime-socket PASS "$(elapsed "$t")" "path ${#long} chars; daemon answered: $MX_OUT"
	else
		record A04-long-path-runtime-socket FAIL "$(elapsed "$t")" "path ${#long} chars; daemon did not answer: $MX_OUT"
	fi
	stop_daemon
	rm -rf "$E2E_HOME/long-$RUN_ID"

	# Without a coding CLI Marshal cannot be ready. Then these three must name
	# that, and only that, as what is missing.
	if command -v claude >/dev/null 2>&1 || command -v codex >/dev/null 2>&1 || command -v agy >/dev/null 2>&1; then
		check A05-doctor "$CLI_PROJ" "Verdict: PASS" doctor
		MX_TIMEOUT=180 check A06-doctor-deep "$CLI_PROJ" "Verdict: PASS" doctor --deep
		check A07-setup-status "$CLI_PROJ" "Readiness: READY" setup status
	else
		check_no_cli A05-doctor 2 "Verdict: DEGRADED" '^\[(DEGRADED|FAIL)' doctor
		MX_TIMEOUT=180 check_no_cli A06-doctor-deep 2 "Verdict: DEGRADED" '^\[(DEGRADED|FAIL)' doctor --deep
		check_no_cli A07-setup-status 0 "Readiness: EXECUTION_BLOCKED" '^  - ' setup status
	fi
	for p in codex claude opencode agy; do
		check "A09-adapter-probe-$p" "$CLI_PROJ" "adapter $p" adapter probe "$p"
	done
	check A10-telemetry-off "$CLI_PROJ" "compiled out|disabled|off" telemetry status

	# Public update status follows the existing GitHub release feed.
	check A13-update-status "$CLI_PROJ" "." update status
	check A14-help "$CLI_PROJ" "Usage: marshal" help
	check A19-egm-status "$CLI_PROJ" "egm/" egm status
	check A20-mcp-status "$CLI_PROJ" "Provider connections" mcp status
	(cd "$CLI_PROJ" && timeout 120 "$BIN" legal audit >"$OUT/legal-scratch.txt" 2>&1)
	MX_TIMEOUT=180 check A21-legal-audit-source "$REPO" "Overall Status" legal audit

	# Each edition says what it really does with the network.
	local network='Marshal does not limit where they connect'
	[ "$EDITION" = governed ] && network='limited to approved destinations'
	check A22-setup-network-wording "$CLI_PROJ" "env.network .*$network" setup status

	# Runtime-backed commands need the local runtime (daemon).
	start_daemon "$CLI_PROJ" "$OUT/daemon.log"
	local i=0
	until [ -S "$CLI_PROJ/.marshal/runtime.sock" ] || [ $i -ge 30 ]; do sleep 0.5; i=$((i + 1)); done
	check A30-status "$CLI_PROJ" "Marshal is open for this project" status
	check A31-agents "$CLI_PROJ" "agents" agents
	t=$(now)
	mx "$CLI_PROJ" agent register --name e2e-bad --role worker --provider codex --model x
	if printf '%s' "$MX_OUT" | grep -qi 'developer\|valid roles\|role'; then
		record A32-agent-register-bad-role-message PASS "$(elapsed "$t")" "$MX_OUT"
	else
		record A32-agent-register-bad-role-message FAIL "$(elapsed "$t")" "unhelpful: $MX_OUT"
	fi
	check A33-agent-register "$CLI_PROJ" "^AGENT-" agent register --name e2e-dev --role developer --provider codex --model gpt-5.5
	check A34-agents-count "$CLI_PROJ" "^[1-9][0-9]* agents" agents
	printf '[{"id":"TASK-E2E-001","title":"E2E import smoke","status":"ready","risk":"R1","base_commit":"HEAD","head_commit":"HEAD"}]\n' >"$OUT/tasks.json"
	check A35-task-import-dry-run "$CLI_PROJ" "TASK-E2E-001" task import "$OUT/tasks.json" --dry-run
	check A36-task-import "$CLI_PROJ" "added=1|matched=1" task import "$OUT/tasks.json"
	check A37-tasks "$CLI_PROJ" "[1-9][0-9]* tasks" tasks
	check A38-task-show "$CLI_PROJ" "TASK-E2E-001" task show TASK-E2E-001
	check A39-events "$CLI_PROJ" "events" events
	check A40-artifacts "$CLI_PROJ" "artifacts" artifacts

	check A50-memory-status "$CLI_PROJ" "status=healthy" memory status
	check A51-memory-remember "$CLI_PROJ" "memory_id=MEM-" memory remember "E2E deploy rule" "Always run unittest before merging calc changes" --kind=decision
	check A52-memory-remember-2 "$CLI_PROJ" "memory_id=MEM-" memory remember "E2E colour" "The calculator banner colour is teal"
	local mem
	mem=$(printf '%s' "$MX_OUT" | grep -o 'MEM-[0-9a-f]*' | head -1)
	check A53-memory-list "$CLI_PROJ" "count=[2-9]" memory list
	check A54-memory-recall-1word "$CLI_PROJ" "results=[1-9]" memory recall unittest
	check A55-memory-recall-2words "$CLI_PROJ" "results=[1-9]" memory recall "banner colour"
	check A56-memory-recall-3words "$CLI_PROJ" "results=[1-9]" memory recall "merging calc changes"
	check A57-memory-show "$CLI_PROJ" "$mem" memory show "$mem"
	check A58-memory-tombstone-dry "$CLI_PROJ" "dry-run" memory tombstone "$mem" --reason="e2e retires the banner rule" --dry-run
	check A59-memory-tombstone "$CLI_PROJ" "tombstoned" memory tombstone "$mem" --reason="e2e retires the banner rule"
	check A60-memory-recall-after-tombstone "$CLI_PROJ" "results=0" memory recall banner
	check A61-memory-audit "$CLI_PROJ" "memory audit count" memory audit
	check A62-memory-candidates "$CLI_PROJ" "memory candidates" memory candidates


	# MCP over stdio: initialize, tools/list, recall, project_context, stop. The
	# governed server offers the project's knowledge only: there a recall is not
	# listed and must be refused.
	t=$(now)
	stop_daemon
	python3 "$SCRIPT_DIR/mcp_probe.py" "$BIN" "$CLI_PROJ" \
		memory_recall '{"query":"unittest"}' project_context '{}' >"$OUT/mcp.jsonl" 2>&1
	local recall='call memory_recall", "ok": true.*E2E deploy rule'
	[ "$EDITION" = governed ] && recall='call memory_recall", "ok": false.*policy denied'
	if grep -q '"step": "tools/list", "ok": true' "$OUT/mcp.jsonl" &&
		grep -q "$recall" "$OUT/mcp.jsonl" &&
		grep -q 'call project_context", "ok": true' "$OUT/mcp.jsonl" &&
		{ [ "$EDITION" != governed ] || ! grep '"step": "tools/list"' "$OUT/mcp.jsonl" | grep -q '"memory_'; }; then
		record A80-mcp-stdio "PASS" "$(elapsed "$t")" "tools/list, memory_recall ($([ "$EDITION" = governed ] && echo refused || echo answered)), project_context"
	else
		record A80-mcp-stdio FAIL "$(elapsed "$t")" "$(grep '"ok": false' "$OUT/mcp.jsonl" | head -2)"
	fi
	python3 "$SCRIPT_DIR/mcp_probe.py" "$BIN" "$CLI_PROJ" \
		memory_remember '{"submission_id":"e2e-standalone","title":"E2E mcp","body":"standalone remember"}' >"$OUT/mcp-remember.jsonl" 2>&1
	record A81-mcp-standalone-remember INFO 0 "$(grep '"call memory_remember' "$OUT/mcp-remember.jsonl" | cut -c1-200) (needs a live Marshal session; tools/list still advertises it)"
}

# ===================================================================== B
section_b() {
	echo "== B. Marshal on a terminal"
	# The walk makes its own project and ends the background Marshal it started.
	python3 "$SCRIPT_DIR/host_walk.py" --out "$OUT/host-walk" --project "$TUI_PROJ" -- "$BIN" \
		>"$OUT/host-walk.log" 2>&1
	local st id secs ev seen=0
	while read -r st id secs ev; do
		case "$st" in PASS | FAIL | SKIP) ;; *) continue ;; esac
		seen=1
		record "B$id" "$st" "${secs%s}" "$ev"
	done <"$OUT/host-walk.log"
	[ $seen = 1 ] || record B00-walk FAIL 0 "host_walk.py printed no step: $(tail -2 "$OUT/host-walk.log" | tr '\n' ' ')"
}

# ================================================================== main
trap stop_daemon EXIT

[ "$SKIP_CLI" = 0 ] && section_a
[ "$SKIP_TUI" = 0 ] && section_b

echo
echo "SUMMARY: $PASSES PASS, $FAILS FAIL, $SKIPS SKIP  (results: $RESULTS, screens: $OUT/host-walk)"
echo "projects: cli=$CLI_PROJ tui=$TUI_PROJ"
[ "$FAILS" -eq 0 ]
