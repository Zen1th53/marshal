//go:build linux

package tui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/Zen1th53/marshal/internal/statepath"
)

// PTY conformance harness.
//
// Every other test in this package calls Go functions in process. That proves a
// handler exists; it does not prove the shipped binary reacts to a real
// terminal. These tests allocate an actual pseudo-terminal, run the compiled
// marshal binary on it, write raw key bytes, and read what the program draws,
// so a keystroke only counts as implemented when it survives the full path
// through the terminal.
//
// The PTY is opened with raw syscalls rather than a third-party package so the
// suite adds no dependency to the release build.

// openPTY allocates a controlling pseudo-terminal pair.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()

	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("cannot open /dev/ptmx: %v", err)
	}

	// Unlock the slave side and learn its number.
	var unlock int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, m.Fd(),
		syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); errno != 0 {
		m.Close()
		t.Skipf("TIOCSPTLCK failed: %v", errno)
	}
	var ptyN uint32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, m.Fd(),
		syscall.TIOCGPTN, uintptr(unsafe.Pointer(&ptyN))); errno != 0 {
		m.Close()
		t.Skipf("TIOCGPTN failed: %v", errno)
	}

	s, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", ptyN), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		m.Close()
		t.Skipf("cannot open pty slave: %v", err)
	}

	t.Cleanup(func() { s.Close(); m.Close() })
	return m, s
}

// setWinsize sets the terminal dimensions so responsive layout can be exercised.
func setWinsize(f *os.File, rows, cols uint16) {
	ws := struct{ Row, Col, X, Y uint16 }{Row: rows, Col: cols}
	syscall.Syscall(syscall.SYS_IOCTL, f.Fd(),
		syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&ws)))
}

// ptySession drives the compiled binary over a real terminal.
type ptySession struct {
	t           *testing.T
	master      *os.File
	cmd         *exec.Cmd
	waitStarted bool

	mu  sync.Mutex
	buf strings.Builder
}

// startTUI builds the marshal binary once, initialises a throwaway project, and
// runs `marshal tui` attached to a pseudo-terminal.
func startFrozenTUI(t *testing.T, rows, cols uint16) *ptySession {
	return startFrozenTUICommand(t, rows, cols, "tui")
}

// mustNotSee fails if the text appears within a short settle window. It is the
// right assertion for a surface that must stay closed, where waiting for the
// full mustSee timeout would only slow the suite down.
func (s *ptySession) mustNotSee(want string) {
	s.t.Helper()
	if s.waitFor(want, 2*time.Second) {
		s.t.Fatalf("did not expect %q on the terminal.\n--- output tail ---\n%s", want, tail(s.output(), 3000))
	}
}

func startFrozenTUICommand(t *testing.T, rows, cols uint16, args ...string) *ptySession {
	t.Helper()

	bin := buildMarshalBinary(t)
	project := initProject(t, bin)
	return startFrozenTUIInProject(t, rows, cols, bin, project, args...)
}

func startFrozenTUIInProject(t *testing.T, rows, cols uint16, bin, project string, args ...string) *ptySession {
	t.Helper()
	// These tests drive the classic screen's composer row; a project
	// with no run opens on the Board otherwise (startBoardTUIInProject).
	return startPTYTUI(t, rows, cols, bin, project, []string{"MARSHAL_TEST_CLASSIC_SCREEN=1"}, args...)
}

// startBoardTUIInProject launches as an operator does: a project with no
// run opens on the Board's first-use card.
func startBoardTUIInProject(t *testing.T, rows, cols uint16, bin, project string, args ...string) *ptySession {
	t.Helper()
	// The Board has no composer prompt; wait for its header instead.
	return startPTYTUIUntil(t, rows, cols, bin, project, nil, "Marshal", args...)
}

