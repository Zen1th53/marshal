package marshal

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// Another account of the same engine: chosen for work at its limit, and gone afterwards.

// twoHomes is the played engine with a second account. A task with "too much" meets the limit
// of the usual one.
type twoHomes struct{ builder }

var secondHome = engines.Account{Engine: "claude", ID: "second", Title: "Claude Code", Name: "~/.second", Email: "b…@example.org", SignIn: engines.SignedIn}

func (h twoHomes) Accounts() []engines.Account { return append(h.builder.Accounts(), secondHome) }

func (h twoHomes) WithRoom(engine, account string) []engines.Account {
	return slices.DeleteFunc(h.Accounts(), func(a engines.Account) bool { return a.Engine != engine || a.ID == account })
}

func (h twoHomes) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	if h.order.Account == "" && strings.Contains(m.Text, "too much") {
		m.Text += " too much" // see playedEngine
	}
	return h.builder.Send(ctx, s, m)
}

func beginTwoHomes(t *testing.T, folder string) (*root, twoHomes) {
	t.Helper()
	alone(t)
	e := twoHomes{builder{planning{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 99), opened: make(chan engines.Order, 99), answers: make(chan string)},
		make(chan struct{}, 9), true, make(chan struct{}, 9)}, make(chan struct{}, 9)}}
	return beginWith(t, e, folder, t.TempDir()), e
}

// One click lets work at its limit go on with another account of its engine, in both windows.
func TestAnotherAccountGoesOnWithTheWork(t *testing.T) {
	for _, where := range []string{"page", "terminal"} {
		t.Run(where, func(t *testing.T) {
			git, folder := gitHere(t), t.TempDir()
			r, e := beginTwoHomes(t, folder)
			defer r.close()
			repository(t, git, folder)
			p, _ := startPage(t, r)
			p.do("work", "build", map[string]any{"text": "This is too much"})
			var d struct {
				Places struct {
					Work struct {
						Runs []struct {
							ID    string
							Limit *struct{ Accounts []struct{ ID, Name string } }
						}
					}
				}
			}
			soonTrue(t, "the other account on the page", func() bool {
				_ = json.Unmarshal([]byte(p.get("/api/board")), &d)
				runs := d.Places.Work.Runs
				return len(runs) == 1 && runs[0].Limit != nil && len(runs[0].Limit.Accounts) == 1
			})
			run, one := d.Places.Work.Runs[0].ID, d.Places.Work.Runs[0].Limit.Accounts[0]
			if one.ID != "second" || one.Name != "b…@example.org" {
				t.Fatalf("offered: %+v", one)
			}
			for len(e.opened) > 0 {
				<-e.opened
			}
			if where == "page" {
				if got := p.ask("/api/do", map[string]any{"section": "work", "action": "goon", "id": run, "account": "third"}); got["status"] != "refused" {
					t.Fatalf("an account that was not offered: %v", got)
				}
				p.do("work", "goon", map[string]any{"id": run, "account": one.ID})
			} else {
				window := r.needsOfTerminal(nil).Work
				if all := window.Accounts(run); len(all) != 1 || all[0] != (terminal.Account{ID: one.ID, Name: one.Name}) {
					t.Fatalf("the terminal offers %+v", all)
				}
				go func() {
					for range window.GoOnWith(context.Background(), run, one.ID) {
					}
				}()
			}
			if o := next(t, e.opened); o.Engine != "claude" || o.Account != "second" {
				t.Fatalf("opened with %q %q", o.Engine, o.Account)
			}
			soonTrue(t, "the end", func() bool {
				all, _ := r.work.Runs()
				return len(all) == 2 && len(r.work.Jobs()) == 0
			})
		})
	}
}

// When the chosen account is not here any more, a conversation and a worker say so in one line
// and go on with the account of the settings.
func TestGoneAccountIsTold(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	const line = "The account that was chosen here is not on this computer any more. Claude Code goes on with the account of Settings."
	told := false
	for ev := range r.take(t.Context(), conversation.Message{Text: "Begin", Engine: "claude", Account: "second"}) {
		told = told || ev.Kind == conversation.Note && ev.Text == line
	}
	if !told || next(t, e.opened).Account != "" {
		t.Error("not told in the conversation")
	}
	p, _ := startPage(t, r)
	p.until("the line on the page", rawHas("goes on with the account of Settings"))

	window := r.needsOfTerminal(nil).Work
	for range window.Build(t.Context(), terminal.Task{Title: "Make made.txt", Do: "Make made.txt"}, terminal.Choice{}) {
	}
	runs, err := r.work.Runs()
	if err != nil || len(runs) != 1 {
		t.Fatalf("%+v %v", runs, err)
	}
	told = false
	for ev := range window.GoOnWith(t.Context(), runs[0].ID, "second") {
		told = told || ev.Text == line
	}
	if !told {
		t.Error("not told by the worker")
	}
}
