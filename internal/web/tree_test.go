package web_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

func TestTreeCards(t *testing.T) {
	updates := make(chan web.TreeState, 1)
	clicks := make(chan web.TreeAction, 8)
	n := newOutside().needs()
	n.Tree = web.TreeNeeds{
		Watch: func(context.Context) <-chan web.TreeState { return updates },
		Act: func(_ context.Context, a web.TreeAction) error {
			clicks <- a
			if a.Kind == "start" {
				return errors.New("There is a folder orders already.")
			}
			return nil
		},
	}
	n.Map.Show = func(web.MapLook) (web.Drawing, error) {
		return web.Drawing{Revision: 1, Accepted: true, Digest: "old", Parts: []web.MapBox{{ID: "shop", Name: "Shop"}}}, nil
	}
	_, p := openWith(t, n)
	p.shows("places.map.state", "map")
	b := newBrowser(t)
	feed := b.whole(p)
	for range 3 {
		feed()
		b.run("timers()")
	}
	b.run(`globalThis.chatTree=document.querySelector("#console-tree");globalThis.arch=document.querySelector("#console-map")`)
	version := 0
	show := func(s web.TreeState, words string) {
		t.Helper()
		version++
		s.Version = version
		updates <- s
		p.shows("places.tree.Version", version)
		feed()
		if text := b.says("chatTree.textContent", words); strings.Count(text, words) != 1 {
			t.Fatal(text)
		}
	}
	click := func(root, label, kind string) web.TreeAction {
		t.Helper()
		b.run(`press(` + root + `, "` + label + `")`)
		select {
		case a := <-clicks:
			if a.Kind != kind || a.Version != version || len(clicks) != 0 {
				t.Fatal(a)
			}
			return a
		default:
			t.Fatalf("missing %s", kind)
			return web.TreeAction{}
		}
	}
	offer := web.TreeOffer{Show: true, Text: "I can study this project.", Study: "Study this project", Later: "Not now"}
	show(web.TreeState{Offer: offer}, offer.Text)
	click("chatTree", offer.Later, "later")
	offer.Show = false
	version++
	updates <- web.TreeState{Version: version, Offer: offer}
	p.shows("places.tree.Version", version)
	feed()
	if b.run("chatTree.textContent").String() != "" {
		t.Fatal("the deferred offer came back")
	}
	p.says(p.json("POST", "/api/do", fields{"section": "tree", "action": "study", "version": version - 1}), "refused")
	b.run(`document.querySelector('[data-section="architecture"]').click()`)
	feed()
	// Put off, it leaves the page of the map too, and waits in the menu of the map.
	b.run(`globalThis.card = arch.querySelector(".tree-card")`)
	if b.run(`card !== null`).ToBoolean() {
		t.Fatal("the deferred offer stands over the map")
	}
	b.run(`press(arch, "How to use the map")`)
	click("arch", offer.Study, "study")
	b.run(`press(arch, "How to use the map")`)
	// A study that did not come to its end can be begun again on the page of the map.
	for _, ended := range []web.TreeState{{Progress: "Stopped.", Offer: offer}, {Failure: "The engine did not answer.", Offer: offer}} {
		version++
		ended.Version = version
		updates <- ended
		p.shows("places.tree.Version", version)
		feed()
		click("arch", "Study again", "study")
	}
	b.run(`document.querySelector('[data-section="chat"]').click()`)
	feed()
	show(web.TreeState{Running: true, Progress: "Reading the project's files.", Question: &web.TreeQuestion{ID: "secret", Text: "Read this?", Choices: []web.TreeChoice{{ID: "yes", Label: "Yes"}}}}, "Read this?")
	version++
	updates <- web.TreeState{Version: version, Running: true, Progress: "Checking.", Question: &web.TreeQuestion{ID: "secret", Text: "Read this?", Choices: []web.TreeChoice{{ID: "yes", Label: "Yes"}}}}
	p.shows("places.tree.Version", version)
	click("chatTree", "Stop", "stop")
	if a := click("chatTree", "Yes", "answer"); a.Question != "secret" || a.Choice != "yes" {
		t.Fatal(a)
	}
	b.run(`globalThis.buttons = [...chatTree.querySelectorAll("button")]`)
	feed()
	b.says("chatTree.textContent", "Checking.")
	if !b.run(`buttons.length === 2 && buttons.every(b => b.isConnected)`).ToBoolean() {
		t.Fatal("progress replaced the study controls")
	}
	show(web.TreeState{Running: true, Progress: "Reading continues.", Question: &web.TreeQuestion{ID: "secret", Withdrawn: true}}, "Reading continues.")
	if at(p.json("GET", "/api/board", nil), "places.tree.Question") != nil || strings.Contains(b.run("chatTree.textContent").String(), "Read this?") {
		t.Fatal("withdrawn question still visible")
	}
	p.says(p.do("tree", "answer", fields{"version": version - 1, "question": "secret", "choice": "yes"}), "refused", "no longer open")
	click("chatTree", "Stop", "stop")
	show(web.TreeState{Progress: "Stopped.", Offer: offer}, "Stopped.")
	click("chatTree", "Study again", "study")
	proposal := web.TreeProposal{Summary: "This project is a tree.", Choice: "Keep it a tree", Leave: "Leave it as it is", Ask: "Why this way?", Why: "I found 2 main folders."}
	study := &web.TreeStudy{Proposal: proposal, Findings: []string{"old link"}, Limits: []string{"unknown use"}}
	show(web.TreeState{Study: study}, proposal.Summary)
	if strings.Contains(b.run("chatTree.textContent").String(), proposal.Why) {
		t.Fatal("reason opened by itself")
	}
	b.run(`press(chatTree,"Why this way?");press(chatTree,"Show tree breaks")`)
	feed()
	b.says("chatTree.textContent", proposal.Why, "old link", "unknown use")
	if a := click("chatTree", proposal.Choice, "choose"); a.Choice != proposal.Choice {
		t.Fatal(a)
	}
	show(web.TreeState{Study: study, Chosen: proposal.Choice, CanGrow: true}, "✓ "+proposal.Choice)
	b.run(`press(chatTree,"Open the map")`)
	feed()
	b.says("arch.textContent", "Study again", "Grow a branch")
	b.run(`press(arch, "Hide study")`)
	feed()
	if b.run(`!!arch.querySelector(".tree-card")`).ToBoolean() {
		t.Fatal("the study still covers the map")
	}
	b.run(`press(arch, "Show study")`)
	b.says("arch.textContent", proposal.Summary)
	click("arch", proposal.Leave, "choose")
	click("arch", "Study again", "study")
	b.run(`arch.querySelector(".ca-node").dispatchEvent(new Event("click", {bubbles:true}));press(arch.querySelector(".ca-inside"),"Grow a branch")`)
	b.run(`arch.querySelector(".tree-card input").value="A basket"`)
	if a := click("arch", "Grow a branch", "suggest"); a.Words != "A basket" || a.Part != "shop" || a.Revision != 1 {
		t.Fatal(a)
	}
	b.run(`document.querySelector('[data-section="chat"]').click()`)
	feed()
	show(web.TreeState{Failure: "The tree could not be planned."}, "Ask Marshal")
	p.says(p.do("tree", "plan", fields{"version": version}), "refused")
	b.run(`press(chatTree,"Ask Marshal")`)
	if !b.run(`document.activeElement === document.querySelector(".cc-input")`).ToBoolean() {
		t.Fatal("no way back to the conversation")
	}
	version++
	updates <- web.TreeState{Version: version, CanPlan: true}
	p.shows("places.tree.Version", version)
	feed()
	if strings.Contains(b.run("chatTree.textContent").String(), "Plan this as a tree") {
		t.Error("offered to plan an empty conversation")
	}
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.0.prompt", "Old words")
	feed()
	if strings.Count(b.run("chatTree.textContent").String(), "Plan this as a tree") != 1 {
		t.Fatal("expected one planning choice")
	}
	if a := click("chatTree", "Plan this as a tree", "plan"); a.Conversation != "kept-1" || a.Turn != "1" {
		t.Errorf("wrong planning target %+v", a)
	}
	p.says(p.do("tree", "plan", fields{"version": version}), "refused")
	show(web.TreeState{Plan: &web.TreePlan{Text: "Shop\norders: Takes orders.", Start: "Start this tree", Change: "Change the plan"}}, "Takes orders.")
	click("chatTree", "Start this tree", "start")
	b.says("chatTree.textContent", "There is a folder orders already.")
	click("chatTree", "Change the plan", "change")
	b.says("chatTree.textContent", "Your next message below changes the plan.")
	show(web.TreeState{Plan: &web.TreePlan{Text: "Shop\norders: Takes orders.", Start: "Start this tree", Change: "Change the plan"}}, "Your next message below changes the plan.")
	if !b.run(`document.activeElement === document.querySelector(".cc-input")`).ToBoolean() {
		t.Fatal("no cursor")
	}
	show(web.TreeState{Suggestion: &web.TreeSuggestion{Question: "Where does this belong?", Choices: []web.TreeChoice{{ID: "part", Label: "Orders"}}}}, "Where does this belong?")
	if a := click("chatTree", "Orders", "father"); a.Choice != "part" {
		t.Fatal(a)
	}
	click("chatTree", "Not now", "cancel") // none of the places may be the one
	show(web.TreeState{Suggestion: &web.TreeSuggestion{Question: "Grow orders/cart under orders?", Yes: "Grow this branch", No: "Not now", Why: "chosen by the user"}}, "Grow orders/cart")
	if strings.Contains(b.run("chatTree.textContent").String(), "chosen by the user") {
		t.Fatal("reason opened by itself")
	}
	b.run(`press(chatTree,"Why this way?")`)
	b.says("chatTree.textContent", "chosen by the user")
	click("chatTree", "Grow this branch", "grow")
	click("chatTree", "Not now", "cancel")
	show(web.TreeState{Failure: "This place changed. Choose it again.", Stale: true}, "Open the map")
	b.calm()
}

