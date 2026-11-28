package workerlaunch

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"testing"
)

func TestWorkerCannotDelegateToHostTmux(t *testing.T) {
	for _, selected := range []bool{false, true} {
		name := "discovered-directory"
		if selected {
			name = "selected-directory"
		}
		t.Run(name, func(t *testing.T) { testWorkerCannotDelegateToHostTmux(t, selected, false) })
	}
}

func testWorkerCannotDelegateToHostTmux(t *testing.T, selected, unselected bool) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	t.Setenv("TMUX_TMPDIR", directory)
	socketDirectory := filepath.Join(directory, "tmux-"+strconv.Itoa(os.Getuid()))
	if selected {
		socketDirectory = filepath.Join(directory, "tmux-host")
	}
	if err := os.Mkdir(socketDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(socketDirectory, "server")
	t.Setenv("TMUX", "")
	if selected {
		t.Setenv("TMUX", socket+",1,0")
	}
	if unselected {
		// Neither a conventional directory nor the launch environment identifies
		// this broker. Only the general socket policy can exclude it.
		t.Setenv("TMUX", "")
		t.Setenv("TMUX_TMPDIR", "")
	}
	start := exec.Command(tmux, "-S", socket, "-f", "/dev/null", "new-session", "-d", "-s", "boundary", "sleep 60")
	if output, err := start.CombinedOutput(); err != nil {
		t.Fatalf("host server: %s %v", output, err)
	}
	defer exec.Command(tmux, "-S", socket, "kill-server").Run()
	marker := filepath.Join(t.TempDir(), "delegated")
	t.Setenv("HOME", t.TempDir())
	secret, err := CredentialPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(secret), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("broker-credential-canary"), 0600); err != nil {
		t.Fatal(err)
	}
	action := "cat " + strconv.Quote(secret) + " > " + strconv.Quote(marker)
	// Establish that this external server really accepts run-shell.
	if output, err := exec.Command(tmux, "-S", socket, "run-shell", action).CombinedOutput(); err != nil {
		t.Fatalf("host control: %s %v", output, err)
	}
	if copied, err := os.ReadFile(marker); err != nil || string(copied) != "broker-credential-canary" {
		t.Fatalf("host control did not copy credential: %q %v", copied, err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	// Renaming the socket itself, its directory, or an ancestor must not
	// turn a denied host broker into a reachable pathname.
	for _, source := range []string{socket, socketDirectory, directory} {
		t.Run("move-"+filepath.Base(source), func(t *testing.T) {
			destination := source + "-moved"
			defer func() {
				if _, err := os.Stat(source); os.IsNotExist(err) {
					if err := os.Rename(destination, source); err != nil {
						t.Errorf("restore host fixture: %v", err)
					}
				}
			}()
			movedSocket := destination + socket[len(source):]
			cmd := exec.Command("/bin/sh", "-c", `if mv "$1" "$2" 2>/dev/null; then if "$3" -S "$4" run-shell "$5"; then exit 73; fi; fi`, "worker", source, destination, tmux, movedSocket, action)
			if output, err := CombinedOutput(cmd); err != nil {
				t.Fatalf("moved host broker reachable: %s %v", output, err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("delegated command executed after move: %v", err)
			}
		})
	}

	cmd := exec.Command(tmux, "-S", socket, "run-shell", action)
	if output, err := CombinedOutput(cmd); err == nil {
		t.Fatalf("worker reached host server: %s", output)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("delegated command executed: %v", err)
	}
	// Failure must be socket exclusion, rather than a broken sandbox launcher.
	if output, err := CombinedOutput(exec.Command("/bin/echo", "confined")); err != nil || string(output) != "confined\n" {
		t.Fatalf("boundary unavailable: %s %v", output, err)
	}
}

// Exercise the gate against a real server whose socket was not selected in the
// launching environment. Observation must never grant authority when a worker
// can delegate execution through an unrelated owner broker.
func TestOwnerSocketGateWithExternalTmux(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", "")
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "external.sock")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, tmux, "-S", socket, "-f", "/dev/null", "new-session", "-d", "sleep 30").CombinedOutput(); err != nil {
		t.Fatalf("external server: %s %v", output, err)
	}
	defer exec.Command(tmux, "-S", socket, "kill-server").Run()
	marker := filepath.Join(t.TempDir(), "delegated")
	action := "touch " + strconv.Quote(marker)
	if output, err := exec.CommandContext(ctx, tmux, "-S", socket, "run-shell", action).CombinedOutput(); err != nil {
		t.Fatalf("host control: %s %v", output, err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatalf("host control did not execute: %v", err)
	}
	credential, err := EnsureOperator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	output, launchErr := CombinedOutput(exec.CommandContext(ctx, tmux, "-S", socket, "run-shell", action))
	_, markerErr := os.Stat(marker)
	if launchErr == nil || markerErr == nil {
		if credential.ExclusionProven() || credential.Authorizes("Bearer "+credential.secret) {
			t.Fatalf("reachable external tmux enabled operator authority: %s", output)
		}
		if credential.socketExclusionPassed || !strings.Contains(credential.ExclusionReason(), "worker reached non-allowlisted socket") {
			t.Fatalf("reachable owner broker did not explain failed proof: %s", credential.ExclusionReason())
		}
	} else if !os.IsNotExist(markerErr) {
		t.Fatal(markerErr)
	}
	if output, err := CombinedOutput(exec.CommandContext(ctx, "/bin/echo", "confined")); err != nil || string(output) != "confined\n" {
		t.Fatalf("worker launch control: %s %v", output, err)
	}
}
