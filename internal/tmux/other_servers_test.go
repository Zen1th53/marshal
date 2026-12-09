package tmux

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux/tmuxtest"
)

func listenSocket(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
}

// A control centre started under another temporary directory lives on a
// tmux server MARSHAL's own socket does not reach (finding 73). Its socket
// is listed; MARSHAL's own socket and plain files are not.
func TestOtherServerSocketsFindsOtherTemporaryDirectories(t *testing.T) {
	base, err := os.MkdirTemp("", "mxs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	uid := os.Getuid()
	oldTmp := filepath.Join(base, "o")
	ownTmux := filepath.Join(base, "n")
	t.Setenv("TMPDIR", oldTmp)
	t.Setenv("TMUX_TMPDIR", ownTmux)
	older := filepath.Join(oldTmp, fmt.Sprintf(statepath.Name+"-tmux-%d", uid), fmt.Sprintf("tmux-%d", uid), "default")
	plain := filepath.Join(oldTmp, fmt.Sprintf("tmux-%d", uid), "work")
	listenSocket(t, older)
	listenSocket(t, plain)
	listenSocket(t, OwnSocketPath())
	if err := os.WriteFile(filepath.Join(filepath.Dir(plain), "notes"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got := OtherServerSockets()
	if !slices.Contains(got, older) {
		t.Fatalf("other sockets = %v, want %s", got, older)
	}
	for _, s := range got {
		// plain is a server of the owner's own (tmux -L work): never Marshal's.
		if sameSocket(s, OwnSocketPath()) || strings.HasSuffix(s, "notes") || sameSocket(s, plain) {
			t.Fatalf("listed %s", s)
		}
	}
}

// The owner's default tmux server (tmux-<uid>/default under a temporary
// directory) holds the owner's sessions. Even when it runs a session with
// this project's Marshal name, Marshal must neither list it nor send it any
// command: every launch used to query /tmp/tmux-<uid>/default and the
// owner's other servers. A real decoy server stands in for it.
func TestOwnersDefaultServerIsNeverAnOtherServer(t *testing.T) {
	bin := tmuxtest.RealBinary()
	if bin == "" {
		t.Skip("tmux not installed")
	}
	base, err := os.MkdirTemp("/tmp", "mxd")
	if err != nil {
		t.Fatal(err)
	}
	uid := os.Getuid()
	decoy := filepath.Join(base, fmt.Sprintf("tmux-%d", uid), "default")
	if err := os.MkdirAll(filepath.Dir(decoy), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = exec.Command(bin, "-S", decoy, "kill-server").Run()
		_ = os.RemoveAll(base)
	})
	t.Setenv("TMPDIR", base)
	t.Setenv("TMUX_TMPDIR", filepath.Join(base, "own"))
	t.Setenv("TMUX", "")
	session := SessionName(t.TempDir())
	for _, s := range []string{"owner-work", session} {
		if out, err := exec.Command(bin, "-f", "/dev/null", "-S", decoy, "new-session", "-d", "-s", s, "sleep 120").CombinedOutput(); err != nil {
			t.Skipf("tmux server unavailable: %v %s", err, out)
		}
	}
	got := OtherServerSockets()
	for _, s := range got {
		if sameSocket(s, decoy) {
			t.Fatalf("the owner's default server %s was listed among %v", decoy, got)
		}
	}
	if found := SessionElsewhere(context.Background(), session, got); found != "" {
		t.Fatalf("found the project's session on %s", found)
	}
	out, err := exec.Command(bin, "-S", decoy, "list-sessions", "-F", "#{session_name}").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "owner-work") || !strings.Contains(string(out), session) {
		t.Fatalf("decoy server lost sessions: %v %q", err, out)
	}
}

// A server counts only when it names the session exactly.
func TestSessionElsewhereNeedsTheServerToNameTheSession(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "tmux")
	script := "#!/bin/sh\nif [ \"$1\" = -S ] && [ \"$2\" = /old ] && [ \"$3\" = list-sessions ]; then printf 'marshal-p-1x\\nmarshal-p-1\\n'; fi\nexit 0\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	SetBinaryPath(fake)
	defer ResetBinaryPath()
	ctx := context.Background()
	if got := SessionElsewhere(ctx, "marshal-p-1", []string{"/silent", "/old"}); got != "/old" {
		t.Fatalf("found on %q, want /old", got)
	}
	if got := SessionElsewhere(ctx, "marshal-p", []string{"/silent", "/old"}); got != "" {
		t.Fatalf("a prefix matched on %q", got)
	}
}
