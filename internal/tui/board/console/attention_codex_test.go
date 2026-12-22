package console

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
)

func codexCardAt(now time.Time) (control.CodexCard, []vm.AccountRoom) {
	none, left, resets := 0, 53, 2
	card := control.CodexCard{ID: "codex-switch:epoch:1", ResetsAt: now.Add(65 * time.Minute),
		Account:   control.CodexCardAccount{Label: app.CodexAccountRef("~/.codex"), Left: &none},
		Candidate: control.CodexCardAccount{Label: app.CodexAccountRef("~/.codex-2"), Left: &left}}
	return card, []vm.AccountRoom{
		{Provider: "claude", Dispatch: true, State: vm.RoomAvailable},
		{Provider: "codex", Label: "dev…@example.com", Plan: "Team", Dispatch: true, State: vm.RoomLimited, Used5h: 100, UsedWk: 60},
		{Provider: "codex", Account: "~/.codex-2", Label: "Codex 2", Plan: "Plus", State: vm.RoomAvailable, Used5h: 47, Reset5h: now.Add(2 * time.Hour), UsedWk: 40, ResetCredits: &resets},
		{Provider: "codex", Account: "~/.codex-3", Label: "Codex 3", State: vm.RoomLimited, Used5h: 100, UsedWk: -1, ReturnsAt: now.Add(26 * time.Hour)},
		{Provider: "codex", Account: "~/.codex-4", Label: "Codex 4", State: vm.RoomUnknown, Stale: true, Used5h: 10, UsedWk: 10},
		{Provider: "codex", Account: "~/.codex-5", Label: "Codex 5", State: vm.RoomUnknown, Used5h: -1, UsedWk: -1},
	}
}

func TestCodexAccountDecision(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	card, accounts := codexCardAt(now)
	d := CodexAccountDecision(card, accounts, now)
	if d.Summary != "Codex has no limit left on dev…@example.com. It resets 11:05 (in 1h05m)." {
		t.Error(d.Summary)
	}
	var got []string
	for _, l := range d.Lines {
		got = append(got, l.Label+": "+l.Text)
	}
	want := []string{
		"Codex 2 · Plus: has room now · 5h 47% used, resets 12:00 (in 2h) · weekly 40% used · 2 limit resets available",
		"Codex 3: limit reached, back Dec 2 12:00 (in 1d2h) · 5h 100% used",
		"Codex 4: unknown: the last reading is old",
		"Codex 5: unknown: no new reading yet",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("accounts:\n%s", strings.Join(got, "\n"))
	}
	if d.Actions[0] != (vm.Key{Key: "⏎/y", Label: "Switch to Codex 2"}) || d.Actions[1] != (vm.Key{Key: "n", Label: "Wait for reset"}) {
		t.Errorf("answers: %+v", d.Actions)
	}
	if words := strings.Join(append(got, d.Title, d.Summary, d.ChangedNote), "\n"); strings.Contains(words, "~/") || strings.Contains(words, "home:") {
		t.Errorf("a folder is shown:\n%s", words)
	}

	// Another account on offer is another question; new figures are not.
	other := card
	other.Candidate.Label = app.CodexAccountRef("~/.codex-3")
	if CodexAccountDecision(other, accounts, now).Revision == d.Revision {
		t.Error("another account kept the revision")
	}
	later := CodexAccountDecision(card, accounts, now.Add(time.Hour))
	if later.Revision != d.Revision || later.Title != d.Title || later.Actions[0] != d.Actions[0] || later.Summary == d.Summary {
		t.Errorf("an hour later: %+v", later)
	}

	// A model's own limit says so, and a missing reading invents nothing.
	card.Model = "example-model"
	if d := CodexAccountDecision(card, accounts, now); !strings.Contains(d.Summary, "no limit left for example-model on") || !strings.HasPrefix(d.Lines[0].Text, "53% left for example-model · ") {
		t.Errorf("model limit: %+v", d)
	}
	card.ResetsAt = time.Time{}
	if d := CodexAccountDecision(card, nil, now); len(d.Lines) != 0 || strings.Contains(d.Summary, "resets") || d.Actions[0].Label != "Switch to the other account" {
		t.Errorf("without readings: %+v", d)
	}
}

// The figures move under a key press; the answer names the painted question.
func TestCodexAccountCardKeepsItsQuestionWhileFiguresMove(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	card, accounts := codexCardAt(now)
	item := func(at time.Time) AttentionItem {
		d := CodexAccountDecision(card, accounts, at)
		d.Choices = []vm.Choice{{ID: "from-you.decide", Value: "allow", Key: d.Actions[0].Key, Label: d.Actions[0].Label},
			{ID: "from-you.decide", Value: "deny", Key: d.Actions[1].Key, Label: d.Actions[1].Label}}
		it, ok := AttentionDecision(d, func(string) (model.InboxItem, bool) { return model.InboxItem{}, false })
		if !ok {
			t.Fatal("no item")
		}
		return it
	}
	h := newAttentionHarness()
	if s := h.show(item(now)); !strings.Contains(s, "Switch to Codex 2") || !strings.Contains(s, "Wait for reset") {
		t.Fatal(s)
	}
	h.press("enter")
	if len(h.answers) != 0 {
		t.Fatal("Enter alone switched the account")
	}
	h.press("y")
	h.show(item(now.Add(time.Minute)))
	h.press("enter")
	if len(h.answers) != 1 || h.answers[0].Choice.Value != "allow" || h.answers[0].ID.Revision != item(now).Card.Revision {
		t.Fatalf("answers: %+v", h.answers)
	}
	h = newAttentionHarness()
	h.show(item(now))
	h.press("y")
	card.Candidate.Label = app.CodexAccountRef("~/.codex-3")
	h.show(item(now))
	h.press("enter")
	if len(h.answers) != 0 {
		t.Fatal("a question about one account answered for another")
	}
}
