package marshal

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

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

// goesAway is twoHomes whose second account is gone from the moment when it is to be used.
type goesAway struct {
	twoHomes
	gone *atomic.Bool
}

func (h goesAway) Accounts() []engines.Account {
	all := h.twoHomes.Accounts()
	for i := range all {
		if all[i].Usual {
			all[i].ID = all[i].Engine
		}
	}
	if h.gone.Load() {
		all = slices.DeleteFunc(all, func(a engines.Account) bool { return a.ID == "second" })
	}
	return all
}

func (h goesAway) WithRoom(engine, account string) []engines.Account {
	return slices.DeleteFunc(h.Accounts(), func(a engines.Account) bool { return a.Engine != engine || a.ID == account })
}

func (h goesAway) OpenTelling(ctx context.Context, o engines.Order, say func(string)) (engines.Session, *engines.Failure) {
	if o.Account == "second" {
		h.gone.Store(true)
		return "", &engines.Failure{Text: goneLine, AccountGone: true}
	}
	return h.twoHomes.OpenTelling(ctx, o, say)
}

const goneLine = "The account that was chosen is not on this computer any more. Choose another one."

// beginGone chose the second account in Settings, and it went away since.
func beginGone(t *testing.T, folder string) (*root, goesAway) {
	t.Helper()
	alone(t)
	e := goesAway{twoHomes{builder{planning{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 99), opened: make(chan engines.Order, 99), answers: make(chan string)},
		make(chan struct{}, 9), true, make(chan struct{}, 9)}, make(chan struct{}, 9)}}, new(atomic.Bool)}
	r := beginWith(t, e, folder, t.TempDir())
	p, f := startPage(t, r)
	p.do("settings", "set", map[string]any{"id": "accounts", "option": f.partOption(t, "accounts", "Claude Code", "b…@example.org")})
	e.gone.Store(true)
	return r, e
}

// When the chosen account is not here any more, a conversation asks with one click for each
// other account, sends nothing before, and goes on with the chosen one.
func TestGoneAccountIsAskedInTheConversation(t *testing.T) {
	r, e := beginGone(t, t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Begin")
	f = p.until("the question", asks)
	if !strings.Contains(f.raw, goneLine) || len(e.got) != 0 || len(e.opened) != 0 {
		t.Fatalf("not asked before something went out: %d messages, %d sessions, %+v", len(e.got), len(e.opened), f.Decision)
	}
	p.decide(f, "Go on with Claude Code (a…@example.org)", "")
	f = p.until("the reply", complete)
	if o := next(t, e.opened); o.Account != "claude" || said(f) != "All done." {
		t.Errorf("opened with %q: %q", o.Account, said(f))
	}

	// The terminal window gets the same question.
	window, answered := r.needsOfTerminal(nil), false
	for ev := range window.Send(t.Context(), terminal.Message{Text: "Another matter", Engine: "claude"}) {
		if ev.Kind == terminal.Question {
			if !strings.Contains(ev.Text, goneLine) || !strings.Contains(ev.Choices[0].Label, "a…@example.org") {
				t.Fatalf("not the question: %+v", ev)
			}
			if err := window.AnswerIn(t.Context(), ev.Conversation, ev.QuestionID, ev.Choices[0].ID); err != nil {
				t.Fatal(err)
			}
			answered = true
		}
	}
	if o := next(t, e.opened); !answered || o.Account != "claude" {
		t.Errorf("asked: %v, opened with %q", answered, o.Account)
	}
}

// A worker whose account is gone does nothing with another one. It waits, and in each window
// one click gives it another account.
func TestGoneAccountIsAskedForAWorker(t *testing.T) {
	for _, where := range []string{"page", "terminal"} {
		t.Run(where, func(t *testing.T) {
			git, folder := gitHere(t), t.TempDir()
			r, e := beginGone(t, folder)
			defer r.close()
			repository(t, git, folder)
			p, _ := startPage(t, r)
			p.do("work", "build", map[string]any{"text": "Make made.txt"})
			var d struct {
				Places struct {
					Work struct {
						Runs []struct {
							ID                string
							AccountGone, Held bool
							Busy              bool // its buttons are off
							Limit             any
							Accounts          []struct{ ID, Name string }
						}
					}
				}
			}
			soonTrue(t, "the other account on the page", func() bool {
				_ = json.Unmarshal([]byte(p.get("/api/board")), &d)
				runs := d.Places.Work.Runs
				return len(runs) == 1 && runs[0].AccountGone && runs[0].Held && !runs[0].Busy && len(runs[0].Accounts) == 1
			})
			run := d.Places.Work.Runs[0]
			if run.Limit != nil || run.Accounts[0].ID != "claude" || run.Accounts[0].Name != "a…@example.org" || len(e.opened) != 0 {
				t.Fatalf("offered: %+v, %d sessions", run, len(e.opened))
			}
			over := make(chan struct{})
			if where == "page" {
				close(over)
				p.do("work", "goon", map[string]any{"id": run.ID, "account": "claude"})
			} else {
				window := r.needsOfTerminal(nil).Work
				all, err := window.Runs()
				if err != nil || len(all) != 1 || !all[0].AccountGone || all[0].Settled {
					t.Fatalf("not in the terminal: %+v %v", all, err)
				}
				if a := window.Accounts(run.ID); len(a) != 1 || a[0].ID != "claude" {
					t.Fatalf("the terminal offers %+v", a)
				}
				go func() {
					defer close(over)
					for range window.GoOnWith(context.Background(), run.ID, "claude") {
					}
				}()
			}
			if o := next(t, e.opened); o.Engine != "claude" || o.Account != "claude" {
				t.Fatalf("opened with %q %q", o.Engine, o.Account)
			}
			soonTrue(t, "the end", func() bool {
				all, _ := r.work.Runs()
				return len(all) == 2 && len(r.work.Jobs()) == 0
			})
			<-over
		})
	}
}