func TestTreeResultCard(t *testing.T) {
	t.Run("wide", func(t *testing.T) { treeResultCard(t, false) })
	t.Run("phone", func(t *testing.T) { treeResultCard(t, true) })
}

func treeResultCard(t *testing.T, phone bool) {
	n := newOutside().needs()
	const first = "cart/a.go, line 3: cart points sideways to orders/pay. Only orders may use orders/pay."
	joined := make(chan bool, 2)
	n.Work = web.WorkNeeds{Runs: func() ([]web.Run, error) {
		return []web.Run{
			{ID: "r", Task: web.Task{Title: "Basket"}, State: web.RunFailed, Join: "Add the sideways import to the root card.", Tree: &web.TreeCheck{First: first, Refused: true, Findings: []web.TreeFinding{{Text: first}, {Text: "old break", Existing: true}, {Text: "unknown", Unknown: true}}, Limits: []string{"scripts only"}}},
			{ID: "j", Decision: "offered", Task: web.Task{Title: "Connect"}, State: web.RunFinished, JoinID: "link", Join: "main.js — Import the new cart.", Tree: &web.TreeCheck{Unclear: true, First: "Could not check the file."}},
		}, nil
	}, JoinBranch: func(_ context.Context, run, join, decision string, on bool) error {
		if run == "j" && join == "link" && decision == "offered" {
			joined <- on
		}
		return nil
	}}
	_, p := openWith(t, n)
	p.shows("places.work.loaded", true)
	b := newBrowser(t)
	if phone {
		p.tell(fields{"action": "resume", "target": "kept-1"})
		p.shows("thread.turns.0.prompt", "Old words")
		b.run(`matchMedia = q => ({matches: q.includes("719"), addEventListener() {}, removeEventListener() {}})`)
	}
	feed := b.whole(p)
	feed()
	b.run(`globalThis.cards=document.querySelector("#console-waits")`)
	if b.run(`cards.querySelector("ul").hidden`).ToBoolean() {
		t.Error("the phone hides the findings and connection choices")
	}
	text := b.says("cards.textContent", first, "scripts only", "Not checked", "Could not check the file.", "main.js")
	if strings.Count(text, "Connect the branch") != 1 || strings.Count(text, "Keep separate") != 1 {
		t.Error("the refused sideways import offers a connection")
	}
	if strings.Contains(text, "old break") || strings.Count(text, first) != 1 {
		t.Fatal(text)
	}
	b.run(`press(cards,"Show all")`)
	b.says("cards.textContent", "They were there before", "old break", "unknown")
	for label, on := range map[string]bool{"Connect the branch": true, "Keep separate": false} {
		b.run(`press(cards,"` + label + `")`)
		if len(joined) != 1 || <-joined != on {
			t.Fatal(label)
		}
	}
	b.calm()
}

