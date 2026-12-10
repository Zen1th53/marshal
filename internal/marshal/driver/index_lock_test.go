package driver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
			if ready, err := removeStaleIndexLock(path, now); err != nil || ready != tc.removed {
				t.Fatalf("removeStaleIndexLock ready = %t, err = %v", ready, err)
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

func TestRecordResultWaitsForIndexLock(t *testing.T) {
	for _, tc := range []struct {
		name, content  string
		disappear      bool
		cancel         bool
		releaseOnRetry bool
		wantWait       time.Duration
	}{
		{name: "fresh empty lock ages out", wantWait: 32 * time.Second},
		{name: "fresh empty lock disappears", disappear: true, wantWait: 2 * time.Second},
		{name: "nonempty lock stays", content: "index in progress", wantWait: 45 * time.Second},
		{name: "context cancelled during wait", cancel: true, wantWait: 2 * time.Second},
		{name: "lock disappears after add collision", content: "index in progress", releaseOnRetry: true, wantWait: 45 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task, wt := newTask(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			lock, err := git(ctx, wt, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")
			if err != nil {
				t.Fatal(err)
			}
			lock = strings.TrimRight(lock, "\n")
			if err := os.WriteFile(lock, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(wt, "README"), []byte("worker change\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			start := time.Now().Truncate(time.Second)
			if err := os.Chtimes(lock, start, start); err != nil {
				t.Fatal(err)
			}
			now, sleep := indexLockNow, indexLockSleep
			t.Cleanup(func() { indexLockNow, indexLockSleep = now, sleep })
			var waited time.Duration
			var checkedAtDeadline bool
			remove := func() {
				if err := os.Remove(lock); err != nil {
					t.Fatal(err)
				}
			}
			indexLockNow = func() time.Time {
				if tc.releaseOnRetry && waited == tc.wantWait {
					// Leave the lock in place for the first add, then release it
					// when recording checks again after the collision.
					if checkedAtDeadline {
						remove()
					}
					checkedAtDeadline = true
				}
				return start.Add(waited)
			}
			indexLockSleep = func(ctx context.Context, delay time.Duration) error {
				waited += delay
				if waited > tc.wantWait {
					t.Fatalf("waited %s, want %s", waited, tc.wantWait)
				}
				if tc.disappear {
					remove()
				}
				if tc.cancel {
					cancel()
					return sleep(ctx, delay)
				}
				return nil
			}

			result, err := recordResult(ctx, wt, task.PlanTaskID, task.Title)
			if waited != tc.wantWait {
				t.Fatalf("waited %s, want %s", waited, tc.wantWait)
			}
			data, lockErr := os.ReadFile(lock)
			switch {
			case tc.cancel:
				if !errors.Is(err, context.Canceled) || lockErr != nil || len(data) != 0 {
					t.Fatalf("record error = %v, lock = %q, lock read error = %v", err, data, lockErr)
				}
			case tc.content != "" && !tc.releaseOnRetry:
				if err == nil || !strings.Contains(err.Error(), "index.lock': File exists") || lockErr != nil || string(data) != tc.content {
					t.Fatalf("record error = %v, lock = %q, lock read error = %v", err, data, lockErr)
				}
			default:
				if err != nil || result == "" || result == task.BaseCommit || !errors.Is(lockErr, os.ErrNotExist) {
					t.Fatalf("result = %q, record error = %v, lock read error = %v", result, err, lockErr)
				}
				if got := run(t, wt, "git", "show", result+":README"); got != "worker change" {
					t.Fatalf("recorded README = %q", got)
				}
			}
		})
	}
}
