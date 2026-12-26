package terminal

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
)

// permitted is joined with permission modes; both engines call one "ask".
func permitted() (*world, Needs) {
	w, needs := joined()
	engines := needs.Engines
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, choice, err := engines(ctx)
		all[0].UsualPermission = "ask"
		all[0].Permissions = []Permission{{"ask", "Manual", "Asks before every step"}, {"plan", "Plan Mode", "Plans, changes nothing"}, {"auto", "Auto", "Decides by itself what to ask"}}
		all[1].UsualPermission = "read"
		all[1].Permissions = []Permission{{"read", "Read Only", "Looks and answers"}, {"ask", "On Request", ""}}
		return all, choice, err
	}
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "Which date is wrong?", Choice: Choice{EngineID: "two", ModelID: "swift", Permission: "ask"}}, {Pieces: inOne("This one.")}}, nil
	}
	return w, needs
}

func (s *seat) gone(what string) {
	s.t.Helper()
	s.until("lose "+what, func() bool { return !strings.Contains(s.glass.text(), what) })
}

// pick opens the page, clicks and closes it.
func (s *seat) pick(what, then string) {
	s.t.Helper()
	s.pass(time.Second)
	if what == "Swift" || what == "Large" {
		s.click("[ Model and effort ]")
	} else {
		s.menu("Permissions")
		s.sees("It counts for this conversation only.")
	}
	s.sees("[ Back ]")
	s.tap(what)
	s.sees(then)
	s.show("chosen: " + what)
	s.click("[ Close ]")
	s.gone("[ Close ]")
}

func (s *seat) allowed(m Message, conversation, engine, permission string) {
	s.t.Helper()
	if got := [3]string{m.Conversation, m.Engine, m.Permission}; got != [3]string{conversation, engine, permission} {
		s.t.Fatalf("the message went to %q", got)
	}
}

func (s *seat) ends(w *world, events ...Event) {
	for _, e := range events {
		w.stream <- e
	}
	close(w.stream)
	s.sees("Ready")
	w.stream = make(chan Event)
}

// The modes are those of the chosen engine, one click chooses, and the choice
// goes with the messages of this conversation only.
func TestPermissions(t *testing.T) {
	w, needs := permitted()
	s := sit(t, needs)
	s.sees("Engine One Large Thorough · Manual")
	s.allowed(s.say(w, "first"), "", "one", "") // nobody chose a mode
	s.ends(w, Event{Kind: Finished, Conversation: "c9"})

	s.pick("Plans, changes nothing", "● Plan Mode") // also the words can be clicked
	s.sees("Engine One Large Thorough · Plan Mode")
	s.allowed(s.say(w, "second"), "c9", "one", "plan")
	// The engine leaves the plan by itself; the next message must not undo that.
	s.ends(w, Event{Kind: PermissionChanged, Permission: "auto"}, Event{Kind: Finished})
	s.sees("Thorough · Auto")
	s.allowed(s.say(w, "third"), "c9", "one", "auto")
	s.ends(w, Event{Kind: Finished})

	// Another engine has its own modes, also where one has the same ID.
	s.pick("Manual", "● Manual")
	s.pick("Swift", "● Swift")
	s.sees("Engine Two Swift · Read Only")
	s.allowed(s.say(w, "fourth"), "c9", "two", "read")
	s.ends(w, Event{Kind: Finished})
	s.pick("On Request", "● On Request")

	s.pass(time.Second)
	s.click("[ New conversation ]")
	s.sees("Engine Two Swift · Read Only")
	s.allowed(s.say(w, "fifth"), "", "two", "")
	s.ends(w, Event{Kind: Finished})
}

// To another engine and back without a message: the start mode is shown again, so
// the engine must be told, or it would stay in the mode of the last message.
func TestPermissionAfterThereAndBack(t *testing.T) {
	w, needs := permitted()
	s := sit(t, needs)
	s.sees("Manual")
	s.pick("Plan Mode", "● Plan Mode")
	s.allowed(s.say(w, "first"), "", "one", "plan")
	s.ends(w, Event{Kind: Finished, Conversation: "c9"})
	s.pick("Swift", "● Swift")
	s.pick("Large", "● Large")
	s.allowed(s.say(w, "second"), "c9", "one", "ask")
	s.ends(w, Event{Kind: Finished})
}

// An opened conversation shows its mode. A mode chosen there takes neither itself
// nor the engine along into a new conversation.
func TestPermissionOfOpened(t *testing.T) {
	w, needs := permitted()
	s := sit(t, needs)
	s.sees("Manual")
	s.pass(time.Second)
	s.click("[ Conversations ]")
	s.sees("Fix the date")
	s.pass(time.Second)
	s.click("Fix the date")
	s.sees("Engine Two Swift · On Request")
	s.pick("Read Only", "● Read Only")
	s.allowed(s.say(w, "go on"), "c2", "two", "read")
	s.ends(w, Event{Kind: Finished})
	s.pass(time.Second)
	s.click("[ New conversation ]")
	s.sees("Engine One Large Thorough · Manual")
	s.allowed(s.say(w, "new"), "", "one", "")
	s.ends(w, Event{Kind: Finished})
}

