package adapters

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsPath(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"codex.cmd", "claude.exe", "agy.cmd"} {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	k := Keeper{Folder: t.TempDir(), Env: []string{"Path=.;" + folder}}
	for _, s := range k.List() {
		if !s.Found {
			t.Error(s.Engine)
		}
	}
}
