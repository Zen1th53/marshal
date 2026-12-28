package conversation

import (
	"context"
	"slices"
	"testing"
)

// What the engine gives up and writes anew stands once in the kept reply.
func TestWrittenAnewIsKeptOnce(t *testing.T) {
	step := Event{Kind: ActivityStep, Activity: Activity{ID: "a", Title: "Run", State: ActivityDone}}
	piece := func(s string) Event { return Event{Kind: TextPiece, Text: s} }
	anew := func(s string) Event { return Event{Kind: WrittenAnew, Text: s} }
	for name, c := range map[string]struct {
		told  []Event
		want  []string
		shown bool
	}{
		"the whole text": {[]Event{step, piece("The page is "), piece("rea"), anew("The page is rea"), piece("The page is ready.")}, []string{"The page is ready."}, true},
		"its end":        {[]Event{piece("First. "), piece("The pa"), anew("The pa"), piece("The page.")}, []string{"First. The page."}, true},
		"behind a thought": {[]Event{piece("The pa"), {Kind: Thinking, On: true, Text: "Hm"}, {Kind: Thinking}, anew("The pa"), piece("The page.")},
			[]string{"The page."}, true},
		"tried again":    {[]Event{piece("The pa"), {Kind: TriesAgain, Text: "Lost."}, anew("The pa"), piece("The page.")}, []string{"The page."}, true},
		"behind a step":  {[]Event{piece("The pa"), step, anew("The pa"), piece("The page.")}, []string{"The pa", "The page."}, false},
		"not what stood": {[]Event{piece("The pa"), anew("Other"), piece("ge.")}, []string{"The page."}, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := connected(Needs{Store: memoryStore(), Engine: scripted(append(c.told, Event{Kind: Finished})...)})
			all := rest(t, h.Take(context.Background(), Message{Text: "Go"}))
			if shown := slices.ContainsFunc(all, func(e Event) bool { return e.Kind == WrittenAnew }); shown != c.shown {
				t.Errorf("told on: %v", shown)
			}
			var got []string
			for _, p := range last(t, h, all[0].Conversation).Reply {
				if p.Text != "" {
					got = append(got, p.Text)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("kept %q, not %q", got, c.want)
			}
		})
	}
}
