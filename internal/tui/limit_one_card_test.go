//go:build linux

package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The line above the chat says until when the provider is at its limit and how
// many messages wait, or that the reset is not known.
func TestChatHeaderAtTheLimit(t *testing.T) {
	now := time.Date(2026, 5, 4, 9, 0, 0, 0, time.Local)
	until := now.Add(90 * time.Minute)
	waits := control.QueuedMessage{ID: "one", State: "intent", Text: "one", Revision: 1}
	held := control.QueuedMessage{ID: "two", State: "intent", Text: "two", Revision: 1, Held: true}
	notice := control.QueuedMessage{ID: "three", State: "intent", Text: "three", Revision: 1, FromMarshal: true}
	for name, tc := range map[string]struct {
		queue *control.MessageQueue
		want  string
	}{
		"no queue":            {nil, ""},
		"no limit":            {&control.MessageQueue{Messages: []control.QueuedMessage{waits}}, ""},
		"known, one waits":    {&control.MessageQueue{Messages: []control.QueuedMessage{waits}, Limit: &control.QueueLimit{Until: &until}}, "at its limit until " + resetClock(until, now) + " · 1 waiting"},
		"known, nothing":      {&control.MessageQueue{Limit: &control.QueueLimit{Until: &until}}, "at its limit until " + resetClock(until, now)},
		"known, only held":    {&control.MessageQueue{Messages: []control.QueuedMessage{held}, Limit: &control.QueueLimit{Until: &until}}, "at its limit until " + resetClock(until, now) + " · 1 waiting"},
		"known, a notice":     {&control.MessageQueue{Messages: []control.QueuedMessage{notice}, Limit: &control.QueueLimit{Until: &until}}, "at its limit until " + resetClock(until, now)},
		"not known, one wait": {&control.MessageQueue{Messages: []control.QueuedMessage{waits}, Limit: &control.QueueLimit{}}, "at its limit; reset not known · 1 waiting"},
	} {
		log := newConsoleThreadLog()
		log.queue = tc.queue
		if got := log.limitHead(now); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if got := (*consoleThreadLog)(nil).limitHead(now); got != "" {
		t.Errorf("without a conversation: %q", got)
	}
}

// One limit gives one card, here and in an attached window: while its card is
// open the notice that the engine cannot plan is left out, and after "wait"
// Marshal reads PAUSED.
func TestOneLimitIsOneCard(t *testing.T) {
	// Marshal reads the limits where Claude Code leaves them, once at its start.
	now := time.Now()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	report, err := json.Marshal(map[string]any{"cachedUsageUtilization": map[string]any{"fetchedAtMs": now.UnixMilli(),
		"utilization": map[string]any{"five_hour": map[string]any{"utilization": 100, "resets_at": now.Add(3 * time.Hour).Format(time.RFC3339)}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), report, 0o600); err != nil {
		t.Fatal(err)
	}
	pair := attachedWindows(t)
	host := pair.board.workspace
	window, client := pair.open(true)
	window.SetPollingService(host.polling)
	for _, w := range []*Workspace{host, window} {
		w.chat.mu.Lock()
		w.chat.tr, w.chat.provider = newFakeChatTransport(), "claude"
		w.chat.mu.Unlock()
		t.Cleanup(func() {
			w.chat.mu.Lock()
			w.chat.tr = nil
			w.chat.mu.Unlock()
		})
	}
	chatWaitFor(t, "the limits of Claude", func() bool { return limitLowOf(host.v2MarshalInput(now), now) != nil })
	blocked := marshal.Readiness{Blocker: "Claude has no quota left"}
	check := func(when string, want limitAskedState, state string) {
		t.Helper()
		chatWaitFor(t, "the attached window to hear that "+when, func() bool {
			window.readHostView(t.Context(), client)
			return window.limitAsked(blocked) == want
		})
		for name, w := range map[string]*Workspace{"host": host, "attached": window} {
			if got := w.limitAsked(blocked); got != want {
				t.Errorf("%s, %s: asked = %d, want %d", when, name, got, want)
			}
			b := vm.Board{}
			b.Top.State = "READY"
			w.applyReadinessOnce(&b, blocked, true)
			if b.Top.State != state {
				t.Errorf("%s, %s: the state is %q, want %q", when, name, b.Top.State, state)
			}
		}
	}
	host.setLimitLow(host.readLimitLow(now))
	low, found := v2Decision{}, 0
	for _, d := range host.stateCardsNow(now, nil) {
		if d.kind == decisionLimitLow {
			low, found = d, found+1
		}
	}
	if found != 1 {
		t.Fatalf("%d cards for one limit", found)
	}
	check("the card is open", limitOpen, "YOUR TURN")
	if _, err := host.decideStateCard(host.decisionRevision(low), limitLowWait, ""); err != nil {
		t.Fatal(err)
	}
	host.setLimitLow(host.readLimitLow(now))
	check("the owner waits", limitWaited, "PAUSED")
	if got := host.limitAsked(marshal.Readiness{Blocker: "sign in", SignInNeeded: true}); got != limitNotAsked {
		t.Errorf("a missing sign-in counts as the limit: %d", got)
	}
}
