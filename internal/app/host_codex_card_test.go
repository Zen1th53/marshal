package app

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/usage"
)

func (f *codexCardFixture) wireCard() control.CodexCard {
	f.t.Helper()
	card := f.CodexCard()
	if card == nil {
		f.t.Fatal("no card")
	}
	return *card
}

func TestCodexAccountRef(t *testing.T) {
	seen := map[control.Ref]string{}
	for _, label := range []string{"~/.codex", ".codex", "~/.codex-2", "~/.codex-…", "~/work/.codex", "codex home", `~/odd\name`, "~", "~/" + strings.Repeat("x", 5000)} {
		ref := CodexAccountRef(label)
		if !ref.Valid() || ref != CodexAccountRef(label) {
			t.Errorf("%.40q gives %.40q", label, ref)
		}
		if other, twice := seen[ref]; twice {
			t.Errorf("%.40q and %.40q have one reference", label, other)
		}
		seen[ref] = label
	}
}

// The most common user has one account: a used-up one is never a question.
// With more accounts there is one card for each exhaustion.
func TestCodexCardOnePerExhaustion(t *testing.T) {
	t.Run("one account", func(t *testing.T) {
		at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		on := true
		job := QuotaJob{Provider: "codex", Label: "~/.codex", Home: "/homes/a"}
		s := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{job}, CodexSwitchCards: &on, SetCodexHome: func(string) {}})
		s.now = func() time.Time { return at }
		s.publishQuota(0, job, usage.Quota{Known: true, AsOf: at, Label: job.Label, Plan: "Team",
			Windows: []usage.Window{{Label: "5h", LeftPercent: 0, ResetsAt: codexShortReset}}}, at)
		if card := s.CodexCard(); card != nil {
			t.Fatalf("one account: %+v", card)
		}
	})
	f := newCodexCardFixture(t)
	f.read(1, 53, 60, 90)
	f.read(0, 0, 40, 90)
	first := f.wireCard()
	if first.Account.Label != CodexAccountRef("~/.codex") || first.Candidate.Label != CodexAccountRef("~/.codex-5") ||
		*first.Account.Left != 0 || *first.Candidate.Left != 53 || first.Candidate.Plan != "Team" || !first.ResetsAt.Equal(codexShortReset) {
		t.Fatalf("card = %+v", first)
	}
	for left := 52.0; left > 40; left-- {
		f.at = f.at.Add(time.Minute)
		f.read(1, left, 60, 90)
		f.read(0, 0, 40, 90)
		if card := f.wireCard(); card.ID != first.ID || card.Candidate.Label != first.Candidate.Label || *card.Candidate.Left != int(left) {
			t.Fatalf("at %v%%: %+v", left, card)
		}
	}
	if len(f.set) != 0 {
		t.Fatalf("Marshal switched by itself: %v", f.set)
	}
}

// Two surfaces show the card. The first answer counts and closes both.
func TestCodexCardAnswerFromEitherSurfaceClosesBoth(t *testing.T) {
	for _, choice := range []control.CodexCardChoice{control.CodexCardSwitch, control.CodexCardWait} {
		t.Run(string(choice), func(t *testing.T) {
			h, owner := sessionOperationHost(t)
			f := newCodexCardFixture(t)
			h.runtime.pollingService.Store(f.PollingService)
			f.read(1, 53, 60, 90)
			f.read(0, 0, 40, 90)
			state, err := h.runtime.OperatorCodexAccount()
			if err != nil || state.Card == nil {
				t.Fatalf("a terminal reads %+v, %v", state.Card, err)
			}
			shown := *state.Card
			answer := func(id, card, candidate control.Ref, choice control.CodexCardChoice) error {
				_, err := h.SessionOperation(owner, control.SessionCommand{RequestID: string(id), ProjectID: h.runtime.ProjectIdentity(),
					Operation: control.AnswerCodexCard{Card: card, Candidate: candidate, Choice: choice}})
				return err
			}
			for id, err := range map[string]error{
				"another card":    answer("r1", "codex-switch:other:1", shown.Candidate.Label, control.CodexCardSwitch),
				"another account": answer("r2", shown.ID, shown.Account.Label, control.CodexCardSwitch),
			} {
				if !errors.Is(err, model.ErrConflict) || f.CodexCard() == nil || len(f.set) != 0 {
					t.Fatalf("%s: %v, switched %v", id, err, f.set)
				}
			}
			if err := answer("terminal", shown.ID, shown.Candidate.Label, choice); err != nil {
				t.Fatal(err)
			}
			state, _ = h.runtime.OperatorCodexAccount()
			if f.CodexCard() != nil || state.Card != nil {
				t.Fatal("the card is still open on one surface")
			}
			want := 0
			if choice == control.CodexCardSwitch {
				want = 1
			}
			// The other surface, a moment later, and the first request again.
			if err := f.AnswerCodexCard(control.AnswerCodexCard{Card: shown.ID, Candidate: shown.Candidate.Label, Choice: control.CodexCardSwitch}); !errors.Is(err, model.ErrConflict) || !errors.Is(err, ErrCodexSwitchStale) {
				t.Fatalf("the second answer: %v", err)
			}
			if err := answer("terminal", shown.ID, shown.Candidate.Label, choice); err != nil || len(f.set) != want {
				t.Fatalf("the same request again: %v, switched %v", err, f.set)
			}
		})
	}
}

