package terminal

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// ordering is joined with functions, and with settings that give work a mode of its own.
// What is ordered comes as "what engine/model mode".
type ordering struct {
	mu   sync.Mutex
	mode string // what the settings say for work with the first engine
	runs []Run
	did  chan string
}

func (o *ordering) set(mode string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.mode = mode
}

func orders() (*world, Needs, *ordering) {
	w, needs := permitted()
	o := &ordering{mode: "auto", did: make(chan string, 8)}
	engines := needs.Engines
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, choice, err := engines(ctx)
		o.mu.Lock()
		defer o.mu.Unlock()
		all[0].WorkPermission, all[1].WorkPermission = o.mode, "read"
		return all, choice, err
	}
	stream := func(ctx context.Context, what string, c Choice) <-chan Event {
		o.did <- what + " " + c.EngineID + "/" + c.ModelID + " " + c.Permission
		out := make(chan Event)
		context.AfterFunc(ctx, func() { close(out) })
		return out
	}
	needs.Work = Work{
		Functions: func(context.Context) []Function {
			return []Function{{ID: "plan", Name: "Plan", Ready: true}, {ID: "build", Name: "Build", Ready: true}}
		},
		Runs:   func() ([]Run, error) { return o.runs, nil },
		Plan:   func(ctx context.Context, _ string, _ []File, c Choice) <-chan Event { return stream(ctx, "plan", c) },
		Build:  func(ctx context.Context, _ Task, c Choice) <-chan Event { return stream(ctx, "build", c) },
		Return: func(ctx context.Context, _, _ string, c Choice) <-chan Event { return stream(ctx, "return", c) },
		GoOn:   func(ctx context.Context, _ string, c Choice) <-chan Event { return stream(ctx, "go on", c) },
		Review: func(ctx context.Context, _ string, c Choice) <-chan Event { return stream(ctx, "review", c) },
	}
	return w, needs, o
}

// line sees the row of a page that has both words.
func (s *seat) line(label, note string) {
	s.t.Helper()
	s.until("see "+label+" "+note, func() bool {
		for _, l := range strings.Split(s.glass.text(), "\n") {
			if _, after, is := strings.Cut(l, label); is && strings.Contains(after, note) {
				return true
			}
		}
		return false
	})
}

const formMode = "Permissions for this"

// The form names the mode of the settings before the press, whatever the conversation has.
// One click there changes it for this work only, and the worker is shown in it at once.
func TestWorkNamesItsPermissions(t *testing.T) {
	_, needs, o := orders()
	s := sit(t, needs)
	s.lastHas("Manual") // the conversation
	s.menu("Functions")
	s.tap("  Build")
	s.line(formMode, "Auto")
	s.show("BUILD")
	s.press("a pond")
	s.tap("[ Give it to a worker ]")
	s.did(o.did, "build one/large auto")
	s.lastHas("Engine One Large Thorough · Auto")

	s.menu("Functions")
	s.tap("  Build", formMode)
	s.sees("Plans, changes nothing")
	s.show("ITS MODES")
	s.tap("Asks before every step") // the words can be clicked too
	s.line(formMode, "Manual")
	s.loses("Plans, changes nothing")
	s.tap("Engine for this", "  Small") // the same engine keeps it
	s.line(formMode, "Manual")
	s.press("a bridge")
	s.tap("[ Give it to a worker ]")
	s.did(o.did, "build one/small ask")
	s.lastHas("Engine One Small · Manual")

	// Another engine has modes of its own, also where one has the same ID.
	s.menu("Functions")
	s.tap("  Plan")
	s.line(formMode, "Auto") // the choice from before was for that work only
	s.tap(formMode, "  Manual", "Engine for this", "  Swift")
	s.line(formMode, "Read Only")
	s.press("a garden")
	s.tap("[ Split it into tasks ]")
	s.did(o.did, "plan two/swift read")
}

