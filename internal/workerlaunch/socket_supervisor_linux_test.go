//go:build governed && linux && (amd64 || arm64)

package workerlaunch

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"golang.org/x/sys/unix"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestPinnedWorkerGrantSurvivesHostReplacement(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "api.sock")
	original, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	original.SetUnlinkOnClose(false)
	revoke, err := RegisterWorkerSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `echo ready; read signal; exec "$1" "$2" "$3"`, "worker", exe, allowedSocketProbeArg, path)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	defer cmd.Process.Kill()
	lines := bufio.NewScanner(output)
	if !lines.Scan() || lines.Text() != "ready" {
		t.Fatal("worker did not start")
	}
	if err := os.Rename(path, path+"-original"); err != nil {
		t.Fatal(err)
	}
	replacement, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	if _, err := input.Write([]byte("continue\n")); err != nil {
		t.Fatal(err)
	}
	input.Close()
	if !lines.Scan() || lines.Text() != "worker-socket-reachable" {
		t.Fatalf("pinned endpoint unavailable: %s", lines.Text())
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	original.SetDeadline(time.Now().Add(time.Second))
	connection, err := original.Accept()
	if err != nil {
		t.Fatalf("original grant was not used: %v", err)
	}
	connection.Close()
	replacement.SetDeadline(time.Now().Add(50 * time.Millisecond))
	connection, err = replacement.Accept()
	if err == nil {
		connection.Close()
		t.Fatal("replacement owner socket reached")
	}
	// Future launches reject a path whose inode no longer matches registration.
	if output, err := CombinedOutput(exec.CommandContext(ctx, "/bin/echo", "unsafe")); err == nil {
		t.Fatalf("replaced endpoint admitted new worker: %s", output)
	}
}

func TestWorkerSocketGrantFromMultipleThreads(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "api.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	revoke, err := RegisterWorkerSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	output, err := CombinedOutput(exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkerSocketThreadHelper$", "--", path))
	if err != nil {
		t.Fatalf("threaded grant: %s %v", output, err)
	}
}
func TestWorkerSocketThreadHelper(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 8 {
				c, err := net.DialTimeout("unix", os.Args[len(os.Args)-1], time.Second)
				if err != nil {
					t.Error(fmt.Errorf("allowed connect: %w", err))
					return
				}
				c.Close()
			}
		})
	}
	wg.Wait()
}

func TestSocketConnectCopiesAddressAndDescriptor(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "api.sock")
	allowed, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer allowed.Close()
	ownerPath := filepath.Join(filepath.Dir(path), "owner.sock")
	owner, err := net.ListenUnix("unix", &net.UnixAddr{Name: ownerPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	revoke, err := RegisterWorkerSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	connector, err := NewSocketConnector()
	if err != nil {
		t.Fatal(err)
	}
	defer connector.Close()
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	replacement, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(replacement)
	address := make([]byte, 128)
	binary.NativeEndian.PutUint16(address[:2], unix.AF_UNIX)
	copy(address[2:], path)
	// Change both worker inputs at the last validation boundary. An implementation
	// that resumes the original connect would now reach the owner's endpoint.
	err = connector.Connect(os.Getpid(), fd, address, func() error {
		clear(address[2:])
		copy(address[2:], ownerPath)
		return unix.Dup3(replacement, fd, unix.O_CLOEXEC)
	})
	if err != nil {
		t.Fatal(err)
	}
	allowed.SetDeadline(time.Now().Add(time.Second))
	c, err := allowed.Accept()
	if err != nil {
		t.Fatalf("copied connection unavailable: %v", err)
	}
	c.Close()
	owner.SetDeadline(time.Now().Add(50 * time.Millisecond))
	c, err = owner.Accept()
	if err == nil {
		c.Close()
		t.Fatal("mutable worker inputs redirected connection")
	}
	if err := connector.Connect(os.Getpid(), fd, address, func() error { return unix.ENOENT }); err != unix.EACCES {
		t.Fatalf("cancelled notification: %v", err)
	}
}

func TestSocketSandboxBootstrapRequiresFinalBoundary(t *testing.T) {
	binary, err := bubblewrapBinary()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		args []string
		want bool
	}{
		{"final boundary", []string{"--unshare-net", "--setenv", "VALUE", "--", "--", sandboxWorkerExecutable, workerSupervisorArg, "0", "/bin/true"}, true},
		{"marker in environment", []string{"--setenv", "VALUE", workerSupervisorArg, "--", "/bin/sh", "-c", "true"}, false},
		{"marker in worker arguments", []string{"--", "/bin/echo", sandboxWorkerExecutable, workerSupervisorArg}, false},
		{"unknown option", []string{"--unknown", "--", sandboxWorkerExecutable, workerSupervisorArg}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := socketSandboxCommand(append([]string{binary}, test.args...)); got != test.want {
				t.Fatalf("bootstrap=%v want %v", got, test.want)
			}
		})
	}
}

func TestWorkerOwnerDatagrams(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "owner.sock")
	listener, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	control, err := net.Dial("unixgram", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.Write([]byte("control")); err != nil {
		t.Fatal(err)
	}
	control.Close()
	var data [32]byte
	if _, _, err := listener.ReadFromUnix(data[:]); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	output, err := CombinedOutput(exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkerDatagramHelper$", "--", path))
	if err != nil {
		t.Fatalf("worker datagram exclusion: %s %v", output, err)
	}
	listener.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if _, _, err := listener.ReadFromUnix(data[:]); err == nil {
		t.Fatal("worker reached owner datagram socket")
	}
}
func TestWorkerDatagramHelper(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	address := &unix.SockaddrUnix{Name: os.Args[len(os.Args)-1]}
	if err := unix.Sendto(fd, []byte("forbidden"), 0, address); err != unix.EACCES {
		t.Fatalf("named sendto: %v", err)
	}
	if _, err := unix.SendmsgN(fd, []byte("forbidden"), nil, address, 0); err != unix.EACCES {
		t.Fatalf("named sendmsg: %v", err)
	}
}
