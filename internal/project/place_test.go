package project

import (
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
