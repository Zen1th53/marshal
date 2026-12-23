package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/testutil/processcheck"
)

func TestProviderMetadataCommands(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("CODEX_HOME", "accounts/work")
	t.Setenv("METADATA_CALLS", filepath.Join(root, "calls"))
	for _, name := range []string{"codex", "claude", "agy", "opencode"} {
		body := `#!/bin/sh
printf '%s:%s\n' "${0##*/}" "$*" >> "$METADATA_CALLS"
case "$*" in
  --version) printf '1.2.3\n';;
  "login status")
    [ "${0##*/}" = codex ] && [ "$CODEX_HOME" = "$PWD/accounts/work" ] || exit 2
    printf 'Logged in using ChatGPT\n';;
  *) exit 3;;
esac
`
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	checks := newProviderChecks(root, os.Getenv)
	if key := checks.active["codex"]; key.home != filepath.Join(root, "accounts", "work") {
		t.Fatalf("Codex account is not the configured home: %+v", key)
	}
	for _, name := range []string{"codex", "claude", "agy", "opencode"} {
		row, retry := readProviderCheck(context.Background(), root, checks.active[name])
		if !row.Installed || row.Version != "1.2.3" || retry {
			t.Fatalf("%s: %+v, retry %v", name, row, retry)
		}
		if name == "codex" && row.Auth.Status != AuthStatusSignedIn || name != "codex" && row.Auth.Status != "" {
			t.Fatalf("%s: got auth state %q", name, row.Auth.Status)
		}
	}
	calls, err := os.ReadFile(os.Getenv("METADATA_CALLS"))
	if err != nil {
		t.Fatal(err)
	}
	const expected = "codex:--version\ncodex:login status\nclaude:--version\nagy:--version\nopencode:--version\n"
	if string(calls) != expected {
		t.Fatalf("unexpected provider calls: %s", calls)
	}
}

func TestProviderMetadataRejectsAmbiguousAuthAndBoundsCommands(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	write := func(script string) {
		t.Helper()
		if err := os.WriteFile(binary, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	key := providerCheckKey{provider: "codex", home: root}
	write("echo 'Not logged in'; exit 0")
	if got := probeCodexAuthIn(context.Background(), root, key, binary, now); got.Status != AuthStatusNotSignedIn {
		t.Fatalf("negative auth evidence: %+v", got)
	}
	write("echo 'unknown outcome'; exit 0")
	if got := probeCodexAuthIn(context.Background(), root, key, binary, now); got.Status != AuthStatusError {
		t.Fatalf("ambiguous auth evidence: %+v", got)
	}
	write("printf '%10000s\n' x")
	if out, err := providerMetadataOutput(context.Background(), root, key, binary, "--version"); err != nil || len(out) != 8*1024 {
		t.Fatalf("uncapped output: %d bytes, error %v", len(out), err)
	}
	write("/bin/sleep 20 & wait")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := providerMetadataOutput(ctx, root, key, binary, "--version"); err == nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("hung CLI returned %v, context %v", err, ctx.Err())
	}
}

func TestProviderMetadataBackoffAndEvidence(t *testing.T) {
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	key := providerCheckKey{provider: "codex", home: "/configured"}
	codex := &providerCheck{wake: make(chan struct{}, 1)}
	other := &providerCheck{wake: make(chan struct{}, 1)}
	checks := &providerChecks{
		active: map[string]providerCheckKey{"codex": key},
		checks: map[providerCheckKey]*providerCheck{key: codex, {provider: "codex", home: "/other"}: other},
	}
	r := &Runtime{providerChecks: checks}
	now := start
	for _, want := range []time.Duration{
		30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 30 * time.Minute, 30 * time.Minute,
	} {
		if got := codex.finishGeneration(0, ProviderCheck{CheckedAt: now}, true, time.Minute); got != want {
			t.Fatalf("at %s got retry %s, want %s", now, got, want)
		}
		now = now.Add(want)
	}
	codex.signal("codex", AuthStatusNotSignedIn, "Provider rejected sign-in", now)
	<-codex.wake
	codex.signal("codex", AuthStatusNotSignedIn, "Provider rejected sign-in", now)
	select {
	case <-codex.wake:
		t.Fatal("duplicate failure queued a second check")
	case <-other.wake:
		t.Fatal("auth failure woke a different account")
	default:
	}
	got := r.ProviderCheckSnapshot("codex")
	if got.Auth.Status != AuthStatusNotSignedIn || !strings.Contains(got.Auth.Source, "rejected") {
		t.Fatalf("missing auth failure: %+v", got)
	}
	r.RecheckProviderSignIn("codex")
	<-codex.wake
	if !codex.signInPending {
		t.Fatal("sign-in completion cannot interrupt backoff")
	}
	if got := r.ProviderCheckSnapshot("codex"); got.Auth.Status != AuthStatusNotSignedIn {
		t.Fatal("a closed window was treated as successful sign-in")
	}
	now = now.Add(time.Second)
	signedIn := ProviderAuthObservation{Provider: "codex", Status: AuthStatusSignedIn, ObservedAt: now}
	if delay := codex.finishGeneration(0, ProviderCheck{CheckedAt: now, Auth: signedIn}, false, -time.Minute); delay != 14*time.Minute || codex.retry != 0 {
		t.Fatalf("successful check failed to restore jittered cadence: %s, retry %s", delay, codex.retry)
	}
	if got := r.ProviderCheckSnapshot("codex"); got.Auth.Status != AuthStatusSignedIn {
		t.Fatalf("new login status did not replace failure: %+v", got)
	}
}

func TestProviderMetadataLoopRunsAtStartAndAfterSignIn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	check := &providerCheck{wake: make(chan struct{}, 1)}
	calls := make(chan struct{}, 1)
	finish := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		check.run(ctx, func(ctx context.Context, _ string) (ProviderCheck, bool) {
			calls <- struct{}{}
			select {
			case <-finish:
			case <-ctx.Done():
			}
			return ProviderCheck{CheckedAt: time.Now()}, false
		})
	}()
	waitForCall := func() {
		t.Helper()
		select {
		case <-calls:
		case <-time.After(2 * time.Second):
			t.Fatal("metadata check did not start")
		}
	}
	waitForCall()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	check.signal("agy", "", "", now)
	check.signal("agy", "", "", now)
	select {
	case <-calls:
		t.Fatal("overlapping metadata checks for one account")
	default:
	}
	finish <- struct{}{}
	waitForCall()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("metadata loop did not stop")
	}
}

