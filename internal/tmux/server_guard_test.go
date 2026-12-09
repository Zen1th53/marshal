package tmux

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/tmux/tmuxtest"
)

// The decoy stands in for the developer's default server. With TMUX naming it
// (as in a shell inside the developer's tmux), neither the cleanups the old
// tests used nor MARSHAL's own helpers may end it.
func TestForeignServerSurvivesTestCleanups(t *testing.T) {
	other := tmuxtest.New(t)
	decoy := tmuxtest.New(t)
	if out, err := decoy.Run("new-session", "-d", "-s", "decoy", "sleep 120"); err != nil {
		t.Skipf("tmux server unavailable: %v %s", err, out)
	}
	alive := func(when string) {
		t.Helper()
		if out, err := decoy.Run("has-session", "-t", "decoy"); err != nil {
			t.Fatalf("decoy server died %s: %v %s", when, err, out)
		}
	}
	t.Setenv("TMUX", decoy.Socket+",1,0")
	t.Setenv("TMUX_TMPDIR", decoy.Dir)

	// MARSHAL's own helper refuses a server-wide command on a foreign server.
	if _, err := RunCommand(context.Background(), "kill-server"); !errors.Is(err, ErrForeignServer) {
		t.Fatalf("RunCommand kill-server inside a foreign tmux: %v", err)
	}
	alive("after RunCommand kill-server")

	// The old cleanups: the bare tmux found on PATH. The test guard refuses.
	bare, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"kill-server"}, {"kill-pane", "-t", "%0"}, {"list-sessions"}} {
		out, err := exec.Command(bare, args...).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 97 {
			t.Fatalf("bare tmux %v was not refused by the guard: %v %s", args, err, out)
		}
	}
	// Even with TMUX cleared, a bare kill-server has no explicit socket.
	t.Setenv("TMUX", "")
	cmd := exec.Command(bare, "kill-server")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("bare kill-server without -S was allowed: %s", out)
	}
	alive("after bare tmux commands")

	// Killing the other server by its explicit socket leaves the decoy alone.
	other.Kill()
	if out, err := other.Run("has-session"); err == nil {
		t.Fatalf("other server still up: %s", out)
	}
	alive("after killing the other server")
}

// With a TMUX_TMPDIR the owner set, MARSHAL's own socket path is the owner's
// default server. The path alone must not make it MARSHAL's: kill-server is
// refused, and a MARSHAL session opened on it does not mark the server.
func TestOwnersDefaultServerAtOwnSocketPathIsNotMarshals(t *testing.T) {
	decoy := tmuxtest.New(t) // TMUX_TMPDIR=decoy.Dir, TMUX cleared
	if !sameSocket(decoy.Default, OwnSocketPath()) {
		t.Fatalf("own socket %s is not the decoy's default %s", OwnSocketPath(), decoy.Default)
	}
	bin := tmuxtest.RealBinary()
	if err := os.MkdirAll(filepath.Dir(decoy.Default), 0o700); err != nil {
		t.Fatal(err)
	}
	owner := func(args ...string) ([]byte, error) {
		cmd := exec.Command(bin, append([]string{"-f", "/dev/null", "-S", decoy.Default}, args...)...)
		cmd.Env = decoy.Env()
		return cmd.CombinedOutput()
	}
	if out, err := owner("new-session", "-d", "-s", "owner-work", "sleep 120"); err != nil {
		t.Skipf("tmux server unavailable: %v %s", err, out)
	}
	alive := func(when string) {
		t.Helper()
		if out, err := owner("has-session", "-t", "=owner-work"); err != nil {
			t.Fatalf("owner's default server died %s: %v %s", when, err, out)
		}
	}
	if OwnServerProven(context.Background()) {
		t.Fatal("the owner's default server was proven MARSHAL's by its path")
	}
	if _, err := RunCommand(context.Background(), "kill-server"); !errors.Is(err, ErrForeignServer) {
		t.Fatalf("kill-server on the owner's default server: %v", err)
	}
	alive("after kill-server")
	if err := NewOperatorSession(context.Background(), "marshal-p-1", t.TempDir(), "marshal", nil, []string{"sleep", "120"}); err != nil {
		t.Fatal(err)
	}
	if OwnServerProven(context.Background()) {
		t.Fatal("a MARSHAL session on the owner's server marked the server MARSHAL's")
	}
	if _, err := RunCommand(context.Background(), "kill-server"); !errors.Is(err, ErrForeignServer) {
		t.Fatalf("kill-server after a MARSHAL session: %v", err)
	}
	alive("after a MARSHAL session and kill-server")
}

// A server MARSHAL started itself carries the marker and is its own.
func TestServerMarshalStartedIsProven(t *testing.T) {
	tmuxtest.New(t)
	if OwnServerProven(context.Background()) {
		t.Fatal("no server yet, but proven")
	}
	if err := NewOperatorSession(context.Background(), "marshal-p-2", t.TempDir(), "marshal", nil, []string{"sleep", "120"}); err != nil {
		t.Skipf("tmux server unavailable: %v", err)
	}
	if !OwnServerProven(context.Background()) {
		t.Fatal("the server MARSHAL started is not proven its own")
	}
}
