package tmux

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

var (
	// ErrTmuxMissing indicates the tmux binary could not be found on PATH.
	ErrTmuxMissing = errors.New("tmux binary not found")

	mu           sync.RWMutex
	cachedPath   string
	forceMissing bool
)

// ResetBinaryPath clears the cached tmux binary path and resets missing flag.
func ResetBinaryPath() {
	mu.Lock()
	defer mu.Unlock()
	cachedPath = ""
	forceMissing = false
}

// SetBinaryMissing forces FindBinary to return ErrTmuxMissing (used in tests).
func SetBinaryMissing(missing bool) {
	mu.Lock()
	defer mu.Unlock()
	forceMissing = missing
}

// SetBinaryPath overrides the tmux binary path (used in tests with fake tmux).
func SetBinaryPath(path string) {
	mu.Lock()
	defer mu.Unlock()
	cachedPath = path
	forceMissing = false
}

// FindBinary returns the absolute path to the tmux executable on PATH.
func FindBinary() (string, error) {
	mu.RLock()
	if forceMissing {
		mu.RUnlock()
		return "", ErrTmuxMissing
	}
	if cachedPath != "" {
		p := cachedPath
		mu.RUnlock()
		return p, nil
	}
	mu.RUnlock()

	p, err := exec.LookPath("tmux")
	if err != nil {
		return "", ErrTmuxMissing
	}
	if err := checkVersion(p, "-V"); err != nil {
		return "", err
	}
	if IsInsideTmux() {
		if err := checkVersion(p, "display-message", "-p", "#{version}"); err != nil {
			return "", err
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p, nil
	}
	mu.Lock()
	defer mu.Unlock()
	if forceMissing {
		return "", ErrTmuxMissing
	}
	if cachedPath == "" {
		cachedPath = abs
	}
	return cachedPath, nil
}

// checkVersion checks both executables and attached servers before using them.
func checkVersion(binary string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("cannot determine tmux version: %w", err)
	}
	version := strings.TrimSpace(strings.TrimPrefix(string(out), "tmux "))
	if len(args) == 1 && args[0] == "-V" {
		lastVersion.Store(version)
	}
	if VersionSupported(version) {
		return nil
	}
	return fmt.Errorf("MARSHAL requires tmux 3.3a or newer (found %q); Ubuntu 22.04 ships 3.2a - use Ubuntu 24.04+, Debian 12+, or build tmux from source", version)
}

// VersionSupported reports whether a tmux version string ("3.4", "3.3a",
// "next-3.6") is the minimum MARSHAL needs (3.3a) or newer.
func VersionSupported(version string) bool {
	parts := regexp.MustCompile(`^(?:next-)?([0-9]+)\.([0-9]+)([a-z]*)$`).FindStringSubmatch(strings.TrimSpace(version))
	if len(parts) != 4 {
		return false
	}
	major, _ := strconv.Atoi(parts[1])
	minor, _ := strconv.Atoi(parts[2])
	return major > 3 || major == 3 && (minor > 3 || minor == 3 && parts[3] >= "a")
}

// lastVersion is the version the last executable check read.
var lastVersion atomic.Value

// CachedVersion is the tmux version FindBinary last read, or "" when this
// process has not checked tmux. It never runs tmux.
func CachedVersion() string {
	version, _ := lastVersion.Load().(string)
	return version
}

// IsInsideTmux reports whether the current process is running inside tmux ($TMUX is set).
func IsInsideTmux() bool {
	return strings.TrimSpace(os.Getenv("TMUX")) != ""
}

// OwnSocketPath is the socket of MARSHAL's own tmux server: tmux's default
// socket under the TMUX_TMPDIR every MARSHAL tmux call runs with.
func OwnSocketPath() string {
	dir := os.Getenv("TMUX_TMPDIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf(statepath.Name+"-tmux-%d", os.Getuid()))
	}
	return filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), "default")
}

// enclosingSocketPath is the server socket $TMUX names, or "".
func enclosingSocketPath() string {
	s := os.Getenv("TMUX")
	if i := strings.IndexByte(s, ','); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func sameSocket(a, b string) bool {
	clean := func(p string) string {
		if r, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
			return filepath.Join(r, filepath.Base(p))
		}
		return filepath.Clean(p)
	}
	return clean(a) == clean(b)
}

// LeaveForeignTmux detaches this process from an enclosing tmux server that
// is not MARSHAL's own (a shell inside the operator's `tmux` or `tmux -L
// other`). tmux prefers $TMUX over TMUX_TMPDIR, so while it is set every
// MARSHAL tmux call would reach that unrelated server and the chat and
// worker windows could never open. When the enclosing session is not this
// project's, TMUX and TMUX_PANE are removed from this process's environment
// so MARSHAL starts or attaches its own session, nested in the operator's
// pane, and it reports true. Inside MARSHAL's own server, or in a session
// that belongs to root, nothing changes.
func LeaveForeignTmux(ctx context.Context, root string) bool {
	if !IsInsideTmux() || sameSocket(enclosingSocketPath(), OwnSocketPath()) {
		return false
	}
	session, _, _, err := CurrentSessionAndWindow(ctx)
	if err != nil || session == "" || SessionBelongs(session, root) {
		return false
	}
	_ = os.Unsetenv("TMUX")
	_ = os.Unsetenv("TMUX_PANE")
	return true
}

// CurrentSessionAndWindow queries tmux for the active session, window name, and window ID.
// It supports tab-delimited formatting to safely handle session or window names with spaces,
// while falling back to whitespace splitting for mock compatibility.
func CurrentSessionAndWindow(ctx context.Context) (session, winName, winID string, err error) {
	args := []string{"display-message", "-p"}
	if pane := os.Getenv("TMUX_PANE"); strings.HasPrefix(pane, "%") {
		args = append(args, "-t", pane)
	}
	out, err := RunCommand(ctx, append(args, "#{session_name}\t#{window_name}\t#{window_id}")...)
	if err != nil || strings.TrimSpace(string(out)) == "" {
		out, err = RunCommand(ctx, append(args, "#{session_name} #{window_name} #{window_id}")...)
		if err != nil {
			return "", "", "", err
		}
	}
	s := strings.TrimSpace(string(out))
	if strings.Contains(s, "\t") {
		parts := strings.Split(s, "\t")
		if len(parts) >= 3 {
			return parts[0], parts[1], parts[2], nil
		}
		if len(parts) == 2 {
			return parts[0], parts[1], "", nil
		}
		if len(parts) == 1 {
			return parts[0], "", "", nil
		}
	}
	parts := strings.Fields(s)
	if len(parts) >= 3 {
		return parts[0], parts[1], parts[2], nil
	}
	if len(parts) == 2 {
		return parts[0], parts[1], "", nil
	}
	if len(parts) == 1 {
		return parts[0], "", "", nil
	}
	return "", "", "", errors.New("empty display-message output")
}

// CurrentPaneID returns the calling terminal's immutable pane identifier,
// from TMUX_PANE. Without it there is no answer: asking the server for "the
// current pane" names the pane of whichever client was active last, on a
// server every project shares, so another project's Board.
func CurrentPaneID(ctx context.Context) (string, error) {
	if pane := os.Getenv("TMUX_PANE"); strings.HasPrefix(pane, "%") {
		return pane, nil
	}
	return "", errors.New("TMUX_PANE is not set: this terminal's pane is unknown")
}

