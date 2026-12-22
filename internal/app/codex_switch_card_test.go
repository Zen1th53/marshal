package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

// codexCardFixture is codexHomeService with the owner's card on and a clock
// the test moves.
type codexCardFixture struct {
	*PollingService
	t    *testing.T
	jobs []QuotaJob
	set  []string
	at   time.Time
}

func newCodexCardFixture(t *testing.T) *codexCardFixture {
	t.Helper()
	// Dispatch holds are kept per CODEX_HOME; none may leak between tests.
	providerHealth.Reset()
	t.Cleanup(providerHealth.Reset)
	t.Setenv("CODEX_HOME", "/homes/a")
	f := &codexCardFixture{t: t, at: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	f.PollingService, f.jobs = codexHomeService(t, true, &f.set)
	f.now = func() time.Time { return f.at }
	return f
}

// read publishes a paid reading of home i: main is the percent left of its
// 5-hour and weekly windows, spark that of the spark model's own window.
func (f *codexCardFixture) read(i int, short, week, spark float64) {
	f.t.Helper()
	f.publish(i, usage.Quota{Known: true, AsOf: f.at, Label: f.jobs[i].Label, Plan: "Team", Windows: []usage.Window{
		{Label: "5h", LeftPercent: short, ResetsAt: codexShortReset},
		{Label: "wk", LeftPercent: week, ResetsAt: codexWeekReset},
		{Label: "5h", LimitID: "spark", LimitModel: codexSpark, LeftPercent: spark, ResetsAt: codexShortReset},
	}})
}

func (f *codexCardFixture) publish(i int, q usage.Quota) { f.publishQuota(i, f.jobs[i], q, f.at) }

func (f *codexCardFixture) card() CodexSwitchCard {
	f.t.Helper()
	card, ok := f.CodexSwitchCard()
	if !ok {
		f.t.Fatal("no card")
	}
	return card
}

func (f *codexCardFixture) noCard(when string) {
	f.t.Helper()
	if card, ok := f.CodexSwitchCard(); ok {
		f.t.Fatalf("%s: card = %+v", when, card)
	}
}

const (
	codexMain  = "gpt-6.2-sol"
	codexOther = "gpt-6.2-terra"
	codexSpark = "gpt-5.3-codex-spark"
)

var (
	codexShortReset = time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	codexWeekReset  = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
)

// A spent home is never left without an answer. The owner gets one card with
// both homes by label, the reset and the room, and one Activity line that
// names the command, however many readings, tasks and models ask.
func TestCodexSwitchCardAsksOncePerExhaustion(t *testing.T) {
	f := newCodexCardFixture(t)
	f.read(1, 53, 60, 90)
	f.read(0, 40, 40, 90)
	f.noCard("the home in use has room")
	f.read(0, 0, 40, 90)

	card := f.card()
	want := CodexSwitchCard{ID: card.ID, OpenedAt: f.at, ResetsAt: codexShortReset,
		Account:   CodexSwitchAccount{Label: "~/.codex", Plan: "Team"},
		Candidate: CodexSwitchAccount{Label: "~/.codex-5", Plan: "Team", Left: 53}}
	if card != want || card.ID == "" {
		t.Fatalf("card = %+v, want %+v", card, want)
	}
	for range 20 {
		f.at = f.at.Add(time.Minute)
		f.SwitchCodexHomeForModel(codexMain, f.at)
		f.SwitchCodexHomeForModel(codexOther, f.at)
		// Work on a model with room of its own neither closes nor repeats it.
		f.SwitchCodexHomeForModel(codexSpark, f.at)
		f.read(0, 0, 40, 90)
		if got := f.card(); got.ID != card.ID {
			t.Fatalf("a second card for one exhaustion: %+v", got)
		}
	}
	if len(f.set) != 0 || f.CodexHomeLabel() != "~/.codex" {
		t.Fatalf("switched without an answer: %q", f.set)
	}
	notes := f.CodexHomeNotes()
	if len(notes) != 1 {
		t.Fatalf("Activity lines = %q, want one", notes)
	}
	for _, part := range []string{"~/.codex has no limit left", "resets 14:00", "~/.codex-5 has 53% left", "/marshal settings codex-home ~/.codex-5"} {
		if !strings.Contains(notes[0], part) {
			t.Fatalf("Activity line lacks %q: %s", part, notes[0])
		}
	}
	if strings.Contains(notes[0], "/homes/") || strings.Contains(card.ID, "/homes/") {
		t.Fatalf("a home's path is shown: %q %q", notes[0], card.ID)
	}
	// A terminal attached to a control centre reads the same line there.
	if state := f.operatorCodexStateLocked(); state.LastSwitch.Text != notes[0] {
		t.Fatalf("detached terminals read %q", state.LastSwitch.Text)
	}
}

// With both windows spent the account is usable only after the later reset,
// and one percent is not room to dispatch.
func TestCodexSwitchCardShowsWhenEverySpentWindowHasReset(t *testing.T) {
	f := newCodexCardFixture(t)
	f.read(1, 53, 60, 90)
	f.read(0, 0, 1, 90)
	if got := f.card().ResetsAt; !got.Equal(codexWeekReset) {
		t.Fatalf("reset = %s, want the weekly one %s", got, codexWeekReset)
	}
}

// A longer window that runs out while the card is open is a new question: the
// owner who agreed to the short wait has not agreed to the long one.
func TestCodexSwitchCardAsksAgainWhenTheResetMovesLater(t *testing.T) {
	f := newCodexCardFixture(t)
	f.read(1, 53, 60, 90)
	f.read(0, 0, 40, 90)
	first := f.card()
	f.at = f.at.Add(time.Minute)
	f.read(0, 0, 1, 90)
	second := f.card()
	if second.ID == first.ID || !second.ResetsAt.Equal(codexWeekReset) {
		t.Fatalf("card = %+v, want a new one to %s", second, codexWeekReset)
	}
	if notes := f.CodexHomeNotes(); len(notes) != 2 || !strings.Contains(notes[1], "resets Dec 4 09:00") {
		t.Fatalf("Activity lines = %q", notes)
	}
	if _, err := f.AnswerCodexSwitch(first.ID, first.Candidate.Label, CodexSwitchWait); !errors.Is(err, ErrCodexSwitchStale) {
		t.Fatalf("the answer to the shorter wait was taken: %v", err)
	}
	if got := f.card(); got.ID != second.ID {
		t.Fatalf("the refused answer closed the card: %+v", got)
	}
	if _, err := f.AnswerCodexSwitch(second.ID, second.Candidate.Label, CodexSwitchWait); err != nil {
		t.Fatal(err)
	}
	f.noCard("waiting for the weekly reset")
}

// The labels on the card are the masked ones, also for a home named after an
// account.
func TestCodexSwitchCardMasksAccounts(t *testing.T) {
	home := isolateCodexHomes(t)
	now := time.Now()
	writeFakeCodexHome(t, filepath.Join(home, ".codex"), "first@example.com", "team", 0, now)
	writeFakeCodexHome(t, filepath.Join(home, ".codex-second@example.com"), "second@example.com", "team", 53, now)
	var jobs []QuotaJob
	for _, job := range providerQuotaJobsIn(t.TempDir(), home) {
		if job.Provider == "codex" {
			jobs = append(jobs, job)
		}
	}
	on := true
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: jobs, CodexSwitchCards: &on, SetCodexHome: func(string) {}})
	for i, job := range jobs {
		service.publishQuota(i, job, job.Read(t.Context(), now), now)
	}
	card, ok := service.CodexSwitchCard()
	if !ok || card.Account.Label != "~/.codex" || card.Candidate.Label != "~/.codex-…" {
		t.Fatalf("card = %+v, %v", card, ok)
	}
	shown := strings.Join(append(service.CodexHomeNotes(), card.ID, card.Account.Label, card.Candidate.Label), "\n")
	for _, leak := range []string{"@", home} {
		if strings.Contains(shown, leak) {
			t.Fatalf("the card shows %q: %s", leak, shown)
		}
	}
}

