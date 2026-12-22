package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// codexAccounts attaches w to its own reading of two Codex accounts, the one
// in use without any limit left. switched is what it was told to use.
func codexAccounts(t *testing.T, w *Workspace, asks bool, homes ...string) (s *app.PollingService, switched func() []string) {
	t.Helper()
	w.crashAsk.once.Do(func() {})
	w.v2m.running = true
	t.Setenv("CODEX_HOME", "/homes/0")
	reset := time.Now().Add(65 * time.Minute)
	var jobs []app.QuotaJob
	for i, label := range homes {
		job := app.QuotaJob{Provider: "codex", Label: label, Home: fmt.Sprintf("/homes/%d", i)}
		if i > 0 {
			job.Account = label
		}
		left := float64(min(i, 1) * 53)
		job.Read = func(_ context.Context, now time.Time) usage.Quota {
			return usage.Quota{Provider: "codex", Known: true, AsOf: now, ReadAt: now, Label: label, Plan: "Team",
				Windows: []usage.Window{{Label: "5h", LeftPercent: left, ResetsAt: reset}}}
		}
		jobs = append(jobs, job)
	}
	uses := make(chan string, 8)
	s = app.NewPollingServiceWithOptions(app.PollingOptions{QuotaJobs: jobs, CodexSwitchCards: &asks, SetCodexHome: func(dir string) { uses <- dir }})
	s.Start(t.Context())
	t.Cleanup(s.Stop)
	waitForCrashReport(t, "the readings", func() bool {
		known := 0
		for _, q := range s.Quotas() {
			if q.Known {
				known++
			}
		}
		return known == len(homes)
	})
	w.SetPollingService(s)
	w.storeUsage(s.Quotas())
	return s, func() []string {
		var out []string
		for len(uses) > 0 {
			out = append(out, <-uses)
		}
		return out
	}
}

func codexCardText(w *Workspace) string {
	d, ok := w.codexAccountDecision(time.Now())
	if !ok {
		return ""
	}
	return fmt.Sprint(d.card)
}

func TestCodexAccountCardIsAskedOnlyWithAnotherAccount(t *testing.T) {
	for _, c := range []struct {
		name  string
		asks  bool
		homes []string
		want  bool
	}{
		{"one account", true, []string{"~/.codex"}, false},
		{"two accounts", true, []string{"~/.codex", "~/.codex-2"}, true},
		{"an edition that does not ask", false, []string{"~/.codex", "~/.codex-2"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := quitTestWorkspace(t)
			defer w.Close()
			codexAccounts(t, w, c.asks, c.homes...)
			a := consoleAttention{w: w}
			s := attentionPaint(&a, true)
			if got := strings.Contains(s, "Switch the Codex account?"); got != c.want {
				t.Fatalf("asked %t:\n%s", got, s)
			}
			text := codexCardText(w)
			if c.want && (!strings.Contains(s, "y enter Switch to Codex 2") || !strings.Contains(s, "n enter Wait for reset") ||
				!strings.Contains(text, "has room now · 5h 47% used, resets ") || strings.Contains(s+text, "~/")) {
				t.Fatalf("%s\n%s", s, text)
			}
			b := vm.Board{Now: time.Now()}
			w.collectV2CardsFrom(&b, w.flowInputs())
			if got := b.Decision != nil && b.Decision.Kind == decisionCodexAccount; got != c.want {
				t.Fatalf("the Web's card: %+v", b.Decision)
			}
		})
	}
}

