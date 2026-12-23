package app

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestResetTimesInWords(t *testing.T) {
	now := time.Date(2026, 12, 23, 13, 0, 0, 0, time.UTC)
	for text, want := range map[string]time.Duration{
		"You've hit your limit · resets 3pm":                      2 * time.Hour,
		"usage limit reached, resets at 11:30 am":                 22*time.Hour + 30*time.Minute,
		"resets 7pm (Asia/Tashkent)":                              time.Hour,
		"Usage limit reached. Try again in 2 hours.":              2 * time.Hour,
		"usage limit; try again in 1 day 2 hours 5 minutes":       26*time.Hour + 5*time.Minute,
		"You've hit your usage limit. Try again in about 3 hours": 3 * time.Hour,
		"rate limit, resets in 45m":                               45 * time.Minute,
	} {
		if got, found := parseCooldownFound(text, now); !found || got != want {
			t.Errorf("%q: %v %v, want %v", text, got, found, want)
		}
	}
	for _, text := range []string{"usage limit reached", "resets 3 times", "try again later"} {
		if got, found := parseCooldownFound(text, now); found {
			t.Errorf("%q: %v", text, got)
		}
	}
}

// A hold that Marshal took from a reading of the limits ends when the limit is
// back, also when nobody knew which model the task would use. One that the
// provider reported stays.
func TestHoldFromAReadingEndsWithTheLimit(t *testing.T) {
	providerHealth.Reset()
	t.Cleanup(providerHealth.Reset)
	f := newCodexCardFixture(t)
	now := time.Now()
	providerHealth.Mark("codex", providerReadEmpty, now.Add(defaultCooldown))
	f.quotaMu.Lock()
	f.endCodexExhaustionLocked("", "", now)
	f.quotaMu.Unlock()
	if reason, held := providerHealth.Cooling("codex", now); held {
		t.Errorf("still held: %q", reason)
	}
	providerHealth.Mark("codex", "usage limit reached", now.Add(time.Hour))
	f.quotaMu.Lock()
	f.endCodexExhaustionLocked("", "", now)
	f.quotaMu.Unlock()
	if _, held := providerHealth.Cooling("codex", now); !held {
		t.Error("the provider's own limit was ended")
	}
}

func TestHostForgetsOldRequests(t *testing.T) {
	h, _ := sessionOperationHost(t)
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, id := range []string{"old", "new", "last"} {
		h.commands[id], h.receipts[id] = control.Command{RequestID: id}, control.Receipt{RequestID: id}
		h.rememberAnsweredLocked(id, now.Add(time.Duration(i)*40*time.Minute))
	}
	h.commands["runs"] = control.Command{RequestID: "runs"} // an execution is never in the list
	if _, kept := h.receipts["old"]; kept || len(h.commands) != 3 || len(h.answered) != 2 {
		t.Errorf("kept %v, %v", h.commands, h.answered)
	}
}

// Somebody who comes in the moment in which an idle host ends keeps it.
func TestIdleHostStaysForWhoeverComesLast(t *testing.T) {
	l := hostLifetimeOf(serveTestHostStartedByClient(t).ExecutionHost)
	l.mu.Lock()
	l.phase = HostDraining
	l.mu.Unlock()
	if _, err := l.join("terminal-1"); err != nil {
		t.Fatal(err)
	}
	if l.leaveIdle(true) || l.draining() {
		t.Error("the host ended under a client that had just joined")
	}
	l.leave("terminal-1")
	l.mu.Lock()
	l.phase, l.seen = HostDraining, l.activity
	l.mu.Unlock()
	if !l.leaveIdle(true) {
		t.Error("an idle host stays")
	}
}

func serveTestHostStartedByClient(t *testing.T) *servedHost {
	hostTestHome(t)
	t.Setenv(HostStartedByClientEnv, "1")
	return serveTestHost(t, diffTestRepo(t))
}

// An outcome that the journal did not take is saved when it can.
func TestOutboxSavesALateOutcome(t *testing.T) {
	h := newOutboxHost(t)
	h.prepare("m", false)
	working := h.journal
	broken := openOutboxJournal(t, filepath.Join(t.TempDir(), hostlog.FileName), 0)
	_ = broken.Close()
	if _, err := h.Deliver(context.Background(), callDriver{h.driver, func(context.Context) error {
		h.SessionOutbox.journal = broken
		return chattransport.Refuse(context.Canceled)
	}}, 1, "m"); err == nil {
		t.Fatal("the outcome was saved in a closed journal")
	}
	if err := h.saveUnsaved(context.Background()); err == nil || !h.hasUnsaved() {
		t.Errorf("a journal that still fails: %v", err)
	}
	h.SessionOutbox.journal = working
	h.want("m", hostlog.MessageSending)
	if err := h.saveUnsaved(context.Background()); err != nil || h.hasUnsaved() {
		t.Fatal(err)
	}
	h.want("m", hostlog.MessageIntent) // it was never sent, so it waits again
}

