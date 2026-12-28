package terminal

import (
	"context"
	"strings"
	"testing"
)

// A worker changed the inputs of a function that another branch calls. That the project would not
// build is read on the card and on the page of the work, above the button that merges it.
func TestWorkThatDoesNotBuildIsSaidBeforeItsMerge(t *testing.T) {
	const notice = "The project does not build with this work: web/web.go:7:40: not enough arguments in call to price.Total."
	const also = "The worker also asks for a change in web/web.go, which belongs to another branch. Marshal does not make it by itself: order it too, or a part of this work may do nothing. What is to change stands at the end of the report."
	for name, check := range map[string]*TreeCheck{
		"no findings": nil,
		"old breaks":  {Findings: oldBreaks},
	} {
		t.Run(name, func(t *testing.T) {
			_, n := joined()
			r := Run{ID: "private-key", Decision: "shown", Task: Task{Title: "A signfee inside the total"}, State: RunFinished, Branch: "work", Into: "main",
				Files: 1, Added: 2, Removed: 2, Why: notice + " " + also, TreeCheck: check,
				Report: "Total takes the wrapped pieces now.\n\nJoin: web/web.go change the call to price.Total(350, 2, 0)"}
			n.Work.Runs = func() ([]Run, error) { return []Run{r}, nil }
			n.Work.Accept = func(context.Context, string, string, string) (Delivery, error) { return Delivery{}, nil }
			s := sit(t, n)
			s.sees("A result waits for you")
			if check != nil {
				s.sees("A signfee")
				s.reads(notice)
				s.show("card")
			}
			s.treeClick("A result waits for you")
			s.sees("[ Merge it into main ]")
			s.reads(notice)
			text := s.flat()
			if strings.Index(text, notice) > strings.Index(text, "[ Merge it into main ]") {
				t.Fatalf("the merge is offered first:\n%s", s.glass.text())
			}
			s.show("work")
		})
	}
}