// DetectInstallCommand returns a one-line install command for tmux on the
// detected OS distribution.
func DetectInstallCommand() string { return InstallCommandFor("tmux") }

// InstallCommandFor returns a one-line install command for pkg on the detected
// OS distribution, using the same distro logic DetectInstallCommand does.
func InstallCommandFor(pkg string) string {
	if runtime.GOOS == "darwin" {
		return "brew install " + pkg
	}

	distroID := ""
	for _, releaseFile := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		data, err := os.ReadFile(releaseFile)
		if err == nil {
			distroID = parseOsReleaseID(string(data))
			if distroID != "" {
				break
			}
		}
	}

	return installCommandFor(pkg, distroID, func(name string) error {
		_, err := exec.LookPath(name)
		return err
	})
}

// installCommandFor is the pure core of InstallCommandFor: it maps an
// os-release ID (and, failing that, which package manager look finds) to an
// install command for pkg. look reports whether a binary is on PATH.
func installCommandFor(pkg, distroID string, look func(string) error) string {
	switch {
	case strings.Contains(distroID, "arch") || strings.Contains(distroID, "manjaro") || strings.Contains(distroID, "endeavouros"):
		return "sudo pacman -S " + pkg
	case strings.Contains(distroID, "ubuntu") || strings.Contains(distroID, "debian") || strings.Contains(distroID, "pop") || strings.Contains(distroID, "mint"):
		return "sudo apt install " + pkg
	case strings.Contains(distroID, "fedora") || strings.Contains(distroID, "rhel") || strings.Contains(distroID, "centos") || strings.Contains(distroID, "rocky") || strings.Contains(distroID, "alma"):
		return "sudo dnf install " + pkg
	case strings.Contains(distroID, "suse") || strings.Contains(distroID, "opensuse") || strings.Contains(distroID, "sles"):
		return "sudo zypper install " + pkg
	}

	if look("pacman") == nil {
		return "sudo pacman -S " + pkg
	}
	if look("apt") == nil {
		return "sudo apt install " + pkg
	}
	if look("apt-get") == nil {
		return "sudo apt-get install " + pkg
	}
	if look("dnf") == nil {
		return "sudo dnf install " + pkg
	}
	if look("zypper") == nil {
		return "sudo zypper install " + pkg
	}
	if look("brew") == nil {
		return "brew install " + pkg
	}

	return "sudo apt install " + pkg
}

func parseOsReleaseID(content string) string {
	var id, idLike string
	lines := strings.Split(content, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ID=") {
			id = strings.ToLower(strings.Trim(strings.TrimPrefix(line, "ID="), `"'`))
		} else if strings.HasPrefix(line, "ID_LIKE=") {
			idLike = strings.ToLower(strings.Trim(strings.TrimPrefix(line, "ID_LIKE="), `"'`))
		}
	}
	return id + " " + idLike
}

// ProjectHash computes a stable, short 8-character hexadecimal hash of the canonical project root.
func ProjectHash(projectRoot string) string {
	resolved := projectRoot
	if r, err := filepath.EvalSymlinks(projectRoot); err == nil {
		resolved = r
	}
	cleaned := filepath.Clean(resolved)
	h := sha256.Sum256([]byte(cleaned))
	return hex.EncodeToString(h[:4])
}

// SessionName returns the dedicated tmux session name for a project.
func SessionName(projectRoot string) string {
	resolved := projectRoot
	if r, err := filepath.EvalSymlinks(projectRoot); err == nil {
		resolved = r
	}
	base := filepath.Base(filepath.Clean(resolved))
	base = sanitizeName(base)
	hash := ProjectHash(projectRoot)
	return fmt.Sprintf(statepath.Name+"-%s-%s", base, hash)
}

// WindowName returns a window name for a given agent provider and project.
func WindowName(provider, projectRoot string) string {
	hash := ProjectHash(projectRoot)
	return fmt.Sprintf(statepath.Name+"-%s-%s", sanitizeName(provider), hash)
}

// ChatWindowName returns the dedicated window name for the protected Marshal planning chat.
func ChatWindowName(projectRoot string) string {
	hash := ProjectHash(projectRoot)
	return fmt.Sprintf(statepath.Name+"-chat-%s", hash)
}

// TaskWindowName returns the dedicated window name for a dispatched task worker.
func TaskWindowName(taskID, projectRoot string) string {
	hash := ProjectHash(projectRoot)
	return fmt.Sprintf(statepath.Name+"-task-%s-%s", sanitizeName(taskID), hash)
}

func sanitizeName(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('-')
		}
	}
	res := strings.Trim(sb.String(), "-")
	if res == "" {
		return "proj"
	}
	return res
}

// EscapeTmuxArg escapes argument tokens for safe passing to tmux commands.
// Tmux's command parser treats ';' or a trailing ';' as a command separator,
// which can cause command injection if user-supplied arguments contain semicolons.
func EscapeTmuxArg(arg string) string {
	if arg == ";" {
		return `\;`
	}
	if strings.HasSuffix(arg, ";") && !strings.HasSuffix(arg, `\;`) {
		return arg[:len(arg)-1] + `\;`
	}
	return arg
}

// EscapeTmuxArgs escapes a slice of arguments for tmux.
func EscapeTmuxArgs(args []string) []string {
	escaped := make([]string, len(args))
	for i, a := range args {
		escaped[i] = EscapeTmuxArg(a)
	}
	return escaped
}

// Command deadlines are bounded but sized for slow hosts: an emulated or
// heavily loaded machine can take seconds to answer even a read-only query,
// and a query cut short there used to fail the worker it served. They are
// variables only so tests can shrink them.
var (
	// queryTimeout bounds one ordinary tmux command.
	queryTimeout = 10 * time.Second
	// spawnTimeout bounds a command that starts a real worker process.
	spawnTimeout = 30 * time.Second
)

// retrySafe names the tmux commands that read state or set it to a fixed
// value, so running one a second time after its own deadline cut it short
// cannot do anything twice. Commands that type, paste, create or kill are
// never repeated.
var retrySafe = map[string]bool{
	"list-keys": true, "list-panes": true, "list-windows": true, "list-sessions": true,
	"list-clients": true, "list-buffers": true, "display-message": true, "show-options": true,
	"show-window-options": true, "capture-pane": true, "has-session": true,
	"set-option": true, "set-window-option": true, "bind-key": true, "unbind-key": true,
	"source-file": true,
}

// RunCommand executes a tmux command using the resolved binary path and argv list.
// A retry-safe command that runs out of its own deadline (not the caller's)
// is tried once more, so one slow answer on a busy host is not a failure.
func RunCommand(ctx context.Context, args ...string) (output []byte, err error) {
	if len(args) > 0 && args[0] == "capture-pane" {
		defer func() {
			if bytes.Contains(output, []byte("?")) {
				output = []byte(redaction.RedactBoardLinks(string(output)))
			}
		}()
	}
	if c, _ := ctx.Value(controlKey{}).(*Control); c != nil {
		if line := controlLine(args); line != "" {
			return c.run(ctx, line)
		}
	}
	timeout := queryTimeout
	if len(args) > 0 && (args[0] == "new-window" || args[0] == "respawn-window" || args[0] == "respawn-pane") {
		// Creating a pane starts a real worker process. Busy hosts may need
		// longer than a read-only tmux query to complete that handshake.
		timeout = spawnTimeout
	}
	if len(args) > 0 && args[0] == "display-popup" {
		// This client owns an operator review surface until it closes. Honor
		// its explicit review deadline instead of the short query deadline.
		timeout = 30 * time.Second
		if deadline, ok := ctx.Deadline(); ok {
			timeout = time.Until(deadline)
		}
		return runCommandOnce(ctx, timeout, args)
	}
	out, ownDeadline, err := runCommandAttempt(ctx, timeout, args)
	if err != nil && ownDeadline && ctx.Err() == nil && len(args) > 0 && retrySafe[args[0]] {
		out, _, err = runCommandAttempt(ctx, timeout, args)
	}
	return out, err
}

