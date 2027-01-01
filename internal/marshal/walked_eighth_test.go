package marshal

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// What a walk with two real engines showed, replayed with the played one.

// The two do not agree and the user clicks whose way it is. The adviser is told of that click when
// it looks at the result. Where it only holds to its objection the turn is over: nothing is asked
// again and nothing says that they do not agree, in both windows and after a restart.
func TestTheAdviserKnowsWhoseWayWasChosen(t *testing.T) {
	const holds = "The adviser holds to what it said before you decided."
	for button, told := range map[string]string{
		"Go the lead's way":    "must follow its own last recommendation. It must reject yours.",
		"Go the adviser's way": "must follow your last recommendation. It must reject its own.",
	} {
		t.Run(button, func(t *testing.T) {
			git, folder, state := gitHere(t), t.TempDir(), t.TempDir()
			r, s := beginScripted(t, folder, state, map[string][]string{
				"codex": {"Round the sum once.\n\nVERDICT: GUIDANCE", "PRICES.md says so.\n\nVERDICT: OBJECT", "It still does.\n\nVERDICT: OBJECT",
					"The work is as decided. I would not have rounded so.\n\nVERDICT: ONLY THE CHOICE"},
				"claude": {"TO THE ADVISER:\nWhy only once?", "TO THE ADVISER:\nThe export needs lines.", "Done."}})
			repository(t, git, folder)
			s.before = func(engine string, n int) {
				if engine == "claude" && n == 3 {
					if err := os.WriteFile(filepath.Join(folder, "price.txt"), []byte("5 cents\n"), 0o600); err != nil {
						t.Error(err)
					}
				}
			}
			p, f := startPage(t, r)
			f = p.addSecond(f)
			p.say(f, "Round every price")
			p.decide(p.until("the question", asks), button, "")
			f, turn := p.both("the end", 1)
			look := s.last("codex")
			if s.sent("codex") != 4 || !strings.Contains(look, "The user decided after sending the message. Claude Code (opus) "+told) {
				t.Fatalf("%d messages to the adviser, the last:\n%s", s.sent("codex"), look)
			}
			check := func(when string, r *root, f frame, turn shownTurn) {
				t.Helper()
				past, err := pastOf(t, r)
				glass, _ := json.Marshal(past)
				if err != nil {
					t.Fatal(err)
				}
				if asks(f) || !strings.Contains(turn.Second.said(), holds) || !strings.Contains(string(glass), holds) {
					t.Errorf("%s: asked %+v, the page says\n%s\nand the terminal has\n%s", when, f.Decision, turn.Second.said(), glass)
				}
				after := turn.Second.said()[strings.Index(turn.Second.said(), "The work is as decided."):]
				for _, wrong := range []string{"They do not agree", "The adviser objects", "The adviser agrees", "did not say whether", "VERDICT"} {
					if strings.Contains(after, wrong) {
						t.Errorf("%s: beside it stands %q:\n%s", when, wrong, after)
					}
				}
			}
			check("live", r, f, turn)
			r.close()
			r, _ = beginScripted(t, folder, state, nil)
			defer r.close()
			p, f = startPage(t, r)
			p.conversation(f, "resume", p.conversation(f, "sessions", "").Sessions[0].ID)
			f, turn = p.both("the kept one", 1)
			check("after a restart", r, f, turn)
		})
	}
}

// The card asks about the order that the adviser is against, and says which one it is.
func TestTheQuestionNamesTheOrder(t *testing.T) {
	r, s := beginScripted(t, t.TempDir(), t.TempDir(), map[string][]string{
		"codex":  {"Vouchers are never reduced, by law.\n\nVERDICT: AGAINST THE ORDER", "I stand by it: vouchers are never reduced.\n\nVERDICT: AGAINST THE ORDER", "VERDICT: AGREE"},
		"claude": {"TO THE ADVISER:\nThe user asks for it.", "Done."}})
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Vouchers get 10 percent off too.")
	f = p.until("the question", asks)
	if !strings.Contains(f.raw, "advises against something that you ordered: “Vouchers are never reduced, by law.”") {
		t.Errorf("the card does not say what it is about: %+v", f.Decision)
	}
	p.decide(f, "Do what I ordered", "")
	p.both("the end", 1)
	if got := s.last("claude"); !strings.Contains(got, "Your adviser said, “Vouchers are never reduced, by law.”") ||
		!strings.Contains(got, "The user confirmed the original order. Carry it out in full.") {
		t.Errorf("the lead was told:\n%s", got)
	}
}

