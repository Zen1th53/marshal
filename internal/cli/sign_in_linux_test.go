//go:build linux

package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/project"
)

// signInCodex is a codex that writes down its home and its arguments, and
// whether it has the terminal.
const signInCodex = `#!/bin/sh
t=no; [ -t 0 ] && [ -t 1 ] && t=yes
echo "$CODEX_HOME|$*|$t" >> "${0%/*}/calls"
case "$*" in
	"login status") echo "Logged in using ChatGPT" ;;
	login) echo "stand-in sign-in page" ;;
esac
`

// signInAt runs marshal codex login in dir as a program of its own, with a
// terminal, as a person types it. It returns the screen and what codex saw.
func signInAt(t *testing.T, dir, home, codexHome string) (screen string, calls []string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(signInCodex), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(bin, "calls")
	master, slave := setupPTY(t)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "codex", "login")
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	cmd.Env = append(os.Environ(), "MARSHAL_TEST_TUI_PROCESS=1", "TERM=xterm-256color", "HOME="+home, "CODEX_HOME="+codexHome,
		"PATH="+bin+":"+os.Getenv("PATH"), "MARSHAL_CLOUD_ENDPOINT=off", "MARSHAL_WEB_OPEN=0", "MARSHAL_NO_USAGE_PROBES=1")
	var mu sync.Mutex
	var shown bytes.Buffer
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			mu.Lock()
			shown.Write(buf[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	text := func() string { mu.Lock(); defer mu.Unlock(); return shown.String() }
	if err := cmd.Run(); err != nil {
		t.Fatalf("marshal codex login: %v\n%s", err, text())
	}
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(text(), "codex is signed in.") && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("codex was not started: %v\n%s", err, text())
	}
	return text(), strings.Split(strings.TrimSpace(string(data)), "\n")
}

func wantSignIn(t *testing.T, screen string, calls []string, home string) {
	t.Helper()
	if len(calls) < 2 || calls[0] != home+"|login|yes" {
		t.Fatalf("codex was started as %q, want the sign-in on this terminal for %s\n%s", calls, home, screen)
	}
	for _, call := range calls[1:] {
		if !strings.HasPrefix(call, home+"|login status|") {
			t.Errorf("after the sign-in codex was started as %q", call)
		}
	}
	if !strings.Contains(screen, "stand-in sign-in page") || !strings.Contains(screen, "codex is signed in.") {
		t.Errorf("the screen shows %q", screen)
	}
}

// Signing in needs no running Marshal, and no project either.
func TestSignInWithoutARunningMarshal(t *testing.T) {
	for name, dir := range map[string]func() string{
		"in a project":  func() string { return initProject(t) },
		"in any folder": func() string { return t.TempDir() },
	} {
		t.Run(name, func(t *testing.T) {
			home := shortHome(t)
			codexHome := filepath.Join(home, ".codex")
			screen, calls := signInAt(t, dir(), home, codexHome)
			wantSignIn(t, screen, calls, codexHome)
			if strings.Contains(screen, "running Marshal") {
				t.Errorf("a Marshal is named that does not run: %q", screen)
			}
		})
	}
}

// The sign-in is for the account the running Marshal works with, also when
// this terminal was opened with another one.
func TestSignInUsesTheCodexHomeOfTheRunningMarshal(t *testing.T) {
	root, home := initProject(t), shortHome(t)
	hosts, terminals := filepath.Join(home, ".codex"), filepath.Join(home, ".codex-2")
	for _, dir := range []string{hosts, terminals} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("CODEX_HOME", hosts)
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	serveProject(t, root)
	screen, calls := signInAt(t, root, home, terminals)
	wantSignIn(t, screen, calls, hosts)
}

// shortHome is a home folder whose path leaves room for a socket's name.
func shortHome(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp("", "si-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	return home
}

// serveProject runs marshal serve for root until the test ends.
func serveProject(t *testing.T, root string) *api.Client {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- (command{root: root, stdout: io.Discard, stderr: io.Discard}).daemon(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(15 * time.Second):
			t.Error("serve did not shut down")
		}
	})
	layout, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	client, err := api.NewOperatorClient(layout.RuntimeDir)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if version, err := client.OperatorVersion(ctx); err == nil && version.ProjectID != "" {
			return client
		}
		select {
		case err := <-done:
			done <- err
			t.Fatalf("serve ended before it was ready: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("serve is not ready")
		}
	}
}