func runCommandOnce(ctx context.Context, timeout time.Duration, args []string) ([]byte, error) {
	out, _, err := runCommandAttempt(ctx, timeout, args)
	return out, err
}

// runCommandAttempt runs tmux once; ownDeadline reports that this attempt's
// own timeout, not the caller's context, ended it.
func runCommandAttempt(parent context.Context, timeout time.Duration, args []string) ([]byte, bool, error) {
	if err := refuseForeignServerWide(args); err != nil {
		return nil, false, err
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	bin, err := FindBinary()
	if err != nil {
		return nil, false, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 100 * time.Millisecond
	if os.Getenv("TMUX_TMPDIR") == "" {
		tmpDir := filepath.Join(os.TempDir(), fmt.Sprintf(statepath.Name+"-tmux-%d", os.Getuid()))
		_ = os.MkdirAll(tmpDir, 0o700)
		cmd.Env = append(os.Environ(), "TMUX_TMPDIR="+tmpDir)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		ownDeadline := ctx.Err() != nil && parent.Err() == nil
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return nil, ownDeadline, fmt.Errorf("tmux %v: %s (%w)", args, errMsg, err)
		}
		return nil, ownDeadline, fmt.Errorf("tmux %v: %w", args, err)
	}
	return stdout.Bytes(), false, nil
}

// ErrForeignServer is returned for a server-wide command aimed at a tmux
// server MARSHAL did not create.
var ErrForeignServer = errors.New("refusing a server-wide tmux command on a server MARSHAL did not create")

// serverWide names the tmux commands that end or take over a whole server.
var serverWide = map[string]bool{"kill-server": true}

// refuseForeignServerWide stops a server-wide command that would reach the
// operator's own server. RunCommand carries no -S, so tmux picks the server
// from $TMUX first and from TMUX_TMPDIR otherwise: the command is allowed only
// when $TMUX is unset or names MARSHAL's own socket, never the enclosing
// foreign server.
//
// The socket path alone is no proof: with a TMUX_TMPDIR the owner set,
// MARSHAL's own socket path is the owner's default server. The server must
// also be proven MARSHAL's (OwnServerProven).
func refuseForeignServerWide(args []string) error {
	if len(args) == 0 || !serverWide[args[0]] {
		return nil
	}
	if IsInsideTmux() && !sameSocket(enclosingSocketPath(), OwnSocketPath()) {
		return fmt.Errorf("tmux %s: %w", args[0], ErrForeignServer)
	}
	if !OwnServerProven(context.Background()) {
		return fmt.Errorf("tmux %s: %w", args[0], ErrForeignServer)
	}
	return nil
}

// serverMarker is the server option MARSHAL sets on a tmux server it started.
const serverMarker = "@" + statepath.Name + "_server"

// marshalSocketDir reports whether socket lies in a directory MARSHAL made
// for its own server (<tmp>/marshal-tmux-<uid>/tmux-<uid>), a place no owner
// server is started.
func marshalSocketDir(socket string) bool {
	return filepath.Base(filepath.Dir(filepath.Dir(socket))) == fmt.Sprintf(statepath.Name+"-tmux-%d", os.Getuid())
}

// OwnServerProven reports whether the server at OwnSocketPath was started
// by MARSHAL: it lives in MARSHAL's own socket directory, or it carries the
// marker NewOperatorSession set when it started the server. A server at a
// path the owner's TMUX_TMPDIR makes tmux's default is the owner's unless
// marked. Any error answers false.
func OwnServerProven(ctx context.Context) bool {
	own := OwnSocketPath()
	if marshalSocketDir(own) {
		return true
	}
	bin, err := FindBinary()
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-S", own, "show-options", "-sqv", serverMarker)
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "1"
}

// requireTarget rejects implicit-current targeting at explicit-target boundaries.
func requireTarget(targets ...string) error {
	for _, target := range targets {
		if strings.TrimSpace(target) == "" {
			return errors.New("empty tmux target refused")
		}
	}
	return nil
}

// ExactSession is the target that names session and nothing else. A bare
// name also matches another session by prefix or pattern when this one is
// gone; every project shares one tmux server, so a bare name could reach
// another project's Board. IDs ($n, @n, %n) and names already exact (=…)
// are kept.
func ExactSession(session string) string {
	if session == "" || strings.HasPrefix(session, "=") || strings.HasPrefix(session, "$") ||
		strings.HasPrefix(session, "@") || strings.HasPrefix(session, "%") {
		return session
	}
	return "=" + session
}

// SessionWindow is the target of window in session, both exact: window is a
// window ID (@n) or a window name.
func SessionWindow(session, window string) string {
	if strings.HasPrefix(window, "@") {
		return ExactSession(session) + ":" + window
	}
	return ExactSession(session) + ":=" + strings.TrimPrefix(window, "=")
}

// PaneSession is the name of the session target (a pane or window ID) is in.
func PaneSession(ctx context.Context, target string) (string, error) {
	if err := requireTarget(target); err != nil {
		return "", err
	}
	out, err := RunCommand(ctx, "display-message", "-p", "-t", target, "#{session_name}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// resolvePane pins capture/kill to a resolved immutable ID. A successful
// display-message with empty output is not proof that a pane exists.
func resolvePane(ctx context.Context, target string) (string, error) {
	if err := requireTarget(target); err != nil {
		return "", err
	}
	out, err := RunCommand(ctx, "display-message", "-p", "-t", target, "#{pane_id}")
	if err != nil {
		return "", err
	}
	pane := strings.TrimSpace(string(out))
	if !regexp.MustCompile(`^%[0-9]+$`).MatchString(pane) {
		return "", fmt.Errorf("unresolved tmux pane target %q", target)
	}
	return pane, nil
}

// HasSession reports whether a tmux session exists.
func HasSession(ctx context.Context, session string) bool {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	if err := requireTarget(session); err != nil {
		return false
	}
	bin, err := FindBinary()
	if err != nil {
		return false
	}
	cmd := exec.CommandContext(ctx, bin, "has-session", "-t", ExactSession(session))
	cmd.WaitDelay = 100 * time.Millisecond
	if os.Getenv("TMUX_TMPDIR") == "" {
		tmpDir := filepath.Join(os.TempDir(), fmt.Sprintf(statepath.Name+"-tmux-%d", os.Getuid()))
		_ = os.MkdirAll(tmpDir, 0o700)
		cmd.Env = append(os.Environ(), "TMUX_TMPDIR="+tmpDir)
	}
	return cmd.Run() == nil
}

// LauncherEnvKeys are settings passed by the launching shell: the Codex home,
// the Community Cloud endpoint (cloud.EnvEndpoint), the update check
// (update.DisableEnv) and MARSHAL_WEB_OPEN, which keeps the browser closed
// (or opens the Web Board at launch), and MARSHAL_ROLE_TURN_TIMEOUT, the limit
// of Marshal's own turns. A tmux server that is already running starts a new
// session, window or respawned pane with its own global environment, not the
// launching client's, so the control centre inside tmux silently dropped them
// unless they are passed with -e.
var LauncherEnvKeys = []string{"MARSHAL_CLOUD_ENDPOINT", "MARSHAL_NO_UPDATE_CHECK", WebOpenEnv, RoleTurnTimeoutEnv, "CODEX_HOME"}

// RoleTurnTimeoutEnv bounds Marshal's own turns (and, when no
// manual-build-minutes setting is saved, a Manual build). Without -e it never
// reached a Marshal started in a tmux server that was already running.
const RoleTurnTimeoutEnv = "MARSHAL_ROLE_TURN_TIMEOUT"

// WebOpenEnv is the launcher's browser choice: 0 keeps every browser tab
// closed, 1 opens the Web Board at launch.
const WebOpenEnv = "MARSHAL_WEB_OPEN"

// LauncherEnv returns the launcher's non-empty control centre settings.
func LauncherEnv() []string {
	return workerenv.FromProcess(os.Getenv, LauncherEnvKeys, nil).Set
}

// envArgs is tmux's -e NAME=value pair for each entry.
func envArgs(env []string) []string {
	var args []string
	for _, e := range workerenv.ChildEnv(env).Set {
		args = append(args, "-e", EscapeTmuxArg(e))
	}
	return args
}

// paneCommand clears settings that tmux could otherwise inherit from its
// server or session. The wrapper also travels with argv in large launches.
func paneCommand(command, unset []string) []string {
	if len(unset) == 0 {
		return command
	}
	switch len(command) {
	case 0:
		command = []string{"/bin/sh", "-c", `exec "${SHELL:-/bin/sh}" -l`}
	case 1:
		command = []string{"/bin/sh", "-c", command[0]}
	}
	args := []string{"/usr/bin/env"}
	for _, key := range unset {
		args = append(args, "-u", key)
	}
	return append(args, command...)
}

// NewOperatorSession starts the trusted terminal client with env (NAME=value)
// added to its environment.
func NewOperatorSession(ctx context.Context, session, workDir, windowName string, env, command []string) error {
	ctx, cancel := context.WithTimeout(ctx, spawnTimeout)
	defer cancel()
	bin, err := FindBinary()
	if err != nil {
		return err
	}
	args := []string{"new-session", "-d", "-s", session, "-c", workDir, "-n", windowName}
	launchEnv := workerenv.ProviderPaneEnv(os.Getenv, env, LauncherEnvKeys...)
	args = append(args, envArgs(launchEnv.Set)...)
	for _, a := range paneCommand(InDir(workDir, command), launchEnv.Unset) {
		args = append(args, EscapeTmuxArg(a))
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 100 * time.Millisecond
	// A tmux server started here keeps this process's directory as its own
	// for its whole life, and tmux starts every later pane there before the
	// pane changes to its own directory (InDir). A project directory can be
	// deleted while the shared server lives on; every later worker pane then
	// opened with the shell's "error retrieving current directory" lines.
	// The root directory is never removed.
	cmd.Dir = "/"
	cmd.Env = os.Environ()
	if os.Getenv("TMUX_TMPDIR") == "" {
		tmpDir := filepath.Join(os.TempDir(), fmt.Sprintf(statepath.Name+"-tmux-%d", os.Getuid()))
		_ = os.MkdirAll(tmpDir, 0o700)
		cmd.Env = append(cmd.Env, "TMUX_TMPDIR="+tmpDir)
	}
	cmd.Env = workerenv.ChildEnv(cmd.Env).Set
	// A server that already answers was not started here: it is left
	// unmarked, so it is never taken for MARSHAL's own (OwnServerProven).
	probe := exec.CommandContext(ctx, bin, "list-sessions", "-F", "#{session_id}")
	probe.Env = cmd.Env
	probe.WaitDelay = cmd.WaitDelay
	probe.Dir = cmd.Dir
	existed := probe.Run() == nil
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("tmux new-session: %s: %w", string(out), err)
	}
	if !existed {
		marker := exec.CommandContext(ctx, bin, "set-option", "-s", serverMarker, "1")
		marker.Env = cmd.Env
		marker.WaitDelay = cmd.WaitDelay
		marker.Dir = cmd.Dir
		_ = marker.Run()
		// tmux folds Esc and a key typed within escape-time (500 ms by
		// default) into one Meta key, so Esc closing the ANSWER popup and
		// typing at once never reached the Escape binding and the typed text
		// went to the chat with an Esc in front of it. Only a server started
		// here is changed.
		esc := exec.CommandContext(ctx, bin, "set-option", "-s", "escape-time", "25")
		esc.Env = cmd.Env
		esc.WaitDelay = cmd.WaitDelay
		esc.Dir = cmd.Dir
		_ = esc.Run()
	}
	// MARSHAL paints its own header and inbox; tmux's status line only
	// repeated alerts in a bar the operator asked not to see.
	off := exec.CommandContext(ctx, bin, "set-option", "-t", ExactSession(session), "status", "off")
	off.Env = cmd.Env
	off.WaitDelay = cmd.WaitDelay
	_ = off.Run()
	// The session is MARSHAL's own: the workspace that quits in it may end
	// it (SessionOwned). A session the operator made never carries this;
	// unmarked, a session is only ever left running.
	mark := exec.CommandContext(ctx, bin, "set-option", "-t", "="+session+":", ownedOption, "1")
	mark.Env = cmd.Env
	mark.WaitDelay = cmd.WaitDelay
	_ = mark.Run()
	return nil
}

// ownedOption marks a session NewSession created.
const ownedOption = "@" + statepath.Name + "_owned"

// SessionOwned reports whether NewSession created session: only such a
// session may be ended when the workspace in it quits. Any error answers
// false, so a session MARSHAL cannot prove is its own is left alone.
func SessionOwned(ctx context.Context, session string) bool {
	if requireTarget(session) != nil {
		return false
	}
	out, err := RunCommand(ctx, "show-options", "-qv", "-t", "="+session+":", ownedOption)
	return err == nil && strings.TrimSpace(string(out)) == "1"
}

func AttachSessionContext(ctx context.Context, session string, stdin io.Reader, stdout, stderr io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	if err := requireTarget(session); err != nil {
		return err
	}
	bin, err := FindBinary()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin, "attach-session", "-d", "-t", ExactSession(session))
	if os.Getenv("TMUX_TMPDIR") == "" {
		tmpDir := filepath.Join(os.TempDir(), fmt.Sprintf(statepath.Name+"-tmux-%d", os.Getuid()))
		_ = os.MkdirAll(tmpDir, 0o700)
		cmd.Env = append(os.Environ(), "TMUX_TMPDIR="+tmpDir)
	}
	return runAttach(cmd, stdin, stdout, stderr)
}

func runAttach(cmd *exec.Cmd, stdin io.Reader, stdout, stderr io.Writer) error {
	// -d detaches any clients already on this exact session. The lifeline
	// keeps the new foreground client tied to the wrapper even on SIGKILL.
	cmd.WaitDelay = 500 * time.Millisecond
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	releaseParent, err := processgroup.WrapParent(cmd, false)
	if err != nil {
		return err
	}
	defer releaseParent()
	return cmd.Run()
}

// InDir makes command start in workDir even when the tmux server's own
// working directory was deleted. tmux 3.8 was observed starting panes in the
// server's deleted directory despite -c, so every launch then failed with
// "getwd: no such file or directory". The wrapper changes directory itself
// and execs the unchanged argv. A single string stays a shell command, as
// tmux would have run it; an empty command keeps tmux's default shell.
func InDir(workDir string, command []string) []string {
	if workDir == "" || len(command) == 0 {
		return command
	}
	if len(command) == 1 {
		command = []string{"/bin/sh", "-c", command[0]}
	}
	return append([]string{"/bin/sh", "-c", `cd -- "$1" || exit 127; shift; exec "$@"`, statepath.Name + "-cd", workDir}, command...)
}

// RespawnPaneIn is RespawnPane starting in workDir.
func RespawnPaneIn(ctx context.Context, target, workDir string, command []string) error {
	return respawnPaneIn(ctx, target, workDir, nil, command)
}

func respawnPaneIn(ctx context.Context, target, workDir string, env, command []string) error {
	if err := requireTarget(target); err != nil {
		return err
	}
	args := []string{"respawn-pane", "-k", "-t", target}
	if workDir != "" {
		args = append(args, "-c", workDir)
	}
	return runWindowCommand(ctx, args, workDir, command, workerenv.ProviderPaneEnv(os.Getenv, env))
}

// RespawnChatPaneIn closes input before replacing the PTY. tmux retains the
// pane's input flag and discards the old PTY, including its pending input.
func RespawnChatPaneIn(ctx context.Context, target, workDir string, env, command []string) error {
	if err := SetPaneReadOnly(ctx, target, true); err != nil {
		return err
	}
	return respawnPaneIn(ctx, target, workDir, env, command)
}

// RespawnOperatorWindowIn restarts the trusted terminal client with env
// (NAME=value) added to its environment.
func RespawnOperatorWindowIn(ctx context.Context, target, workDir string, env, command []string) error {
	if err := requireTarget(target); err != nil {
		return err
	}
	args := []string{"respawn-window", "-k", "-t", target}
	if workDir != "" {
		args = append(args, "-c", workDir)
	}
	launchEnv := workerenv.ProviderPaneEnv(os.Getenv, env, LauncherEnvKeys...)
	args = append(args, envArgs(launchEnv.Set)...)
	return runPreparedWindowCommand(ctx, args, workDir, paneCommand(InDir(workDir, command), launchEnv.Unset))
}

// ListWindows lists window names in the given session (or current session if empty).
func ListWindows(ctx context.Context, session string) ([]string, error) {
	args := []string{"list-windows"}
	if session != "" {
		args = append(args, "-t", ExactSession(session))
	}
	args = append(args, "-F", "#{window_name}")
	out, err := RunCommand(ctx, args...)
	if err != nil {
		return nil, err
	}
	var res []string
	lines := strings.Split(string(out), "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			res = append(res, trimmed)
		}
	}
	return res, nil
}

// WindowExists reports whether a window with the given name exists in the session.
func WindowExists(ctx context.Context, session, windowName string) (bool, error) {
	wins, err := ListWindows(ctx, session)
	if err != nil {
		return false, err
	}
	for _, w := range wins {
		if w == windowName {
			return true, nil
		}
	}
	return false, nil
}

// SelectWindow selects the target window in tmux.
func SelectWindow(ctx context.Context, target string) error {
	if err := requireTarget(target); err != nil {
		return err
	}
	// A pane ID alone leaves tmux needing a current client to find the session.
	if strings.HasPrefix(target, "%") {
		out, err := RunCommand(ctx, "display-message", "-p", "-t", target, "#{session_name}:#{window_id}")
		if err != nil {
			return err
		}
		target = strings.TrimSpace(string(out))
	}
	if err := requireTarget(target); err != nil {
		return err
	}
	_, err := RunCommand(ctx, "select-window", "-t", target)
	return err
}

// SelectPane selects the target pane in tmux.
func SelectPane(ctx context.Context, target string) error {
	if err := requireTarget(target); err != nil {
		return err
	}
	_, err := RunCommand(ctx, "select-pane", "-t", target)
	return err
}

// NewWindow creates a detached window without changing the operator's focus.
// Command arguments remain literal, including in the launcher for large commands.
// An optional paneID receives the immutable ID from the creation response.
func NewWindow(ctx context.Context, targetSession, windowName, workDir string, env []string, command []string, paneID ...*string) error {
	return newWindow(ctx, targetSession, windowName, workDir, env, command, false, paneID...)
}

// NewChatWindow creates a placeholder PTY so even a client selecting the
// detached window immediately cannot send input to the startup provider.
func NewChatWindow(ctx context.Context, session, name, root string, env, command []string) (string, error) {
	var pane string
	if err := NewOperatorWindow(ctx, session, name, root, []string{"/bin/sleep", "60"}, &pane); err != nil {
		return "", err
	}
	err := SetWindowOption(ctx, pane, "remain-on-exit", "on")
	if err == nil {
		err = SetPaneReadOnly(ctx, pane, true)
	}
	if err == nil {
		err = respawnPaneIn(ctx, pane, root, env, command)
	}
	if err != nil {
		_ = KillPane(context.WithoutCancel(ctx), pane)
		return "", err
	}
	return pane, nil
}

// NewOperatorWindow starts a trusted terminal client or presentation relay.
// Provider commands must use NewWindow and retain their worker boundary.
func NewOperatorWindow(ctx context.Context, targetSession, windowName, workDir string, command []string, paneID ...*string) error {
	return newWindow(ctx, targetSession, windowName, workDir, nil, command, true, paneID...)
}

// NewOperatorWindowWithEnv is NewOperatorWindow with env (NAME=value) added
// to the client's environment; the control centre's launcher carries its
// opt-outs this way.
func NewOperatorWindowWithEnv(ctx context.Context, targetSession, windowName, workDir string, env, command []string, paneID ...*string) error {
	return newWindow(ctx, targetSession, windowName, workDir, env, command, true, paneID...)
}

func newWindow(ctx context.Context, targetSession, windowName, workDir string, env []string, command []string, operator bool, paneID ...*string) error {
	args := []string{"new-window", "-d"}
	if targetSession != "" {
		args = append(args, "-t", targetSession)
	}
	if windowName != "" {
		args = append(args, "-n", windowName)
	}
	if workDir != "" {
		args = append(args, "-c", workDir)
	}
	launchEnv := workerenv.ProviderPaneEnv(os.Getenv, env)
	if operator {
		args = append(args, envArgs(launchEnv.Set)...)
		return runPreparedWindowCommand(ctx, args, workDir, paneCommand(InDir(workDir, command), launchEnv.Unset), paneID...)
	}
	return runWindowCommand(ctx, args, workDir, command, launchEnv, paneID...)
}

// tmux 3.2a bounds command messages at 16 KiB. Keep large prompts out of
// that transport without changing the provider's argv or interpreting it.
func runWindowCommand(ctx context.Context, args []string, workDir string, command []string, env workerenv.Environment, paneID ...*string) error {
	guarded, cleanup, err := workerlaunch.CommandInDir(command, workDir, env.Set, InDir, env.Unset...)
	if err != nil {
		return err
	}
	args = append(args, envArgs(env.Set)...)
	if err := runPreparedWindowCommand(ctx, args, workDir, paneCommand(guarded, env.Unset), paneID...); err != nil {
		cleanup()
		return err
	}
	return nil
}

func runPreparedWindowCommand(ctx context.Context, args []string, workDir string, command []string, paneID ...*string) error {
	record := centreproc.Recording() && workDir != "" && len(command) > 0
	const paneFormat = "#{pane_id} #{pane_pid} #{pid} #{pane_dead}"
	format := "#{pane_id}"
	if record {
		format = paneFormat
	}
	creating := args[0] == "new-window"
	if creating && (record || len(paneID) > 0) {
		args = append(args, "-P", "-F", format)
	}
	size := 0
	for _, arg := range append(append([]string(nil), args...), command...) {
		size += len(arg) + 1
	}
	var launchPath string
	if size > 8<<10 {
		file, err := os.CreateTemp("", statepath.Name+"-tmux-launch-*")
		if err != nil {
			return err
		}
		launchPath = file.Name()
		var script strings.Builder
		script.WriteString("#!/bin/sh\nrm -f -- \"$0\"\nexec")
		for _, arg := range command {
			script.WriteString(" '")
			script.WriteString(strings.ReplaceAll(arg, "'", "'\"'\"'"))
			script.WriteString("'")
		}
		script.WriteByte('\n')
		_, writeErr := file.WriteString(script.String())
		closeErr := file.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			_ = os.Remove(launchPath)
			return err
		}
		command = []string{"/bin/sh", launchPath}
	}
	// Ask the server for the respawned pane identity in the same queue.
	target := ""
	if record && !creating {
		for j, arg := range args[:len(args)-1] {
			if arg == "-t" {
				target = args[j+1]
				break
			}
		}
	}
	args = append(args, EscapeTmuxArgs(command)...)
	if target != "" {
		args = append(args, ";", "display-message", "-p", "-t", target, paneFormat)
	}
	out, err := RunCommand(ctx, args...)
	if err == nil && (record || len(paneID) > 0) {
		fields := strings.Fields(string(out))
		if len(paneID) > 0 {
			if len(fields) == 0 || !strings.HasPrefix(fields[0], "%") {
				return fmt.Errorf("new window returned invalid pane ID %q", strings.TrimSpace(string(out)))
			}
			*paneID[0] = fields[0]
		}
		if record && len(fields) == 4 && strings.HasPrefix(fields[0], "%") && fields[3] == "0" {
			pid, _ := strconv.Atoi(fields[1])
			centreproc.Record(pid, workDir, func() bool {
				current, err := RunCommand(ctx, "display-message", "-p", "-t", fields[0], paneFormat)
				return err == nil && strings.TrimSpace(string(current)) == strings.Join(fields, " ")
			})
		}
	}
	if err != nil && launchPath != "" {
		_ = os.Remove(launchPath)
	}
	return err
}

