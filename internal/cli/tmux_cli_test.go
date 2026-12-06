package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func TestTmuxMissingRefusal(t *testing.T) {
	// Simulate tmux missing
	tmux.SetBinaryMissing(true)
	defer tmux.ResetBinaryPath()

	repo := cliRepo(t)
	var stdout, stderr bytes.Buffer

	// 1. Initialize project so runtime is valid
	if code := Execute(context.Background(), repo.Path(), []string{"init"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("init failed: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()

	// 2. Running tui without tmux must refuse with install hint
	code := Execute(context.Background(), repo.Path(), []string{"tui"}, strings.NewReader(""), &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected non-zero exit code when tmux is missing, got 0")
	}
	errStr := stderr.String()
	if !strings.Contains(errStr, "tmux is required") {
		t.Fatalf("expected 'tmux is required' in stderr, got:\n%s", errStr)
	}
	hint := tmux.DetectInstallCommand()
	if !strings.Contains(errStr, hint) {
		t.Fatalf("expected install hint %q in stderr, got:\n%s", hint, errStr)
	}

	// 3. Plain CLI subcommand `marshal status` does not require tmux!
	stdout.Reset()
	stderr.Reset()
	_ = Execute(context.Background(), repo.Path(), []string{"status"}, strings.NewReader(""), &stdout, &stderr)
	if strings.Contains(stderr.String(), "tmux is required") {
		t.Fatalf("marshal status refused on tmux when it should not require it: %s", stderr.String())
	}

	// 4. Plain CLI subcommand `marshal doctor` works without tmux!
	stdout.Reset()
	stderr.Reset()
	doctorCode := Execute(context.Background(), repo.Path(), []string{"doctor"}, strings.NewReader(""), &stdout, &stderr)
	if doctorCode != 2 || !strings.Contains(stdout.String(), "Choose your planner") {
		t.Fatalf("expected doctor to report planner setup without tmux, got code=%d: %s %s", doctorCode, stdout.String(), stderr.String())
	}
}

func TestStartOutsideTmuxCreatesAndAttachesSession(t *testing.T) {
	tempDir := t.TempDir()
	logFile := filepath.Join(tempDir, "tmux_argv.log")
	fakeTmux := filepath.Join(tempDir, "tmux")

	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
case "$1" in
  has-session)
    exit 1 # Session does not exist yet
    ;;
  *)
    exit 0
    ;;
esac
`, logFile)

	if err := os.WriteFile(fakeTmux, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	tmux.SetBinaryPath(fakeTmux)
	defer tmux.ResetBinaryPath()

	t.Setenv("TMUX", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX_LAUNCH", "1")

	repo := cliRepo(t)
	var stdout, stderr bytes.Buffer

	// Initialize project
	if code := Execute(context.Background(), repo.Path(), []string{"init"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("init failed: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()

	// Run tui outside tmux
	code := Execute(context.Background(), repo.Path(), []string{"tui"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("tui failed: code=%d stderr=%s", code, stderr.String())
	}

	logData, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(logData)

	expectedSession := tmux.SessionName(repo.Path())

	if !strings.Contains(logStr, "has-session -t ="+expectedSession) {
		t.Fatalf("missing has-session call for %s:\n%s", expectedSession, logStr)
	}
	if !strings.Contains(logStr, "new-session -d -s "+expectedSession) {
		t.Fatalf("missing new-session call for %s:\n%s", expectedSession, logStr)
	}
	selectAt := strings.Index(logStr, "select-window -t "+expectedSession+":="+statepath.Name)
	attachAt := strings.Index(logStr, "attach-session -t ="+expectedSession)
	if selectAt < 0 || selectAt >= attachAt {
		t.Fatalf("startup must select control centre before attaching:\n%s", logStr)
	}
	if !strings.Contains(logStr, "attach-session -t ="+expectedSession) {
		t.Fatalf("missing attach-session call for %s:\n%s", expectedSession, logStr)
	}
}

func TestStartInsideTmuxUsesCurrentSessionWithoutNesting(t *testing.T) {
	tempDir := t.TempDir()
	logFile := filepath.Join(tempDir, "tmux_argv.log")
	fakeTmux := filepath.Join(tempDir, "tmux")
	repo := cliRepo(t)

	// Already inside this project's own session: it is used, never nested.
	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
case "$1" in
  display-message)
    printf '%s main-win @1\n'
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, logFile, tmux.SessionName(repo.Path()))

	if err := os.WriteFile(fakeTmux, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	tmux.SetBinaryPath(fakeTmux)
	defer tmux.ResetBinaryPath()

	t.Setenv("TMUX", "/tmp/tmux-1000/default,12345,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX_LAUNCH", "1")

	var stdout, stderr bytes.Buffer

	// Initialize project
	if code := Execute(context.Background(), repo.Path(), []string{"init"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("init failed: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()

	// Run tui inside tmux with /quit
	in := strings.NewReader("/quit\n")
	code := Execute(context.Background(), repo.Path(), []string{"tui"}, in, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("tui inside tmux failed: code=%d stderr=%s", code, stderr.String())
	}

	logData, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(logData)

	if strings.Contains(logStr, "new-session") {
		t.Fatalf("nested new-session was called inside tmux:\n%s", logStr)
	}
	if strings.Contains(logStr, "attach-session") {
		t.Fatalf("nested attach-session was called inside tmux:\n%s", logStr)
	}
}

func TestTwoProjectsDoNotCollide(t *testing.T) {
	tempDir := t.TempDir()
	logFile := filepath.Join(tempDir, "tmux_argv.log")
	fakeTmux := filepath.Join(tempDir, "tmux")

	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
case "$1" in
  has-session)
    exit 1
    ;;
  *)
    exit 0
    ;;
esac
`, logFile)

	if err := os.WriteFile(fakeTmux, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	tmux.SetBinaryPath(fakeTmux)
	defer tmux.ResetBinaryPath()

	t.Setenv("TMUX", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX_LAUNCH", "1")

	repo1 := cliRepo(t)
	repo2 := cliRepo(t)

	sess1 := tmux.SessionName(repo1.Path())
	sess2 := tmux.SessionName(repo2.Path())

	if sess1 == sess2 {
		t.Fatalf("session names collided: %s == %s", sess1, sess2)
	}

	var stdout, stderr bytes.Buffer
	_ = Execute(context.Background(), repo1.Path(), []string{"init"}, strings.NewReader(""), &stdout, &stderr)
	stdout.Reset()
	stderr.Reset()
	_ = Execute(context.Background(), repo2.Path(), []string{"init"}, strings.NewReader(""), &stdout, &stderr)
	stdout.Reset()
	stderr.Reset()

	code1 := Execute(context.Background(), repo1.Path(), []string{"tui"}, strings.NewReader(""), &stdout, &stderr)
	if code1 != 0 {
		t.Fatalf("repo1 tui failed: code=%d stderr=%s", code1, stderr.String())
	}

	code2 := Execute(context.Background(), repo2.Path(), []string{"tui"}, strings.NewReader(""), &stdout, &stderr)
	if code2 != 0 {
		t.Fatalf("repo2 tui failed: code=%d stderr=%s", code2, stderr.String())
	}

	logData, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(logData)

	if !strings.Contains(logStr, "new-session -d -s "+sess1) {
		t.Fatalf("expected new-session for %s:\n%s", sess1, logStr)
	}
	if !strings.Contains(logStr, "new-session -d -s "+sess2) {
		t.Fatalf("expected new-session for %s:\n%s", sess2, logStr)
	}
}

func TestSessionNameFromSubdirectoryMatchesCanonicalRoot(t *testing.T) {
	repo := cliRepo(t)
	subDir := filepath.Join(repo.Path(), "pkg", "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	c := &command{root: subDir}
	ctx := context.Background()
	canonicalRoot := c.canonicalRoot(ctx)
	if canonicalRoot != repo.Path() {
		t.Fatalf("expected canonicalRoot %q, got %q", repo.Path(), canonicalRoot)
	}

	rootSess := tmux.SessionName(repo.Path())
	subSess := tmux.SessionName(canonicalRoot)
	if rootSess != subSess {
		t.Fatalf("session mismatch: root=%s sub=%s", rootSess, subSess)
	}
}

func TestOutsideTmuxRepairsDeadMarshalWindow(t *testing.T) {
	tempDir := t.TempDir()
	logFile := filepath.Join(tempDir, "tmux_argv.log")
	fakeTmux := filepath.Join(tempDir, "tmux")

	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
case "$1" in
  has-session)
    exit 0 # Session already exists
    ;;
  list-windows)
    printf 'marshal-dead\n'
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, logFile)

	if err := os.WriteFile(fakeTmux, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	tmux.SetBinaryPath(fakeTmux)
	defer tmux.ResetBinaryPath()

	t.Setenv("TMUX", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX_LAUNCH", "1")

	repo := cliRepo(t)
	var stdout, stderr bytes.Buffer
	_ = Execute(context.Background(), repo.Path(), []string{"init"}, strings.NewReader(""), &stdout, &stderr)
	stdout.Reset()
	stderr.Reset()

	code := Execute(context.Background(), repo.Path(), []string{"tui"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("tui failed: code=%d stderr=%s", code, stderr.String())
	}

	logData, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(logData)

	sess := tmux.SessionName(repo.Path())
	// Should create a window for marshal and attach
	if !strings.Contains(logStr, "new-window -d -t "+sess+" -n marshal") {
		t.Fatalf("expected new-window for dead marshal:\n%s", logStr)
	}
	if !strings.Contains(logStr, "attach-session -t ="+sess) {
		t.Fatalf("expected attach-session:\n%s", logStr)
	}
}

func TestTUIRefusesOldTmuxBeforeStartup(t *testing.T) {
	for _, oldVer := range []string{"3.1c", "3.2", "3.2a"} {
		t.Run(oldVer, func(t *testing.T) {
			dir := t.TempDir()
			script := fmt.Sprintf("#!/bin/sh\necho 'tmux %s'\n", oldVer)
			if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			tmux.ResetBinaryPath()
			t.Cleanup(tmux.ResetBinaryPath)
			t.Setenv("PATH", dir)
			t.Setenv("TMUX", "")
			var stdout, stderr bytes.Buffer
			code := Execute(context.Background(), dir, []string{"tui"}, strings.NewReader(""), &stdout, &stderr)
			if code == 0 || !strings.Contains(stderr.String(), "requires tmux 3.3a or newer") || !strings.Contains(stderr.String(), oldVer) {
				t.Fatalf("old tmux refusal: code=%d stderr=%q", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), "Ubuntu 22.04 ships 3.2a - use Ubuntu 24.04+, Debian 12+, or build tmux from source") {
				t.Fatalf("missing upgrade instructions in stderr: %q", stderr.String())
			}

			// CLI subcommands keep working without a compatible tmux.
			stdout.Reset()
			stderr.Reset()
			if vCode := Execute(context.Background(), dir, []string{"version"}, strings.NewReader(""), &stdout, &stderr); vCode != 0 {
				t.Fatalf("cli subcommand 'version' failed with old tmux: code=%d stderr=%q", vCode, stderr.String())
			}
		})
	}
}

func TestReattachSelectsControlCentreBeforeAttach(t *testing.T) {
	dir := t.TempDir()
	logFile := filepath.Join(dir, "argv.log")
	fake := filepath.Join(dir, "tmux")
	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
case "$1" in
 list-windows) printf '%s\n%s-chat\n' ;;
 display-message) printf '0 0\n' ;;
esac
`, logFile, statepath.Name, statepath.Name)
	if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fake)
	defer tmux.ResetBinaryPath()
	c := &command{stdin: strings.NewReader(""), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	if err := c.launchOrAttachTmux(context.Background(), dir, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	sess := tmux.SessionName(dir)
	selectAt := strings.Index(log, "select-window -t "+sess+":="+statepath.Name)
	attachAt := strings.Index(log, "attach-session -t ="+sess)
	if selectAt < 0 || selectAt >= attachAt {
		t.Fatalf("re-attach must select control centre before attaching:\n%s", log)
	}
	if strings.Contains(log, "new-window") || strings.Contains(log, "respawn-window") {
		t.Fatalf("re-attach restarted a live window:\n%s", log)
	}
}

// TestReattachAfterQuitFindsControlCentreByExactName: after /quit the
// session keeps its provider windows (marshal-codex-…, the chat) but not
// the control centre. The bare name matched a leftover window by prefix:
// the relaunch respawned that window and then failed to select the control
// centre. It now creates the control centre and selects it by exact name.
func TestReattachAfterQuitFindsControlCentreByExactName(t *testing.T) {
	dir := t.TempDir()
	logFile := filepath.Join(dir, "argv.log")
	fake := filepath.Join(dir, "tmux")
	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
case "$1" in
 list-windows) printf '%s-codex-1\n%s-chat-1\n' ;;
 display-message) printf '1 0\n' ;;
esac
`, logFile, statepath.Name, statepath.Name)
	if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fake)
	defer tmux.ResetBinaryPath()
	c := &command{stdin: strings.NewReader(""), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	if err := c.launchOrAttachTmux(context.Background(), dir, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	sess := tmux.SessionName(dir)
	if strings.Contains(log, "respawn-window") {
		t.Fatalf("relaunch respawned a leftover window:\n%s", log)
	}
	if !strings.Contains(log, "new-window -d -t "+sess+" -n "+statepath.Name+" ") {
		t.Fatalf("relaunch did not create the control centre:\n%s", log)
	}
	if !strings.Contains(log, "select-window -t "+sess+":="+statepath.Name) {
		t.Fatalf("relaunch did not select the control centre by exact name:\n%s", log)
	}
}