// Switch uses the candidate for what starts from now on. A worker already
// started keeps its home, and the same spent home is not asked about again.
func TestCodexSwitchCardSwitchAppliesToNewWorkOnly(t *testing.T) {
	f := newCodexCardFixture(t)
	f.setCodexHome = setProcessCodexHome
	homeOf := func() string {
		dir, err := providerspec.Must("codex").StateDirIn(nil, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	f.read(1, 53, 60, 90)
	f.read(0, 0, 40, 90)
	// What a launch gives its worker, as dispatch does.
	running := workerenv.WithCodexHome(t.Context(), homeOf())
	card := f.card()
	if homeOf() != "/homes/a" {
		t.Fatal("new work left the home in use before the answer")
	}
	label, err := f.AnswerCodexSwitch(card.ID, card.Candidate.Label, CodexSwitchHome)
	if err != nil || label != "~/.codex-5" || homeOf() != "/homes/b" {
		t.Fatalf("switch = %q, %v; new work uses %s", label, err, homeOf())
	}
	if got := workerenv.WorkerGetenv(running)("CODEX_HOME"); got != "/homes/a" {
		t.Fatalf("the running worker's home changed to %s", got)
	}
	f.noCard("answered")
	if _, err := f.AnswerCodexSwitch(card.ID, card.Candidate.Label, CodexSwitchHome); !errors.Is(err, ErrCodexSwitchStale) {
		t.Fatalf("a second click: %v", err)
	}
	f.read(0, 0, 40, 90)
	f.noCard("the other home has room")
	// Going back to the spent home by hand is an answer too.
	if _, err := f.UseCodexHome("~/.codex"); err != nil {
		t.Fatal(err)
	}
	f.SwitchCodexHomeForModel(codexMain, f.at)
	f.noCard("the owner went back to the spent home")
	if notes := f.CodexHomeNotes(); len(notes) != 2 || !strings.Contains(notes[1], "now uses ~/.codex-5") {
		t.Fatalf("Activity lines = %q", notes)
	}
}

// Wait keeps the home and stays silent until the reset shown. A limit still
// spent after it is a new exhaustion.
func TestCodexSwitchCardWaitHoldsUntilTheShownReset(t *testing.T) {
	f := newCodexCardFixture(t)
	f.read(1, 53, 60, 90)
	f.read(0, 0, 40, 90)
	first := f.card()
	if label, err := f.AnswerCodexSwitch(first.ID, first.Candidate.Label, CodexSwitchWait); err != nil || label != "~/.codex" {
		t.Fatalf("wait = %q, %v", label, err)
	}
	f.CodexHomeNotes()
	for f.at = f.at.Add(time.Minute); f.at.Before(codexShortReset); f.at = f.at.Add(30 * time.Minute) {
		f.read(0, 0, 40, 90)
		f.SwitchCodexHomeForModel(codexMain, f.at)
		f.noCard("waiting")
	}
	if notes := f.CodexHomeNotes(); len(notes) != 0 || len(f.set) != 0 {
		t.Fatalf("while waiting: lines %q, homes %q", notes, f.set)
	}
	// The weekly window ran out meanwhile.
	f.at = codexShortReset.Add(time.Minute)
	f.read(1, 53, 60, 90)
	f.read(0, 100, 0, 90)
	second := f.card()
	if second.ID == first.ID || !second.ResetsAt.Equal(codexWeekReset) {
		t.Fatalf("after the reset: %+v, want a new card to %s", second, codexWeekReset)
	}
}

// An answer counts only for the card as it was shown.
func TestCodexSwitchCardRefusesAnswersToAnotherCard(t *testing.T) {
	f := newCodexCardFixture(t)
	if _, err := f.AnswerCodexSwitch("", "", CodexSwitchWait); !errors.Is(err, ErrCodexSwitchStale) {
		t.Fatalf("no card: %v", err)
	}
	f.read(1, 53, 60, 90)
	f.read(0, 0, 40, 90)
	card := f.card()
	for name, c := range map[string]struct {
		id, candidate string
		choice        CodexSwitchChoice
		want          error
	}{
		"other card":      {"codex-switch:x:1", card.Candidate.Label, CodexSwitchHome, ErrCodexSwitchStale},
		"other candidate": {card.ID, "~/.codex-9", CodexSwitchHome, ErrCodexSwitchStale},
		"unknown answer":  {card.ID, card.Candidate.Label, "later", model.ErrInvalid},
	} {
		if _, err := f.AnswerCodexSwitch(c.id, c.candidate, c.choice); !errors.Is(err, c.want) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// The candidate ran out between the paint and the click.
	f.read(1, 0, 60, 90)
	if _, err := f.AnswerCodexSwitch(card.ID, card.Candidate.Label, CodexSwitchHome); !errors.Is(err, ErrCodexSwitchStale) {
		t.Fatalf("spent candidate: %v", err)
	}
	if len(f.set) != 0 {
		t.Fatalf("a refused answer switched: %q", f.set)
	}
	// It has room again: the same question, not a new one.
	f.read(1, 30, 60, 90)
	if again := f.card(); again.ID != card.ID || again.Candidate.Left != 30 {
		t.Fatalf("reopened = %+v, want %s", again, card.ID)
	}
	f.read(0, 80, 40, 90)
	f.noCard("the home in use has room again")
}

// "Old must not break": a project with a saved codex-home starts on it and,
// when it runs out, keeps it. Neither answer rewrites what the owner saved.
func TestCodexSwitchCardKeepsTheSavedCodexHome(t *testing.T) {
	for _, choice := range []CodexSwitchChoice{CodexSwitchWait, CodexSwitchHome} {
		t.Run(string(choice), func(t *testing.T) {
			home := isolateCodexHomes(t)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			t.Setenv("CODEX_HOME", "")
			now := time.Now()
			writeFakeCodexHome(t, filepath.Join(home, ".codex"), "first@example.com", "team", 53, now)
			writeFakeCodexHome(t, filepath.Join(home, ".codex-5"), "five@example.com", "team", 0, now)
			path, err := settingscatalog.PreferencesPath()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := settingscatalog.ApplyListedCodexHome(path, "~/.codex-5", "owner", 0, []string{"~/.codex", "~/.codex-5"}); err != nil {
				t.Fatal(err)
			}
			saved, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			on := true
			service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: providerQuotaJobs(t.TempDir()), CodexSwitchCards: &on})
			for i, job := range service.quotaJobs {
				if job.Provider == "codex" {
					service.publishQuota(i, job, job.Read(t.Context(), now), now)
				}
			}
			card, ok := service.CodexSwitchCard()
			if !ok || card.Account.Label != "~/.codex-5" || service.CodexHomeLabel() != "~/.codex-5" {
				t.Fatalf("card = %+v, %v; in use %s", card, ok, service.CodexHomeLabel())
			}
			if _, err := service.AnswerCodexSwitch(card.ID, card.Candidate.Label, choice); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != string(saved) || settingscatalog.UserCodexHome() != "~/.codex-5" {
				t.Fatalf("the saved choice changed: %v\n%s", err, after)
			}
		})
	}
}