// startPTYTUI runs bin on a PTY in project with env added to the inherited
// environment.
func startPTYTUI(t *testing.T, rows, cols uint16, bin, project string, env []string, args ...string) *ptySession {
	t.Helper()
	return startPTYTUIUntil(t, rows, cols, bin, project, env, PromptMarker, args...)
}

// startPTYTUIUntil is startPTYTUI waiting for ready instead of the prompt.
func startPTYTUIUntil(t *testing.T, rows, cols uint16, bin, project string, env []string, ready string, args ...string) *ptySession {
	t.Helper()

	master, slave := openPTY(t)
	setWinsize(master, rows, cols)

	cmd := exec.Command(bin, args...)
	cmd.Dir = project
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}

	if err := cmd.Start(); err != nil {
		t.Fatalf("start marshal tui on pty: %v", err)
	}
	slave.Close()

	s := &ptySession{t: t, master: master, cmd: cmd}

	go func() {
		chunk := make([]byte, 8192)
		for {
			n, err := master.Read(chunk)
			if n > 0 {
				s.mu.Lock()
				s.buf.Write(chunk[:n])
				s.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()

	t.Cleanup(func() {
		if !s.waitStarted {
			_ = cmd.Process.Kill()
			s.waitForExit(t)
		}
	})

	// The header is painted before the composer is ready to accept input. Wait
	// for the prompt itself so callers never race the initial frame on slow CI.
	s.mustSee(ready)
	return s
}

// startTUI enters the secondary composer surface used by the historical
// slash-command conformance tests. Production still launches into frozen
// navigation; this helper presses Esc exactly as a power user would.
// startTUI launches `marshal tui`, which opens on the composer. Navigation is
// an ULTRA surface and a test project holds no entitlement, so there is nothing
// to back out of before the composer accepts a command.
func startTUI(t *testing.T, rows, cols uint16) *ptySession {
	t.Helper()
	return startFrozenTUI(t, rows, cols)
}

// startCommandTUI switches from the flagship frozen navigation to the legacy
// composer. Slash commands remain a supported power-user surface, but they are
// deliberately secondary to the navigation-first launch experience.
func startCommandTUI(t *testing.T, rows, cols uint16) *ptySession {
	return startTUI(t, rows, cols)
}

// TestPTYWorkspaceStartsInComposerAndHasNoMenu proves a real `marshal tui`
// launch lands on the composer and menu keys do not leave it.
func TestPTYWorkspaceStartsInComposerAndHasNoMenu(t *testing.T) {
	s := startFrozenTUI(t, 40, 120)
	s.mustSee("Marshal")
	s.send("\x0e")
	s.send("\x1b")
	time.Sleep(ptyWait(1 * time.Second))
	s.mustNotSee("[TOP_LEVEL_SECTION]")
	s.mustNotSee("Continue Work")
	s.mustNotSee("not available yet")

	// The composer itself keeps working, which is the whole point of the refusal.
	s.sendLine("/status")
	s.mustSee("Run:")
}

func (s *ptySession) output() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// send writes raw bytes to the terminal, exactly as a keyboard would.
//
// The short settle lets the process consume the keystroke (and, for the first
// key of a command, paint its completion popup) before the next byte arrives.
// Output is otherwise asserted through waitFor/mustSee, which poll; the sleep
// here is pacing only, so it stays far smaller than the old per-keystroke 120ms
// that dominated the suite's wall clock.
func (s *ptySession) send(raw string) {
	s.t.Helper()
	if _, err := s.master.WriteString(raw); err != nil {
		s.t.Fatalf("write to pty: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
}

// Wait only once, including when cleanup follows a quit timeout.
func (s *ptySession) waitForExit(t *testing.T) error {
	t.Helper()
	s.waitStarted = true
	done := make(chan error, 1)
	go func() { done <- s.cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		_ = s.cmd.Process.Kill()
		t.Fatal("terminal did not exit within 20 seconds")
		return nil
	}
}

func quitPTY(t *testing.T, terminal *ptySession) {
	t.Helper()
	terminal.sendLine("/quit")
	terminal.mustSee("Leave this terminal?")
	// The Enter that leaves counts only confirmPause after the question
	// (board_typing.go); an earlier one keeps Marshal open.
	time.Sleep(confirmPause + 300*time.Millisecond)
	terminal.send("\r")
	if err := terminal.waitForExit(t); err != nil {
		t.Fatal(err)
	}
}

// sendLine types a line and presses Enter.
func (s *ptySession) sendLine(line string) {
	s.send(line + "\r")
	time.Sleep(60 * time.Millisecond)
}

// ptyWait scales a wait by ptyPatience, so every deadline in this suite moves
// together when the race detector slows the processes it is waiting on.
func ptyWait(d time.Duration) time.Duration { return d * ptyPatience }

// waitFor blocks until the substring appears in the terminal output.
//
// The timeout is scaled by ptyWait, so callers pass the duration the wait
// should take on an unloaded machine and do not each have to remember the
// instrumented case.
func (s *ptySession) waitFor(want string, timeout time.Duration) bool {
	deadline := time.Now().Add(ptyWait(timeout))
	for time.Now().Before(deadline) {
		if strings.Contains(s.output(), want) {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

// waitForCount blocks until the substring has appeared at least n times, for
// a marker an earlier step already printed.
func (s *ptySession) waitForCount(want string, n int, timeout time.Duration) bool {
	deadline := time.Now().Add(ptyWait(timeout))
	for time.Now().Before(deadline) {
		if strings.Count(s.output(), want) >= n {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

// waitForSettle blocks until the terminal output stops growing, signalling
// that every buffered command has been processed and repainted. It is bounded
// so a genuinely stalled session still fails fast rather than waiting forever.
func (s *ptySession) waitForSettle(timeout time.Duration) {
	deadline := time.Now().Add(ptyWait(timeout))
	last := -1
	lastChange := time.Now()
	for time.Now().Before(deadline) {
		cur := len(s.output())
		if cur != last {
			last = cur
			lastChange = time.Now()
		} else if time.Since(lastChange) >= 750*time.Millisecond {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *ptySession) mustSee(want string) {
	s.t.Helper()
	const patient = 8 * time.Second
	if !s.waitFor(want, patient) {
		s.t.Fatalf("expected %q on the terminal after %s.\n--- output tail ---\n%s",
			want, ptyWait(patient), tail(s.output(), 3000))
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

var (
	buildOnce sync.Once
	buildPath string
	buildErr  error
)

// buildMarshalBinary compiles the binary under test once per package run.
func buildMarshalBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "marshal-pty-bin-")
		if err != nil {
			buildErr = err
			return
		}
		out := filepath.Join(dir, "marshal")
		tags := "marshal_pty_test"
		if !statepath.PublicEngine {
			tags += ",governed"
		}
		cmd := exec.Command("go", "build", "-p", "2", "-tags="+tags, "-o", out, "../../cmd/marshal")
		if combined, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("build marshal: %v: %s", err, combined)
			return
		}
		buildPath = out
	})
	if buildErr != nil {
		t.Fatalf("%v", buildErr)
	}
	return buildPath
}

// initProject creates a git repository with an initialised MARSHAL store. The
// binary refuses to start outside one, so this mirrors real first use.
func initProject(t *testing.T, bin string) string {
	t.Helper()
	dir := t.TempDir()

	run := func(name string, args ...string) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=conformance", "GIT_AUTHOR_EMAIL=conformance@example.invalid",
			"GIT_COMMITTER_NAME=conformance", "GIT_COMMITTER_EMAIL=conformance@example.invalid")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v: %s", name, args, err, out)
		}
	}

	run("git", "init", "-q", ".")
	// A real owner's repository has a Git identity. The environment above
	// covers only these setup commands; MARSHAL itself, started later
	// without it, stops a file-writing task before its worker starts when
	// `git config` finds no user.name or user.email (handin_identity.go),
	// and CI runners have no global identity.
	run("git", "config", "user.name", "conformance")
	run("git", "config", "user.email", "conformance@example.invalid")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("conformance\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("git", "add", "-A")
	run("git", "commit", "-qm", "chore: init")
	run(bin, "init")
	if _, err := os.Stat(statepath.Path(dir, "state.db")); err != nil {
		t.Fatalf("compiled PTY binary did not initialize %s: %v", statepath.DirName, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, statepath.OtherDirName)); !os.IsNotExist(err) {
		t.Fatalf("compiled PTY binary initialized foreign namespace %s: %v", statepath.OtherDirName, err)
	}

	return dir
}

// TestPTYWorkspacePaintsRealState proves the shipped binary renders a workspace
// on a real terminal, and that the values shown come from the store.
func TestPTYWorkspacePaintsRealState(t *testing.T) {
	s := startCommandTUI(t, 40, 120)

	s.mustSee("Marshal")

	// /status shows the Board's initial run state.
	s.sendLine("/status")
	s.mustSee("Run: none yet. Press s and tell the Marshal what to build.")
}

// TestPTYEveryRegisteredCommandDispatches drives every slash command the
// capability registry advertises through the real terminal and fails if any of
// them falls through to the unknown-command branch. A registry entry that names
// a command the binary rejects is a false capability claim.
func TestPTYEveryRegisteredCommandDispatches(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "://invalid")
	s := startCommandTUI(t, 40, 120)

	seen := map[string]bool{}
	var commands []string
	for _, cap := range GlobalRegistry.All() {
		surface := strings.TrimSpace(cap.TUISurface)
		if !strings.HasPrefix(surface, "/") {
			continue
		}
		name := strings.Fields(surface)[0]
		if seen[name] {
			continue
		}
		seen[name] = true
		commands = append(commands, name)
	}

	if len(commands) == 0 {
		t.Fatal("registry advertises no slash commands")
	}

	for _, cmd := range commands {
		s.sendLine(cmd)
	}

	// Give every buffered command time to render before sampling the output.
	s.waitForSettle(10 * time.Second)
	out := s.output()

	var broken []string
	for _, cmd := range commands {
		if strings.Contains(out, fmt.Sprintf("Unknown command %q", cmd)) {
			broken = append(broken, cmd)
		}
	}
	if len(broken) > 0 {
		t.Fatalf("registry advertises %d command(s) the binary does not dispatch: %s",
			len(broken), strings.Join(broken, ", "))
	}
}

// TestPTYKeyboardContract drives the documented control keys as raw bytes.
func TestPTYKeyboardContract(t *testing.T) {
	s := startCommandTUI(t, 40, 120)

	// Seed history so Up has something to recall.
	s.sendLine("/status")

	// Up recalls the previous entry; Ctrl+A jumps home, Ctrl+E to end, and
	// Ctrl+W deletes the preceding word. Ctrl+U clears, leaving a clean line.
	s.send("\x1b[A") // Up
	s.send("\x01")   // Ctrl+A
	s.send("\x05")   // Ctrl+E
	s.send("\x1b[D") // Left
	s.send("\x1b[C") // Right
	s.send("\x17")   // Ctrl+W
	s.send("\x15")   // Ctrl+U (clear line)

	// The session must still be alive and accepting commands after all of that.
	s.sendLine("/status")
	s.mustSee("Run:")

	if s.cmd.ProcessState != nil && s.cmd.ProcessState.Exited() {
		t.Fatal("terminal session died while handling control keys")
	}
}

// TestPTYTabCompletion proves Tab completion happens inside the real terminal
// rather than only in the in-process completer.
func TestPTYTabCompletion(t *testing.T) {
	// 43 rows: the always-on vitals row takes the top row of every screen, so
	// the classic screen's body is one row shorter than the terminal, and
	// /doctor lists an execution readiness row. The extra rows keep /doctor's
	// DIAGNOSTICS header on screen.
	s := startCommandTUI(t, 43, 120)

	// A machine with no coding CLI (CI, a fresh VM) opens on the install
	// screen first; Enter goes on to the screen this test is about.
	if s.waitFor("No coding CLI is installed", 3*time.Second) {
		s.send("\r")
	}

	// "/doc" + Tab must resolve to /doctor and then run it.
	s.send("/doc")
	s.send("\t")
	s.send("\r")

	// The doctor lists more rows than the screen holds, so its header may
	// scroll off; its closing line is on screen either way.
	if !s.waitFor("DIAGNOSTICS", 20*time.Second) && !s.waitFor("Run marshal doctor from the project root", 2*time.Second) {
		t.Fatalf("Tab did not complete /doc into a runnable /doctor.\n--- output tail ---\n%s",
			tail(s.output(), 2500))
	}
}

// TestPTYCtrlCDoesNotKillSession proves Ctrl+C is a safe interrupt: it must not
// terminate the durable workspace.
func TestPTYCtrlCDoesNotKillSession(t *testing.T) {
	s := startCommandTUI(t, 40, 120)

	s.send("some partial input")
	s.send("\x03") // Ctrl+C
	time.Sleep(500 * time.Millisecond)

	if s.cmd.ProcessState != nil && s.cmd.ProcessState.Exited() {
		t.Fatal("Ctrl+C terminated the MARSHAL session; it must only interrupt input")
	}

	// The workspace must still serve commands afterwards.
	s.sendLine("/status")
	s.mustSee("Run:")
}

// TestPTYResizeKeepsWorkspaceUsable resizes the terminal underneath a running
// session, including down to the 80x24 floor, and proves it still renders.
func TestPTYResizeKeepsWorkspaceUsable(t *testing.T) {
	s := startCommandTUI(t, 40, 160)
	s.sendLine("/status")
	s.mustSee("Run:")

	for _, dim := range []struct{ rows, cols uint16 }{{24, 80}, {50, 200}, {24, 80}} {
		setWinsize(s.master, dim.rows, dim.cols)
		syscall.Kill(s.cmd.Process.Pid, syscall.SIGWINCH)
		time.Sleep(300 * time.Millisecond)

		s.sendLine("/status")
		if !s.waitFor("Run:", 8*time.Second) {
			t.Fatalf("workspace unusable at %dx%d", dim.cols, dim.rows)
		}
		if s.cmd.ProcessState != nil && s.cmd.ProcessState.Exited() {
			t.Fatalf("session died on resize to %dx%d", dim.cols, dim.rows)
		}
	}
}

// TestPTYNoFabricatedModelNames is the anti-fabrication guard. On a project with
// no registered agents and no configured models, the terminal must not display
// a specific model name it cannot possibly have established.
func TestPTYNoFabricatedModelNames(t *testing.T) {
	s := startCommandTUI(t, 40, 140)

	s.sendLine("/roster")
	s.sendLine("/msg all hello")
	s.sendLine("/roster")
	s.sendLine("/provider status")
	time.Sleep(600 * time.Millisecond)

	out := s.output()
	for _, fabricated := range []string{
		"claude-3-7-sonnet", "claude-3-5-sonnet",
		"gpt-4o", "o3-mini",
		"deepseek-coder",
		"gemini-2.5-pro", "gemini-2.5-flash",
		"gemini-3.8-flash-high", "gemini-3.8-flash-medium",
	} {
		if strings.Contains(out, fabricated) {
			t.Errorf("terminal displayed fabricated model %q on a project with no configured model", fabricated)
		}
	}

	// It must also not assert authentication it never verified.
	if strings.Contains(out, "Status: AUTHENTICATED") {
		t.Error("terminal claimed AUTHENTICATED without performing any authentication check")
	}
}
