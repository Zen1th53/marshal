package architecture

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Backdate access times before opening. Read the same files afterwards to
// verify that the filesystem really records reads.
func TestOpenLeavesFilesUnread(t *testing.T) {
	t.Setenv("PATH", "")
	folder, keep := t.TempDir(), t.TempDir()
	written(t, folder, map[string]string{"main.go": "package main", "node.json": "{}"})
	written(t, keep, map[string]string{"map/000001.json": "broken"})
	paths := []string{filepath.Join(folder, "main.go"), filepath.Join(folder, "node.json"), filepath.Join(keep, "map/000001.json")}
	old := time.Unix(1000000000, 0)
	for _, p := range paths {
		if err := os.Chtimes(p, old, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	project := must(New().Open(Needs{Folder: folder, Keep: keep}))
	defer project.Close()
	accessed := func(p string) bool { return must(os.Stat(p)).Sys().(*syscall.Stat_t).Atimespec.Sec != old.Unix() }
	for _, p := range paths {
		if accessed(p) {
			t.Fatal("opened early", p)
		}
		must(os.ReadFile(p))
		if !accessed(p) {
			t.Skip("access times disabled")
		}
	}
}
