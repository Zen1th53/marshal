//go:build governed && (darwin || linux)

package workerlaunch

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

func TestWorkerCannotDelegateToUnselectedHostTmux(t *testing.T) {
	testWorkerCannotDelegateToHostTmux(t, true, true)
}

func TestWorkerCannotConnectToArbitraryHostSocket(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	// No tmux environment variable identifies this directory to the launcher.
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", "")
	socket := filepath.Join(tmuxshim.SocketDir(t), "broker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	connection, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatalf("host control: %v", err)
	}
	connection.Close()
	// Establish a working sandbox separately, so a broken launcher cannot
	// masquerade as a successful connection refusal.
	if output, err := CombinedOutput(exec.Command("/bin/echo", "confined")); err != nil || string(output) != "confined\n" {
		t.Fatalf("boundary unavailable: %s %v", output, err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestOperatorSocketWorkerHelper$", "--", socket)
	if output, err := CombinedOutput(cmd); err != nil {
		t.Fatalf("worker reached arbitrary host socket: %s %v", output, err)
	}
	// A host rename must not turn a forbidden socket into an allowed one.
	moved := filepath.Join(tmuxshim.SocketDir(t), "moved.sock")
	if err := os.Rename(socket, moved); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(moved)
	cmd = exec.Command(os.Args[0], "-test.run=^TestOperatorSocketWorkerHelper$", "--", moved)
	if output, err := CombinedOutput(cmd); err != nil {
		t.Fatalf("worker reached moved host socket: %s %v", output, err)
	}
}

func TestWorkerSocketAllowlist(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := EnsureOperator(t.Context()); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(tmuxshim.SocketDir(t), "worker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	revoke, err := RegisterWorkerSocket(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	// A grant is for one pathname, not the directory or its name prefix.
	for _, name := range []string{"broker.sock", "worker.sock-other"} {
		other := filepath.Join(filepath.Dir(socket), name)
		broker, err := net.Listen("unix", other)
		if err != nil {
			t.Fatal(err)
		}
		defer broker.Close()
		connection, err := net.Dial("unix", other)
		if err != nil {
			t.Fatalf("host control: %v", err)
		}
		connection.Close()
		cmd := exec.Command(os.Args[0], "-test.run=^TestOperatorSocketWorkerHelper$", "--", other)
		if output, err := CombinedOutput(cmd); err != nil {
			t.Fatalf("worker reached neighboring broker: %s %v", output, err)
		}
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestAllowedWorkerSocketHelper$", "--", socket)
	if output, err := CombinedOutput(cmd); err != nil {
		t.Fatalf("registered worker transport refused: %s %v", output, err)
	}
	// Registering one protocol endpoint must not permit adjacent host brokers.
	if err := probeSocketExclusion(t.Context()); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("/bin/mv", socket, socket+"-moved")
	if output, err := CombinedOutput(cmd); err == nil {
		t.Fatalf("worker moved granted socket: %s", output)
	}
	revoke()
	cmd = exec.Command(os.Args[0], "-test.run=^TestOperatorSocketWorkerHelper$", "--", socket)
	if output, err := CombinedOutput(cmd); err != nil {
		t.Fatalf("revoked transport accessible: %s %v", output, err)
	}
}

func TestAllowedWorkerSocketHelper(t *testing.T) {
	for i, arg := range os.Args {
		if arg == "--" && i+1 < len(os.Args) {
			connection, err := net.Dial("unix", os.Args[i+1])
			if err != nil {
				t.Fatal(err)
			}
			connection.Close()
			return
		}
	}
}