func TestChooseAgain(t *testing.T) {
	n := newOutside().needs()
	var undone kept[bool]
	n.Work.Runs = func() ([]web.Run, error) {
		r := web.Run{ID: "r", Task: web.Task{Title: "Cart"}, State: web.RunFinished, Decision: "connected", CanUndoJoin: true, Join: "Connected."}
		if undone.get() {
			r.Decision, r.CanUndoJoin, r.Join = "open", false, "Connect this branch?"
		}
		return []web.Run{r}, nil
	}
	n.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	n.Work.JoinBranch = func(context.Context, string, string, string, bool) error { return nil }
	n.Work.UndoJoin = func(_ context.Context, run, decision string) error {
		undone.set(run == "r" && decision == "connected")
		return nil
	}
	_, p := openWith(t, n)
	p.shows("waits.0.id", "r")
	b, draw := drawn(t, p)
	b.run(`globalThis.cards=document.querySelector("#console-waits")`)
	if strings.Contains(b.says("cards.textContent", "Choose again", "Accept"), "Keep separate") {
		t.Fatal("the choice has already been made")
	}
	b.run(`press(cards, "Choose again")`)
	p.shows("places.work.runs.0.decision", "open")
	draw()
	if strings.Contains(b.says("cards.textContent", "Connect the branch", "Keep separate"), "Choose again") {
		t.Fatal("the choice is open again")
	}
}

