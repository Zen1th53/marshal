package project

import (
	"path/filepath"
	"testing"
)

func TestLocalState(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	got, err := New().Place()
	if err != nil || got != filepath.Join(base, "Marshal", "tree") {
		t.Fatal(got, err)
	}
}
