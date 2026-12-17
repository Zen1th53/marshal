package usage

import (
	"path/filepath"
	"testing"
	"time"
)

// A reset restores the displayed allowance and retains the previous deadline.
func resetWindow(w Window, at time.Time) bool {
	return w.Known() && w.LeftPercent == 100 && w.ResetsAt.Equal(at)
}

func TestReadersAndNotExposed(t *testing.T) {
	dir := t.TempDir()
	place(t, dir, "2026/11/08", "rollout-a.jsonl", fixture(t, "fresh.jsonl"), now.Add(-time.Minute))
	if q := ReadCodex(now, dir); !q.Known || q.Provider != "codex" {
		t.Fatalf("codex = %+v", q)
	}
	// With no Claude file, claude is unknown with ReasonNoFile, not a number.
	if cl := ReadClaude(now, "", ""); cl.Known || cl.Reason != ReasonNoFile || len(cl.Windows) != 0 || cl.Provider != "claude" {
		t.Fatalf("claude = %+v", cl)
	}
	for _, p := range []string{"opencode", "agy"} {
		q := Unexposed(p)
		if q.Known || q.Reason != NotExposed || len(q.Windows) != 0 {
			t.Fatalf("%s must be unknown, not exposed: %+v", q.Provider, q)
		}
		if s := q.String(); s != q.Provider+" unknown (not exposed)" {
			t.Fatalf("String = %q", s)
		}
	}
	if q := ReadCodex(now, filepath.Join(dir, "missing")); q.Known || q.Reason != ReasonNoFile {
		t.Fatalf("missing codex dir = %+v", q)
	}
}

func TestQuotaBinding(t *testing.T) {
	win := func(label string, left float64, resetsAfter time.Duration) Window {
		return Window{Label: label, LeftPercent: left, ResetsAt: now.Add(resetsAfter)}
	}
	// Highest used (lowest left) wins.
	q := Quota{Provider: "claude", Known: true, Windows: []Window{win("5h", 88, time.Hour), win("wk", 58, 96*time.Hour)}}
	if w, ok := q.Binding(); !ok || w.Label != "wk" {
		t.Fatalf("highest used = %+v (ok %v)", w, ok)
	}
	// Equal used: the one that resets first wins.
	q = Quota{Provider: "claude", Known: true, Windows: []Window{win("5h", 60, 10*time.Hour), win("wk", 60, 2*time.Hour)}}
	if w, ok := q.Binding(); !ok || w.Label != "wk" {
		t.Fatalf("tie resets first = %+v (ok %v)", w, ok)
	}
	// An unknown window is skipped; only the known one can bind.
	q = Quota{Provider: "claude", Known: true, Windows: []Window{{Label: "5h"}, win("wk", 58, time.Hour)}}
	if w, ok := q.Binding(); !ok || w.Label != "wk" {
		t.Fatalf("skip unknown = %+v (ok %v)", w, ok)
	}
	// Not known, or no known window, binds nothing.
	if _, ok := (Quota{Provider: "claude", Reason: ReasonNoFile}).Binding(); ok {
		t.Fatal("unknown quota must not bind")
	}
	if _, ok := (Quota{Provider: "claude", Known: true, Windows: []Window{{Label: "5h"}}}).Binding(); ok {
		t.Fatal("no known window must not bind")
	}
}

func TestQuotaPreservesFractionalRoom(t *testing.T) {
	for _, tc := range []struct {
		left  float64
		shown string
		used  int
	}{
		{0, "0", 100},
		{0.01, "<0.1", 99},
		{0.9, "0.9", 99},
		{1, "1", 99},
		{9.8, "9.8", 91},
		{12.5, "12", 88},
	} {
		w := Window{LeftPercent: tc.left}
		if w.LeftShown() != tc.shown || w.UsedShown() != tc.used {
			t.Errorf("%g%% left shown as %s%% left, %d%% used, want %s%% left, %d%% used", tc.left, w.LeftShown(), w.UsedShown(), tc.shown, tc.used)
		}
	}
	q := Quota{Provider: "agy", Known: true, AsOf: now, Windows: []Window{
		{Label: "Gemini 5h", LeftPercent: 1, ResetsAt: now.Add(time.Minute)},
		{Label: "Gemini wk", LeftPercent: 0.9, ResetsAt: now.Add(time.Hour)},
	}}
	if w, ok := q.Binding(); !ok || w.Label != "Gemini wk" {
		t.Fatalf("binding must compare the original percentages: %+v", w)
	}
	if !FamilyRoomAfter(q, "gemini-4-neon-high", now.Add(-time.Minute), now) {
		t.Fatal("0.9% still leaves room in the family")
	}
	q.Windows[1].ResetsAt = now
	if !q.WindowNotStarted(q.Windows[1], now) || !q.Windows[1].ResetPassed(now) {
		t.Fatal("the previous period is not evidence of usage in the new window")
	}
	if got := q.String(); got != "agy Gemini 5h 1% Gemini wk 0.9% left" {
		t.Fatalf("String = %q", got)
	}
}

func TestBindingAtSkipsWindowsThatHaveReset(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	q := Quota{Provider: "codex", Known: true, Windows: []Window{
		{Label: "5h", LeftPercent: 0, ResetsAt: now.Add(-time.Minute)},
		{Label: "wk", LeftPercent: 60, ResetsAt: now.Add(48 * time.Hour)},
	}}
	if win, ok := q.BindingAt(now); !ok || win.Label != "wk" {
		t.Fatalf("BindingAt = %+v %v, want the weekly window: the 5h one reset", win, ok)
	}
	if win, ok := q.ModelBindingAt("gpt-5.5", now); !ok || win.Label != "wk" {
		t.Fatalf("ModelBindingAt = %+v %v, want the weekly window", win, ok)
	}
	q.Windows[1].ResetsAt = now
	if win, ok := q.BindingAt(now); !ok || win.Label != "5h" || !resetWindow(win, now.Add(-time.Minute)) {
		t.Fatalf("BindingAt = %+v, want the earlier reset at 100%%", win)
	}
}
