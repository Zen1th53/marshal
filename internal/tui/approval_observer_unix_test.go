//go:build unix

package tui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	"golang.org/x/sys/unix"
)

func TestApprovalObserverAndExpiryCancelWhileApprovalFileIsLocked(t *testing.T) {
	root := testgit.New(t).Path()
	if _, err := app.Bootstrap(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	rt, err := app.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	w := NewWorkspace(rt.Store(), rt.ProjectIdentity(), "fixture")
	w.runtime = rt
	dir := filepath.Join(root, statepath.DirName, "approvals")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, ".approval.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()

	for _, tc := range []struct {
		name string
		run  func(context.Context)
	}{
		{"observer", func(ctx context.Context) {
			w.approvalRequestExpiredOrSettled(ctx, permission.Request{Kind: "marshal-command", Object: "/marshal approve-task fixture"})
		}},
		{"expiry", func(ctx context.Context) { _, _, _ = rt.ExpireApproval(ctx, "run", "fixture", time.Now()) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
			defer cancel()
			done := make(chan struct{})
			go func() { defer close(done); tc.run(ctx) }()
			select {
			case <-done:
				_ = unix.Flock(int(lock.Fd()), unix.LOCK_UN)
			case <-time.After(450 * time.Millisecond):
				_ = unix.Flock(int(lock.Fd()), unix.LOCK_UN)
				<-done
				t.Fatal("approval lookup waited for the lock after cancellation")
			}
		})
	}
}
