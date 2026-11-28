package workerlaunch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWorkerCannotReadCredentialThroughHostProc(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := EnsureOperator(t.Context()); err != nil {
		t.Fatal(err)
	}
	path, err := CredentialPath()
	if err != nil {
		t.Fatal(err)
	}
	// A private mount alone does not hide the host filesystem: proc exposes
	// another process's original root and its still-open credential descriptor.
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	rootAlias := fmt.Sprintf("/proc/%d/root%s", os.Getpid(), path)
	fdAlias := fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), held.Fd())
	hostNamespace, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		t.Fatal(err)
	}
	hostNetwork, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	// Prove these are readable attack paths before entering the boundary.
	for _, alias := range []string{rootAlias, fdAlias} {
		if _, err := os.ReadFile(alias); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `test "$(readlink /proc/self/ns/pid)" != "$1" || exit 74; test "$(readlink /proc/self/ns/net)" != "$2" || exit 75; shift 2; for path do if cat "$path" 2>/dev/null; then exit 73; fi; done; printf confined`, "worker", hostNamespace, hostNetwork, path, rootAlias, fdAlias)
	cmd.Dir = filepath.Dir(path)
	output, err := CombinedOutput(cmd)
	if err != nil || string(output) != "confined" {
		t.Fatalf("host proc exposed operator authority: %q %v", output, err)
	}
}