func TestAcceptWaitsForConnection(t *testing.T) {
	n := newOutside().needs()
	var finished kept[bool]
	n.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{{ID: "r", Task: web.Task{Title: "Cart"}, State: web.RunFinished, CanUndoJoin: true, Joining: !finished.get(), InTheWay: []string{"cart.go"}}}, nil
	}
	n.Work.UndoJoin = func(context.Context, string, string) error { return nil }
	n.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	n.Work.Settle = func(context.Context, string, string, []string, bool) (string, error) { return "", nil }
	_, p := openWith(t, n)
	p.shows("waits.0.id", "r")
	b, draw := drawn(t, p)
	b.run(`document.querySelector('[data-section="tasks"]').click()`)
	draw()
	for _, id := range []string{"console-waits", "console-section"} {
		if strings.Contains(strings.ToLower(b.says(`document.querySelector("#`+id+`").textContent`, "Cart", "Connecting the branch…")), "accept") {
			t.Errorf("%s offers acceptance while connecting", id)
		}
	}
	finished.set(true)
	p.says(p.do("work", "reload", nil), "done")
	p.shows("places.work.runs.0.joining", false)
	draw()
	for _, id := range []string{"console-waits", "console-section"} {
		b.says(`document.querySelector("#`+id+`").textContent`, "Accept", "Put my changes aside, then accept")
	}
}

