package cli

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestLifelineCancelsOnHangup(t *testing.T) {
	hup := make(chan os.Signal, 1)
	ctx, stop := watchLifeline(context.Background(), hup, func() int { return 7 }, time.Hour, time.Hour, func() { t.Error("overrun after stop") })
	defer stop()
	hup <- syscall.SIGHUP
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("SIGHUP did not end the control centre")
	}
}

func TestLifelineCancelsWhenParentDies(t *testing.T) {
	var parent atomic.Int64
	parent.Store(4242)
	ctx, stop := watchLifeline(context.Background(), nil, func() int { return int(parent.Load()) }, 10*time.Millisecond, time.Hour, func() {})
	defer stop()
	select {
	case <-ctx.Done():
		t.Fatal("cancelled while the parent lives")
	case <-time.After(50 * time.Millisecond):
	}
	parent.Store(1) // reparented: the pane's shell is gone
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a dead parent did not end the control centre")
	}
}

func TestLifelineForcesExitWhenShutdownOverruns(t *testing.T) {
	hup := make(chan os.Signal, 1)
	forced := make(chan struct{})
	_, stop := watchLifeline(context.Background(), hup, func() int { return 7 }, time.Hour, 20*time.Millisecond, func() { close(forced) })
	defer stop()
	hup <- syscall.SIGHUP
	select {
	case <-forced:
	case <-time.After(5 * time.Second):
		t.Fatal("a hung shutdown kept the process alive")
	}
}

// The helper is the control centre stand-in: it watches its lifeline and
// reports whether its context ended.
func TestTUIChildLifelineHelper(t *testing.T) {
	if os.Getenv("MARSHAL_LIFELINE_HELPER") != "1" {
		t.Skip("helper process")
	}
	ctx, stop := watchTUIChildLifeline(context.Background())
	defer stop()
	os.Stdout.WriteString("ready\n")
	select {
	case <-ctx.Done():
		os.Exit(0)
	case <-time.After(30 * time.Second):
		os.Exit(3)
	}
}

func lifelineHelper(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestTUIChildLifelineHelper$")
	cmd.Env = append(os.Environ(), "MARSHAL_LIFELINE_HELPER=1")
	return cmd
}

func TestTUIChildExitsOnRealHangup(t *testing.T) {
	cmd := lifelineHelper(t)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "ready\n" {
		_ = cmd.Process.Kill()
		t.Fatalf("helper did not start: %q", line)
	}
	if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case err := <-waited:
		if err != nil {
			t.Fatalf("helper ended with %v, want a clean exit through its context", err)
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the control centre survived SIGHUP")
	}
}

func TestTUIChildExitsWhenPaneShellDies(t *testing.T) {
	helper := lifelineHelper(t)
	// The pane's shell starts the child in the background and reports its pid.
	shell := exec.Command("/bin/sh", "-c", `"$@" & echo $!; wait`, "pane", helper.Path)
	shell.Args = append(shell.Args, helper.Args[1:]...)
	shell.Env = helper.Env
	out, err := shell.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := shell.Start(); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(out)
	pidLine, _ := r.ReadString('\n')
	pid, err := strconv.Atoi(strings.TrimSpace(pidLine))
	if err != nil {
		_ = shell.Process.Kill()
		t.Fatalf("no child pid: %q", pidLine)
	}
	if line, _ := r.ReadString('\n'); line != "ready\n" {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		_ = shell.Process.Kill()
		t.Fatalf("helper did not start: %q", line)
	}
	// SIGKILL the shell so no hangup reaches the child: only the parent check can end it.
	_ = shell.Process.Kill()
	_ = shell.Wait()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatal("the control centre outlived its pane's shell")
}

// The stdio MCP server ends with the Marshal session that started it even
// when the provider CLI that spawned it keeps running.
func TestStdioParentWatchEndsWithOwner(t *testing.T) {
	var owner atomic.Bool
	owner.Store(true)
	alive := func(int) bool { return owner.Load() }
	watch := stdioParentWatch(4242, func() int { return 7 }, alive)
	if watch() != 7 {
		t.Fatal("live owner changes the parent")
	}
	ctx, stop := watchLifeline(context.Background(), nil, watch, 10*time.Millisecond, time.Hour, func() {})
	defer stop()
	owner.Store(false)
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("server outlived its Marshal session")
	}
	// A configuration naming an owner that was already gone is stale.
	if stdioParentWatch(4242, func() int { return 7 }, func(int) bool { return false })() != 7 {
		t.Fatal("a stale owner stops the server")
	}
	if !processAlive(os.Getpid()) || processAlive(0) {
		t.Fatal("processAlive")
	}
}
