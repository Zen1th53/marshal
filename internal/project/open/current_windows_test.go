package opennode

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsCurrent(t *testing.T) {
	dir := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{cwd, cwd + "\\.", "."} {
		p, err := Open(dir, name)
		if err != nil || filepath.Clean(p.Folder) != cwd {
			t.Error(name, err)
		}
	}
}