// The pictures of a message that was added to a running turn go with that turn.
func TestPicturesOfAnAddedMessageGoWithItsTurn(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", allAbilities)
	chat.say("one")
	chat.received("one")
	picture, err := h.Sessions().Pictures().Put(chat.ID(), pngPicture(t))
	if err != nil {
		t.Fatal(err)
	}
	added, err := chat.Send(t.Context(), HostMessage{ID: "two", Text: "look", Pictures: []string{picture.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if m, err := chat.SendNow(t.Context(), added.ID, added.Revision); err != nil || m.Turn != "one" {
		t.Fatalf("%+v %v", m, err)
	}
	if err := h.Sessions().Pictures().Check(chat.ID(), []string{picture.ID}); err != nil {
		t.Fatal(err)
	}
	chat.driver.Finish()
	chat.until("the picture goes", func() bool { return h.Sessions().Pictures().Check(chat.ID(), []string{picture.ID}) != nil })
	if len(chat.picturesOf("two")) != 0 {
		t.Error("the message still has its picture")
	}
}

func TestManyToolCallsAreSaidOnce(t *testing.T) {
	s := newTranscriptTest(t)
	transcriptTurnState(t, s, 1, "a", TranscriptRunning)
	for i := range transcriptTurnTools + 5 {
		transcriptObserve(t, s, 1, chattransport.Event{TurnID: "a", Kind: chattransport.EventToolUse, ToolID: strings.Repeat("i", i+1), ToolName: "Read"})
	}
	records := transcriptOf(t, s.journal)
	said := slices.DeleteFunc(slices.Clone(records), func(r SessionTranscriptRecord) bool { return r.Note != control.NoteWarning })
	if len(said) != 1 || said[0].Seq != uint64(len(records)) || !strings.Contains(string(said[0].Detail), "first 64 tool calls") {
		t.Errorf("%d notes: %+v", len(said), said)
	}
}

// A check that ran when Marshal ended is not said to run for ever.
func TestCheckCutByARestartIsClosed(t *testing.T) {
	r := runtimeForPlan(t)
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.Dispatching,
		Tasks: []marshal.Task{{PlanTaskID: "a", State: marshal.HandedIn, OwnerCheckCommand: "true", OwnerCheckState: marshal.OwnerCheckRunning}}}
	if _, err := r.store.SetMarshalRun(t.Context(), r.ProjectID(), "run", run, 0); err != nil {
		t.Fatal(err)
	}
	s := r.Marshal()
	loaded, rev, err := s.load(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	if loaded, _, err = s.endCutOwnerChecks(t.Context(), "run", loaded, rev); err != nil {
		t.Fatal(err)
	}
	if task := loaded.Tasks[0]; task.OwnerCheckState != marshal.OwnerCheckNotRun || task.OwnerCheckLine == "" {
		t.Errorf("the check is %q: %q", task.OwnerCheckState, task.OwnerCheckLine)
	}
}

// A file of a submodule goes into a message with its text.
func TestMessageFileOfASubmodule(t *testing.T) {
	root := diffTestRepo(t)
	putFile(t, root, ".gitignore", "vendor/\n")
	for _, dir := range []string{"part", "vendor/lib"} {
		putFile(t, root, dir+"/.gitignore", "own.txt\n")
		putFile(t, root, dir+"/read.txt", "text")
		putFile(t, root, dir+"/own.txt", "text")
		if out, err := exec.Command("git", "init", "-q", filepath.Join(root, dir)).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	files := messageFiles(t, root)
	for name, note := range map[string]MessageFileNote{"part/read.txt": "", "part/own.txt": MessageFileIgnored, "vendor/lib/read.txt": MessageFileIgnored} {
		if file, err := files.Read(t.Context(), name); err != nil || file.NameOnly != note {
			t.Errorf("%s: %+v, %v", name, file, err)
		}
	}
}

// A message that was held keeps waiting in the next conversation, with its picture.
func TestHeldMessageMovesWithItsPicture(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	old, next := startHostChat(t, h, "old", allAbilities), startHostChat(t, h, "next", allAbilities)
	old.say("one")
	old.received("one")
	picture, err := h.Sessions().Pictures().Put(old.ID(), pngPicture(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Send(t.Context(), HostMessage{ID: "two", Text: "look", Pictures: []string{picture.ID}}); err != nil {
		t.Fatal(err)
	}
	if err := old.queue.Hold(t.Context()); err != nil {
		t.Fatal(err)
	}
	next.takeWaiting(t.Context(), old.ID())
	open, err := next.queue.Open(t.Context())
	if err != nil || len(open) != 1 || !open[0].Held || string(open[0].Text) != "look" {
		t.Fatalf("%+v %v", open, err)
	}
	if err := h.Sessions().Pictures().Check(next.ID(), next.picturesOf(open[0].ID)); err != nil || len(next.picturesOf(open[0].ID)) != 1 {
		t.Errorf("its picture did not come along: %v", err)
	}
}