func TestTaskConnection(t *testing.T) {
	n := newOutside().needs()
	var choice kept[string]
	var stale kept[bool]
	const why = "This choice has changed."
	n.Work.Runs = func() ([]web.Run, error) {
		c := choice.get()
		return []web.Run{{ID: "counter", Task: web.Task{Title: "Screens"}, State: web.RunFinished, Decision: "shown" + c, JoinID: "link", Join: "main.js calls the counter", CanUndoJoin: c != "", Joining: c == "connecting"}}, nil
	}
	n.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	n.Work.JoinBranch = func(_ context.Context, id, join, decision string, on bool) error {
		if stale.get() {
			return errors.New(why)
		}
		if id == "counter" && join == "link" && decision == "shown" {
			if on {
				choice.set("connecting")
			} else {
				choice.set("separate")
			}
		}
		return nil
	}
	n.Work.UndoJoin = func(_ context.Context, id, decision string) error {
		if stale.get() {
			return errors.New(why)
		}
		if id == "counter" && decision == "shown"+choice.get() {
			choice.set("")
		}
		return nil
	}
	_, p := openWith(t, n)
	p.shows("places.work.loaded", true)
	b, draw := drawn(t, p)
	b.run(`document.querySelector('[data-section="tasks"]').click(); globalThis.tasks=document.querySelector("#console-section")`)
	draw()
	for _, step := range [][3]string{{"Connect the branch", "connecting", "Connecting the branch…"}, {"Choose again", "", "Keep separate"}, {"Keep separate", "separate", "Accept"}} {
		if strings.Contains(b.says("tasks.textContent", "main.js calls the counter", step[0]), "Accept") {
			t.Fatal("early acceptance")
		}
		stale.set(true)
		b.run(`press(tasks,"` + step[0] + `")`)
		b.says(`document.querySelector("#console-feedback").textContent`, why)
		stale.set(false)
		b.run(`press(tasks,"` + step[0] + `")`)
		p.shows("places.work.runs.0.decision", "shown"+step[1])
		draw()
		b.says("tasks.textContent", step[2])
	}
}

func TestTreeRepair(t *testing.T) {
	for _, state := range []string{web.RunFailed, web.RunStopped} {
		t.Run(state, func(t *testing.T) { treeRepair(t, state) })
	}
}

func treeRepair(t *testing.T, state string) {
	var decision kept[string]
	decision.set("old")
	n := newOutside().needs()
	n.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{{ID: "r", Decision: decision.get(), Join: "Connect it?", JoinID: "link", State: state, Engine: "codex", Task: web.Task{Title: "Shop"}, Tree: &web.TreeCheck{Refused: true, First: "shop/a.go, line 1 points sideways.", Findings: []web.TreeFinding{{Text: "shop/a.go, line 1 points sideways."}, {Text: "shop/b.go, line 3 skips its parent."}}}}}, nil
	}
	notes := make(chan string, 1)
	n.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	n.Work.Decline = func(context.Context, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	n.Work.JoinBranch = func(context.Context, string, string, string, bool) error { return nil }
	n.Work.FixTree = func(_ context.Context, id, decision, note string) <-chan web.WorkEvent {
		notes <- id + " " + decision + " " + note
		out := make(chan web.WorkEvent)
		close(out)
		return out
	}
	_, p := openWith(t, n)
	board := p.shows("places.work.runs.0.decision", "old")
	b, draw := drawn(t, p)
	draw()
	const label = "Fix again"
	b.says(`document.querySelector("#console-waits").textContent`, label, "Accept", "Decline", "shop/b.go, line 3 skips its parent.")
	tasks := newBrowser(t)
	tasks.section("tasks", "console-tasks.js")
	tasks.js.Set("places", board["places"])
	tasks.run(`show(places)`)
	if strings.Contains(tasks.says("slot.textContent", label, "Accept", "Decline", "shop/b.go, line 3 skips its parent."), "Connect") {
		t.Fatal("unrelated connection")
	}
	tasks.run(`press(slot, "Fix again")`)
	tasks.last(`"decision":"old"`, `"text":""`)
	tasks.run(`slot.querySelector(".tree-note-input").value="Keep the docs"`)
	b.run(`document.querySelector("#console-waits .tree-note-input").value="Keep the tests"`)
	decision.set("shown")
	board = p.shows("places.work.runs.0.decision", "shown")
	draw()
	tasks.js.Set("places", board["places"])
	tasks.run(`show(places); press(slot, "Fix again")`)
	tasks.last(`"decision":"shown"`, `"text":"Keep the docs"`)
	p.says(p.do("work", "fixtree", fields{"id": "r", "decision": "old"}), "refused")
	b.run(`press(document.querySelector("#console-waits"),"Fix again")`)
	p.waitFor("repair", func() bool { return len(notes) > 0 })
	if note := <-notes; note != "r shown shop/a.go, line 1 points sideways.\nshop/b.go, line 3 skips its parent.\n\nKeep the tests" {
		t.Error(note)
	}
}

