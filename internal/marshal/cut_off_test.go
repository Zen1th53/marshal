package marshal

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// Replies and work that ended with Marshal, also when it was killed: they are not called
// stopped by the user, and the first page names them.

// A reply that ended with Marshal is not called stopped by the user in the journal.
func TestEndOfMarshalIsNoStop(t *testing.T) {
	r, e := beginPlanning(t, t.TempDir(), t.TempDir())
	p, f := startPage(t, r)
	p.say(f, "Go on for ever")
	next(t, e.begun)
	r.close()
	lines, err := r.opened.LastLines(9)
	if err != nil || !slices.ContainsFunc(lines, func(l project.Line) bool { return strings.HasSuffix(l.Text, "because Marshal was closed.") }) {
		t.Fatalf("not in the journal: %+v %v", lines, err)
	}
}

// Nor on the page when Marshal was killed, also after the user has decided about the message.
func TestKilledIsNoStop(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	killed, e := beginPlanning(t, folder, state)
	defer killed.close()
	p, f := startPage(t, killed)
	p.say(f, "Go on for ever")
	next(t, e.begun)

	// Another one finds what a killed one leaves: a reply that never came to its end. It gets
	// a copy, because the first one still lives here and goes on saving its reply.
	left := t.TempDir()
	if err := os.CopyFS(left, os.DirFS(state)); err != nil {
		t.Fatal(err)
	}
	r, _ := beginPlanning(t, folder, left)
	defer r.close()
	p, f = startPage(t, r)
	id := p.conversation(f, "sessions", "").Sessions[0].ID
	p.conversation(f, "resume", id)
	const ended, stopped = "Marshal was closed before the reply was done", "Stopped by you"
	here := func(f frame) bool { return len(f.Thread.Turns) == 1 && rawHas(ended)(f) } // the first page says it too
	f = p.until("what ended it", here)
	turns, err := r.turns(id)
	if err != nil || len(turns) != 1 || !turns[0].CutOff || strings.Contains(f.raw, stopped) {
		t.Fatalf("not cut off: %+v %v", turns, err)
	}
	news := r.needsOfTerminal(nil).News(t.Context())
	p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "arrived", "message": turns[0].ID, "request": "arrived"})
	for next(t, news).Kind != terminal.Settled { // so its question goes in the terminal too
	}
	p, f = startPage(t, r)
	p.conversation(f, "resume", id)
	f = p.shows("the same after the decision", here) // this page was opened after it
	if turns, _ = r.turns(id); turns[0].CutOff || strings.Contains(f.raw, stopped) {
		t.Fatalf("called stopped by the user, or not decided: %+v", turns)
	}
}

// When Marshal is told to end, the work that the terminal window began is not stopped by the
// user, and the journal says so.
func TestToldToEndIsNoStop(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	folder := t.TempDir()
	r, _ := beginPlanning(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	ctx, end := context.WithCancel(t.Context())
	defer end()
	window, leave := r.lifeOfWindow(ctx)
	defer leave()
	build := r.needsOfTerminal(nil).Work.Build(window, terminal.Task{Title: "Stay at it", Do: "Stay at it"}, terminal.Choice{})
	var last terminal.Event
	for last = range build {
		if last.Kind == terminal.TextPiece {
			end()
		}
	}
	if !last.Stopped || !last.EndedByMarshal {
		t.Fatalf("not ended by Marshal: %+v", last)
	}
	lines, err := r.opened.LastLines(1)
	if err != nil || len(lines) != 1 || !strings.HasSuffix(lines[0].Text, "because Marshal was closed.") {
		t.Fatalf("not in the journal: %+v %v", lines, err)
	}
}

// waiting is what the first page names, by its ID.
func waiting(f frame) map[string]string {
	var s struct{ Waits []struct{ ID, Text string } }
	_ = json.Unmarshal([]byte(f.raw), &s)
	all := map[string]string{}
	for _, w := range s.Waits {
		all[w.ID] = w.Text
	}
	return all
}

// killed is the state as a hard end would leave it: a copy while everything still runs,
// taken when ready says that what has to be there is written.
func killed(t *testing.T, state string, ready func() bool) string {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ready(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it was never written")
		}
	}
	left := t.TempDir()
	if err := os.CopyFS(left, os.DirFS(state)); err != nil {
		t.Fatal(err)
	}
	return left
}

