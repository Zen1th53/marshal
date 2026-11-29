package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

// This proves exclusion for a single confined launch. It deliberately does not
// authorize operator IPC: host execution and optional mounts require separate
// composition-wide enforcement before that surface can grant authority.
func TestBwrapWorkerCannotReadOperatorCredential(t *testing.T) {
	binary, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bwrap unavailable")
	}
	backend := NewBwrap(binary)
	if capability := backend.Probe(t.Context()); !capability.Available {
		t.Skip(capability.Reason)
	}
	private := t.TempDir()
	credential := filepath.Join(private, "operator-credential")
	secret := "operator-canary-91bda83b"
	if err := os.WriteFile(credential, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	// Keep a host descriptor open during launch so the worker must also be
	// unable to recover the credential through descriptor inheritance or proc.
	held, err := os.Open(credential)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	// The adversary knows the path. It also checks the inherited environment
	// and every visible descriptor, including descriptors of visible processes.
	script := `if cat "$1" 2>/dev/null; then exit 71; fi
 env
 for fd in /proc/self/fd/* /proc/[0-9]*/fd/*; do
  [ -f "$fd" ] && head -c 4096 "$fd" 2>/dev/null
 done
 exit 0`
	spec, err := backend.Wrap(model.SandboxRequest{Worktree: t.TempDir()}, []string{"/bin/sh", "-c", script, "worker", credential})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(append(spec.Args, spec.Env...), "\n"), secret) {
		t.Fatal("credential leaked into launch envelope")
	}
	cmd := exec.CommandContext(t.Context(), spec.Path, spec.Args...)
	cmd.Env, cmd.Dir = spec.Env, spec.Dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("worker read private credential or launch failed: %v: %s", err, output)
	}
	if strings.Contains(string(output), secret) {
		t.Fatal("worker found credential through environment or descriptors")
	}
}

func TestHostWorkerCanReadSameAccountPrivateFile(t *testing.T) {
	if !HostExecutionPreferred() {
		t.Skip("host execution disabled")
	}
	credential := filepath.Join(t.TempDir(), "operator-credential")
	if err := os.WriteFile(credential, []byte("private-canary"), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("/bin/cat", credential).Output()
	if err != nil || string(output) != "private-canary" {
		t.Fatalf("same-account exclusion assumptions changed: %q %v", output, err)
	}
}