// Work in a new branch is declined whose folder above never had a card. The real map and a real Git
// take the new folder away again, and both windows say so.
func TestDeclineWithoutACardAbove(t *testing.T) {
	for _, window := range []string{"page", "terminal"} {
		t.Run(window, func(t *testing.T) {
			w := plant(t, map[string]string{
				"go.mod":         "module example.invalid/shop\n\ngo 1.22\n",
				"price/price.go": "package price\n\nfunc Total(cents, n int) int { return cents * n }\n",
				"web/web.go":     "package web\n\nimport \"example.invalid/shop/price\"\n\nfunc Show() { println(price.Total(350, 2)) }\n",
				"main.go":        "package main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
				"store/store.go": "package store\n\nimport \"example.invalid/shop/web\"\n\nvar Show = web.Show\n",
			})
			w.playing(`"files":["main.js"]`, `"files":["main.go","go.mod","store/"]`, `"files":["screens/"]`, `"files":["web/"]`, `"files":["lists/"]`, `"files":["price/"]`,
				"when: customers\n", "when: coupon\n"+writes("price/coupon/coupon.go", "package coupon\n\n// Off takes a coupon off.\nfunc Off(cents int) int { return cents - 500 }\n")+"  say: The coupon is there.\n\nwhen: customers\n")
			w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
			w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
			if asked, head := w.ordersIn("Grow the branch price/coupon: a Go function that takes the cents of a coupon off."); len(asked) != 1 || head != "price/coupon" {
				t.Fatalf("asked %q, begun in %q", asked, head)
			}
			k := w.run("the work", "coupon", finished)
			if !w.has("price/coupon/node.json") || w.has("price/node.json") {
				t.Fatal("no branch was grown, or price has a card, so this is not the case")
			}
			note := w.declines(window, k)
			if !strings.Contains(note, "The folder price/coupon, which was new for this work, is gone from your branch main too") {
				t.Errorf("it says %q", note)
			}
			if w.has("price/coupon/node.json") || !w.has("price/price.go") {
				t.Error("the folder is still there, or more is gone")
			}
			if left := w.says("status", "--porcelain"); left != "" {
				t.Errorf("not committed: %s", left)
			}
		})
	}
}

// declines declines a work in one of the windows and returns what is said then.
func (w *wood) declines(window string, k web.Run) string {
	w.Helper()
	if window == "terminal" {
		needs := w.r.needsOfTerminal(nil).Work
		d, err := needs.Decline(w.Context(), k.ID, versionIn(w.T, needs, k.ID))
		if err != nil {
			w.Fatal(err)
		}
		return d.Note
	}
	said := w.p.ask("/api/do", map[string]any{"section": "work", "action": "decline", "id": k.ID, "decision": k.Decision})
	if said["status"] != "done" {
		w.Fatalf("not declined: %v", said)
	}
	of, _ := said["delivery"].(map[string]any)
	note, _ := of["note"].(string)
	return note
}

