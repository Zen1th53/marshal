package tmux

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAttachClientDiesWithWrapper(t *testing.T) {
	const socketEnv = "MARSHAL_TEST_ATTACH_SOCKET"
	const session = "marshal-lifeline-regression"
	if socket := os.Getenv(socketEnv); socket != "" {
		if err := os.WriteFile(socket+".pid", []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			t.Fatal(err)
		}
		if err := AttachSessionOnServer(context.Background(), socket, session, os.Stdin, os.Stdout, os.Stderr); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	binary, err := FindBinary()
	if err != nil {
		t.Skip(err)
	}
	dir, err := os.MkdirTemp("/tmp", "marshal-attach-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "tmux")
	run := func(args ...string) ([]byte, error) {
		return exec.Command(binary, append([]string{"-S", socket}, args...)...).CombinedOutput()
	}
	if out, err := run("-f", "/dev/null", "new-session", "-d", "-s", session, "sleep 30"); err != nil {
		t.Skipf("isolated tmux inaccessible: %v: %s", err, out)
	}
	defer run("kill-server")
	if _, err := run("list-sessions"); err != nil {
		t.Skipf("isolated tmux socket inaccessible: %v", err)
	}
	if out, err := run("new-session", "-d", "-s", "other", "sleep 30"); err != nil {
		t.Fatalf("second session: %v: %s", err, out)
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is needed to allocate an isolated terminal")
	}
	start := func(env []string, argv ...string) {
		c := exec.Command(python, append([]string{"-c", `
import os, pty, sys
pty.spawn(["/bin/sh", "-c", '"$@"; sleep 10', "terminal-shell", *sys.argv[1:]], master_read=lambda fd: os.read(fd, 4096))
`}, argv...)...)
		c.Env = append(append(os.Environ(), "TERM=xterm-256color"), env...)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = c.Process.Kill()
			_ = c.Wait()
		})
	}
	waitClients := func(name string, want int) []int {
		t.Helper()
		var pids []int
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			pids = nil
			out, err := run("list-clients", "-t", name, "-F", "#{client_pid}")
			if err != nil {
				t.Fatalf("list clients: %v: %s", err, out)
			}
			s := bufio.NewScanner(strings.NewReader(string(out)))
			for s.Scan() {
				if pid, err := strconv.Atoi(s.Text()); err == nil {
					pids = append(pids, pid)
				}
			}
			if len(pids) == want {
				return pids
			}
		}
		t.Fatalf("%s clients: %v, want %d", name, pids, want)
		return nil
	}
	start(nil, binary, "-S", socket, "attach-session", "-t", "other")
	start(nil, binary, "-S", socket, "attach-session", "-t", session)
	stale := waitClients(session, 1)[0]
	start([]string{socketEnv + "=" + socket}, os.Args[0], "-test.run", "^TestAttachClientDiesWithWrapper$")
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		pids := waitClients(session, 1)
		if pids[0] != stale {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("wrapper did not detach the stale client")
		}
	}
	data, err := os.ReadFile(socket + ".pid")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil || pid <= 1 {
		t.Fatalf("wrapper pid %q: %v", data, err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitClients(session, 0)
	waitClients("other", 1)
	start([]string{socketEnv + "=" + socket}, os.Args[0], "-test.run", "^TestAttachClientDiesWithWrapper$")
	waitClients(session, 1)
}
