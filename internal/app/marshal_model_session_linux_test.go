//go:build linux

package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/processgroup"
)

// TestMarshalProviderDiesWithAbortedOwner: a provider started for a Marshal
// turn runs outside the owner's session, so a kill of the owner's process
// group never reaches it. When the owner dies abruptly (SIGKILL, a check
// timeout, a go test -timeout panic) the provider must die too, with a tool it
// started in another session, instead of looping under init.
func TestMarshalProviderDiesWithAbortedOwner(t *testing.T) {
	const ownerEnv = "MARSHAL_PROVIDER_ORPHAN_OWNER"
	if dir := os.Getenv(ownerEnv); dir != "" {
		binary := filepath.Join(dir, "claude")
		script := "#!/bin/sh\n/usr/bin/setsid /bin/sleep 120 &\necho ready > '" + dir + "/ready'\nwhile :; do /bin/sleep 0.05; done\n"
		if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		cli := &MarshalCLI{Provider: "claude", Binary: binary, Dir: dir}
		_, err := cli.Review(requiredMarshalTestContext(t, cli), marshal.Task{PlanTaskID: "a", Criteria: []string{"output exists"}}, marshal.HandIn{}, marshal.ControlFree)
		t.Fatalf("the turn ended before its owner: %v", err)
		return
	}
	dir := t.TempDir()
	owner := exec.Command(os.Args[0], "-test.run", "^TestMarshalProviderDiesWithAbortedOwner$", "-test.count=1")
	owner.Env = append(os.Environ(), ownerEnv+"="+dir)
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	joined := false
	t.Cleanup(func() {
		if !joined {
			_ = owner.Process.Kill()
			_ = owner.Wait()
		}
	})
	ownerRef, ok, err := processgroup.ReferenceOf(owner.Process.Pid)
	if err != nil || !ok {
		t.Fatalf("owner has no identity: %v", err)
	}
	var refs []processgroup.Reference
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		// Supervisor, provider and the provider's tool, seen from outside.
		refs, err = processgroup.Descendants(ownerRef)
		if _, ready := os.Stat(filepath.Join(dir, "ready")); err == nil && ready == nil && len(refs) >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the turn has %d processes (%v)", len(refs), err)
		}
	}
	t.Cleanup(func() {
		_, _ = processgroup.StopOwned(refs[0], processgroup.StopOptions{Known: refs, Grace: 50 * time.Millisecond})
	})
	// Outside the owner's session the provider cannot reach the terminal.
	ownerSession, err := unix.Getsid(owner.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range refs {
		if session, err := unix.Getsid(ref.PID); err == nil && session == ownerSession {
			t.Errorf("process %d of the turn is in the owner's session", ref.PID)
		}
	}
	if err := owner.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = owner.Wait()
	joined = true
	for _, ref := range refs {
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			alive, err := processgroup.RunningReference(ref)
			if err != nil {
				t.Fatal(err)
			}
			if !alive {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("process %d survived its owner's SIGKILL", ref.PID)
			}
		}
	}
}
