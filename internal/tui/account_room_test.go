package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The accounts follow from real readings through the Board's own limits
// collector: a second Codex home counts although no work is sent to it, a
// spent model window does not limit it, and a reset that has passed is not
// read as a full limit.
func TestAccountRoomFromReadings(t *testing.T) {
	in := liveLimitsIn("gemini-4-argon-high")
	home := func(label string, windows ...usage.Window) usage.Quota {
		return usage.Quota{Provider: "codex", Account: "home " + label, Label: label, Known: true,
			AsOf: in.Now.Add(-time.Minute), ReadAt: in.Now.Add(-time.Minute), Windows: windows}
	}
	window := func(label string, left float64, resets time.Duration) usage.Window {
		return usage.Window{Label: label, LeftPercent: left, ResetsAt: in.Now.Add(resets)}
	}
	spark := window("GPT-5.3-Codex-Spark · wk", 0, 48*time.Hour)
	spark.LimitID, spark.LimitModel = "codex_bengalfox", "gpt-5.3-codex-spark"
	in.QuotaAccounts = []usage.Quota{
		home("~/.codex-2", window("5h", 0, 65*time.Minute), window("wk", 60, 72*time.Hour)),
		home("~/.codex-3", window("5h", 70, time.Hour), window("wk", 80, 72*time.Hour), spark),
		home("~/.codex-4", window("5h", 0, -time.Minute), window("wk", 80, 72*time.Hour)),
	}
	accounts := vm.Accounts(buildV2Limits(in), in.Now)
	got := map[string]vm.AccountRoom{}
	for _, a := range accounts {
		got[a.Label] = a
	}
	for label, want := range map[string]vm.RoomState{
		"~/.codex-2": vm.RoomLimited,
		"~/.codex-3": vm.RoomAvailable,
		"~/.codex-4": vm.RoomUnknown,
		"codex":      vm.RoomAvailable,
		"agy":        vm.RoomAvailable,
		"claude":     vm.RoomUnknown, // it reported no limits
	} {
		if got[label].State != want {
			t.Errorf("%s: %q, want %q (%+v)", label, got[label].State, want, got[label])
		}
	}
	if len(accounts) != 6 {
		t.Errorf("accounts: %+v", accounts)
	}
	if a := got["~/.codex-2"]; !a.ResetsNext || !a.ReturnsAt.Equal(in.Now.Add(65*time.Minute)) || a.Used5h != 100 || a.UsedWk != 40 {
		t.Errorf("limited home: %+v", a)
	}
	if a := got["~/.codex-3"]; a.Used5h != 30 || a.UsedWk != 20 {
		t.Errorf("home with room: %+v", a)
	}
	if a := got["~/.codex-4"]; a.Used5h != -1 || a.UsedWk != 20 {
		t.Errorf("home whose reset has passed: %+v", a)
	}
	if text, _ := vm.ResetsText(accounts, vm.StatusFull, in.Now, false); text != "room 3/6 ?2 · next ~/.codex-2 1h05m (20:42)" {
		t.Errorf("status text: %q", text)
	}

	// The Marshal's own line counts down, and says when a reset has passed.
	in.QuotaAccounts, in.Chat = nil, v2Chat{Live: true, Provider: "codex"}
	line := func() string {
		return vm.LimitsText(buildV2Marshal(in), limitsFor(t, buildV2Limits(in), "codex").Rows, vm.StatusFull, in.Now, false)
	}
	if text := line(); text != "5h 2% used (3h33m) · wk 92% used (2h15m)" {
		t.Errorf("limits text: %q", text)
	}
	q := in.Quotas["codex"]
	q.Windows = []usage.Window{window("5h", 98, time.Hour), window("wk", 8, -time.Minute)}
	in.Quotas["codex"] = q
	if text := line(); text != "5h 2% used (1h) · wk reset · awaiting reading" {
		t.Errorf("limits text after a reset: %q", text)
	}
}
