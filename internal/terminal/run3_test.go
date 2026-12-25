package terminal

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rivo/uniseg"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

func (s *seat) last() string {
	rows := strings.Split(s.glass.text(), "\n")
	return rows[len(rows)-1]
}

func (s *seat) lastHas(what string) {
	s.t.Helper()
	s.until("see in the last line "+what, func() bool { return strings.Contains(s.last(), what) })
}

// The page of the models names every engine, also those that cannot be chosen.
func TestMissingEngines(t *testing.T) {
	_, needs := permitted()
	needs.EngineStates = func(context.Context) ([]EngineState, error) {
		return []EngineState{{Name: "Engine One", Usable: true, Sentence: "Ready."}, {ID: "two", Name: "The Second", Usable: true},
			{ID: "three", Name: "Engine Three", Sentence: "Not installed on this computer."},
			{ID: "four", Name: "Engine Four", Usable: true, Sentence: "Ready."}}, nil
	}
	s := sit(t, needs)
	s.sees("Engine One")
	s.tap("[ Model and effort ]")
	s.sees("Not installed on this computer.")
	s.sees("Its models could not be read.") // until then they are still being asked for
	s.show("MODELS")
	text := s.glass.text()
	if !strings.Contains(text, "Its models could not be read.") || strings.Contains(text, "The Second") || strings.Contains(text, "Ready.") {
		t.Fatalf("the engines are told wrongly:\n%s", text)
	}
	if strings.Contains(text, "It counts for") {
		t.Fatal("the permissions are still on this page")
	}
	s.tap("Engine Three") // nothing to choose
	s.sees("Not installed on this computer.")
	s.tap("[ Engines and limits ]")
	s.sees("[ Look again ]")

	needs.Engines = func(context.Context) ([]Engine, Choice, error) { return nil, Choice{}, errors.New("none") }
	s = sit(t, needs)
	s.tap("[ Model and effort ]")
	s.sees("Not installed on this computer.")
	s.sees("The Second")
}

// While a worker is shown, the last line is about the worker.
func TestLastLineOfAWorker(t *testing.T) {
	w, needs := permitted()
	engines := needs.Engines
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, choice, err := engines(ctx)
		all[1].WorkPermission = "ask" // a conversation begins in "read"
		return all, choice, err
	}
	stream := make(chan Event)
	needs.Work.Functions = func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} }
	needs.Work.Usual = func(string) Choice { return Choice{EngineID: "two", ModelID: "swift"} }
	needs.Work.Build = func(context.Context, Task, Choice) <-chan Event { return stream }
	needs.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "far", Task: Task{Title: "Far"}, Engine: "Engine One", Model: "Small", State: RunRunning}}, nil
	}
	far := make(chan Event)
	needs.Work.Watch = func(context.Context, string) (<-chan Event, bool) { return far, true }
	s := sit(t, needs)
	s.lastHas("Engine One Large Thorough · Manual")
	s.say(w, "hello")
	s.ends(w, Event{Kind: Context, Conversation: "c9", Used: 7, Size: 100}, Event{Kind: Finished})
	s.lastHas("context 7%")

	s.menu("Functions")
	s.tap("  Build")
	s.sees("Engine Two Swift")
	s.press("a pond")
	s.tap("[ Give it to a worker ]")
	s.lastHas("Engine Two Swift · On Request")
	s.show("A WORKER")
	if line := s.last(); strings.Contains(line, "Manual") || strings.Contains(line, "context") {
		t.Fatalf("the last line is about the conversation: %q", line)
	}
	stream <- Event{Kind: PermissionChanged, Job: "j1", Permission: "read"}
	s.lastHas("Engine Two Swift · Read Only")
	s.tap("[ Back to the conversation ]")
	s.lastHas("Engine One Large Thorough · Manual")
	close(stream)

	// One that was begun elsewhere, with an engine that does not say what its workers begin in.
	s.menu("Functions")
	s.tap("  All workers", "  Far", "[ Watch it work ]")
	s.lastHas("Engine One Small · Working")
	close(far)
}

// What Settings say about new conversations reaches one in which nothing was said
// yet, unless the user has chosen there; one that has begun stays as it is.
func TestSettingsReachTheEmptyConversation(t *testing.T) {
	w, needs := permitted()
	engines, usual := needs.Engines, "ask"
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, choice, err := engines(ctx)
		all[0].UsualPermission = usual
		return all, choice, err
	}
	needs.Settings.List = func(context.Context) ([]SettingGroup, error) {
		return []SettingGroup{{Heading: "Conversations", Settings: []Setting{{ID: "p", Title: "Start with", Kind: SettingChoice, Default: true,
			Parts: []SettingPart{{Options: []SettingOption{{ID: "ask", Name: "To Manual"}, {ID: "plan", Name: "To Plan"}, {ID: "auto", Name: "To Auto"}}}}}}}}, nil
	}
	needs.Settings.Set = func(_ context.Context, _, option string) error { usual = option; return nil }
	s := sit(t, needs)
	s.lastHas("Manual")
	set := func(option, then string) {
		t.Helper()
		s.menu("Settings")
		s.tap("  Start with", "  "+option)
		s.lastHas(then)
		if !strings.Contains(s.glass.text(), "Start with") || strings.Contains(s.glass.text(), "could not") {
			t.Fatalf("the page of settings was disturbed:\n%s", s.glass.text())
		}
		s.tap("[ Close ]")
		s.gone("[ Close ]")
	}
	set("To Plan", "Plan Mode")
	// Also after another engine and back, which chooses no mode.
	s.pick("Swift", "● Swift")
	s.lastHas("Read Only")
	s.pick("Large", "● Large")
	set("To Auto", "· Auto ·")

	s.allowed(s.say(w, "first"), "", "one", "")
	s.ends(w, Event{Kind: Finished, Conversation: "c9"})
	set("To Manual", "· Auto ·")
	s.menu("Permissions") // asks for the engines again
	s.sees("● Auto")
	time.Sleep(40 * time.Millisecond)
	s.lastHas("· Auto ·")
	s.tap("[ Close ]", "[ New conversation ]")
	s.lastHas("Manual")

	s.pick("Plan Mode", "● Plan Mode")
	set("To Auto", "Plan Mode")
	time.Sleep(40 * time.Millisecond)
	s.lastHas("Plan Mode")
}