// KillPane terminates a specific tmux pane.
func KillPane(ctx context.Context, target string) error {
	target, err := resolvePane(ctx, target)
	if err != nil {
		return err
	}
	_, err = RunCommand(ctx, "kill-pane", "-t", target)
	return err
}

// CapturePane captures the plain-text screen output of the pane.
func CapturePane(ctx context.Context, target string) (string, error) {
	target, err := resolvePane(ctx, target)
	if err != nil {
		return "", err
	}
	out, err := RunCommand(ctx, "capture-pane", "-p", "-S", "-", "-t", target)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// CapturePaneJoined includes scrollback and joins lines wrapped by tmux.
func CapturePaneJoined(ctx context.Context, target string) (string, error) {
	target, err := resolvePane(ctx, target)
	if err != nil {
		return "", err
	}
	out, err := RunCommand(ctx, "capture-pane", "-p", "-J", "-S", "-", "-t", target)
	return string(out), err
}

// CaptureVisiblePane captures the currently visible plain-text screen of the pane without scrollback history.
func CaptureVisiblePane(ctx context.Context, target string) (string, error) {
	target, err := resolvePane(ctx, target)
	if err != nil {
		return "", err
	}
	out, err := RunCommand(ctx, "capture-pane", "-p", "-t", target)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// CaptureVisiblePaneStyled is CaptureVisiblePane with the cells' colours and
// attributes kept as escape sequences (capture-pane -e), for a caller that
// tells dimmed placeholder text from typed text. It is the same one
// capture-pane call.
func CaptureVisiblePaneStyled(ctx context.Context, target string) (string, error) {
	target, err := resolvePane(ctx, target)
	if err != nil {
		return "", err
	}
	out, err := RunCommand(ctx, "capture-pane", "-p", "-e", "-t", target)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// PipePaneOutput sends everything the pane writes to its terminal to the
// standard input of shellCommand, which tmux runs with /bin/sh. It replaces
// any pipe the pane already has. The output stream carries the escape
// sequences capture-pane drops, such as OSC status reports.
func PipePaneOutput(ctx context.Context, target, shellCommand string) error {
	if err := requireTarget(shellCommand); err != nil {
		return err
	}
	target, err := resolvePane(ctx, target)
	if err != nil {
		return err
	}
	_, err = RunCommand(ctx, "pipe-pane", "-O", "-t", target, shellCommand)
	return err
}

// StopPipePane closes the pane's output pipe, if it has one.
func StopPipePane(ctx context.Context, target string) error {
	target, err := resolvePane(ctx, target)
	if err != nil {
		return err
	}
	_, err = RunCommand(ctx, "pipe-pane", "-t", target)
	return err
}

// SetPaneReadOnly enables or disables input to a pane (-d disables input / view-only, -e enables input).
func SetPaneReadOnly(ctx context.Context, target string, readOnly bool) error {
	if err := requireTarget(target); err != nil {
		return err
	}
	flag := "-e"
	if readOnly {
		flag = "-d"
	}
	_, err := RunCommand(ctx, "select-pane", "-t", target, flag)
	return err
}

// JoinPane joins a pane into the target window (side-by-side if horizontal is true).
func JoinPane(ctx context.Context, source, target string, horizontal bool) error {
	if err := requireTarget(source, target); err != nil {
		return err
	}
	flag := "-v"
	if horizontal {
		flag = "-h"
	}
	_, err := RunCommand(ctx, "join-pane", flag, "-s", source, "-t", target)
	return err
}

// BreakPane breaks a joined pane out into its own window.
func BreakPane(ctx context.Context, target string, newWinName ...string) error {
	if err := requireTarget(target); err != nil {
		return err
	}
	args := []string{"break-pane", "-s", target}
	if len(newWinName) > 0 && newWinName[0] != "" {
		args = append(args, "-n", newWinName[0])
	}
	_, err := RunCommand(ctx, args...)
	return err
}

// DockPane joins source at the left edge of target's window, width columns
// wide, without moving focus: -b puts it before (left of) target, -d keeps
// the target's window and active pane as they were.
func DockPane(ctx context.Context, source, target string, width int) error {
	if err := requireTarget(source, target); err != nil {
		return err
	}
	if width < 1 {
		return fmt.Errorf("dock width %d is not positive", width)
	}
	_, err := RunCommand(ctx, "join-pane", "-h", "-b", "-d", "-l", strconv.Itoa(width), "-s", source, "-t", target)
	return err
}

// UndockPane breaks a joined pane back out into its own window named name,
// without selecting that window.
func UndockPane(ctx context.Context, pane, name string) error {
	if err := requireTarget(pane); err != nil {
		return err
	}
	args := []string{"break-pane", "-d", "-s", pane}
	if name != "" {
		args = append(args, "-n", name)
	}
	_, err := RunCommand(ctx, args...)
	return err
}

// ResizePaneWidth sets a pane's width in columns.
func ResizePaneWidth(ctx context.Context, pane string, width int) error {
	if err := requireTarget(pane); err != nil {
		return err
	}
	if width < 1 {
		return fmt.Errorf("pane width %d is not positive", width)
	}
	_, err := RunCommand(ctx, "resize-pane", "-t", pane, "-x", strconv.Itoa(width))
	return err
}

// PaneGeometry is where a pane sits: its window and the widths of both.
type PaneGeometry struct {
	WindowID    string
	WindowWidth int
	PaneWidth   int
}

// QueryPaneGeometry reads a pane's window and widths in one query.
func QueryPaneGeometry(ctx context.Context, pane string) (PaneGeometry, error) {
	if err := requireTarget(pane); err != nil {
		return PaneGeometry{}, err
	}
	out, err := RunCommand(ctx, "display-message", "-p", "-t", pane, "#{pane_id} #{window_id} #{window_width} #{pane_width}")
	if err != nil {
		return PaneGeometry{}, err
	}
	var id string
	var g PaneGeometry
	if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "%s %s %d %d", &id, &g.WindowID, &g.WindowWidth, &g.PaneWidth); err != nil {
		return PaneGeometry{}, fmt.Errorf("pane geometry %q: %w", strings.TrimSpace(string(out)), err)
	}
	// display-message falls back to the current pane for a target that no
	// longer exists on some versions; a different id means it is gone.
	if strings.HasPrefix(pane, "%") && id != pane {
		return PaneGeometry{}, fmt.Errorf("pane %s not found", pane)
	}
	return g, nil
}

// BindMouseKeys copies the server's root-table mouse bindings (a click
// selects the pane, a drag selects text, the wheel scrolls) into table. A
// private key table is a client's default table while one of its panes is
// selected, and tmux then looks mouse events up only there: without these
// a click would never select another pane and the wheel would never scroll
// a provider CLI. They take effect only while the session's mouse option is
// on. The bindings are copied as list-keys prints them, so the server's own
// version of each (and any the operator changed) is kept.
func BindMouseKeys(ctx context.Context, table string) error {
	if strings.TrimSpace(table) == "" || strings.ContainsAny(table, " \t\n'\"") {
		return errors.New("missing tmux key table")
	}
	out, err := RunCommand(ctx, "list-keys", "-T", "root")
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, line := range strings.Split(string(out), "\n") {
		if key, ok := rootBindingKey(line); ok && isMouseKey(key) {
			b.WriteString(strings.Replace(line, "-T root ", "-T "+table+" ", 1) + "\n")
		}
	}
	if b.Len() == 0 {
		return nil
	}
	f, err := os.CreateTemp("", "marshal-mouse-*.conf")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	_, err = RunCommand(ctx, "source-file", f.Name())
	return err
}

// rootBindingKey is the key of one list-keys line of the root table.
func rootBindingKey(line string) (string, bool) {
	f := strings.Fields(line)
	for i := 0; i+2 < len(f); i++ {
		if f[i] == "-T" {
			return f[i+2], f[i+1] == "root" && f[0] == "bind-key"
		}
	}
	return "", false
}

// isMouseKey reports whether a tmux key name is a mouse event.
func isMouseKey(key string) bool {
	for {
		rest, ok := strings.CutPrefix(key, "M-")
		if !ok {
			if rest, ok = strings.CutPrefix(key, "C-"); !ok {
				rest, ok = strings.CutPrefix(key, "S-")
			}
		}
		if !ok {
			break
		}
		key = rest
	}
	for _, p := range []string{"Mouse", "Wheel", "DoubleClick", "TripleClick", "SecondClick"} {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

// UnbindKeyTable removes every binding of a key table.
func UnbindKeyTable(ctx context.Context, table string) error {
	if strings.TrimSpace(table) == "" {
		return errors.New("missing tmux key table")
	}
	_, err := RunCommand(ctx, "unbind-key", "-q", "-a", "-T", table)
	return err
}

// UnbindKey removes key from a key table; a key the table lacks is fine.
func UnbindKey(ctx context.Context, table, key string) error {
	if strings.TrimSpace(table) == "" || strings.TrimSpace(key) == "" {
		return errors.New("missing tmux key table or key")
	}
	_, err := RunCommand(ctx, "unbind-key", "-q", "-T", table, key)
	return err
}

// BindWindowKey installs a key in a private project table. Session hooks
// activate it only when a MARSHAL terminal is selected; root is untouched.
func BindWindowKey(ctx context.Context, target, table, key string, actionArgs ...string) error {
	if err := requireTarget(target); err != nil {
		return err
	}
	for i := 0; i < len(actionArgs); i++ {
		if actionArgs[i] == "-t" {
			if i+1 == len(actionArgs) {
				return errors.New("missing tmux action target")
			}
			if err := requireTarget(actionArgs[i+1]); err != nil {
				return err
			}
		}
	}
	if _, err := RunCommand(ctx, "set-option", "-p", "-t", target, "@marshal_key_table", table); err != nil {
		return err
	}
	if len(actionArgs) >= 3 && actionArgs[0] == "select-window" && actionArgs[1] == "-t" && strings.HasPrefix(actionArgs[2], "%") {
		out, err := RunCommand(ctx, "display-message", "-p", "-t", actionArgs[2], "#{session_name}:#{window_id}")
		if err != nil {
			return err
		}
		actionArgs[2] = strings.TrimSpace(string(out))
		if err := requireTarget(actionArgs[2]); err != nil {
			return err
		}
	}
	// Remove the old catch-all when reusing a table from an earlier run.
	if _, err := RunCommand(ctx, "unbind-key", "-q", "-T", table, "Any"); err != nil {
		return err
	}
	condition := "#{==:#{@marshal_key_table}," + table + "}"
	if _, err := RunCommand(ctx, "bind-key", "-T", table, key, "if-shell", "-F", condition, strings.Join(actionArgs, " "), "send-keys "+key); err != nil {
		return err
	}
	session, err := RunCommand(ctx, "display-message", "-p", "-t", target, "#{session_id}")
	if err != nil {
		return err
	}
	sessionName := strings.TrimSpace(string(session))
	if err := requireTarget(sessionName); err != nil {
		return err
	}
	// Save the user's default once, including when projects share a session.
	if _, err := RunCommand(ctx, "set-option", "-oqF", "-t", sessionName, "@marshal_default_key_table", "#{key-table}"); err != nil {
		return err
	}
	// Unbound keys are forwarded only from the default table. In tmux 3.2a,
	// an Any binding with argument-less send-keys silently discards the key.
	// Let tmux forward input, handle prefixes and enter copy mode natively.
	condition = "#{!=:#{key-table}," + modalKeyTableFormat + "}"
	setDefault := "set-option -F key-table '" + modalKeyTableFormat + "'"
	activate := "if-shell -F -t '" + sessionName + "' \"" + condition + "\" \"" + setDefault + "\""
	// Remove creation-time handlers left by an earlier runtime. Replacing
	// client key tables inside pane creation is unnecessary: selection hooks
	// and the explicit activation below run after the pane exists.
	for _, hook := range []string{"after-new-window[805]", "after-split-window[805]", "after-kill-pane[805]"} {
		if _, err := RunCommand(ctx, "set-hook", "-u", "-t", sessionName, hook); err != nil {
			return err
		}
	}
	for _, hook := range []string{"after-select-window[805]", "after-select-pane[805]", "session-window-changed[805]", "client-session-changed[805]"} {
		if _, err := RunCommand(ctx, "set-hook", "-t", sessionName, hook, activate); err != nil {
			return err
		}
	}
	_, err = RunCommand(ctx, "if-shell", "-F", "-t", sessionName, condition, setDefault)
	if err != nil {
		return err
	}
	return nil
}

const paneKeyTableFormat = "#{?@marshal_key_table,#{@marshal_key_table},#{@marshal_default_key_table}}"
const modalKeyTableFormat = "#{?@marshal_modal_key_table,#{@marshal_modal_key_table}," + paneKeyTableFormat + "}"

// CapturePaneKeys makes a session's modal prompt take input even when another
// pane has focus. Keys outside the prompt's vocabulary cancel the prompt.
func CapturePaneKeys(ctx context.Context, session, pane, table string, keys ...string) error {
	if err := requireTarget(session); err != nil {
		return err
	}
	if err := requireTarget(pane); err != nil {
		return err
	}
	var args []string
	for _, key := range keys {
		args = append(args, "bind-key", "-T", table, key, "send-keys", "-t", pane, key, ";")
	}
	args = append(args,
		"bind-key", "-T", table, "Any", "send-keys", "-t", pane, "Escape", ";",
		"set-option", "-t", session, "@marshal_modal_key_table", table, ";",
		"set-option", "-t", session, "key-table", table)
	_, err := RunCommand(ctx, args...)
	return err
}

// ReleasePaneKeys restores the selected pane's table after a modal prompt.
func ReleasePaneKeys(ctx context.Context, session, table string) error {
	if err := requireTarget(session); err != nil {
		return err
	}
	_, err := RunCommand(ctx,
		"set-option", "-u", "-t", session, "@marshal_modal_key_table", ";",
		"set-option", "-F", "-t", session, "key-table", paneKeyTableFormat, ";",
		"unbind-key", "-aq", "-T", table)
	return err
}

// SetWindowOption sets a window-level option in tmux.
func SetWindowOption(ctx context.Context, target, option, value string) error {
	if err := requireTarget(target); err != nil {
		return err
	}
	_, err := RunCommand(ctx, "set-option", "-w", "-t", target, option, value)
	return err
}

// SetPaneOption sets a pane-level option in tmux. A pane option travels
// with the pane when it is joined into another window.
func SetPaneOption(ctx context.Context, target, option, value string) error {
	if err := requireTarget(target); err != nil {
		return err
	}
	_, err := RunCommand(ctx, "set-option", "-p", "-t", target, option, value)
	return err
}

// IsPaneDead checks whether the pane has exited.
func IsPaneDead(ctx context.Context, target string) (bool, error) {
	dead, _, err := PaneDeadStatus(ctx, target)
	return dead, err
}

// PaneDeadStatus checks whether the pane has exited, and returns its dead status and exit code.
func PaneDeadStatus(ctx context.Context, target string) (dead bool, exitCode int, err error) {
	if err := requireTarget(target); err != nil {
		return false, 0, err
	}
	out, err := RunCommand(ctx, "display-message", "-p", "-t", target, "#{pane_dead} #{pane_dead_status}")
	if err != nil {
		return false, 0, err
	}
	parts := strings.Fields(strings.TrimSpace(string(out)))
	if len(parts) == 0 || (parts[0] != "0" && parts[0] != "1") {
		return false, 0, fmt.Errorf("unresolved tmux pane status for %q", target)
	}
	if parts[0] == "1" {
		code := 0
		if len(parts) >= 2 {
			if c, err := strconv.Atoi(parts[1]); err == nil {
				code = c
			}
		}
		return true, code, nil
	}
	return false, 0, nil
}

// GetPaneTitle returns the current title of a pane.
func GetPaneTitle(ctx context.Context, target string) (string, error) {
	if err := requireTarget(target); err != nil {
		return "", err
	}
	out, err := RunCommand(ctx, "display-message", "-p", "-t", target, "#{pane_title}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// PanePIDAndPGID returns the PID and PGID of the process running in the pane.
func PanePIDAndPGID(ctx context.Context, target string) (pid, pgid int, err error) {
	if err := requireTarget(target); err != nil {
		return 0, 0, err
	}
	out, err := RunCommand(ctx, "display-message", "-p", "-t", target, "#{pane_pid}")
	if err != nil {
		return 0, 0, err
	}
	pStr := strings.TrimSpace(string(out))
	if p, err := strconv.Atoi(pStr); err == nil && p > 0 {
		pg, _ := syscall.Getpgid(p)
		if pg <= 0 {
			pg = p
		}
		return p, pg, nil
	}
	return 0, 0, fmt.Errorf("invalid pane PID %q", pStr)
}

// PaneInfo holds metadata for a discovered tmux pane.
type PaneInfo struct {
	PaneID     string
	WindowID   string
	WindowName string
	PID        int
	Dead       bool
	ExitCode   int
	Title      string
	InputOff   bool
}

// ListPanes lists all panes in the session with their details.
func ListPanes(ctx context.Context, session string) ([]PaneInfo, error) {
	args := []string{"list-panes"}
	if session != "" {
		args = append(args, "-s", "-t", ExactSession(session))
	} else {
		args = append(args, "-a")
	}
	args = append(args, "-F", "#{pane_id}\t#{window_id}\t#{window_name}\t#{pane_pid}\t#{pane_dead}\t#{pane_dead_status}\t#{pane_input_off}\t#{pane_title}")
	out, err := RunCommand(ctx, args...)
	if err != nil {
		return nil, err
	}
	var res []PaneInfo
	lines := strings.Split(string(out), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) >= 7 {
			pid, _ := strconv.Atoi(parts[3])
			dead := parts[4] == "1"
			code, _ := strconv.Atoi(parts[5])
			title := ""
			if len(parts) >= 8 {
				title = parts[7]
			}
			res = append(res, PaneInfo{
				PaneID:     parts[0],
				WindowID:   parts[1],
				WindowName: parts[2],
				PID:        pid,
				Dead:       dead,
				ExitCode:   code,
				Title:      title,
				InputOff:   parts[6] == "1",
			})
		}
	}
	return res, nil
}

// SetWindowStatus changes only the workspace's own window in a shared session.
func SetWindowStatus(ctx context.Context, target, text string) error {
	if err := requireTarget(target); err != nil {
		return err
	}
	if _, err := RunCommand(ctx, "set-option", "-w", "-t", target, "@marshal_status", text); err != nil {
		return err
	}
	for _, option := range []string{"window-status-format", "window-status-current-format"} {
		if err := SetWindowOption(ctx, target, option, "#{window_index}:#{window_name} #{@marshal_status}"); err != nil {
			return err
		}
	}
	return nil
}

// SessionBelongs refuses the other variant before any pane recovery or binding.
// Community retains existing attachment to user-created sessions.
func SessionBelongs(session, root string) bool {
	if statepath.PublicEngine {
		return session == SessionName(root)
	}
	return !strings.HasPrefix(session, "marshal-extreme-")
}
