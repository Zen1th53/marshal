package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
)

// One Codex, one Claude and one agy account, read through the Board's own
// limits collector: the status line has the engine's limits and reset, and
// nothing that names or counts accounts.
func TestOneAccountStatusFromReadings(t *testing.T) {
	in := liveLimitsIn("gemini-4-argon-high")
	in.Chat = v2Chat{Live: true, Provider: "codex"}
	line := func(tier vm.StatusTier) string {
		limits := buildV2Limits(in)
		accounts := vm.Accounts(limits, in.Now)
		if len(accounts) != 3 {
			t.Fatalf("accounts: %+v", accounts)
		}
		for _, a := range accounts {
			if a.Label != "" || a.ResetsNext {
				t.Errorf("a provider's only account is named or compared: %+v", a)
			}
		}
		text, timed := vm.LimitsText(buildV2Marshal(in), limitsFor(t, limits, "codex").Rows, tier, in.Now, false)
		resets, _ := vm.ResetsText(accounts, "codex", timed, tier, in.Now, false)
		return text + " | " + resets
	}
	if text := line(vm.StatusFull); text != "5h 2% used (3h33m) · wk 92% used (2h15m) | " {
		t.Errorf("full: %q", text)
	}
	if text := line(vm.StatusShort); text != "wk 92% used | resets 2h15m" {
		t.Errorf("short: %q", text)
	}
	q := in.Quotas["codex"]
	windows := q.Windows
	q.Windows = windows[1:]
	in.Quotas["codex"] = q
	if text := line(vm.StatusFull); text != "wk 92% used · resets 2h15m (21:52) | " {
		t.Errorf("weekly only: %q", text)
	}
	passed := windows[1]
	passed.ResetsAt = in.Now.Add(-time.Minute)
	q.Windows = []usage.Window{windows[0], passed}
	in.Quotas["codex"] = q
	if text := line(vm.StatusFull); text != "5h 2% used (3h33m) · wk reset · awaiting reading | " {
		t.Errorf("after a reset: %q", text)
	}
}

// Several Codex homes through the same collector: a home counts although no
// work is sent to it, a spent model window does not limit it, and a reset
// that has passed is not read as a full limit.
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
	in.QuotaAccounts[0].Email = "dev…@example.com"
	accounts := vm.Accounts(buildV2Limits(in), in.Now)
	got := map[string]vm.AccountRoom{}
	for _, a := range accounts {
		got[a.Provider+a.Account] = a
	}
	for key, want := range map[string]struct {
		state vm.RoomState
		label string
	}{
		"codex":                {vm.RoomAvailable, "Codex 1"},
		"codexhome ~/.codex-2": {vm.RoomLimited, "dev…@example.com"},
		"codexhome ~/.codex-3": {vm.RoomAvailable, "Codex 3"},
		"codexhome ~/.codex-4": {vm.RoomUnknown, "Codex 4"},
		"agy":                  {vm.RoomAvailable, ""},
		"claude":               {vm.RoomUnknown, ""}, // it reported no limits
	} {
		if a := got[key]; a.State != want.state || a.Label != want.label {
			t.Errorf("%s: %q %q, want %q %q (%+v)", key, a.State, a.Label, want.state, want.label, a)
		}
	}
	if len(accounts) != 6 {
		t.Errorf("accounts: %+v", accounts)
	}
	if a := got["codexhome ~/.codex-2"]; !a.ResetsNext || !a.ReturnsAt.Equal(in.Now.Add(65*time.Minute)) || a.Used5h != 100 || a.UsedWk != 40 {
		t.Errorf("limited home: %+v", a)
	}
	if a := got["codexhome ~/.codex-3"]; a.Used5h != 30 || a.UsedWk != 20 {
		t.Errorf("home with room: %+v", a)
	}
	if a := got["codexhome ~/.codex-4"]; a.Used5h != -1 || a.UsedWk != 20 {
		t.Errorf("home whose reset has passed: %+v", a)
	}
	if text, _ := vm.ResetsText(accounts, "codex", true, vm.StatusFull, in.Now, false); text != "room 2/4 ?1 · next dev…@example.com 1h05m (20:42)" {
		t.Errorf("status text: %q", text)
	}
}