// Enter alone is not an answer; y then Enter is. The Web, which showed the
// same card, is then told that it is closed.
func TestCodexAccountAnswerInTheTerminalClosesTheWeb(t *testing.T) {
	for _, c := range []struct {
		key  rune
		uses int
	}{{'y', 1}, {'n', 0}} {
		t.Run(string(c.key), func(t *testing.T) {
			w := quitTestWorkspace(t)
			defer w.Close()
			s, switched := codexAccounts(t, w, true, "~/.codex", "~/.codex-2")
			d, _ := w.codexAccountDecision(time.Now())
			page := webboard.FromBoard(vm.Board{Decision: w.boardDecisionCard(d, nil)})
			a := consoleAttention{w: w}
			attentionPaint(&a, true)
			enter := KeyEvent{Type: KeyEnter}
			attentionPress(&a, enter)
			if s.CodexCard() == nil || len(switched()) != 0 {
				t.Fatal("Enter alone answered")
			}
			attentionPress(&a, runeKey(c.key))
			attentionPress(&a, enter)
			if got := switched(); s.CodexCard() != nil || len(got) != c.uses {
				t.Fatalf("after %c: card %+v, used %v", c.key, s.CodexCard(), got)
			}
			if text := attentionPaint(&a, true); strings.Contains(text, "Switch the Codex account?") {
				t.Fatal(text)
			}
			if res := w.webDecide(page, webboard.Action{Choice: fromYouChoice, Value: "allow", Revision: page.Decision.Revision}); res.Status == "done" || len(switched()) != 0 {
				t.Fatalf("a late click: %+v", res)
			}
		})
	}
}

func TestCodexAccountAnswerFromTheWebClosesTheTerminal(t *testing.T) {
	w := quitTestWorkspace(t)
	defer w.Close()
	s, switched := codexAccounts(t, w, true, "~/.codex", "~/.codex-2")
	a := consoleAttention{w: w}
	attentionPaint(&a, true)
	attentionPress(&a, runeKey('y'))
	b := vm.Board{Now: time.Now()}
	w.collectV2CardsFrom(&b, w.flowInputs())
	page := webboard.FromBoard(b)
	if res := w.webDecide(page, webboard.Action{Choice: fromYouChoice, Value: "deny", Revision: "codex-account:other"}); res.Status != "stale" || s.CodexCard() == nil {
		t.Fatalf("an answer to another card: %+v", res)
	}
	if res := w.webDecide(page, webboard.Action{Choice: fromYouChoice, Value: "deny", Revision: page.Decision.Revision}); res.Status != "done" || !strings.Contains(res.Text, "waits for its reset") {
		t.Fatalf("wait = %+v", res)
	}
	a.handle(KeyEvent{Type: KeyEnter}, true, false)
	if s.CodexCard() != nil || len(switched()) != 0 || strings.Contains(attentionPaint(&a, true), "Switch the Codex account?") {
		t.Fatal("the terminal still asks, or its key switched")
	}
}

// A used-up account is often the reason for the pause, so the pause does not
// hide the question.
func TestCodexAccountCardShowsWhileTheRunIsPaused(t *testing.T) {
	w, _ := dvPausedWorkspace(t)
	codexAccounts(t, w, true, "~/.codex", "~/.codex-2")
	if _, paused := w.v2PauseNow(time.Now()); !paused {
		t.Fatal("the run is not paused")
	}
	for _, it := range w.attentionQueue().items {
		if it.Card.Kind == decisionCodexAccount {
			return
		}
	}
	t.Fatal("the pause hides the question")
}

// Ordinary typing on the Board, at any speed, answers nothing.
func TestTypedSentencesNeverAnswerTheCodexAccountCard(t *testing.T) {
	for _, sp := range holeSpeeds {
		for _, text := range holeSentences {
			t.Run(sp.name+"/"+strings.TrimSpace(text), func(t *testing.T) {
				recordActions(t)
				w := typingWorkspace(t)
				defer w.Close()
				s, switched := codexAccounts(t, w, true, "~/.codex", "~/.codex-2")
				c := newTypingClock(t)
				c.advance(c.now.Add(5 * time.Second))
				typeTimed(w, c, text, sp.first, sp.rest)
				if got := switched(); len(got) != 0 || s.CodexCard() == nil {
					t.Fatalf("typing %q answered: card %+v, used %v", text, s.CodexCard(), got)
				}
			})
		}
	}
}

