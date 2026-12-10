package driver

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRemoveStaleIndexLock(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	for _, tc := range []struct {
		name, content string
		age           time.Duration
		removed       bool
	}{
		{name: "old and empty", age: 31 * time.Second, removed: true},
		{name: "exact threshold", age: 30 * time.Second},
		{name: "fresh and empty", age: time.Second},
		{name: "old and nonempty", content: "index in progress", age: time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "index.lock")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			mtime := now.Add(-tc.age)
			if err := os.Chtimes(path, mtime, mtime); err != nil {
				t.Fatal(err)
			}
			if err := removeStaleIndexLock(path, now); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if tc.removed {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected the stale lock to be removed, got %v", err)
				}
			} else if err != nil || string(data) != tc.content {
				t.Fatalf("expected the lock to be preserved, got %q, %v", data, err)
			}
		})
	}
}
