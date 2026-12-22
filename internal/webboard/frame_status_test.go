package webboard

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// limitsBoard is one account per provider; several adds two Codex accounts.
func limitsBoard(several bool) vm.Board {
	now := time.Date(2026, 3, 2, 13, 0, 0, 0, time.UTC)
	rows := func(five, week int) []vm.LimitRow {
		return []vm.LimitRow{
			{Window: "5h", PercentLeft: five, ResetsAt: now.Add(65 * time.Minute)},
			{Window: "weekly", PercentLeft: week, ResetsAt: now.Add(51 * time.Hour)},
		}
	}
	b := vm.Board{
		Now: now, Top: vm.TopBar{Clock: now},
		Marshal: vm.Marshal{Provider: "codex", Limit5hPct: 58, WeeklyPct: 20},
		Limits: []vm.ProviderLimits{
			{Provider: "codex", State: vm.LimitUsable, Dispatch: true, Label: "~/.codex", Rows: rows(58, 20)},
			{Provider: "claude", State: vm.LimitUsable, Dispatch: true, Rows: rows(90, 90)},
			{Provider: "opencode", State: vm.LimitUsable, Dispatch: true},
		},
	}
	if several {
		b.Limits = append(b.Limits,
			vm.ProviderLimits{Provider: "codex", Account: "/home/user/.codex-2", Label: "~/.codex-2", Email: "dev…@example.com", Rows: rows(0, 60)},
			vm.ProviderLimits{Provider: "codex", Account: "/home/user/.codex-3", Label: "~/.codex-3", Email: "whole.address@example.com",
				ResetCredits: new(0), UsageAllowed: new(false), Rows: rows(40, 60)})
	}
	return b
}

