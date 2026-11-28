package workerlaunch

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkerCannotReachHostAbstractSocket(t *testing.T) {
	address := fmt.Sprintf("@worker-boundary-%d-%d", os.Getpid(), time.Now().UnixNano())
	listener, err := net.Listen("unix", address)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	control, err := net.DialTimeout("unix", address, time.Second)
	if err != nil {
		t.Fatalf("host socket unavailable: %v", err)
	}
	control.Close()
	t.Setenv("HOME", t.TempDir())
	cmd := exec.Command(os.Args[0], "-test.run=^TestWorkerSocketProbe$", "--", address)
	output, err := CombinedOutput(cmd)
	if err != nil {
		t.Fatalf("host abstract broker exclusion: %s %v", output, err)
	}
}

func TestWorkerSocketProbe(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	conn, err := net.DialTimeout("unix", os.Args[len(os.Args)-1], time.Second)
	if err == nil {
		conn.Close()
		t.Fatal("worker reached host broker socket")
	}
}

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