// A CLI that exits non-zero while a child it started still holds the output
// pipes: Wait reports the exit, not ErrWaitDelay, and the child must still be
// killed with the rest of the process group.
func TestProviderMetadataKillsLeftoverChildAfterAFailedExit(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(t.TempDir(), "codex")
	child := processcheck.NewLifetimePipe(t, "provider metadata child")
	t.Setenv("CHILD_LIFETIME_PIPE", child.Path)
	script := `#!/bin/sh
set -eu
exec 3>"$CHILD_LIFETIME_PIPE"
/bin/sleep 30 &
printf x >&3
exit 3
`
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	key := providerCheckKey{provider: "codex", home: root}
	if _, err := providerMetadataOutput(context.Background(), root, key, binary, "login", "status"); err == nil {
		t.Fatal("a non-zero exit returned no error")
	}
	child.WaitStarted(t, 0)
	child.WaitExited(t, 2*time.Second)
}

func TestProviderVersionIgnoresAccountDiagnostics(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	path := filepath.Join(dir, "claude")
	for _, tc := range []struct{ script, want string }{
		{"printf 'Account: user@example.test\n' >&2; printf '2.1.3 (Claude Code)\n'", "2.1.3 (Claude Code)"},
		{"printf 'Account: user@example.test\n'; printf '2.1.3 (Claude Code)\n'", "2.1.3 (Claude Code)"},
		{"printf '2.1.3 user@example.test\n'", ""},
	} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+tc.script), 0o700); err != nil {
			t.Fatal(err)
		}
		row, _ := readProviderCheck(t.Context(), dir, providerCheckKey{provider: "claude"})
		if row.Version != tc.want {
			t.Errorf("version = %q, want %q", row.Version, tc.want)
		}
	}
}