// codexHostStub is the host of an attached terminal.
type codexHostStub struct {
	state   app.OperatorCodexState
	err     error
	answers []control.SessionCommand
	reply   error
}

func (h *codexHostStub) OperatorCodexAccount(context.Context, string) (app.OperatorCodexState, error) {
	return h.state, h.err
}

func (h *codexHostStub) SessionOperation(_ context.Context, c control.SessionCommand) (control.SessionReply, error) {
	h.answers = append(h.answers, c)
	h.state.Card = nil
	return control.SessionReply{}, h.reply
}

func TestCodexAccountCardInAnAttachedTerminal(t *testing.T) {
	left, none := 53, 0
	now := time.Now()
	attached := func(t *testing.T) (*Workspace, *codexHostStub) {
		t.Setenv("CODEX_HOME", "")
		w := quitTestWorkspace(t)
		t.Cleanup(w.Close)
		quota := func(account, label string, left float64) usage.Quota {
			return usage.Quota{Provider: "codex", Known: true, AsOf: now, ReadAt: now, Account: account, Label: label,
				Windows: []usage.Window{{Label: "5h", LeftPercent: left, ResetsAt: now.Add(time.Hour)}}}
		}
		h := &codexHostStub{state: app.OperatorCodexState{Home: "/homes/0", Label: "~/.codex",
			Quotas: []usage.Quota{quota("", "~/.codex", 0), quota("~/.codex-2", "~/.codex-2", 53)},
			Card: &control.CodexCard{ID: "codex-switch:epoch:1", ResetsAt: now.Add(time.Hour),
				Account:   control.CodexCardAccount{Label: app.CodexAccountRef("~/.codex"), Left: &none},
				Candidate: control.CodexCardAccount{Label: app.CodexAccountRef("~/.codex-2"), Left: &left}}}}
		w.hostCodexAccount = h
		if _, err := w.readHostCodexAccount(t.Context(), ""); err != nil {
			t.Fatal(err)
		}
		return w, h
	}

	w, h := attached(t)
	d, ok := w.codexAccountDecision(now)
	if !ok || d.card.Actions[0].Label != "Switch to Codex 2" {
		t.Fatalf("card = %+v", d.card)
	}
	if text, err := w.decideFromYou(t.Context(), d, true, ""); err != nil || !strings.Contains(text, "from now on") {
		t.Fatalf("%q %v", text, err)
	}
	want := control.AnswerCodexCard{Card: "codex-switch:epoch:1", Candidate: app.CodexAccountRef("~/.codex-2"), Choice: control.CodexCardSwitch}
	if len(h.answers) != 1 || h.answers[0].Operation != want || h.answers[0].Validate() != nil {
		t.Fatalf("sent %+v", h.answers)
	}
	if _, ok := w.codexAccountDecision(now); ok {
		t.Fatal("the answered card is still shown")
	}
	if _, err := w.decideFromYou(t.Context(), d, true, ""); !errors.Is(err, app.ErrCodexSwitchStale) || len(h.answers) != 1 {
		t.Fatalf("a second answer: %v, %d sent", err, len(h.answers))
	}

	// Another terminal was first.
	w, h = attached(t)
	h.reply = fmt.Errorf("%w: closed", model.ErrConflict)
	d, _ = w.codexAccountDecision(now)
	if text, err := w.decideFromYou(t.Context(), d, false, ""); text != "" || !errors.Is(err, app.ErrCodexSwitchStale) {
		t.Fatalf("%q %v", text, err)
	}
	if _, ok := w.codexAccountDecision(now); ok {
		t.Fatal("the closed card is still shown")
	}

	// A host that is gone has no question that could be answered.
	w, h = attached(t)
	h.err = errors.New("no host")
	_, _ = w.readHostCodexAccount(t.Context(), "")
	if _, ok := w.codexAccountDecision(now); ok {
		t.Fatal("the card of a lost host is still shown")
	}
}
