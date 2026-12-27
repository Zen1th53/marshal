package web_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

func treeIs(s web.TreeState) web.TreeNeeds {
	s.Version = 1
	return web.TreeNeeds{Watch: func(context.Context) <-chan web.TreeState {
		all := make(chan web.TreeState, 1)
		all <- s
		return all
	}, Act: func(context.Context, web.TreeAction) error { return nil }}
}

func mapWaits() web.MapNeeds {
	return web.MapNeeds{Show: func(web.MapLook) (web.Drawing, error) {
		return web.Drawing{Revision: 2, Digest: "two", Parts: []web.MapBox{{ID: "shop", Name: "Shop"}}}, nil
	}, Accept: func(int, string) error { return nil }}
}

// talkedWithBoth is a conversation after three pieces of work were merged, a fact was
// forgotten, the way of the project was chosen and a map was drawn.
func talkedWithBoth() web.Needs {
	needs := newOutside().needs()
	merged := func(order string) string { return "The work of “" + order + "” was merged into main." }
	news := []string{
		merged(`A badge in site: a TypeScript function that puts "sale" before a name when the price is below 100 cents. The function label in site/label.ts must call it; ask for that connection of your branch, do not write that file yourself.`),
		merged(`A discount: 10 percent off when somebody buys five or more pieces of one good. The total price must use it; ask for the connection of your branch.`),
		merged(`A stock note in site: a TypeScript function that adds "few left" after a name when fewer than 3 pieces are left. The function label in site/label.ts must call it; ask for that connection of your branch, do not write that file yourself.`),
		"Marshal will not send this fact again, but it cannot take back what it already sent to a provider. It may have been said in other words too, so engines are not told anything that was said before now. You still see all your conversations.",
	}
	needs.Conversation.News = func(context.Context) <-chan string {
		all := make(chan string, len(news))
		for _, one := range news {
			all <- one
		}
		return all
	}
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		facts := web.Facts{TokensIn: 27500, TokensOut: 102, Duration: 2700 * time.Millisecond, Sent: time.Now()}
		return []web.Turn{{ID: "1", Text: "On which side is the warehouse entry door? One line.", Engine: "claude", Model: "opus", Who: web.Both, State: web.TurnFinished, Facts: facts,
			Reply:  []web.Part{{Text: "Вход на склад — с северной стороны."}},
			After:  []string{merged("A sale mark in tools: a Python function that puts a star before a name when the price is below 100 cents. The function lines in tools/report.py calls it.")},
			Second: &web.Turn{Engine: "codex", Model: "gpt", State: web.TurnFinished, Facts: facts, Reply: []web.Part{{Text: "Входная дверь склада находится на северной стороне."}}}}}, nil
	}
	const choice = "Grow new features as new branches"
	needs.Tree = treeIs(web.TreeState{CanGrow: true, Chosen: choice, Study: &web.TreeStudy{Proposal: web.TreeProposal{
		Summary: "I will leave the old code as it is and grow new features as new branches. Nothing old is rewritten unless you ask for it.", Choice: choice, Leave: "Leave it as it is", Ask: "Why this way?", Why: "It is the safest."}}})
	needs.Map = mapWaits()
	return needs
}