func TestTreeFixing(t *testing.T) {
	n := newOutside().needs()
	var fixing kept[bool]
	const finding = "basket/index.js, line 1 points sideways to lists."
	n.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{{ID: "r", State: web.RunRunning, Task: web.Task{Title: "Basket"}, Tree: &web.TreeCheck{Fixing: fixing.get(), First: finding}}}, nil
	}
	events := make(chan web.WorkEvent)
	n.Work.Watch = func(ctx context.Context, _ string) (<-chan web.WorkEvent, bool) {
		go func() { <-ctx.Done(); close(events) }()
		return events, true
	}
	stopped := make(chan string, 1)
	n.Work.StopJob = func(id string) { stopped <- id }
	_, p := openWith(t, n)
	p.shows("places.work.jobs.0.run", "r")
	fixing.set(true)
	p.shows("places.work.runs.0.tree.Fixing", true)
	b, draw := drawn(t, p)
	b.run(`document.querySelector('[data-section="tasks"]').click()`)
	draw()
	for _, id := range []string{"console-section", "console-waits"} {
		b.says(`document.querySelector("#`+id+`").textContent`, "Sent back to be fixed: "+finding, "Stop")
	}
	b.run(`document.querySelector('[data-section="chat"]').click()`)
	draw()
	b.run(`press(document.querySelector("#console-waits"),"Stop")`)
	if len(stopped) != 1 || <-stopped != "r" {
		t.Fatal("repair still running")
	}
}

func TestAcceptedTreeBreak(t *testing.T) {
	n := newOutside().needs()
	const finding = "shop/main.go, line 3 skips a branch."
	n.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{{ID: "r", State: web.RunAccepted, Task: web.Task{Title: "Shop"}, Tree: &web.TreeCheck{Refused: true, First: finding}}}, nil
	}
	n.Map.Show = func(web.MapLook) (web.Drawing, error) {
		return web.Drawing{Revision: 1, Accepted: true, Parts: []web.MapBox{{ID: "shop", Name: "Shop"}}}, nil
	}
	_, p := openWith(t, n)
	p.shows("places.work.loaded", true)
	p.shows("places.map.state", "map")
	b, draw := drawn(t, p)
	for _, pair := range [][2]string{{"tasks", "console-section"}, {"architecture", "console-map"}} {
		b.run(`document.querySelector('[data-section="` + pair[0] + `"]').click()`)
		draw()
		if strings.Contains(b.says(`document.querySelector("#`+pair[1]+`").textContent`, "Accepted tree break", finding), "Fix again") {
			t.Fatal("already accepted")
		}
	}
	b.says(`document.querySelector("#console-map .ca-layer-problems").textContent`, "Problems1")
	b.says(`document.querySelector("#console-map .ca-inside").textContent`, "Problems", finding, "Accepted with “Shop”")
	b.run(`document.querySelector("#console-map .ca-inside .ca-row-warn").click()`)
	b.says(`document.querySelector("#console-map .ca-inside .ca-problem").textContent`, finding, "Accepted with “Shop”")
	b.calm()
}