// Only a setting that is not about the look asks for the engines again, once, also
// when it was changed in the Web window. A message that is sent meanwhile begins in
// the new mode, and that one stays.
func TestSettingsChangedElsewhere(t *testing.T) {
	w, needs := permitted()
	engines, looks := needs.Engines, make(chan Look)
	var mu sync.Mutex
	usual, calls := "ask", 0
	hold := make(chan struct{})
	close(hold)
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, choice, err := engines(ctx)
		mu.Lock()
		calls++
		all[0].UsualPermission = usual
		wait := hold
		mu.Unlock()
		<-wait
		return all, choice, err
	}
	var s *seat
	asked := func(want int) {
		t.Helper()
		s.until("ask for the engines", func() bool { mu.Lock(); defer mu.Unlock(); return calls >= want })
		time.Sleep(40 * time.Millisecond) // and not once more
		mu.Lock()
		defer mu.Unlock()
		if calls != want {
			t.Fatalf("the engines were asked for %d times, not %d", calls, want)
		}
	}
	change := func(to string, wait chan struct{}) {
		mu.Lock()
		usual, hold = to, wait
		mu.Unlock()
		looks <- Look{Appearance: "light", StatusLine: usualLine}
	}
	free := hold
	needs.Settings.Look = func(context.Context) <-chan Look { return looks }
	needs.Settings.List = func(context.Context) ([]SettingGroup, error) {
		return []SettingGroup{{Heading: "Conversations", Settings: []Setting{{ID: "p", Title: "Start with", Kind: SettingChoice, Default: true,
			Parts: []SettingPart{{Options: []SettingOption{{ID: "plan", Name: "To Plan"}}}}}}}}, nil
	}
	needs.Settings.Set = func(context.Context, string, string) error {
		change("plan", free)
		return nil
	}
	s = sit(t, needs)
	defer close(looks)
	looks <- Look{Appearance: "dark", StatusLine: usualLine}
	s.lastHas("Manual")
	looks <- Look{Appearance: "light", StatusLine: usualLine}
	asked(1)
	s.menu("Settings")
	s.tap("  Start with", "  To Plan")
	s.lastHas("Plan Mode")
	asked(2)
	s.tap("[ Close ]")
	s.gone("[ Close ]")

	slow := make(chan struct{})
	change("auto", slow)
	asked(3)
	s.allowed(s.say(w, "first"), "", "one", "")
	w.stream <- Event{Kind: TextPiece, Conversation: "c9", Text: "Hm."}
	s.sees("Hm.")
	close(slow)
	s.lastHas("· Auto ·")
	s.ends(w, Event{Kind: Finished})
	change("ask", free) // for new conversations and for work, not for this one
	asked(4)
	s.menu("Permissions") // asks for them again
	asked(5)
	s.sees("● Auto")
	s.lastHas("· Auto ·")
}

// A limit is never cut in the middle, and the one that runs out first goes last.
func TestLimitsInTheLastLine(t *testing.T) {
	const both = "Codex 5h limit 99% left · Codex Weekly limit 5% left"
	for _, c := range []struct {
		cols       int
		has, hasNo string
	}{{160, both, "…"}, {120, "· Codex Weekly 5% left · 5h 99% left  ", "…"}, {105, "· Codex Weekly 5% left  ", "99%"}, {80, "context 7%  ", "Codex W"}} {
		status := screen.Status{Web: screen.Button{ID: "w", Label: "Open in browser"}, Parts: []screen.Part{{Text: "demo"},
			{Text: "Codex 6.3 Astra Low", Keep: true}, {Text: "Read-only"}, {Text: "Ready", Main: true}, {Text: "context 7%"},
			{Text: both, Shorter: shorterLimits(both)}}}
		f := (&screen.Screen{}).Paint(screen.View{Cols: c.cols, Rows: 30, Status: status, Writing: screen.Writing{Rows: []string{""}}})
		line := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(f.Painted[len(f.Painted)-1], "")
		if !strings.Contains(line, c.has) || strings.Contains(line, c.hasNo) || uniseg.StringWidth(line) > c.cols {
			t.Errorf("%d cells: %q", c.cols, line)
		}
	}
	if got := shorterLimits("Claude Code 5h limit 80% left · Codex Weekly limit 9% left · Codex 5h limit 50% left"); got[0] != "Codex Weekly 9% left · 5h 50% left · Claude Code 5h 80% left" {
		t.Errorf("three limits are %q", got)
	}
	if got := shorterLimits("all is well"); got == nil || len(got) > 0 {
		t.Errorf("other words became %q", got)
	}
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
