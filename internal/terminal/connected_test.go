package terminal

import (
	"context"
	"strings"
	"testing"
)

const (
	asksForFee = "price/price.go add gift_wrap_fee.Fee(wrapped) to the total returned by Total, with the wrapped count passed in as a new argument\nprice/node.json list gift_wrap_fee as a child"
	doesNot    = "The project does not build with this connection: web/web.go:5:39: not enough arguments in call to price.Total"
	engineSays = "The engine that connected it says:\ngo build ./... fails in web/web.go at line 5, which passes two arguments."
	notJoined  = "The branch is not connected: The parent still needs a call or registration. Send the work back or keep it separate."
)

// oldBreaks are of a project whose folders pointed sideways before the work began.
var oldBreaks = []TreeFinding{
	{Text: "store/store.go, line 3: store points sideways to web. Only the root may use web. Write what store needs in store.", Existing: true},
	{Text: "web/web.go, line 3: web points sideways to price. Only the root may use price. Write what web needs in web.", Existing: true},
}

// flat is what stands on the screen as running text, however it was wrapped.
func (s *seat) flat() string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if strings.ContainsRune("│┃|", r) {
			return ' '
		}
		return r
	}, s.glass.text())), " ")
}

func (s *seat) reads(what string) {
	s.t.Helper()
	what = strings.Join(strings.Fields(what), " ")
	s.until("read once "+what, func() bool { return strings.Count(s.flat(), what) == 1 })
}

// Whether connected work builds, and why a connection failed, stands on the card and on the page
// of the work before the user can merge it, whatever is known about the tree.
func TestConnectionSaysWhatBroke(t *testing.T) {
	const unknown = "main.js, line 2: Could not check what is loaded here."
	const sideways = "price/price.go, line 3: price points sideways to store."
	for name, c := range map[string]struct {
		check     *TreeCheck
		connected bool
		button    string
	}{
		"does not build, no findings":    {nil, true, "Merge it into main"},
		"does not build, old breaks":     {&TreeCheck{Findings: oldBreaks}, true, "Merge it into main"},
		"does not build, a new break":    {&TreeCheck{Refused: true, First: sideways, Findings: []TreeFinding{{Text: sideways}}}, true, "Accept"},
		"failed connection, no findings": {nil, false, "Connect the branch"},
		"failed connection, not checked": {&TreeCheck{Unclear: true, First: unknown, Findings: []TreeFinding{{Text: unknown, Unknown: true}, oldBreaks[0]}}, false, "Connect the branch"},
		"failed connection, old breaks":  {&TreeCheck{Findings: oldBreaks}, false, "Connect the branch"},
	} {
		t.Run(name, func(t *testing.T) {
			_, n := joined()
			r := Run{ID: "private-key", Decision: "shown", Task: Task{Title: "Give refunds"}, State: RunFinished, Branch: "work", Into: "main", Files: 3,
				TreeCheck: c.check, Connections: []TreeJoin{{"link", asksForFee}}, CanUndoJoin: c.connected}
			said := []string{notJoined}
			if c.connected {
				said = []string{doesNot, engineSays}
			}
			r.Why = strings.Join(said, "\n")
			n.Work.Runs = func() ([]Run, error) { return []Run{r}, nil }
			n.Work.Accept = func(context.Context, string, string, string) (Delivery, error) { return Delivery{}, nil }
			n.Tree.Join = func(context.Context, string, string, string, bool) error { return nil }
			n.Tree.UndoJoin = func(context.Context, string, string) error { return nil }
			s := sit(t, n)
			s.sees("Give refunds")
			for _, words := range said {
				s.reads(words)
			}
			s.show("card")
			if strings.Contains(s.glass.text(), "Show all") {
				s.treeClick("Show all")
				s.sees("They were there before")
				for _, words := range said {
					s.reads(words)
				}
			}
			s.treeClick("A result waits for you")
			s.sees("[ Back ]")
			s.sees("[ " + c.button + " ]")
			for _, words := range said {
				s.reads(words)
			}
			s.show("work")
		})
	}
}

// Work that failed because it breaks the tree says so once.
func TestBreakIsNotToldTwice(t *testing.T) {
	const sideways = "price/price.go, line 3: price points sideways to store."
	_, n := joined()
	n.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "private-key", Decision: "shown", Task: Task{Title: "Give refunds"}, State: RunFailed, Branch: "work", Why: sideways,
			TreeCheck: &TreeCheck{Refused: true, First: sideways, Findings: []TreeFinding{{Text: sideways}}}}}, nil
	}
	s := sit(t, n)
	s.reads(sideways)
	s.treeClick("A result waits for you")
	s.sees("[ Back ]")
	s.reads("failed " + sideways + " └") // the card is still seen behind the page
}

// An engine can write a long report about its connection. What broke is still seen at once, and the
// buttons of the card can be reached.
func TestLongWordsOfAnEngineHideNothing(t *testing.T) {
	_, n := joined()
	long := strings.Repeat("The four calls in price_test.go pass two arguments, and web/web.go fails at lines 38 and 52.\n", 25)
	n.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "private-key", Decision: "shown", Task: Task{Title: "Give refunds"}, State: RunFinished, Branch: "work", Into: "main",
			TreeCheck: &TreeCheck{Findings: oldBreaks}, Connections: []TreeJoin{{"link", asksForFee}}, CanUndoJoin: true,
			Why: doesNot + "\nThe engine that connected it says:\n" + long}}, nil
	}
	n.Tree.UndoJoin = func(context.Context, string, string) error { return nil }
	s := sit(t, n)
	s.sees("Give refunds")
	s.show("long card")
	s.reads(doesNot)
	s.sees("[ Choose again ]")
	s.sees("[ Show all ]")
	s.treeClick("A result waits for you")
	s.sees("[ Back ]")
	s.reads(doesNot)
}
