package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")

	h := New()
	own, err := h.Place()
	if err != nil || !strings.HasPrefix(own, home+string(filepath.Separator)) {
		t.Fatalf("without KeepIn: %q, %v; want a folder under %q", own, err, home)
	}

	dir := t.TempDir()
	h.KeepIn(dir)
	if got, err := h.Place(); err != nil || got != dir {
		t.Fatalf("after KeepIn: %q, %v; want %q", got, err, dir)
	}
}

func TestProjectPlace(t *testing.T) {
	kept, folder := t.TempDir(), t.TempDir()
	place := func(folder, name string) string {
		t.Helper()
		h := New()
		h.KeepIn(kept)
		p, err := h.Open(folder)
		if err != nil {
			t.Fatal(err)
		}
		dir, err := p.Place(name)
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}

	dir := place(folder, "Records") // a name the project uses itself
	if !strings.HasPrefix(dir, filepath.Join(kept, "projects")) || filepath.Base(filepath.Dir(dir)) != "places" {
		t.Fatalf("place is %q", dir)
	}
	if err := os.WriteFile(filepath.Join(dir, "index"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if again := place(folder, "records"); again != dir {
		t.Fatalf("again: %q, want %q", again, dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "index")); err != nil {
		t.Fatal(err)
	}
	if other := place(t.TempDir(), "records"); other == dir {
		t.Fatalf("two projects share %q", dir)
	}

	h := New()
	h.KeepIn(kept)
	p, err := h.Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, "a b", "a.b", "é"} {
		if got, err := p.Place(bad); err == nil {
			t.Errorf("Place(%q) gave %q, want a refusal", bad, got)
		}
	}
}
