package marshal

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// "Grow the branch …?" for an order that was given on the page stands in the terminal too and can
// be answered there. The order is there once, from the question to the worker.
func TestTheTerminalKnowsWhatThePageIsAsked(t *testing.T) {
	w := plant(t, map[string]string{
		"go.mod":         "module example.invalid/shop\n\ngo 1.22\n",
		"price/price.go": "package price\n\nfunc Total(cents, n int) int { return cents * n }\n",
		"web/web.go":     "package web\n\nimport \"example.invalid/shop/price\"\n\nfunc Show() { println(price.Total(350, 2)) }\n",
		"main.go":        "package main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
		"store/store.go": "package store\n\nimport \"example.invalid/shop/web\"\n\nvar Show = web.Show\n",
	})
	w.playing(`"files":["main.js"]`, `"files":["main.go","go.mod","store/"]`, `"files":["screens/"]`, `"files":["web/"]`, `"files":["lists/"]`, `"files":["price/"]`,
		"when: customers\n", "when: member\n"+writes("price/member/member.go", "package member\n\nfunc Off(n int) int { return n / 20 }")+"  say: Members pay less.\n\nwhen: customers\n")
	w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
	w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
	glass := w.r.needsOfTerminal(nil).Work
	orders := func() (id, question string) {
		t.Helper()
		w.p.do("work", "build", map[string]any{"text": "Grow the branch price/member: a Go function Off for each member."})
		w.p.card() // the page is asked
		all := glass.Jobs()
		if len(all) != 1 || all[0].Waits == "" {
			t.Fatalf("the terminal has %+v", all)
		}
		events, runs := glass.Watch(t.Context(), all[0].ID)
		if !runs {
			t.Fatal("the terminal cannot follow it")
		}
		e := <-events
		if e.Kind != terminal.Question || e.Job != all[0].ID {
			t.Fatalf("the terminal is asked %+v", e)
		}
		return e.Job, e.QuestionID
	}
	job, question := orders()
	if err := glass.AnswerJob(job, question, "no"); err != nil {
		t.Fatal(err)
	}
	w.p.until("the end of it on the page too", func(f frame) bool {
		return len(glass.Jobs()) == 0 && !strings.Contains(f.raw, "Grow the branch price/member for")
	})
	job, question = orders()
	names, end, over := map[string]bool{}, make(chan bool), make(chan int)
	go func() {
		most := 0
		for {
			select {
			case <-end:
				over <- most
				return
			default:
				all := glass.Jobs()
				most = max(most, len(all))
				for _, j := range all {
					names[j.ID] = true
				}
			}
		}
	}()
	if err := glass.AnswerJob(job, question, "grow"); err != nil {
		t.Fatal(err)
	}
	run := w.run("the work", "member", finished)
	close(end)
	if most := <-over; most != 1 || len(names) != 1 || run.ID != job {
		t.Errorf("at most %d at once, named %v, the run %s", most, names, run.ID)
	}
}
