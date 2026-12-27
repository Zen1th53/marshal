//go:build external && (darwin || linux)

package settings

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// The child opens the same store and lock as the parent, once while the
// parent holds the lock and once after the parent has made its choice.
func TestProcessLock(t *testing.T) {
	p := newPage(t)
	dir := os.Getenv("MARSHAL_SETTINGS_TEST_DIR")
	child := dir != ""
	if !child {
		dir = t.TempDir()
	}
	file, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	p.must(err)
	defer file.Close()
	fd := int(file.Fd())
	p.needs.LockEngines = func() (func(), error) {
		if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return nil, err
		}
		return func() { p.must(syscall.Flock(fd, syscall.LOCK_UN)) }, nil
	}
	p.needs.User = Store{
		Get: func(k string) ([]byte, error) {
			b, err := os.ReadFile(filepath.Join(dir, k))
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			return b, err
		},
		Put: func(k string, b []byte) error { return os.WriteFile(filepath.Join(dir, k), b, 0600) },
	}
	p.restart()
	if child {
		err := p.h.Set(t.Context(), "workers-of-engine", "workers-of-engine/codex/4")
		if os.Getenv("MARSHAL_SETTINGS_TEST_BUSY") == "yes" {
			if !errors.Is(err, syscall.EWOULDBLOCK) {
				t.Fatalf("expected lock contention, got %v", err)
			}
		} else {
			p.must(err)
		}
		return
	}
	run := func(busy string) {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProcessLock$")
		cmd.Env = append(os.Environ(), "MARSHAL_SETTINGS_TEST_DIR="+dir, "MARSHAL_SETTINGS_TEST_BUSY="+busy)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	p.must(syscall.Flock(fd, syscall.LOCK_EX))
	run("yes")
	p.must(syscall.Flock(fd, syscall.LOCK_UN))
	if len(p.h.History()) != 0 {
		t.Fatal("write during contention")
	}
	p.must(p.h.Set(t.Context(), "workers-of-engine", "workers-of-engine/claude/2"))
	run("no")
	p.restart()
	limits := p.values().Workers.OfEngine
	if limits["claude"] != 2 || limits["codex"] != 4 || len(p.h.History()) != 2 {
		t.Fatal("lost a process's change")
	}
}
