//go:build linux

package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// Provider readings to the page's frame, through the Workspace's own
// collectors: first one account per provider, then a second Codex home.
func TestStatusLimitsReachFrame(t *testing.T) {
	now := boardNow()
	w := v2Fixture(t, now)
	status := func() (vm.Board, webboard.Frame, string) {
		t.Helper()
		b := w.webBoardFrame()
		f := webboard.FromBoard(b)
		if f.Console == nil {
			t.Fatal("no Console in the frame")
		}
		body, err := json.Marshal(f.Console.Status)
		if err != nil {
			t.Fatal(err)
		}
		return b, f, string(body)
	}

	b, f, wire := status()
	if len(b.Accounts) == 0 {
		t.Fatal("the Board has no accounts")
	}
	for _, a := range b.Accounts {
		if a.Label != "" || a.ResetsNext {
			t.Errorf("a provider's only account is named or compared: %+v", a)
		}
	}
	l, r := f.Console.Status.Limits, f.Console.Status.Resets
	if l == nil || !l.Timed || l.Medium != "5h 42% used · wk 29% used" || l.Short != "5h 42% used" || !strings.HasPrefix(l.Full, "5h 42% used (") {
		t.Fatalf("limits: %s", wire)
	}
	if r == nil || !strings.HasPrefix(r.Full, "resets ") || r.At != l.Reset5h || r.BesideLimits != nil {
		t.Fatalf("resets: %s", wire)
	}
	if tokens := f.Console.Status.Tokens; tokens == nil || *tokens != int64(b.Marshal.ContextUsed) || *tokens != 82_000 {
		t.Fatalf("context tokens: %s", wire)
	}
	if strings.Contains(wire, `"rate"`) || strings.Contains(wire, "room") {
		t.Fatalf("an unmeasured speed or an account count: %s", wire)
	}

	w.usage.mu.Lock()
	w.usage.quotas = append(w.usage.quotas, usage.Quota{Provider: "codex", Account: "/home/user/.codex-2", Label: "~/.codex-2", Email: "dev…@example.com",
		Known: true, AsOf: now, ReadAt: now, Windows: []usage.Window{{Label: "5h", LeftPercent: 0, ResetsAt: now.Add(time.Hour)}, {Label: "wk", LeftPercent: 60, ResetsAt: now.Add(48 * time.Hour)}}})
	w.usage.mu.Unlock()
	b, f, wire = status()
	r = f.Console.Status.Resets
	if r == nil || !strings.HasPrefix(r.Full, "codex room 1/2 · next dev…@example.com ") || r.BesideLimits == nil || r.BesideLimits.Full != r.Full {
		t.Fatalf("resets of several accounts: %s", wire)
	}
	if strings.Contains(wire, ".codex-2") || strings.Contains(wire, "/home") {
		t.Fatalf("a folder names an account: %s", wire)
	}
	next := 0
	for _, p := range f.Limits {
		if p.Room != nil && p.Room.ResetsNext {
			next++
			if p.Room.State != "limited" || p.Room.Name != "dev…@example.com" || p.Room.ReturnsAt == "" {
				t.Errorf("the account that is back first: %+v", p.Room)
			}
		}
	}
	if next != 1 {
		t.Errorf("%d accounts reset next", next)
	}
}
