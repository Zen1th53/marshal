package marshal

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// startsWith is the model with which a new conversation of the terminal starts.
func (r *root) startsWith(t *testing.T) terminal.Choice {
	t.Helper()
	_, choice, err := r.needsOfTerminal(nil).Engines(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return choice
}

const threeModels = `speed: 1ms
model: large | Played Large | For the hard work
model: middle | Played Middle | For most work
model: small | Played Small | Quick
mode: look | Read only | Only reads | only reads

otherwise
  say: Good.
`

// A new conversation starts with the model that was chosen last, whichever window it was chosen
// in, and also after a restart. Going on with an older conversation is no choice, and a changed
// setting is a newer one.
func TestNewConversationStartsWithTheLastModel(t *testing.T) {
	alone(t)
	script, folder, state := filepath.Join(t.TempDir(), "three.play"), t.TempDir(), t.TempDir()
	if err := os.WriteFile(script, []byte(threeModels), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MARSHAL_PLAYED_ENGINE", script)
	var r *root
	var p *page
	open := func() {
		r = beginWith(t, engines.New(), folder, state)
		p = visit(t, r)
	}
	open()
	defer func() { r.close() }()
	f := p.until("the usual model", usesModel("large"))
	p.say(f, "The first one")
	f = p.until("the reply", ended(1))
	all, err := r.conversation.Conversations()
	if err != nil || len(all) != 1 {
		t.Fatalf("%+v %v", all, err)
	}
	older := all[0].ID
	p.conversation(f, "new", "")
	fresh := func(model string) func(frame) bool {
		return func(f frame) bool { return len(f.Thread.Turns) == 0 && usesModel(model)(f) }
	}
	f = p.until("a new conversation", fresh("large"))
	f = p.pickModel(f, "small")
	soonTrue(t, "the terminal to follow", func() bool { return r.startsWith(t).ModelID == "small" })
	p.say(f, "The second one")
	f = p.until("the reply", ended(1))

	r.close()
	open()
	f = p.until("the last model after a restart", usesModel("small"))
	p.conversation(f, "resume", older)
	f = p.until("the older one with its own", func(f frame) bool { return len(f.Thread.Turns) == 1 && usesModel("large")(f) })
	p.say(f, "Go on")
	f = p.until("its reply", ended(2))
	if got := r.startsWith(t).ModelID; got != "small" {
		t.Fatalf("going on with an older conversation chose %q", got)
	}
	p.conversation(f, "new", "")
	f = p.until("a new one with the last model", fresh("small"))

	for e := range r.take(t.Context(), conversation.Message{Text: "Before any list has come"}) {
		if e.Kind == conversation.Finished && e.Facts.Model != "small" && e.Facts.Model != "Played Small" {
			t.Fatalf("a message that names no model went to %q", e.Facts.Model)
		}
	}
	r.needsOfTerminal(nil).GetReady(t.Context(), terminal.Next{Lead: terminal.Choice{EngineID: "played", ModelID: "middle"}})
	r.close()
	open()
	p.until("the choice of the terminal on the page", usesModel("middle"))
	if work := r.startOrLeading(); work.Model != "" {
		t.Fatalf("workers follow a conversation: %+v", work)
	}
	for _, name := range []string{"Played", "Played Large"} {
		groups, err := r.settings.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := r.settings.Set(t.Context(), "start", optionNamed(groups, name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if got := r.startsWith(t).ModelID; got != "large" {
		t.Fatalf("after the setting it starts with %q", got)
	}
}
