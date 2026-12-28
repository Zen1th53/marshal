package marshal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// Going back to before a message makes a new conversation with what stood before it, and
// gives the message back. The old conversation stays.
func TestGoingBackMakesACopy(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "The first matter")
	f = p.until("the first reply", ended(1))
	p.say(f, "The second matter")
	f = p.until("the second reply", ended(2))
	next(t, engine.got)
	next(t, engine.got)
	var turns struct {
		Thread struct{ Turns []struct{ ID string } }
	}
	if err := json.Unmarshal([]byte(f.raw), &turns); err != nil {
		t.Fatal(err)
	}
	got := p.ask("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "copy", "target": f.Conversation.ID,
		"turn": turns.Thread.Turns[1].ID, "request": "copy"})
	if got["status"] != "done" || got["message"] != "The second matter" {
		t.Fatalf("the message does not come back: %v", got)
	}
	f = p.until("the copy", complete)
	if f.Thread.Turns[0].Prompt != "The first matter" {
		t.Fatalf("not what stood before: %+v", f.Thread)
	}
	if all, _ := r.conversation.Conversations(); len(all) != 2 {
		t.Fatalf("not both conversations: %+v", all)
	}
	p.say(f, "Another way")
	p.until("the reply in the copy", ended(2))
	m := next(t, engine.got)
	if _, own, there := strings.Cut(m.Text, "What was said so far"); !there || !strings.Contains(own, "The first matter") || strings.Contains(m.Text, "The second matter") {
		t.Fatalf("the engine of the copy is not told what stood before: %q", m.Text)
	}
}

// A conversation that was held with an engine itself is found with one press and goes on
// in Marshal. One of Marshal's own sessions is not offered a second time.
func TestConversationHeldElsewhere(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Our own words")
	f = p.until("the reply", complete)
	next(t, engine.got)

	folder := regexp.MustCompile("[^A-Za-z0-9]").ReplaceAllString(r.opened.Folder, "-")
	place := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", folder)
	if err := os.MkdirAll(place, 0o700); err != nil {
		t.Fatal(err)
	}
	for session, words := range map[string]string{"kept-1": "Our own words", "other-1": "Words said elsewhere"} {
		line, _ := json.Marshal(object{"type": "user", "sessionId": session, "cwd": r.opened.Folder, "timestamp": time.Now(), "message": object{"content": words}})
		if err := os.WriteFile(filepath.Join(place, session+".jsonl"), append(line, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := p.conversation(f, "elsewhere", "")
	if len(got.Sessions) != 1 || got.Sessions[0].Title != "Words said elsewhere" || !got.Sessions[0].ReadOnly {
		t.Fatalf("not the one from elsewhere: %+v", got)
	}
	p.conversation(f, "resume", got.Sessions[0].ID)
	f = p.until("what was said there", func(f frame) bool {
		return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].Prompt == "Words said elsewhere"
	})
	p.say(f, "Go on here")
	p.until("the reply", ended(2))
	if m := next(t, engine.got); !strings.Contains(m.Text, "Words said elsewhere") {
		t.Fatalf("the engine does not know what was said there: %q", m.Text)
	}
}

// What only the engine can read is listed too and goes on with that engine. What Marshal
// opened itself, and what it can read, is not told as such.
func TestConversationOnlyTheEngineReads(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Our own words")
	f = p.until("the reply", complete)
	next(t, engine.got)
	next(t, engine.opened)
	if err := r.opened.OwnSession("claude", "review-1"); err != nil {
		t.Fatal(err)
	}
	engine.talks = []engines.Talk{{ID: "kept-1", Title: "Ours"}, {ID: "review-1", Title: "A review"}, {ID: "only-1", Title: "Held with Claude", At: time.Now()}}
	got := p.conversation(f, "elsewhere", "")
	if len(got.Sessions) != 1 || got.Sessions[0].Title != "Held with Claude" {
		t.Fatalf("not the one that only the engine reads: %+v", got)
	}
	p.conversation(f, "resume", got.Sessions[0].ID)
	f = p.until("what can be told of it", func(f frame) bool { return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].Prompt == "" })
	p.say(f, "Go on here")
	next(t, engine.got)
	o := next(t, engine.opened)
	for o.Resume == "" { // one that was made ready for a new conversation
		o = next(t, engine.opened)
	}
	if o.Resume != "only-1" || !o.Copy || o.Engine != "claude" {
		t.Fatalf("the engine did not go on from it: %+v", o)
	}
}

// A copy from before the first message has nothing that says what was used. Opened later it
// goes on with the model and the mode all the same.
func TestEmptyCopyKeepsItsModel(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, e := beginPlanning(t, folder, state)
	p, f := startPage(t, r)
	f = p.pickModel(f, "haiku")
	p.pickMode(f, "edits")
	f = p.until("the mode", func(f frame) bool { return f.Conversation.Facts.Mode.Current == "edits" })
	p.say(f, "The first matter")
	f = p.until("the reply", ended(1))
	// It was opened when the model was chosen, and the message brought the mode.
	if o := next(t, e.opened); o.Model != "haiku" || e.mode.Load() != "edits" {
		t.Fatalf("not as chosen: %+v in %v", o, e.mode.Load())
	}
	// A choice that comes in the same moment as the message can open one for the next new
	// conversation. The message itself opens none.
	if len(e.opened) > 0 && !r.conversation.Unprepare() {
		t.Fatalf("opened anew for the message: %+v", next(t, e.opened))
	}
	first, err := r.needsOfWeb().Conversation.Conversations()
	if err != nil || len(first) != 1 {
		t.Fatalf("not one: %+v %v", first, err)
	}
	p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "copy", "target": f.Conversation.ID, "turn": f.Thread.Turns[0].ID, "request": "copy"})
	f = p.until("the empty copy", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	all, _ := r.needsOfWeb().Conversation.Conversations()
	at := slices.IndexFunc(all, func(s web.Summary) bool { return s.ID != first[0].ID })
	if at < 0 {
		t.Fatalf("no copy: %+v", all)
	}
	r.close()

	r, _ = beginPlanning(t, folder, state)
	defer r.close()
	p, f = startPage(t, r)
	p.conversation(f, "resume", all[at].ID)
	p.until("the copy with its own choice", func(f frame) bool {
		return f.Conversation.Facts.Model.Current == "haiku" && f.Conversation.Facts.Mode.Current == "edits"
	})
}

