package running

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestWindowsLocks(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "lock")
	for range 2 {
		release, err := Lock(name, true)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	if _, err := Lock(name, false); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}

func TestWindowsPresence(t *testing.T) {
	dir := t.TempDir()
	e, err := Enter(dir, Marshal{Project: "one"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(n int) {
		all, err := List(dir, func(Marshal) { t.Error("clean exit counted as crash") })
		if err != nil || len(all) != n {
			t.Fatal(all, err)
		}
	}
	check(1)
	e.Leave()
	check(0)
}
