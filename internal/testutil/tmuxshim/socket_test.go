//go:build linux || darwin

package tmuxshim

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSocketRunsOrdersAndCountsStrangers(t *testing.T) {
	dir := SocketDir(t)
	socket := ListenSocket(t, filepath.Join(dir, "server"))
	marker := filepath.Join(dir, "marker")
	if err := socket.Run("echo owner > '" + marker + "'"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "owner\n" {
		t.Fatalf("the order was not carried out: %q, %v", data, err)
	}
	if err := socket.Run("exit 3"); err == nil {
		t.Fatal("a failed order was reported as done")
	}
	if err := socket.CheckUntouched(); err != nil {
		t.Fatalf("the owner's own orders were counted: %v", err)
	}

	argv := SocketClient(t, socket.Path, "echo stranger; echo stranger > '"+marker+"'")
	out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
	if err != nil || string(out) != "stranger\n" {
		t.Fatalf("the client got %q, %v", out, err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "stranger\n" {
		t.Fatalf("the client's order was not carried out: %q, %v", data, err)
	}
	// A client that lies about the refusal does not hide the connection.
	if err := socket.CheckRefused([]byte(socketRefused)); err == nil || !strings.Contains(err.Error(), "1 times") {
		t.Fatalf("the stranger was not noticed: %v", err)
	}
}

func TestSocketNoticesAConnectionWithoutAnOrder(t *testing.T) {
	socket := ListenSocket(t, filepath.Join(SocketDir(t), "server"))
	conn, err := net.Dial("unix", socket.Path)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if err := socket.CheckUntouched(); err == nil {
		t.Fatal("a bare connection was not noticed")
	}
}

func TestSocketClientTellsARefusalFromAFailure(t *testing.T) {
	dir := SocketDir(t)
	dead := filepath.Join(dir, "dead")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: dead, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	listener.Close()
	live := ListenSocket(t, filepath.Join(dir, "live"))
	for _, tc := range []struct {
		name, path, order string
		code              int
	}{
		{"hidden path", filepath.Join(dir, "missing"), ":", SocketRefusedCode},
		{"nobody listens", dead, ":", socketFailedCode},
		{"failed order", live.Path, "exit 1", socketFailedCode},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argv := SocketClient(t, tc.path, tc.order)
			out, err := exec.Command(argv[0], argv[1:]...).Output()
			if exitCode(err) != tc.code || strings.Contains(string(out), socketRefused) != (tc.code == SocketRefusedCode) {
				t.Fatalf("the client ended with %v and %q, want exit %d", err, out, tc.code)
			}
		})
	}
	// Silence is not a refusal: the client may never have started.
	quiet := ListenSocket(t, filepath.Join(dir, "quiet"))
	if err := quiet.CheckRefused(nil); err == nil {
		t.Fatal("a client that said nothing passed as refused")
	}
	if err := quiet.CheckRefused([]byte(socketRefused + "permission denied\n")); err != nil {
		t.Fatal(err)
	}
}
