package workerlaunch

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestPrepareSupervisedAcceptsOnlySystemBwrapAliases(t *testing.T) {
	binary, err := bubblewrapBinary()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	alias := filepath.Join(t.TempDir(), "bwrap")
	if err := os.Symlink(binary, alias); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(alias, "--", "/bin/true")
	if err := PrepareSupervised(cmd); err != nil {
		t.Fatalf("system bwrap alias rejected: %v", err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(alias, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if cmd.Args[len(cmd.Args)-3] != binary {
		t.Fatalf("bootstrap retained mutable alias: %v", cmd.Args)
	}
	if err := PrepareSupervised(exec.Command(alias)); err == nil {
		t.Fatal("accepted a replacement bootstrap")
	}
}

func TestPreparePinsRecognizedSandboxAlias(t *testing.T) {
	binary, err := bubblewrapBinary()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	alias := filepath.Join(t.TempDir(), "bwrap")
	if err := os.Symlink(binary, alias); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(alias, "--", sandboxWorkerExecutable, workerSupervisorArg, "0", "/bin/true")
	if err := Prepare(cmd); err != nil {
		t.Fatal(err)
	}
	for _, arg := range cmd.Args {
		if arg == alias {
			t.Fatalf("recognized bootstrap retained mutable alias: %v", cmd.Args)
		}
	}
	if cmd.Args[len(cmd.Args)-6] != binary {
		t.Fatalf("recognized bootstrap lost trusted executable: %v", cmd.Args)
	}
}

func TestCommandPinsRecognizedSandboxAlias(t *testing.T) {
	binary, err := bubblewrapBinary()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	alias := filepath.Join(t.TempDir(), "bwrap")
	if err := os.Symlink(binary, alias); err != nil {
		t.Fatal(err)
	}
	command := []string{alias, "--", sandboxWorkerExecutable, workerSupervisorArg, "0", "/bin/true"}
	args, err := Command(command)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(alias, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, arg := range args {
		if arg == alias {
			t.Fatalf("tmux bootstrap retained mutable alias: %v", args)
		}
	}
	if args[len(args)-6] != binary {
		t.Fatalf("tmux bootstrap lost trusted executable: %v", args)
	}
	if command[0] != alias {
		t.Fatal("Command mutated the caller's argv")
	}
}

func TestPrepareDoesNotCreateInheritedTmuxDirectories(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	missing := filepath.Join(t.TempDir(), "unowned", "tmux")
	t.Setenv("TMUX", filepath.Join(missing, "default")+",1,0")
	t.Setenv("TMUX_TMPDIR", missing)
	cmd := exec.Command("/bin/true")
	if err := Prepare(cmd); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(missing)); !os.IsNotExist(err) {
		t.Fatalf("preparing a worker mutated an inherited tmux path: %v", err)
	}
}

func TestWorkerConfinementUsesSystemToolWithProviderPath(t *testing.T) {
	if _, err := exec.LookPath("/usr/bin/bwrap"); err != nil {
		if _, err := exec.LookPath("/bin/bwrap"); err != nil {
			t.Skip("system bubblewrap unavailable")
		}
	}
	directory := t.TempDir()
	// A provider installation may replace PATH. Its programs must not replace
	// the confinement tool or prevent use of the system installation.
	if err := os.WriteFile(filepath.Join(directory, "bwrap"), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	t.Setenv("HOME", t.TempDir())
	cmd := exec.Command("/bin/sh", "-c", "printf confined")
	output, err := CombinedOutput(cmd)
	if err != nil || string(output) != "confined" {
		t.Fatalf("provider PATH replaced system confinement: %q %v", output, err)
	}
}

func TestWorkerCannotDelegateToLateHostTmux(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", directory)
	socket := filepath.Join(directory, "tmux-"+strconv.Itoa(os.Getuid()), "late")
	marker := filepath.Join(directory, "delegated")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	// The worker announces that the mount boundary is installed, then waits
	// while the owner starts an external server in the previously absent path.
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `echo ready; read signal; if "$1" -S "$2" run-shell "$3"; then exit 73; fi; echo confined`, "worker", tmux, socket, "touch "+strconv.Quote(marker))
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); cmd.Wait() }()
	lines := bufio.NewScanner(output)
	if !lines.Scan() || lines.Text() != "ready" {
		t.Fatalf("worker did not enter boundary: %s %v", lines.Text(), lines.Err())
	}
	if err := os.MkdirAll(filepath.Dir(socket), 0700); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.CommandContext(ctx, tmux, "-S", socket, "-f", "/dev/null", "new-session", "-d", "sleep 60").CombinedOutput(); err != nil {
		t.Fatalf("late host server: %s %v", output, err)
	}
	defer exec.Command(tmux, "-S", socket, "kill-server").Run()
	if output, err := exec.CommandContext(ctx, tmux, "-S", socket, "run-shell", "touch "+strconv.Quote(marker)).CombinedOutput(); err != nil {
		t.Fatalf("host control: %s %v", output, err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatalf("host control did not execute: %v", err)
	}
	if _, err := input.Write([]byte("continue\n")); err != nil {
		t.Fatal(err)
	}
	input.Close()
	if !lines.Scan() || lines.Text() != "confined" {
		t.Fatalf("worker reached late host server: %s %v", lines.Text(), lines.Err())
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("delegated command executed: %v", err)
	}
}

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

func TestAbstractSocketRuntimeProof(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := probeAbstractSocketExclusion(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := probeAbstractSocketExclusion(ctx); err == nil {
		t.Fatal("cancelled abstract proof passed")
	}
	// Refusal alone is insufficient: the helper must also observe a different
	// network namespace, so an unrestricted launch cannot attest isolation.
	namespace, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], abstractSocketProbeArg, "@missing-worker-probe", namespace)
	if output, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("host namespace attested exclusion: %s", output)
	}
}
