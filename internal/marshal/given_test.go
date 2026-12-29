package marshal

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
)

// steps are the steps of the newest job as the page draws them, by title.
func (p *page) steps() map[string]string {
	p.t.Helper()
	var d struct {
		Places struct {
			Work struct {
				Jobs []struct {
					State string
					Steps []struct{ Title, State string }
				}
			}
		}
	}
	body := p.get("/api/board")
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		p.t.Fatal(err)
	}
	all := map[string]string{}
	if jobs := d.Places.Work.Jobs; len(jobs) > 0 {
		for _, s := range jobs[len(jobs)-1].Steps {
			all[s.Title] = s.State
		}
	}
	return all
}

// A worker asks, and the user says no in the terminal while the page has its work open. The step
// that it leaves out is declined on the page too, and has not failed. After a yes it is a failure.
func TestANoInTheTerminalIsNoFailureOnThePage(t *testing.T) {
	for _, from := range []string{"page", "terminal"} {
		for press, want := range map[string]string{"No": "declined", "Yes": "failed"} {
			t.Run("begun in the "+from+" "+press, func(t *testing.T) {
				e := refusing{answers: make(chan string), goOn: make(chan struct{})}
				defer close(e.goOn)
				g, r, _ := inTerminalWith(t, t.TempDir(), t.TempDir(), func(h *engines.Head) engineBranch { e.Head = h; return e })
				g.sees("Ready")
				p := visit(t, r)
				p.until("the engine", func(f frame) bool { return f.Conversation.Facts.Model.Current != "" })
				if from == "page" {
					p.do("work", "build", map[string]any{"text": "Paint the fence"})
				} else {
					g.pressesTo("[ Functions ]", "  Build ")
					g.pressesTo("  Build ", "What is to be built?")
					g.writes("Paint the fence", "[ Give it to a worker ]")
				}
				g.sees("Change fence.txt?")
				p.card()
				g.pressesAway("[ " + press + " ]")
				soonTrue(t, "the end of the step on the page", func() bool {
					now := p.steps()["Change fence.txt"]
					return now != "" && now != "started" && now != "running" && strings.Contains(p.get("/api/board"), "I left the fence.")
				})
				if now := p.steps()["Change fence.txt"]; now != want {
					t.Errorf("the step is %q on the page after %q in the terminal", now, press)
				}
			})
		}
	}
}
