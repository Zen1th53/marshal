package app

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func setPhase(l *hostLifetime, phase HostPhase) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.phase, l.seen = phase, l.activity
}

// Work that begins while an idle host ends keeps the host, and what was saved
// for the next host goes out in this one.
func TestIdleHostServesAgainWhenWorkBegins(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", allAbilities)
	setPhase(h.life, HostDraining)
	chat.say("one")
	chat.receivedAre()
	if h.life.leaveIdle(false) || h.life.draining() {
		t.Fatal("the host still ends")
	}
	chat.received("one")
}

// An order to end stands, whoever joins.
func TestOrderedEndStands(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	setPhase(h.life, HostDraining) // the host had begun to end by itself
	if err := h.Drain(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.life.join("late"); err != nil {
		t.Fatal(err)
	}
	if h.life.leaveIdle(false) || !h.life.draining() {
		t.Error("the host serves again although it was told to end")
	}
	if !h.life.leaveIdle(true) {
		t.Error("the host stays although it was told to end")
	}
}

// A journal that fails while the provider is started again is no attempt: the
// saved message goes out without another word of the owner.
func TestFailedJournalKeepsTheOwnersRequest(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Resume: true})
	chat.say("one")
	chat.received("one")
	chat.driver.Finish()
	chat.idle()
	chat.driver.script.Fail(sessiontest.StepOutput, sessiontest.Crash)
	chat.driver.Say("lost")
	chat.until("the process ends", func() bool { return !chat.State().Running })

	broken := openOutboxJournal(t, filepath.Join(t.TempDir(), hostlog.FileName), 0)
	_ = broken.Close()
	s := h.Sessions()
	swap := func(to *hostlog.Store) (was *hostlog.Store) {
		s.mu.Lock()
		defer s.mu.Unlock()
		was, s.journal = s.journal, to
		return was
	}
	working := swap(broken)
	defer swap(working)
	chat.say("two")
	chat.until("the failure is known", func() bool { return chat.State().Trouble != "" })
	chat.receivedAre("one")
	swap(working)
	chat.received("two")
	if starts := chat.driver.script.Launches(); len(starts) != 2 {
		t.Errorf("starts: %q", starts)
	}
}

// Opening the project closes a check that the last Marshal could not finish.
func TestOwnerCheckOfTheLastMarshalIsClosedAtStart(t *testing.T) {
	r := runtimeForPlan(t)
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.Dispatching,
		Tasks: []marshal.Task{{PlanTaskID: "a", State: marshal.HandedIn, OwnerCheckCommand: "true", OwnerCheckState: marshal.OwnerCheckRunning}}}
	if _, err := r.store.SetMarshalRun(t.Context(), r.ProjectID(), "run", run, 0); err != nil {
		t.Fatal(err)
	}
	root := r.ProjectRoot()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Marshal().RecoverPendingOperations(t.Context()); err != nil {
		t.Fatal(err)
	}
	after, err := r.Marshal().Snapshot(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	if task := after.Tasks[0]; task.OwnerCheckState != marshal.OwnerCheckNotRun || !strings.Contains(task.OwnerCheckLine, "restart") {
		t.Errorf("the check is %q: %q", task.OwnerCheckState, task.OwnerCheckLine)
	}
}

// One damaged entry of the history does not take the Settings away, and no value
// is said to be Marshal's.
func TestSettingsStayReadableWithADamagedHistory(t *testing.T) {
	p := newDecidedSettings(t)
	db, err := sql.Open("sqlite", p.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO audit_events(event_id,event_type,project_id,aggregate_revision,timestamp,data_json)
		VALUES('synthetic','marshal.settings.changed','decided',1,'2026-01-02T03:04:05Z','{"key":7}')`); err != nil {
		t.Fatal(err)
	}
	if source := p.row("rework-limit").Source; !strings.Contains(source, "it is not known who set this value") {
		t.Errorf("the row says %q", source)
	}
	if _, err := UndoAutomaticSetting(t.Context(), p.st, "decided", "owner", "synthetic", 0); err == nil {
		t.Error("a change was undone although the history cannot be read")
	}
}

// A No without words, or one that Marshal's rules gave, tells the agent nothing
// that the owner did not write.
func TestMarshalsWordsWithANoAreNotTheOwners(t *testing.T) {
	caps := allAbilities
	caps.NoWithoutWords = true
	for message, wrote := range map[string]string{
		"":                          "",
		chattransport.DeniedInInbox: "",
		marshal.RootCommandRefusal:  "",
		chattransport.RefusedByMarshal + "outside the project":                             "",
		chattransport.DeniedInInbox + chattransport.DeniedReason + "Use the other folder.": "Use the other folder.",
	} {
		chat, fake := startHosted(t, caps)
		chat.say("one")
		chat.received("one")
		answer := fake.Ask("call")
		if err := chat.Decide(chat.host.owner, HostAnswer{ID: chat.ask().Decision.ID, Message: message}); err != nil {
			t.Fatal(err)
		}
		<-answer
		if says := note(chat.facts(), "words-with-a-no"); (says != "") != (wrote != "") {
			t.Errorf("%q: the note is %q", message, says)
		}
		fake.Finish()
		chat.idle()
		chat.say("two")
		chat.received("two")
		two := chat.driver.script.Received()[1].Text
		if wrote == "" && two != "text of two" || wrote != "" && !strings.Contains(two, "wrote: "+wrote+"\n") {
			t.Errorf("%q: the next message is %q", message, two)
		}
		fake.Finish()
		chat.idle()
	}
}

// What the owner writes with a No reaches an agent whose protocol has no place
// for it: once, with the next message, and the journal keeps that as written.
func TestWordsWithANoGoWithTheNextMessage(t *testing.T) {
	caps := allAbilities
	caps.NoWithoutWords = true
	chat, fake := startHosted(t, caps)
	const words = "Use the test folder instead."
	chat.say("one")
	chat.received("one")
	answer := fake.Ask("call")
	if err := chat.Decide(chat.host.owner, HostAnswer{ID: chat.ask().Decision.ID, Message: words}); err != nil {
		t.Fatal(err)
	}
	if got := <-answer; got.Allow {
		t.Fatal("the No became a yes")
	}
	if says := note(chat.facts(), "words-with-a-no"); says == "" {
		t.Error("the owner is not told when the agent reads it")
	}
	fake.Finish()
	chat.idle()
	chat.receivedAre("one") // no turn of its own
	for _, id := range []string{"two", "three"} {
		chat.say(id)
		chat.received(id)
		fake.Say("answer")
		fake.Finish()
		chat.idle()
	}
	sent := chat.driver.script.Received()
	if two := sent[1].Text; strings.Count(two, words) != 1 || !strings.HasSuffix(two, "text of two") {
		t.Errorf("the next message is %q", two)
	}
	if strings.Contains(sent[2].Text, words) {
		t.Errorf("it was told again: %q", sent[2].Text)
	}
	if says := note(chat.facts(), "words-with-a-no"); says != "" {
		t.Errorf("the note stays: %q", says)
	}
	if text := chat.transcriptText(); strings.Contains(text, "refused these requests") {
		t.Errorf("the journal has Marshal's words in the owner's message: %s", text)
	}
}