// A setting that is changed in the middle of a conversation counts for the next work.
func TestWorkTakesTheChangedSetting(t *testing.T) {
	w, needs, o := orders()
	looks := make(chan Look)
	defer close(looks)
	needs.Settings.Look = func(context.Context) <-chan Look { return looks }
	s := sit(t, needs)
	looks <- Look{Appearance: "dark", StatusLine: usualLine}
	s.lastHas("Manual")
	s.say(w, "hello")
	s.ends(w, Event{Kind: Finished, Conversation: "c9"})
	s.menu("Functions")
	s.tap("  Build")
	s.line(formMode, "Auto")
	o.set("plan")
	looks <- Look{Appearance: "dark", StatusLine: usualLine}
	s.line(formMode, "Plan Mode") // also while the form is open
	s.lastHas("Manual")
	s.press("a pond")
	s.tap("[ Give it to a worker ]")
	s.did(o.did, "build one/large plan")
}

// What goes on from a run goes on in its mode, unless another engine does it. The quick
// button for another engine says the mode as well.
func TestMoreWorkKeepsTheModeOfTheRun(t *testing.T) {
	_, needs, o := orders()
	limit := &UsedUp{Engine: "one", Until: time.Now().Add(time.Hour)}
	o.runs = []Run{{ID: "r1", Task: Task{Title: "Water"}, Engine: "Engine One", State: RunFinished, Branch: "b1", Mode: Permission{ID: "ask", Name: "Manual"}},
		{ID: "r2", Task: Task{Title: "Rake"}, Engine: "one", State: RunFailed, Branch: "b2", Limit: limit, Mode: Permission{ID: "ask", Name: "Manual"}}}
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  All workers", "  Water")
	s.line(formMode, "Manual")
	s.tap("[ Send it back with a word ]")
	s.line(formMode, "Manual")
	s.press("Less.")
	s.tap("[ Send it back ]")
	s.did(o.did, "return one/large ask")

	s.menu("Functions")
	s.tap("  All workers", "  Rake")
	s.line(formMode, "Manual")
	s.show("AFTER A LIMIT")
	s.tap("[ Go on with Engine Two · Read Only ]")
	s.did(o.did, "go on two/ read")
	s.lastHas("Read Only")
}

// Work that goes on without a form shows the mode of its run at once, and what the engine
// tells later.
func TestWorkWithoutAFormShowsItsMode(t *testing.T) {
	_, needs, o := orders()
	manual := Permission{ID: "ask", Name: "Manual"}
	o.runs = []Run{{ID: "r1", Task: Task{Title: "Water"}, Engine: "one", State: RunFinished, Branch: "b1", Reopens: true, Mode: manual},
		{ID: "r2", Task: Task{Title: "Rake"}, Engine: "one", State: RunFailed, Branch: "b2", Limit: &UsedUp{Engine: "one", Until: time.Now().Add(time.Hour)}, Mode: manual}}
	reopened, waiting := make(chan Event), make(chan Event)
	needs.Work.Reopen = func(context.Context, string, string) <-chan Event { return reopened }
	needs.Work.LetFinish = func(string) error { return nil }
	needs.Work.GoOnAt = func(context.Context, string, time.Time) <-chan Event { return waiting }
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  All workers", "  Water", "[ Go on in its own session ]")
	s.press("And then?")
	s.tap("[ Go on with it ]")
	s.sees("Build: Water")
	s.lastHas("Engine One · Manual")
	reopened <- Event{Kind: PermissionChanged, Job: "r3", Permission: "plan"}
	s.lastHas("Engine One · Plan Mode")
	close(reopened)

	s.menu("Functions")
	s.tap("  All workers", "  Rake", "[ Wait until")
	s.sees("Build: Rake")
	s.lastHas("Engine One · Manual")
	close(waiting)
}

// Modes that the settings do not tell are not made up, and one can be chosen.
func TestWorkWithoutAKnownMode(t *testing.T) {
	_, needs, o := orders()
	o.set("")
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	s.line(formMode, "not known")
	s.press("a pond")
	s.tap("[ Give it to a worker ]")
	s.did(o.did, "build one/large ")
}