func TestProviderMetadataCleansUpHelpersAfterSuccess(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "survived")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := providerMetadataOutput(ctx, dir, providerCheckKey{}, "/bin/sh", "-c",
		`(/bin/sleep 0.1; : > "$1") </dev/null >/dev/null 2>&1 & exit 0`, "fixture", marker); err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("helper survived successful metadata probe: %v", err)
	}
}

func TestProviderMetadataReportSnapshot(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("PATH", t.TempDir())
	checks := newProviderChecks(root, os.Getenv)
	check := checks.checks[checks.active["codex"]]
	now := time.Now()
	check.finishGeneration(0, ProviderCheck{Installed: true, Version: "codex-cli 0.99.1", Auth: ProviderAuthObservation{Status: AuthStatusSignedIn, ObservedAt: now}}, false, 0)
	ring := bugreport.Ring{Dir: t.TempDir()}
	rec, err := ring.Record(bugreport.Failure{ProjectRoot: root, Kind: bugreport.KindTUIExit, Command: "tui", ErrorClass: "exit_1.terminal", ExitCode: 1})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := bugreport.AutoPayload(rec)
	if err != nil || len(payload.Providers) != 1 || payload.Providers[0] != (bugreport.Provider{Name: "codex", Version: "0.99.1", Login: "logged_in"}) {
		t.Fatalf("%+v %v", payload.Providers, err)
	}
	check.signal("codex", AuthStatusNotSignedIn, "", now.Add(time.Second))
	report := bugreport.Collect(t.Context(), bugreport.Inputs{Root: root})
	if !strings.Contains(string(bugreport.Render(report)), "- codex: 0.99.1, signed out") {
		t.Fatalf("%+v", report.Env.Providers)
	}
}

func TestProviderMetadataBoardAndSessionEvidence(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("PATH", t.TempDir())
	checks := newProviderChecks(root, os.Getenv)
	rt := &Runtime{providerChecks: checks}
	for name, version := range map[string]string{"claude": "1.2.3 (Claude Code)", "codex": "codex-cli 1.2.3", "agy": "v1.2.3", "opencode": "1.2.3"} {
		check := checks.checks[checks.active[name]]
		check.finishGeneration(0, ProviderCheck{Installed: true, Version: version, CheckedAt: time.Now()}, false, 0)
		before := rt.ProviderCheckSnapshot(name)
		rt.CacheBoardSignIn(name, before, AuthStatusNotSignedIn)
		if rt.ProviderCheckSnapshot(name) != before {
			t.Fatal("report changed admission evidence")
		}
		report := bugreport.Collect(t.Context(), bugreport.Inputs{Root: root})
		if !strings.Contains(string(bugreport.Render(report)), "- "+name+": 1.2.3, signed out") {
			t.Fatalf("Board evidence missing for %s: %+v", name, report.Env.Providers)
		}
		rt.noteProviderSessionSucceeded(name)
		rt.CacheBoardSignIn(name, before, AuthStatusNotSignedIn)
	}
	report := bugreport.Collect(t.Context(), bugreport.Inputs{Root: root})
	if len(report.Env.Providers) != 4 {
		t.Fatal(report.Env.Providers)
	}
	for _, p := range report.Env.Providers {
		if p.Version != "1.2.3" || p.Login != "logged_in" {
			t.Fatal(p)
		}
	}
}