func wire(t *testing.T, v any) string {
	t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// The status texts as the page gets them, one account per provider first.
func TestFrameStatusLimits(t *testing.T) {
	const limitsWire = `"limits":{"full":"5h 42% used (1h05m) · wk 80% used (2d3h)","medium":"5h 42% used · wk 80% used","short":"wk 80% used","timed":true,"reset5h":"2026-03-02T14:05:00Z","resetWk":"2026-03-04T16:00:00Z"}`
	one := FromBoard(limitsBoard(false))
	if got, want := wire(t, one.Console.Status), `{`+limitsWire+`,"resets":{"full":"resets 2d3h (Mar 4 16:00)","medium":"resets 2d3h","short":"resets 2d3h","at":"2026-03-04T16:00:00Z"}}`; got != want {
		t.Errorf("one account:\n got %s\nwant %s", got, want)
	}
	if got := wire(t, one.Limits[0].Room); got != `{"state":"room"}` {
		t.Errorf("one account's room: %s", got)
	}
	if one.Limits[2].Room != nil {
		t.Errorf("OpenCode has no account limits: %+v", one.Limits[2].Room)
	}

	several := FromBoard(limitsBoard(true))
	const texts = `"full":"room 1/3 ?1 · next dev…@example.com 1h05m (14:05)","medium":"room 1/3 ?1 · next dev…@example.com 1h05m","short":"next 1h05m"`
	if got, want := wire(t, several.Console.Status), `{`+limitsWire+`,"resets":{`+texts+`,"besideLimits":{`+texts+`},"at":"2026-03-02T14:05:00Z"}}`; got != want {
		t.Errorf("several accounts:\n got %s\nwant %s", got, want)
	}
	for i, want := range map[int]string{
		0: `{"state":"room","name":"Codex 1"}`,
		3: `{"state":"limited","returnsAt":"2026-03-02T14:05:00Z","resetsNext":true,"name":"dev…@example.com"}`,
		4: `{"state":"unknown","name":"Codex 3"}`, // ordinary use is not allowed although the windows have room
	} {
		if got := wire(t, several.Limits[i].Room); got != want {
			t.Errorf("room %d: got %s, want %s", i, got, want)
		}
	}
	if got := wire(t, several.Console) + wire(t, several.Limits[4].Room); strings.Contains(got, "whole.address") || strings.Contains(got, ".codex") || strings.Contains(got, "/home") {
		t.Errorf("a whole email or a folder names an account: %s", got)
	}
}

// What a provider did not say is absent, never zero; a reported zero and
// false are sent.
func TestFrameUnknownStaysAbsent(t *testing.T) {
	b := limitsBoard(true)
	b.Lanes.Items = []vm.Lane{{Name: "one"}, {Name: "two", Rate: new(38.4)}, {Name: "three", Rate: new(0.4)}}
	b.Plan.Tokens, b.Plan.TokensKnown = 450, true
	f := FromBoard(b)
	silent, told := wire(t, f.Limits[0]), wire(t, f.Limits[4])
	if strings.Contains(silent, "resetCredits") || strings.Contains(silent, "usageAllowed") {
		t.Errorf("unreported facts are sent: %s", silent)
	}
	if !strings.Contains(told, `"resetCredits":0`) || !strings.Contains(told, `"usageAllowed":false`) {
		t.Errorf("reported facts are lost: %s", told)
	}
	for i, want := range []string{"", `"rate":38`, `"rate":0`} {
		if got := wire(t, f.Lanes.Items[i]); want == "" && strings.Contains(got, `"rate"`) || !strings.Contains(got, want) {
			t.Errorf("lane %d: %s", i, got)
		}
	}
	if s := wire(t, f.Console.Status); strings.Contains(s, `"rate"`) || strings.Contains(s, `"tokens"`) {
		t.Errorf("an unmeasured speed or context is sent: %s", s)
	}
	if p := wire(t, f.Plan); !strings.Contains(p, `"tokens":450,"tokensKnown":true`) {
		t.Errorf("the run's tokens changed: %s", p)
	}
	b.Marshal.Rate, b.Marshal.ContextUsed = new(41.6), 12300
	if s := wire(t, FromBoard(b).Console.Status); !strings.Contains(s, `"tokens":12300,"rate":42`) {
		t.Errorf("measured speed and context: %s", s)
	}
}

// The most workers at once is a number of its own, absent when unknown, and
// a new one is sent.
func TestFrameMostWorkers(t *testing.T) {
	b := limitsBoard(false)
	if got := wire(t, FromBoard(b).Lanes); strings.Contains(got, `"max"`) {
		t.Errorf("an unknown maximum is sent: %s", got)
	}
	before := string(frameKey(t, b))
	b.Lanes.Max = 12
	if got := wire(t, FromBoard(b).Lanes); !strings.Contains(got, `"max":12`) {
		t.Errorf("the maximum is not sent: %s", got)
	}
	if string(frameKey(t, b)) == before {
		t.Error("another maximum sends no frame")
	}
}

// An idle Board sends no frame because a countdown moved on: the page moves
// it from the times in the frame. A new figure, a passed reset or an account
// that changed is sent.
func TestChangeKeyIgnoresCountdowns(t *testing.T) {
	for name, several := range map[string]bool{"one account": false, "several accounts": true} {
		t.Run(name, func(t *testing.T) {
			a := limitsBoard(several)
			key := string(frameKey(t, a))
			before := wire(t, FromBoard(a).Console.Status)
			// Two windows can have the same time left, and each unit rolls over.
			for _, d := range []time.Duration{time.Second, time.Minute, 5 * time.Minute, 64 * time.Minute, 65*time.Minute - time.Second} {
				b := limitsBoard(several)
				b.Now, b.Top.Clock = b.Now.Add(d), b.Top.Clock.Add(d)
				f := FromBoard(b)
				if _, ok := changeKey(mustEncode(t, f), f); !ok {
					t.Fatal("the change key did not find the frame's volatile parts")
				}
				if d >= time.Minute && wire(t, f.Console.Status) == before {
					t.Fatalf("after %v the texts did not move", d)
				}
				if string(frameKey(t, b)) != key {
					t.Errorf("%v later the frame key changed: %s", d, wire(t, f.Console.Status))
				}
			}
			for change, edit := range map[string]func(*vm.Board){
				"reset passed": func(b *vm.Board) { b.Now = b.Now.Add(65 * time.Minute) },
				"percentage":   func(b *vm.Board) { b.Marshal.Limit5hPct = 57 },
				"stale":        func(b *vm.Board) { b.Marshal.LimitsStale = true },
				"speed":        func(b *vm.Board) { b.Marshal.Rate = new(3.0) },
				"credits":      func(b *vm.Board) { b.Limits[0].ResetCredits = new(1) },
				"another reset": func(b *vm.Board) {
					b.Limits[0].Rows[1].ResetsAt = b.Limits[0].Rows[1].ResetsAt.Add(time.Hour)
				},
			} {
				b := limitsBoard(several)
				edit(&b)
				if string(frameKey(t, b)) == key {
					t.Errorf("%s did not change the frame key", change)
				}
			}
		})
	}
}
