package nativehistory

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLiveScanIdleAndAppend(t *testing.T) {
	dir := t.TempDir()
	c, err := NewAt(Codex, dir, dir, WithChatFile(func(string) bool { return false }))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "session.jsonl")
	var s LiveScan
	check := func(want bool) {
		t.Helper()
		got, err := c.SyncLive(t.Context(), &s, path)
		if err != nil || got != want {
			t.Fatalf("collection = %v, want %v, err %v", got, want, err)
		}
	}
	check(true)
	check(false)
	for _, text := range []string{"{}\n", "{}\n{}\n"} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		check(true)
		check(false)
	}
	s.last = s.last.Add(-time.Minute)
	check(true)
}
