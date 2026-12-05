package workerlaunch

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestOperatorSocketStaysInCredentialDirWhenShort(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "mh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)

	runtimeDir := t.TempDir()
	socket, err := OperatorSocket(runtimeDir)
	if err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(home, ".marshal-operator")
	if filepath.Dir(socket) != wantDir {
		t.Fatalf("short HOME socket = %q, want directory %q", socket, wantDir)
	}
	if len(socket) > maxOperatorSocketPath {
		t.Fatalf("socket path %q is %d bytes, over %d", socket, len(socket), maxOperatorSocketPath)
	}
}

func TestOperatorSocketFallsBackWhenHomeIsLong(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	longHome := filepath.Join(t.TempDir(), strings.Repeat("long-home-segment-", 5), "home")
	if err := os.MkdirAll(longHome, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", longHome)

	runtimeDir := t.TempDir()
	socket, err := OperatorSocket(runtimeDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(socket) > maxOperatorSocketPath {
		t.Fatalf("fallback socket %q is %d bytes, over %d", socket, len(socket), maxOperatorSocketPath)
	}
	credDir := filepath.Join(longHome, ".marshal-operator")
	if filepath.Dir(socket) == credDir {
		t.Fatalf("long HOME should not place socket in %q, got %q", credDir, socket)
	}
	again, err := OperatorSocket(runtimeDir)
	if err != nil || again != socket {
		t.Fatalf("OperatorSocket not deterministic: got %q (%v), want %q", again, err, socket)
	}
	other, err := OperatorSocket(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if other == socket {
		t.Fatalf("different runtime dirs collided on %q", socket)
	}
	info, err := os.Lstat(filepath.Dir(socket))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateDirectory(info); err != nil {
		t.Fatalf("fallback directory failed security validation: %v", err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("bind fallback operator socket %q: %v", socket, err)
	}
	defer listener.Close()

	if revoke, err := RegisterWorkerSocket(socket); err == nil {
		revoke()
		t.Fatalf("RegisterWorkerSocket accepted fallback operator socket %q", socket)
	}
}

func TestOperatorSocketFallbackRejectsUnsafeDirectory(t *testing.T) {
	shortBase, err := os.MkdirTemp("/tmp", "mx-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(shortBase) })
	t.Setenv("XDG_RUNTIME_DIR", shortBase)

	longHome := filepath.Join(t.TempDir(), strings.Repeat("long-home-segment-", 5), "home")
	if err := os.MkdirAll(longHome, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", longHome)

	target := filepath.Join(shortBase, "marshal-operator")
	t.Run("symlink", func(t *testing.T) {
		realDir := filepath.Join(shortBase, "real")
		if err := os.Mkdir(realDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realDir, target); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(target)
		if _, err := OperatorSocket(t.TempDir()); err == nil {
			t.Fatal("symlink fallback operator directory was accepted")
		}
	})
	t.Run("group-readable", func(t *testing.T) {
		if err := os.Mkdir(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(target, 0o755); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(target)
		if _, err := OperatorSocket(t.TempDir()); err == nil {
			t.Fatal("0755 fallback operator directory was accepted")
		}
	})
}

func TestPrepareConfinesFallbackOperatorSocketDirectory(t *testing.T) {
	if !OSConfinement {
		t.Skip("requires Marshal OS confinement in the governed edition")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("darwin seatbelt profile check")
	}
	longHome := filepath.Join(t.TempDir(), strings.Repeat("long-home-segment-", 5), "home")
	if err := os.MkdirAll(longHome, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", longHome)

	socket, err := OperatorSocket(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fallbackDir := canonicalPath(filepath.Dir(socket))

	cmd := exec.Command("/bin/true")
	if _, err := Prepare(cmd); err != nil {
		t.Fatal(err)
	}
	if len(cmd.Args) < 3 || cmd.Args[1] != "-p" {
		t.Fatalf("unexpected darwin confinement args: %v", cmd.Args)
	}
	profile := cmd.Args[2]
	if !strings.Contains(profile, fallbackDir) {
		t.Fatalf("darwin sandbox profile did not confine fallback operator directory %q: %s", fallbackDir, profile)
	}
}

func TestBwrapArgsMaskFallbackOperatorSocketDirectoryReadOnly(t *testing.T) {
	if !OSConfinement {
		t.Skip("requires Marshal OS confinement in the governed edition")
	}
	shortBase, err := os.MkdirTemp("/tmp", "mx-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(shortBase) })
	alias := filepath.Join(shortBase, "runtime")
	if err := os.Symlink(shortBase, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", alias)

	home := filepath.Join(t.TempDir(), strings.Repeat("long-home-segment-", 5), "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	credential, err := CredentialPath()
	if err != nil {
		t.Fatal(err)
	}
	credentialDir := filepath.Dir(credential)
	parent := canonicalPath(shortBase)
	fallbackDir := filepath.Join(parent, "marshal-operator")

	args, err := bwrapFilesystemArgs("bwrap", credentialDir, canonicalPath(credentialDir), []string{parent})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--tmpfs", parent, "--tmpfs", fallbackDir, "--remount-ro", fallbackDir}
	parentIndex := slices.Index(args, parent)
	if parentIndex < 1 || len(args) < parentIndex-1+len(want) ||
		!slices.Equal(args[parentIndex-1:parentIndex-1+len(want)], want) {
		t.Fatalf("expected bubblewrap arguments to include %v, got %v", want, args)
	}
	if _, err := os.Stat(fallbackDir); err != nil {
		t.Fatalf("fallback directory was not prepared: %v", err)
	}
	socket, err := OperatorSocket(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if dir := canonicalPath(filepath.Dir(socket)); dir != fallbackDir {
		t.Fatalf("operator socket directory %q does not match mask %q", dir, fallbackDir)
	}
}

func TestWorkerCannotImpersonateFallbackOperatorSocket(t *testing.T) {
	if !OSConfinement {
		t.Skip("requires Marshal OS confinement in the governed edition")
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	longHome := filepath.Join(t.TempDir(), strings.Repeat("long-home-segment-", 5), "home")
	if err := os.MkdirAll(longHome, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", longHome)

	if _, err := EnsureOperator(t.Context()); err != nil {
		t.Fatal(err)
	}
	socket, err := OperatorSocket(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()

	// A confined worker must not be able to connect to the fallback operator socket.
	cmd := exec.Command(os.Args[0], "-test.run=^TestOperatorSocketWorkerHelper$", "--", socket)
	if output, err := CombinedOutput(cmd); err != nil {
		t.Fatalf("worker reached fallback operator socket: %v: %s", err, output)
	}
	// A confined worker must also not be able to write/impersonate inside the fallback directory.
	probeFile := filepath.Join(filepath.Dir(socket), "impersonate.tmp")
	writeCmd := exec.Command("/bin/sh", "-c", `touch "$1" 2>/dev/null && exit 71; exit 0`, "worker", probeFile)
	if output, err := CombinedOutput(writeCmd); err != nil {
		t.Fatalf("worker wrote into fallback operator socket directory: %v: %s", err, output)
	}
	if _, err := os.Stat(probeFile); !os.IsNotExist(err) {
		os.Remove(probeFile)
		t.Fatal("worker created file in fallback operator socket directory")
	}
}