func TestCodexCardShowsNoFolderOrAddress(t *testing.T) {
	f := newCodexCardFixture(t)
	f.jobs[1].Label, f.quotaJobs[1].Label = "~/.codex-…", "~/.codex-…"
	f.read(1, 53, 60, 90)
	f.read(0, 0, 40, 90)
	card := f.wireCard()
	data, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	wrong := f.AnswerCodexCard(control.AnswerCodexCard{Card: "x", Candidate: card.Candidate.Label, Choice: control.CodexCardWait})
	for _, leak := range []string{"/homes", "~", "@"} {
		if strings.Contains(string(data)+wrong.Error(), leak) {
			t.Fatalf("%q in %s, %v", leak, data, wrong)
		}
	}
	for _, ref := range []control.Ref{card.ID, card.Account.Label, card.Candidate.Label} {
		if !ref.Valid() {
			t.Fatalf("%q cannot be sent", ref)
		}
	}
	// As part of a host reply nothing of it is changed or refused.
	h, _ := sessionOperationHost(t)
	c := control.SessionCommand{RequestID: "r", ProjectID: h.runtime.ProjectIdentity(), Session: "chat", Operation: control.ReadFacts{}}
	reply, err := h.finishSessionReply(c, control.SessionReply{Facts: &control.SessionFacts{Signals: control.HostSignals{CodexCard: &card}}})
	if err != nil || reply.Facts.Signals.CodexCard.Candidate.Label != card.Candidate.Label || reply.Facts.Signals.CodexCard.ID != card.ID {
		t.Fatalf("%+v, %v", reply.Facts, err)
	}
	if err := f.AnswerCodexCard(control.AnswerCodexCard{Card: card.ID, Candidate: card.Candidate.Label, Choice: "maybe"}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("an unknown answer: %v", err)
	}
}

// Only the default edition asks. The governed one shows no card and has
// nothing to answer.
func TestCodexCardRespectsEdition(t *testing.T) {
	f := newCodexCardFixture(t)
	f.codexSwitchCards = codexHomeSwitchCards
	f.read(1, 53, 60, 90)
	f.read(0, 0, 40, 90)
	if got := f.CodexCard() != nil; got != codexHomeSwitchCards {
		t.Fatalf("card shown: %t", got)
	}
	if !codexHomeSwitchCards {
		if err := f.AnswerCodexCard(control.AnswerCodexCard{Card: "c", Candidate: "b", Choice: control.CodexCardSwitch}); !errors.Is(err, model.ErrConflict) || len(f.set) != 0 {
			t.Fatalf("%v, switched %v", err, f.set)
		}
	}
	var none *PollingService
	if err := none.AnswerCodexCard(control.AnswerCodexCard{Card: "c", Candidate: "b", Choice: control.CodexCardWait}); none.CodexCard() != nil || !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("without limits: %v", err)
	}
}
