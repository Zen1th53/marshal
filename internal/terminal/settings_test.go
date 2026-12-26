package terminal

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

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

// What an option does stands under it, and a click on that chooses too.
func TestSettingsSayWhatAnOptionDoes(t *testing.T) {
	_, needs := joined()
	set := make(chan string, 4)
	needs.Settings = Settings{
		Set: func(_ context.Context, id, option string) error { set <- id + "=" + option; return nil },
		List: func(context.Context) ([]SettingGroup, error) {
			return []SettingGroup{{Heading: "Begin", Settings: []Setting{
				{ID: "m", Title: "Permissions", Kind: SettingChoice, Words: "Ask", Default: true, Parts: []SettingPart{{Title: "Engine One",
					Options: []SettingOption{{ID: "ask", Name: "Ask", Chosen: true}, {ID: "free", Name: "Free"}},
					About:   map[string]string{"free": "Asks for nothing at all."}}}},
				{ID: "k", Title: "Memory", Kind: SettingOnOff, Words: "On", Default: true, Parts: []SettingPart{{
					Options: []SettingOption{{ID: "on", Name: "On", Chosen: true}, {ID: "off", Name: "Off"}}, About: map[string]string{"on": "Water at dusk"}}}},
			}}}, nil
		},
	}
	s := sit(t, needs)
	s.tap("[ Actions ]", "  Settings")
	s.sees("Water at dusk")
	s.tap("  Permissions")
	s.sees("Asks for nothing at all.")
	s.show("SETTINGS")
	s.tap("Asks for nothing at all.")
	s.did(set, "m=free")
}