// A worker changes the sentence on the card of its branch, and meanwhile the user orders a second
// branch below it, which stands in the line beneath. One Accept brings the first work, and the card
// keeps both.
func TestASecondBranchDoesNotBlockTheFirstWork(t *testing.T) {
	w := reportShop(t)
	w.playing("when: customers\n", "when: percent\n"+writes("price/price.go", "// Package price works out what a customer pays.\npackage price\n\n// Total is the price of n pieces, less 10 percent from five on.\nfunc Total(cents, n int) int {\n\tif n >= 5 {\n\t\treturn cents * n * 9 / 10\n\t}\n\treturn cents * n\n}")+
		writes("price/node.json", `{"address":"price","does":"Works out what a customer pays, with the discount.","children":[]}`)+"  say: Five or more cost less.\n\n"+
		"when: stamp\n"+writes("price/stamp/stamp.go", "package stamp\n\n// Fee is what a stamp costs.\nfunc Fee() int { return 85 }")+"  say: The stamp is there.\n\nwhen: customers\n")
	if asked, head := w.ordersIn("10 percent off in price/price.go when somebody buys five or more pieces of one good."); len(asked) != 0 || head != "price" {
		t.Fatalf("asked %q, begun in %q", asked, head)
	}
	w.run("the discount", "10 percent", finished)
	w.p.do("work", "build", map[string]any{"text": "Grow the branch price/stamp: a Go function Fee that gives the cents of a stamp."})
	job, question, _ := w.p.card()
	w.p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "grow"})
	soonTrue(t, "the new branch on the card", func() bool {
		return strings.Contains(w.read("price/node.json"), "stamp") && w.says("status", "--porcelain") == ""
	})
	if why := w.accept(w.run("the discount again", "10 percent", finished)); why != "" {
		t.Fatalf("not merged by one Accept: %q", why)
	}
	card := w.read("price/node.json")
	if !strings.Contains(card, "with the discount") || !strings.Contains(card, "stamp") || !strings.Contains(w.read("price/price.go"), "9 / 10") {
		t.Errorf("the card does not keep both: %s", card)
	}
	if left := w.says("status", "--porcelain"); left != "" {
		t.Errorf("not committed: %s", left)
	}
}

// The model that is chosen for the adviser is the one that the engine is asked for, from both
// windows. Claude Code itself can answer with another one in the mode in which it only reads, and
// then its real name is shown.
func TestTheAdviserIsAskedForAsChosen(t *testing.T) {
	for _, window := range []string{"page", "terminal"} {
		t.Run(window, func(t *testing.T) {
			r, d := beginDuo(t, t.TempDir(), t.TempDir())
			defer r.close()
			if window == "page" {
				for range r.needsOfWeb().Conversation.Send(t.Context(), web.Message{Text: "Look at it", Engine: "codex", Model: "gpt", Second: &web.Voice{Engine: "claude", Model: "haiku"}}) {
				}
			} else {
				for range r.needsOfTerminal(nil).Send(t.Context(), terminal.Message{Text: "Look at it", Engine: "codex", Model: "gpt", Second: terminal.Choice{EngineID: "claude", ModelID: "haiku"}}) {
				}
			}
			o := d.last(t, "claude").order
			if !o.Advises || o.Model != "haiku" || d.last(t, "codex").order.Advises {
				t.Errorf("the adviser was opened as %+v", o)
			}
		})
	}
}

// refusing is a worker that asks before it changes a file. After a no it leaves that out, which an
// engine tells as a failed step, and goes on.
type refusing struct {
	*engines.Head
	answers chan string
	goOn    chan struct{}
}

func (e refusing) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	if !strings.HasPrefix(m.Text, "You do one task") {
		return e.Head.Send(ctx, s, m)
	}
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		step := func(state engines.State) {
			out <- engines.Event{Kind: engines.KindActivity, Activity: engines.Activity{ID: "1", Title: "Change fence.txt", State: state}}
		}
		step(engines.Started)
		out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: "own", Text: "Change fence.txt?",
			Choices: []engines.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
		<-e.answers
		step(engines.Broken)
		out <- engines.Event{Kind: engines.KindText, Text: "I left the fence."}
		<-e.goOn
		out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Played"}}
	}()
	return out
}

func (e refusing) Answer(_ engines.Session, _, choice string) *engines.Failure {
	e.answers <- choice
	return nil
}

