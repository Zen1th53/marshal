//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/hostwatch"
)

// fillDisk makes the last reading say that the disk of the project has this
// share of the low-disk limit free. With other, it is a disk of another size.
func fillDisk(t *testing.T, w *Workspace, runtime *app.Runtime, limits float64, other bool) {
	t.Helper()
	var disk syscall.Statfs_t
	if err := syscall.Statfs(runtime.ProjectRoot(), &disk); err != nil {
		t.Fatal(err)
	}
	total := disk.Blocks * uint64(disk.Bsize)
	if other {
		total += 1 << 30
	}
	h := newHostWatcher(nil)
	free := uint64(limits * float64(h.policy.DiskFreeThresholdBytes(total)))
	h.ring.Push(hostwatch.Sample{At: time.Now(), DiskMounts: []hostwatch.DiskMountUsage{{MountPoint: "/", Known: true, TotalBytes: total, FreeBytes: free}}})
	w.hostWatch.Store(h)
}

func lowDiskCard(d v2Decision) bool {
	return strings.Contains(d.card.Summary, "The disk is almost full.")
}

func waitOldWorkers(t *testing.T, w *Workspace, what string, ok func(v2Decision, bool) bool) v2Decision {
	t.Helper()
	var d v2Decision
	waitForCrashReport(t, what, func() bool {
		var asks bool
		d, asks = w.oldWorkersNow()
		return ok(d, asks)
	})
	return d
}

// A disk that fills up asks once more, as a question of its own: neither Esc
// nor Keep on the normal card answers it. When there is space again the card
// goes, and the next time it is asked anew.
func TestLowDiskAsksAboutOldWorkersAsItsOwnQuestion(t *testing.T) {
	w, runtime, files := oldWorkersWorkspace(t)
	normal, rev := shownOldWorkers(t, w)
	w.handleV2DecisionKey(KeyEvent{Type: KeyEsc}, normal)
	if d, ok := w.v2HomeDecisionNow(time.Now()); ok && d.kind == decisionOldWorkers && w.v2CardState().dismissed[d.key] == false {
		t.Fatal("Esc did not put the card off")
	}
	fillDisk(t, w, runtime, 0.5, false)
	low := waitOldWorkers(t, w, "the low-disk card", func(d v2Decision, asks bool) bool { return asks && lowDiskCard(d) })
	if low.key == normal.key || w.v2CardState().dismissed[low.key] {
		t.Fatalf("the low-disk card is the one put off: %q", low.key)
	}
	if !strings.Contains(low.card.Summary, "2 workers") || !strings.Contains(low.card.Summary, " frees ") || !strings.Contains(low.card.ChangedNote, "cannot be undone") {
		t.Errorf("card = %+v", low.card)
	}
	if _, err := w.decideOldWorkers(rev, oldWorkersRemove); err == nil {
		t.Fatal("an answer to the normal card removed the records")
	}
	text, err := w.decideOldWorkers(w.decisionRevision(low), oldWorkersKeep)
	if err != nil || !strings.Contains(text, "Kept the old records of 2 workers") || !strings.HasSuffix(text, "only when the disk fills up another time.") {
		t.Fatalf("keep: %q, %v", text, err)
	}
	// Around the limit it is the same time, and nothing asks again.
	fillDisk(t, w, runtime, 1.5, false)
	if _, asks := w.oldWorkersNow(); asks {
		t.Fatal("it asks again in the same low-disk time")
	}
	fillDisk(t, w, runtime, 3, false)
	w.oldWorkersNow()
	waitForCrashReport(t, "the end of the low-disk time", func() bool {
		s := w.v2CardState()
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.oldWorkers.disk == diskFine && !s.oldWorkers.busy
	})
	fillDisk(t, w, runtime, 0.5, false)
	waitOldWorkers(t, w, "the next low-disk card", func(d v2Decision, asks bool) bool { return asks && lowDiskCard(d) })
	if !recordExists(files["one"]) || !recordExists(files["two"]) {
		t.Error("records were removed without an answer")
	}
}

// A card that the full disk raised goes with it, and Keep on the normal card
// says when it comes again.
func TestLowDiskCardGoesWhenThereIsSpace(t *testing.T) {
	w, runtime, _ := oldWorkersWorkspace(t)
	d, _ := shownOldWorkers(t, w)
	text, err := w.decideOldWorkers(w.decisionRevision(d), oldWorkersKeep)
	if err != nil || !strings.HasSuffix(text, "only when the disk is almost full.") {
		t.Fatalf("keep: %q, %v", text, err)
	}
	fillDisk(t, w, runtime, 0.5, false)
	waitOldWorkers(t, w, "the low-disk card", func(d v2Decision, asks bool) bool { return asks && lowDiskCard(d) })
	fillDisk(t, w, runtime, 3, false)
	waitOldWorkers(t, w, "the card to leave", func(_ v2Decision, asks bool) bool { return !asks })
}

// Another disk that is full says nothing about the records.
func TestAnotherFullDiskDoesNotAskAboutOldWorkers(t *testing.T) {
	w, runtime, _ := oldWorkersWorkspace(t)
	fillDisk(t, w, runtime, 0.5, true)
	w.oldWorkersNow()
	waitForCrashReport(t, "the reading of the other disk", func() bool {
		s := w.v2CardState()
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.oldWorkers.disk == diskLow && !s.oldWorkers.busy
	})
	if d, asks := w.oldWorkersNow(); !asks || lowDiskCard(d) {
		t.Fatalf("asks %v: %+v", asks, d.card)
	}
}

// The disk fills up while the records are being removed: the removal ends as
// it was ordered, and nothing asks about records that are gone.
func TestDiskFillsUpDuringTheRemoval(t *testing.T) {
	w, runtime, files := oldWorkersWorkspace(t)
	d, _ := shownOldWorkers(t, w)
	if _, err := w.decideOldWorkers(w.decisionRevision(d), oldWorkersRemove); err != nil {
		t.Fatal(err)
	}
	fillDisk(t, w, runtime, 0.5, false)
	waitForCrashReport(t, "the receipt", func() bool {
		w.oldWorkersNow()
		return strings.Contains(oldWorkersReceipts(w), "Removed the old records of 2 workers")
	})
	waitOldWorkers(t, w, "no card", func(_ v2Decision, asks bool) bool { return !asks })
	for _, path := range files {
		if _, err := os.Lstat(path); err == nil {
			t.Errorf("%s is still there", filepath.Base(path))
		}
	}
}