// workerWanted is a running reply that asks where a worker may write, while the map, a
// connection that was refused and a question about the tree wait as well.
func workerWanted() (web.Needs, chan web.Event, web.Question) {
	needs := newOutside().needs()
	notices := make(chan web.Notice, 1)
	notices <- web.Notice{ID: "join", Text: "The branch of “Implement the new TypeScript badge in the scaffold site/badge. Export a…” was not connected. Marshal could not verify the connection. Check that only the requested files changed and try again."}
	needs.Conversation.Told = func(context.Context) <-chan web.Notice { return notices }
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{ID: "1", Text: "Give a worker a new branch below web, in Go: a receipt line for a product and a count. The worker writes only its own folder.", Engine: "codex", Model: "gpt", State: web.TurnRunning}}, nil
	}
	events := make(chan web.Event, 16)
	events <- web.Event{Kind: web.TextPiece, Text: "I’ll check the web tree and give the worker a new folder with writes limited to that folder."}
	for _, a := range []web.Activity{{ID: "a", Title: "Run ls; find web -maxdepth 2 -type f; cat web/node.json web/*.go", State: web.ActivityFailed}, {ID: "b", Title: "Find the place in the tree", State: web.ActivityDone},
		{ID: "c", Title: "Start a worker (Codex · 6.3 Astra · low effort · Auto review): Create web/receipt in Go with an exported function formatting a product…", State: web.ActivityStarted}} {
		events <- web.Event{Kind: web.ActivityStep, Activity: a}
	}
	events <- web.Event{Kind: web.TextPiece, Text: "I submitted the Go receipt task with writes limited to web/receipt. I’m waiting for Marshal to confirm the worker has started."}
	var once sync.Once
	needs.Conversation.Follow = func(ctx context.Context, _ string) (out <-chan web.Event, runs bool) {
		once.Do(func() {
			reply := make(chan web.Event)
			go func() {
				defer close(reply)
				for {
					select {
					case <-ctx.Done():
						return
					case e := <-events:
						reply <- e
					}
				}
			}()
			out, runs = reply, true
		})
		return out, runs
	}
	needs.Conversation.AnswerWith = func(_, _, _, _ string) error { return nil }
	needs.Tree = treeIs(web.TreeState{CanGrow: true, Suggestion: &web.TreeSuggestion{Question: "Where does this belong? I suggest Product catalog (store).", Why: "This part includes Add a product.",
		Choices: []web.TreeChoice{{ID: "store", Label: "Product catalog (store)"}, {ID: "site", Label: "Product labels (site)"}, {ID: "tools", Label: "Name formatting (tools)"}}}})
	needs.Map = mapWaits()
	needs.Work.Runs = func() ([]web.Run, error) {
		const unclear = "site/badge/index.test.ts, line 2: Could not check what is loaded here."
		return []web.Run{{ID: "badge", Decision: "d", Task: web.Task{Do: "Implement the new TypeScript badge in the scaffold site/badge. Export a function that returns the word."}, Engine: "codex", State: web.RunFinished, Branch: "b", Into: "main", Files: 3, JoinID: "j",
			Join: "site/node.json Create the site card listing badge as a child.\nsite/label.ts Import badge from ./badge and display it beside the product name.",
			Tree: &web.TreeCheck{Unclear: true, First: unclear, Findings: []web.TreeFinding{{Text: unclear, Unknown: true}, {Text: "another place", Unknown: true}}}}}, nil
	}
	needs.Work.JoinBranch = func(context.Context, string, string, string, bool) error { return nil }
	needs.Work.Decline = func(context.Context, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	needs.Work.Review = func(context.Context, string, web.WorkWith) <-chan web.WorkEvent { return nil }
	return needs, events, web.Question{ID: "q", Text: "Grow the branch web/receipt for “Create web/receipt in Go with an exported function formatting a product…”?",
		Choices: []web.Choice{{ID: "y", Label: "Grow this branch"}, {ID: "n", Label: "Not now", No: true}}}
}

// TestOneThingStandsOpen keeps the room for the reply: beside a conversation the notices are
// one line, and of the question of the engine, the one about the tree and what else waits
// only the first stands open. The others open with one press.
func TestOneThingStandsOpen(t *testing.T) {
	t.Parallel()
	start := func(needs web.Needs, ready string, want any) (*browser, func()) {
		_, p := openWith(t, needs)
		p.tell(fields{"action": "resume", "target": "kept-1"})
		p.shows("waits.0.name", "The map")
		p.shows(ready, want)
		b, draw := drawn(t, p)
		b.run(`globalThis.open = s => !!document.querySelector(s) && !document.querySelector(s).closest("[hidden]");
		  globalThis.page = document.querySelector("#console-chat"); globalThis.note = document.querySelector("#console-notice")`)
		return b, draw
	}

	b, draw := start(talkedWithBoth(), "notices.3", "Marshal will not send this fact again, but it cannot take back what it already sent to a provider. It may have been said in other words too, so engines are not told anything that was said before now. You still see all your conversations.")
	if got := b.says(`note.textContent`, "Marshal will not send this fact again", "Show all 4"); strings.Contains(got, "was merged") {
		t.Errorf("more than the newest notice stands there: %s", got)
	}
	b.says(`[open(".tree-card"), open("#console-waits li")].join()`, "false,true")
	b.run(`press(note, "Show all 4")`)
	b.says(`note.textContent`, "do not write that file yourself.” was merged into main.", "10 percent off", "Show less")
	b.run(`press(page, "Show the project tree")`)
	draw()
	b.says(`[open(".tree-card"), open(".tree-card input")].join()`, "true,true")
	b.run(`press(note, "Dismiss all")`)
	draw()
	b.says(`String(note.hidden)`, "true")
	b.calm()

	needs, events, question := workerWanted()
	b, draw = start(needs, "thread.turns.0.blocks.4.kind", "text")
	b.says(`[open(".tree-card"), open("#console-waits li")].join()`, "true,false")
	events <- web.Event{Kind: web.Asked, Question: question}
	for end := time.Now().Add(5 * time.Second); !b.run(`open(".ca-card")`).ToBoolean() && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		draw()
	}
	b.says(`[open(".ca-card"), open(".tree-card"), open("#console-waits li")].join()`, "true,false,false")
	b.run(`press(page, "Show the question about the tree"); press(page, "Show the 2 things that wait for your word")`)
	draw()
	b.says(`[open(".ca-card"), open(".tree-card"), open("#console-waits li")].join()`, "true,true,true")
	b.calm()
}