// A worker asks, and the user says no on the page while its work is open in the terminal. The step
// that it leaves out is declined there too, and has not failed.
func TestANoOnThePageIsNoFailureInTheTerminal(t *testing.T) {
	e := refusing{answers: make(chan string), goOn: make(chan struct{})}
	defer close(e.goOn)
	g, r, _ := inTerminalWith(t, t.TempDir(), t.TempDir(), func(h *engines.Head) engineBranch { e.Head = h; return e })
	g.sees("Ready")
	g.pressesTo("[ Actions ]", "  Functions")
	g.pressesTo("  Functions", "  Build ")
	g.pressesTo("  Build ", "What is to be built?")
	g.writes("Paint the fence", "[ Give it to a worker ]")
	g.sees("Change fence.txt?")
	p := visit(t, r)
	job, question, _ := p.card()
	p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "n"})
	g.sees("I left the fence.")
	g.sees("– Change fence.txt")
	g.sees("→ No")
	if all := g.shown(); strings.Contains(all, "✗") {
		t.Errorf("a no stands there as a failure:\n%s", all)
	}
}

// The same, while the window has taken the click and not yet put it on its screen when it asks what
// still waits. It learns there that the question is closed, and only then what was clicked.
func TestANoOnThePageThatComesAfterTheAsking(t *testing.T) {
	e := refusing{answers: make(chan string), goOn: make(chan struct{})}
	defer close(e.goOn)
	begun, asked := make(chan struct{}), make(chan struct{})
	g, r, _ := inTerminalShown(t, t.TempDir(), t.TempDir(), func(h *engines.Head) engineBranch { e.Head = h; return e }, func(ctx context.Context, r *root, _ bool) error {
		needs := r.needsOfTerminal(nil)
		build := needs.Work.Build
		needs.Work.Build = func(ctx context.Context, task terminal.Task, with terminal.Choice) <-chan terminal.Event {
			return relay(build(ctx, task, with), func(e terminal.Event) terminal.Event {
				if e.Kind == terminal.Answered {
					close(begun)
					<-asked
				}
				return e
			})
		}
		r.terminal.Connect(needs)
		return r.terminal.Run(ctx)
	})
	g.sees("Ready")
	g.pressesTo("[ Actions ]", "  Functions")
	g.pressesTo("  Functions", "  Build ")
	g.pressesTo("  Build ", "What is to be built?")
	g.writes("Paint the fence", "[ Give it to a worker ]")
	g.sees("Change fence.txt?")
	p := visit(t, r)
	job, question, _ := p.card()
	p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "n"})
	next(t, begun)
	g.waits("the end of the question", func() bool { _, _, is := g.find("✓ Answered"); return is })
	close(asked)
	g.sees("I left the fence.")
	g.sees("→ No")
	g.sees("– Change fence.txt")
	if all := g.shown(); strings.Contains(all, "✗") {
		t.Errorf("a no stands there as a failure:\n%s", all)
	}
}

// twice is a worker that asks for two steps at once. A step that gets its answer is left out.
type twice struct {
	*engines.Head
	answers chan string
	goOn    chan struct{}
}

func (e twice) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	if !strings.HasPrefix(m.Text, "You do one task") {
		return e.Head.Send(ctx, s, m)
	}
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		step := func(id string, state engines.State) {
			out <- engines.Event{Kind: engines.KindActivity, Activity: engines.Activity{ID: id, Title: "Change " + id + ".txt", State: state}}
		}
		for _, id := range []string{"one", "two"} {
			step(id, engines.Started)
			out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: id, Text: "Change " + id + ".txt?",
				Choices: []engines.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
		}
		for range 2 {
			step(<-e.answers, engines.Broken)
		}
		out <- engines.Event{Kind: engines.KindText, Text: "I left both."}
		<-e.goOn
		out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Played"}}
	}()
	return out
}

func (e twice) Answer(_ engines.Session, question, _ string) *engines.Failure {
	e.answers <- question
	return nil
}