// Without modes nothing about them is shown.
func TestPermissionsNotKnown(t *testing.T) {
	_, needs := joined()
	s := sit(t, needs)
	s.sees("Engine One Large Thorough")
	s.pass(time.Second)
	s.click("[ Model and effort ]")
	s.sees("● Thorough")
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.tap("[ Actions ]")
	s.sees("Help and updates")
	if text := s.glass.text(); strings.Contains(text, "Permissions") {
		t.Fatalf("permissions without modes:\n%s", text)
	}
}

// Marshal's own Auto is locked, and stands in Actions, not among the modes.
func TestAutoIsLocked(t *testing.T) {
	w, needs := permitted()
	s := sit(t, needs)
	s.sees("Manual")
	s.click("[ Actions ]")
	s.sees("Marshal's Auto")
	s.pass(time.Second)
	_, row, _ := s.glass.find("Marshal's Auto")
	if line := strings.Split(s.glass.text(), "\n")[row-1]; !strings.Contains(line, "Soon") {
		t.Fatalf("no Soon beside it: %q", line)
	}
	s.show("menu")
	s.click("Marshal's Auto")
	s.sees(actions.AutoLine)
	s.gone("[ Close ]")
	if len(w.sent)+len(w.opened) > 0 {
		t.Fatal("the locked entry did something")
	}
	s.menu("Permissions")
	s.sees("It counts for this conversation only.")
	if strings.Contains(s.glass.text(), "Marshal's Auto") {
		t.Fatal("Marshal's Auto is among the permissions")
	}
}

// While a reply of another window comes in, a mode chosen here for the next
// message stays; else the mode of the conversation counts.
func TestPermissionOfTheNextMessage(t *testing.T) {
	_, needs := permitted()
	engines, _, _ := needs.Engines(t.Context())
	w := &window{main: &talk{}, engines: engines}
	past := []Past{{FromUser: true, Choice: Choice{EngineID: "one", Permission: "plan"}}}
	w.permissionFrom(past)
	w.permissionChanged("auto")
	if got := w.permission().Name; got != "Auto" {
		t.Fatalf("the engine's change shows as %q", got)
	}
	w.choosePermission(0)
	w.permissionChanged("auto")
	w.permissionFrom(past)
	if got := w.permission().Name; got != "Manual" {
		t.Fatalf("the choice became %q", got)
	}
}

// The name of the permission mode is shown whole or not at all, and before the project.
func TestPermissionIsNotCut(t *testing.T) {
	_, needs := joined()
	engines, _, _ := needs.Engines(context.Background())
	engines[0].Permissions, engines[0].UsualPermission = []Permission{{ID: "ask", Name: "Ask first"}}, "ask"
	seen := false
	for cols := 30; cols <= 120; cols++ {
		rows := strings.Split(frame(needs, cols, 30, func(w *window) {
			w.engines, w.project.Name, w.web = engines, "demo", "x"
			w.main.turn = &turn{began: true, cancel: func() {}, since: w.now()}
			w.question(w.main, w.main.turn, Event{Kind: Question, QuestionID: "q", Text: "Dig?", Choices: limitChoices})
		}), "\n")
		l := rows[len(rows)-1]
		whole := strings.Contains(l, "Ask first")
		if strings.Contains(l, "Ask") && !whole || seen && !whole || !strings.Contains(l, "Large") {
			t.Errorf("%d: %q", cols, l)
		}
		seen = seen || whole
		if cols == 80 && !whole {
			t.Errorf("80: %q", l)
		}
	}
}

// A mode that the engine went into between two replies goes with the next message. News
// that this window does not know changes nothing.
func TestPermissionMovedBetweenReplies(t *testing.T) {
	w, needs := permitted()
	news := make(chan News)
	needs.News = func(context.Context) <-chan News { return news }
	needs.OpenConversation = func(context.Context, string) ([]Past, error) { return nil, nil }
	s := sit(t, needs)
	s.say(w, "hello")
	s.ends(w, Event{Kind: Thinking, Conversation: "c9", On: true}, Event{Kind: Finished})
	engines, _, _ := needs.Engines(context.Background())
	to := engines[0].Permissions[len(engines[0].Permissions)-1]
	news <- News{Conversation: "elsewhere", Kind: PermissionMoved, Permission: engines[0].Permissions[0].ID}
	news <- News{Conversation: "c9", Kind: PermissionMoved + 40}
	news <- News{Conversation: "c9", Kind: PermissionMoved, Permission: to.ID}
	s.lastHas(to.Name)
	s.sees("Ready")
	if strings.Contains(s.glass.text(), "At work in another conversation") {
		t.Fatal("news of a mode was taken for a reply")
	}
	w.stream = make(chan Event)
	if m := s.say(w, "again"); m.Permission != to.ID {
		t.Fatalf("sent with %q", m.Permission)
	}
	close(w.stream)
}

// Permissions stand in Actions by themselves, and wait like the model for the end
// of a reply.
func TestPermissionsInActions(t *testing.T) {
	at := func(now actions.Now) int {
		return slices.IndexFunc(actions.Menu(now), func(e actions.Entry) bool { return e.ID == actions.Permissions })
	}
	if at(actions.Now{}) >= 0 || at(actions.Now{Permitted: true}) < 0 || !actions.Menu(actions.Now{Permitted: true, Bound: true})[3].Off {
		t.Fatal("the entry is not there as it should be")
	}
	if found := actions.Search(actions.Menu(actions.Now{Permitted: true}), "permission"); len(found) != 1 || found[0].ID != actions.Permissions {
		t.Fatalf("found %v", found)
	}
}
