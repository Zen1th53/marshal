// Package tmuxtest keeps tests off the developer's own tmux server.
//
// tmux prefers $TMUX over TMUX_TMPDIR and over -L, so a test that runs a
// server-wide command (kill-server, kill-session on an implicit target, a
// pane kill by %id) without an explicit -S socket reaches whichever server the
// shell that started "go test" sits in. Two layers prevent that:
//
//   - Isolate, called from a package's TestMain, scrubs TMUX and TMUX_PANE,
//     points TMUX_TMPDIR at a fresh private directory, and puts a guard named
//     tmux first on PATH. The guard refuses kill-server without -S/-L, and
//     refuses any command with no -S/-L while TMUX is set or TMUX_TMPDIR is
//     empty, so a bare command can only reach the private directory.
//   - New starts one isolated server (own short socket, -f /dev/null) and is
//     the only way a test should run tmux commands or kill that server.
//
// The package does not import internal/tmux so that package's own tests can
// use it.
package tmuxtest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	realEnv  = "MARSHAL_TMUX_REAL"
	guardEnv = "MARSHAL_TMUX_GUARD_DIR"
)

// guardScript is the PATH shim. It reads only the leading global options of
// the tmux command line (-S/-L/-f/-c/-T take a value) so "capture-pane -S -"
// is not mistaken for a socket.
const guardScript = `#!/bin/sh
REAL="$MARSHAL_TMUX_REAL"
for a in "$@"; do [ "$a" = "-V" ] && exec "$REAL" "$@"; done
explicit=0; skip=0; cmd=""
for a in "$@"; do
  if [ $skip = 1 ]; then skip=0; continue; fi
  case "$a" in
    -S|-L) explicit=1; skip=1 ;;
    -f|-c|-T) skip=1 ;;
    -*) ;;
    *) cmd="$a"; break ;;
  esac
done
if [ "$cmd" = kill-server ] && [ $explicit = 0 ]; then
  echo "marshal tmux test guard: kill-server without -S/-L refused" >&2
  exit 97
fi
if [ $explicit = 0 ] && { [ -n "$TMUX" ] || [ -z "$TMUX_TMPDIR" ]; }; then
  echo "marshal tmux test guard: tmux $cmd without -S/-L could reach a foreign server (TMUX='$TMUX' TMUX_TMPDIR='$TMUX_TMPDIR'); refused" >&2
  exit 97
fi
exec "$REAL" "$@"
`

// Isolate prepares the whole test process; call it first in TestMain and
// run the returned cleanup before exiting. It never touches a server.
func Isolate() (cleanup func(), err error) {
	_ = os.Unsetenv("TMUX")
	_ = os.Unsetenv("TMUX_PANE")
	// A short base keeps socket paths under the Unix path limit.
	dir, err := os.MkdirTemp("/tmp", "mtg-")
	if err != nil {
		return func() {}, err
	}
	cleanup = func() { _ = os.RemoveAll(dir) }
	if err := os.Setenv("TMUX_TMPDIR", dir); err != nil {
		return cleanup, err
	}
	real := os.Getenv(realEnv)
	if real == "" {
		real, _ = exec.LookPath("tmux")
	}
	if real == "" {
		return cleanup, nil // no tmux: nothing to guard
	}
	guardDir := filepath.Join(dir, "guard")
	if err := os.MkdirAll(guardDir, 0o700); err != nil {
		return cleanup, err
	}
	if err := os.WriteFile(filepath.Join(guardDir, "tmux"), []byte(guardScript), 0o700); err != nil {
		return cleanup, err
	}
	_ = os.Setenv(realEnv, real)
	_ = os.Setenv(guardEnv, guardDir)
	_ = os.Setenv("PATH", guardDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return cleanup, nil
}

// Main is Isolate plus m.Run for a package whose TestMain does nothing else.
func Main(m *testing.M) int {
	cleanup, err := Isolate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tmux test isolation failed:", err)
		return 1
	}
	code := m.Run()
	cleanup()
	return code
}

// RealBinary is the genuine tmux (never the guard); "" when not installed.
func RealBinary() string {
	if p := os.Getenv(realEnv); p != "" {
		return p
	}
	p, _ := exec.LookPath("tmux")
	return p
}

// Server is one isolated tmux server.
type Server struct {
	// Socket is the explicit -S path of the server.
	Socket string
	// Wrapper is an executable that runs the real tmux pinned to Socket
	// (-f /dev/null -S Socket); hand it to tmux.SetBinaryPath.
	Wrapper string
	// Default is the socket a bare tmux command reaches under TMUX_TMPDIR=Dir,
	// for tests of code that runs tmux without -S.
	Default string
	// Dir is the private directory holding the socket (also TMUX_TMPDIR).
	Dir string

	bin string
}

// New creates an isolated server handle. It skips the test when tmux is not
// installed. For the test it clears TMUX and TMUX_PANE, sets TMUX_TMPDIR to
// the private directory, and registers cleanup that kills only this server by
// explicit socket. Nothing is started until the test runs a command.
func New(t testing.TB) *Server {
	t.Helper()
	bin := RealBinary()
	if bin == "" {
		t.Skip("tmux not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "mtx-")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Dir: dir, Default: filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), "default"), Socket: filepath.Join(dir, "s"), Wrapper: filepath.Join(dir, "tmux"), bin: bin}
	script := "#!/bin/sh\nexec " + shellQuote(bin) + " -f /dev/null -S " + shellQuote(s.Socket) + " \"$@\"\n"
	if err := os.WriteFile(s.Wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("TMUX_TMPDIR", dir)
	t.Cleanup(func() {
		s.Kill()
		_ = os.RemoveAll(dir)
	})
	return s
}

// Command builds a tmux command for this server only: explicit -S, TMUX
// scrubbed from the child's environment.
func (s *Server) Command(args ...string) *exec.Cmd {
	cmd := exec.Command(s.bin, append([]string{"-f", "/dev/null", "-S", s.Socket}, args...)...)
	cmd.Env = s.Env()
	return cmd
}

// Run runs a tmux command on this server and returns its combined output.
func (s *Server) Run(args ...string) ([]byte, error) {
	return s.Command(args...).CombinedOutput()
}

// Env is the environment for child processes: no TMUX, private TMUX_TMPDIR.
func (s *Server) Env() []string {
	var env []string
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "TMUX=") || strings.HasPrefix(e, "TMUX_PANE=") || strings.HasPrefix(e, "TMUX_TMPDIR=") {
			continue
		}
		env = append(env, e)
	}
	return append(env, "TMUX_TMPDIR="+s.Dir)
}

// Kill ends this server and the private default one, by explicit socket.
func (s *Server) Kill() {
	_, _ = s.Run("kill-server")
	if s.Default != "" {
		_, _ = exec.Command(s.bin, "-S", s.Default, "kill-server").CombinedOutput()
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