// After a hard end the first page names the replies that were cut off before anything is
// pressed, also that of the second alone, and the terminal is told the same.
func TestFirstPageNamesCutOffReplies(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	before, _ := beginDuo(t, folder, state)
	defer before.close()
	p, f := startPage(t, before)
	p.say(f, "First wait") // its lead is cut off
	f = p.until("the first reply", rawHas("claude says "))
	p.conversation(f, "new", "")
	f = p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 && f.Conversation.ID != "" })
	f = p.addSecond(f)
	p.say(f, "Then codex waits") // only its second is
	p.until("the end of the lead", func(f frame) bool {
		all := drawn(f).Thread.Turns
		return len(all) == 1 && all[0].State == "complete" && all[0].Second != nil && all[0].Second.text() != ""
	})
	left := killed(t, state, func() bool {
		all, err := before.needsOfConversation().Store.List("turn")
		done := 0
		for _, c := range all {
			if s := string(c.Data); strings.Contains(s, "claude says ") && (strings.Contains(s, "First wait") || strings.Contains(s, "codex says ") && strings.Contains(s, "yes.")) {
				done++
			}
		}
		return err == nil && done == 2
	})

	r, _ := beginDuo(t, folder, left)
	defer r.close()
	cuts, err := r.needsOfTerminal(nil).CutOffs(t.Context())
	if err != nil || len(cuts) != 2 {
		t.Fatalf("the terminal is told of %+v %v", cuts, err)
	}
	slices.SortFunc(cuts, func(a, b terminal.CutReply) int { return cmp.Compare(a.Title, b.Title) })
	lead, second := cuts[0], cuts[1]
	if !lead.Lead || lead.Second || second.Lead || !second.Second {
		t.Fatalf("not whose reply it was: %+v", cuts)
	}
	visit(t, r).until("both on the first page", func(f frame) bool {
		all := waiting(f)
		return strings.Contains(all[lead.Conversation], "before the reply was done") && strings.Contains(all[second.Conversation], "the reply of the second model")
	})
}

// So is a build that was cut off, until somebody decides about it.
func TestFirstPageNamesACutOffBuild(t *testing.T) {
	git, folder, state := gitHere(t), t.TempDir(), t.TempDir()
	before, e := beginPlanning(t, folder, state)
	repository(t, git, folder)
	p, _ := startPage(t, before)
	p.do("work", "build", map[string]any{"text": "Stay at it"})
	next(t, e.begun)
	left := killed(t, state, func() bool {
		all, _ := before.work.Runs()
		return len(all) == 1 && all[0].State == work.Running && all[0].Branch != ""
	})
	before.close() // the copy does not know of it

	r, _ := beginPlanning(t, folder, left)
	defer r.close()
	runs, err := r.needsOfWeb().Work.Runs()
	if err != nil || len(runs) != 1 || !runs[0].CutOff {
		t.Fatalf("the page is not told: %+v %v", runs, err)
	}
	inTerminal := func() terminal.Run {
		all, err := r.needsOfTerminal(nil).Work.Runs()
		if err != nil || len(all) != 1 {
			t.Fatalf("not one: %+v %v", all, err)
		}
		return all[0]
	}
	if !inTerminal().CutOff {
		t.Fatal("the terminal is not told")
	}
	p = visit(t, r)
	p.until("the build on the first page", func(f frame) bool { return strings.Contains(waiting(f)[runs[0].ID], "Marshal was closed") })
	p.do("work", "decline", map[string]any{"id": runs[0].ID, "decision": p.version(runs[0].ID)})
	p.until("nothing that waits", func(f frame) bool { _, there := waiting(f)[runs[0].ID]; return !there })
	if inTerminal().CutOff {
		t.Fatal("it still waits in the terminal")
	}
}

// The first page names a reply that was cut off also when many conversations are newer.
func TestOldCutOffIsNamed(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	before, _ := beginDuo(t, folder, state)
	defer before.close()
	p, f := startPage(t, before)
	p.say(f, "First wait")
	p.until("the reply", rawHas("claude says "))
	left := killed(t, state, func() bool {
		all, err := before.needsOfConversation().Store.List("turn")
		return err == nil && slices.ContainsFunc(all, func(c conversation.Record) bool { return strings.Contains(string(c.Data), "claude says ") })
	})

	r, _ := beginDuo(t, folder, left)
	window := r.needsOfTerminal(nil)
	cuts, err := window.CutOffs(t.Context())
	if err != nil || len(cuts) != 1 {
		t.Fatalf("not cut off: %+v %v", cuts, err)
	}
	for range 5 {
		for range window.Send(t.Context(), terminal.Message{Text: "Something newer"}) {
		}
	}
	r.close()

	r, _ = beginDuo(t, folder, left)
	defer r.close()
	visit(t, r).until("the old one on the first page", func(f frame) bool {
		return strings.Contains(waiting(f)[cuts[0].Conversation], "before the reply was done")
	})
}