// A worker can ask a second question while the first one waits. The page shows the newest, so that
// one is answered first, and the terminal is told of both answers.
func TestTwoNosOnThePageAreNoFailuresInTheTerminal(t *testing.T) {
	e := twice{answers: make(chan string), goOn: make(chan struct{})}
	defer close(e.goOn)
	g, r, _ := inTerminalWith(t, t.TempDir(), t.TempDir(), func(h *engines.Head) engineBranch { e.Head = h; return e })
	g.sees("Ready")
	g.pressesTo("[ Actions ]", "  Functions")
	g.pressesTo("  Functions", "  Build ")
	g.pressesTo("  Build ", "What is to be built?")
	g.writes("Paint the fence", "[ Give it to a worker ]")
	g.sees("Change two.txt?")
	p := visit(t, r)
	for _, text := range []string{"Change two.txt?", "Change one.txt?"} {
		job, question, asked := p.card()
		if asked != text {
			t.Fatalf("the page asks %q and not %q", asked, text)
		}
		p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "n"})
	}
	g.sees("I left both.")
	g.sees("– Change one.txt")
	g.sees("– Change two.txt")
	if all := g.shown(); strings.Contains(all, "✗") || strings.Count(all, "→ No") != 2 {
		t.Errorf("the two answers do not stand there:\n%s", all)
	}
}

// The window has the click before the worker hears it. If it only learned that the question is gone,
// it would close the card without its answer.
func TestTheTerminalHasAClickBeforeTheWorker(t *testing.T) {
	r := &root{}
	in := make(chan work.Event)
	defer close(in)
	window := r.toTerminalWork(t.Context(), in)
	in <- work.Event{Kind: work.Asked, Job: "JOB-1", Question: work.Question{ID: "own", Text: "Change it?"}}
	<-window
	in <- work.Event{Kind: work.Progress, Job: "JOB-1", Text: "It waits."} // so the question counts as known
	<-window
	heard := make(chan bool)
	go func() {
		r.onPage.add("JOB-1", "own", "n")
		r.onPage.heard("JOB-1", "own")
		close(heard)
	}()
	select {
	case <-heard:
		t.Fatal("the worker hears it first")
	case <-time.After(100 * time.Millisecond):
	}
	if e := <-window; e.Kind != terminal.Answered || e.QuestionID != "own" || e.Answer != "n" {
		t.Fatalf("%+v", e)
	}
	<-heard
}

// Another program holds Git's lock while a new branch is committed. For a moment that is waited out.
// When it takes longer the user is told, and the next order of the same commits the branch first, so
// that the worker finds it.
func TestGitIsBusyWhileABranchGrows(t *testing.T) {
	for name, moment := range map[string]bool{"for a moment": true, "for long": false} {
		t.Run(name, func(t *testing.T) {
			w := reportShop(t)
			w.playing("when: customers\n", "when: stamp\n"+writes("price/stamp/stamp.go", "package stamp\n\n// Fee is what a stamp costs.\nfunc Fee() int { return 85 }")+"  say: The stamp is there.\n\nwhen: customers\n")
			lock := filepath.Join(w.folder, ".git", "index.lock")
			order := func() {
				w.p.do("work", "build", map[string]any{"text": "Grow the branch price/stamp: a Go function Fee that gives the cents of a stamp."})
			}
			order()
			job, question, _ := w.p.card()
			if err := os.WriteFile(lock, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if moment {
				time.AfterFunc(300*time.Millisecond, func() { _ = os.Remove(lock) })
			}
			w.p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "grow"})
			if !moment {
				w.p.until("why it was not begun", func(f frame) bool { return strings.Contains(f.raw, "but in no commit yet. Git could not") })
				if err := os.Remove(lock); err != nil {
					t.Fatal(err)
				}
				order()
			}
			w.run("the stamp", "stamp", finished)
			if card := w.says("show", "HEAD:price/node.json"); !strings.Contains(card, "stamp") {
				t.Errorf("the worker did not find its branch: %s", card)
			}
			if left := w.says("status", "--porcelain"); left != "" {
				t.Errorf("not committed: %s", left)
			}
		})
	}
}