// An old conversation says the permission mode it is in, also in a copy, and goes on in it.
// The one that the settings have is for a new conversation.
func TestOldConversationKeepsItsMode(t *testing.T) {
	r, e := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	needs := r.needsOfTerminal(nil)
	send := func(m terminal.Message) {
		t.Helper()
		var last terminal.Event
		for last = range needs.Send(t.Context(), m) {
		}
		if last.Kind != terminal.Finished {
			t.Fatalf("not answered: %+v", last)
		}
	}
	send(terminal.Message{Text: "Go on"})
	all, _ := r.conversation.Conversations()
	id := all[0].ID
	if c, _ := r.conversation.Open(id); c.GoesOn.PermissionMode != "asks" {
		t.Fatalf("it does not keep the mode that the engine began in: %+v", c.GoesOn)
	}
	p, f := startPage(t, r)
	p.do("settings", "set", map[string]any{"id": "permissions", "option": f.option(t, "permissions", "Plans")})
	if usual, _ := r.startMode("claude"); usual != "plans" {
		t.Fatalf("the settings have %q", usual)
	}
	past, err := needs.OpenConversation(t.Context(), id)
	if err != nil || past[0].Choice.Permission != "asks" {
		t.Fatalf("it says %+v %v", past, err)
	}
	copied, err := needs.CopyConversation(t.Context(), id, "")
	if err != nil || copied.GoesOn.Permission != "asks" {
		t.Fatalf("the copy says %+v %v", copied, err)
	}
	for _, in := range []string{id, copied.ID} { // as the window sends it
		send(terminal.Message{Conversation: in, Text: "Go on", Engine: "claude", Permission: past[0].Choice.Permission})
		if now := e.mode.Load(); now != "asks" {
			t.Fatalf("the engine works in %v", now)
		}
	}
	// When the mode could not be found out, the next message begins as a new one does.
	if c := r.toTerminalPast(conversation.Turn{Engine: "claude", ModeUnknown: true})[0].Choice; c.Permission != "" {
		t.Fatalf("a mode that nobody knows: %+v", c)
	}
}
