package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCodexLimitWatch(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	now := time.Now()
	dir := filepath.Join(root, "sessions", now.Format("2006/01/02"))
	var watch CodexLimitWatch
	watch.Read(now, root)
	if watch.Changed() {
		t.Fatal("unchanged empty home")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-test.jsonl")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !watch.Changed() {
		t.Fatal("missed new session")
	}
	watch.Read(now, root)
	if watch.Changed() {
		t.Fatal("unchanged session")
	}
	later := now.Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if !watch.Changed() {
		t.Fatal("missed rollout change")
	}
}