func TestRetryUnfinishedWork(t *testing.T) {
	n := newOutside().needs()
	const order = "Make a shop.\nInclude a basket."
	plans := make(chan string, 2)
	n.Work.Plan = func(_ context.Context, text string, _ []web.WorkFile, _ web.WorkWith) <-chan web.WorkEvent {
		plans <- text
		out := make(chan web.WorkEvent, 1)
		out <- web.WorkEvent{Kind: web.WorkFailed, Text: "The planner stopped."}
		close(out)
		return out
	}
	n.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{{ID: "r", State: web.RunFailed, Task: web.Task{Title: "Shop"}, Tree: &web.TreeCheck{Unclear: true, First: "Could not follow the import."}}}, nil
	}
	n.Work.GoOn = func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent {
		out := make(chan web.WorkEvent)
		close(out)
		return out
	}
	n.Work.Decline = func(context.Context, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	_, p := openWith(t, n)
	p.says(p.do("work", "plan", fields{"text": order}), "done")
	p.shows("places.work.jobs.0.state", "failed")
	b, draw := drawn(t, p)
	b.run(`document.querySelector('[data-section="tasks"]').click()`)
	draw()
	for _, id := range []string{"console-section", "console-waits"} {
		b.says(`document.querySelector("#`+id+`").textContent`, "Could not follow the import.", "Go on", "Decline")
	}
	b.run(`press(document.querySelector("#console-section"),"Try again")`)
	p.waitFor("second plan", func() bool { return len(plans) == 2 })
	if <-plans != order || <-plans != order {
		t.Fatal("the order changed")
	}
}

func TestNoConnectionNeeded(t *testing.T) {
	n := newOutside().needs()
	n.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{{ID: "shop", State: web.RunFinished, Task: web.Task{Title: "Shop"}, JoinID: "link", Join: "None needed."}}, nil
	}
	n.Work.JoinBranch = func(context.Context, string, string, string, bool) error { return nil }
	n.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	_, p := openWith(t, n)
	p.shows("waits.0.id", "shop")
	b, draw := drawn(t, p)
	b.run(`document.querySelector('[data-section="tasks"]').click()`)
	draw()
	for _, id := range []string{"console-section", "console-waits"} {
		if strings.Contains(b.says(`document.querySelector("#`+id+`").textContent`, "Shop", "Accept"), "Connect the branch") {
			t.Error(id)
		}
	}
}

func TestUnavailableWorkHasAWayBack(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`show({work:{ready:false}})`)
	b.says("slot.textContent", "Open the conversation")
	b.run(`show({work:{ready:true, loaded:true, version:1, can:{build:true}, functions:[{id:"build",name:"Build",ready:false,why:"No worker is available."}], tasks:[{id:"basket",title:"Basket",do:"Add a basket."}], runs:[{id:"r",state:"failed",title:"Shop"}], jobs:[]}})`)
	if got := b.run(`[...slot.querySelectorAll(".ct-row")].filter(row=>[...row.querySelectorAll("button")].some(b=>!b.disabled && b.textContent==="Open the conversation")).length`).ToInteger(); got != 3 {
		t.Fatalf("%d of three rows have a way forward", got)
	}
}

func TestOnlyLatestTreeResultWaits(t *testing.T) {
	n := newOutside().needs()
	n.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{
			{ID: "old", State: web.RunFinished, Next: "new", Task: web.Task{Title: "First version"}},
			{ID: "new", State: web.RunFailed, Decision: "shown", Task: web.Task{Title: "Second version"}, Tree: &web.TreeCheck{Refused: true, First: "shop/cart.go, line 2 points sideways."}},
		}, nil
	}
	n.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	_, p := openWith(t, n)
	p.shows("places.work.loaded", true)
	b, draw := drawn(t, p)
	b.run(`document.querySelector('[data-section="tasks"]').click()`)
	draw()
	for _, id := range []string{"console-section", "console-waits"} {
		if got := strings.Count(b.says(`document.querySelector("#`+id+`").textContent`, "Second version", "Accept"), "Accept"); got != 1 {
			t.Errorf("%s offers %d versions", id, got)
		}
	}
}
