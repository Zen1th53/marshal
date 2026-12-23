package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Zen1th53/marshal/internal/bugreport"
)

// A window crashes while the host runs. The host asks about it within 20
// seconds, without a restart. The clock is the test's own.
func TestHostAsksAboutACrashWithin20Seconds(t *testing.T) {
	_, sender, rec := crashTUIFixture(t)
	w := NewWorkspace(nil, "project", "session")
	w.workDir = t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		w.crashAskNow()
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go w.followCrashQuestion(ctx)
		time.Sleep(25 * time.Second) // the crash comes between two looks
		if id := w.crashAskNow(); id != "" {
			t.Fatalf("asked about %q before the crash", id)
		}
		rec.ProjectRoot, rec.OccurredAt = w.workDir, time.Now().UTC()
		data, err := json.Marshal([]bugreport.FailureRecord{rec})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sender.Dir, "failures.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if id := w.crashAskNow(); id != rec.ID {
			t.Errorf("20 seconds after the crash the host asks about %q, want %q", id, rec.ID)
		}
	})
}
