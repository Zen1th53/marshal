package web_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// told is an engine that says what the test puts into the channel.
func told(needs *web.Needs) chan web.Event {
	events := make(chan web.Event)
	needs.Conversation.Send = func(ctx context.Context, _ web.Message) <-chan web.Event {
		out := make(chan web.Event)
		go func() {
			defer close(out)
			for {
				select {
				case e := <-events:
					e.Conversation = "kept-1"
					out <- e
					if e.Kind == web.Finished || e.Kind == web.Failed {
						return
					}
				case <-ctx.Done():
					return
				}
			}
		}()
		return out
	}
	needs.Conversation.Answer = func(string, string, string) error { return nil }
	return events
}

func step(id, title, state string) web.Event {
	return web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: id, Title: title, State: state}}
}

func wants(id, text string) web.Event {
	return web.Event{Kind: web.Asked, Question: web.Question{ID: id, Text: text, Choices: []web.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
}

func (p *page) choose(f frame, value string) {
	p.t.Helper()
	if code, r := p.act(f, "choice:card.choose/"+value, map[string]any{"action": "decide", "choice": "card.choose", "value": value}); code != 200 || r.Status != "done" {
		p.t.Fatalf("not answered: %d %+v", code, r)
	}
}

// state is how the block with the text stands; "" when there is none.
func state(f frame, text string) string {
	for _, b := range f.Thread.Turns[len(f.Thread.Turns)-1].Blocks {
		if b.Text == text {
			return b.State
		}
	}
	return ""
}

const change = "Codex wants to change a.go:\n  package a\n- old := 1\n+ now := 2\n+ // more"

// A change is asked for as the file with its lines, a command as a command, and
// what the user refused has not failed.
func TestQuestionShowsWhatIsAsked(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	events := told(&needs)
	_, p := openWith(t, needs)
	f := p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.act(p.now(), "say", map[string]any{"action": "say", "text": "Change it"})
	events <- step("1", "Change a.go", web.ActivityStarted)
	events <- wants("q1", change)
	asked := p.until("the question", func(f frame) bool { return f.Decision != nil })
	board := p.shows("decision.title", "Marshal asks · Codex wants to change a.go")
	if at(board, "decision.lines.0.text") != change {
		t.Errorf("the lines are %v", at(board, "decision.lines"))
	}

	b := newBrowser(t)
	feed := b.whole(p)
	feed()
	b.says(`document.querySelector(".ca-head h2").textContent`, "Codex wants to change a.go")
	b.says(`document.querySelector(".ck-file").textContent`, "a.go")
	b.says(`document.querySelectorAll(".ca-facts .cd-code span").map(n => n.getAttribute("class") + "|" + (n.getAttribute("data-s") || "") + "|" + n.textContent.trim()).join("\n")`,
		"||package a\ncd-del|−|old := 1\ncd-add|+|now := 2\ncd-add|+|// more")

	p.choose(asked, "ask:1")
	events <- step("1", "Change a.go", web.ActivityFailed)
	f = p.until("the refused step", func(f frame) bool { return state(f, "Change a.go") == "declined" })
	if state(f, "Codex wants to change a.go · No") == "" {
		t.Errorf("the answer is not on one line: %+v", f.Thread.Turns[0].Blocks)
	}

	// A step that failed by itself is still one, also after an earlier No.
	events <- step("2", "Run /bin/bash -lc 'go test ./...'", web.ActivityStarted)
	events <- wants("q2", "Codex wants to run this command:\n/bin/bash -lc 'go test ./...'")
	asked = p.until("the second question", func(f frame) bool { return f.Decision != nil })
	feed()
	b.says(`document.querySelector(".ca-facts .ck-command").textContent`, "go test ./...")
	if got := b.says(`document.querySelector(".ca-facts").textContent`); strings.Contains(got, "bash") {
		t.Errorf("the shell stands around the command: %s", got)
	}
	b.run(`document.querySelector(".ck-whole").click()`)
	b.says(`document.querySelector(".ca-facts .ck-command").textContent`, "/bin/bash -lc 'go test ./...'")
	p.choose(asked, "ask:0")
	events <- step("2", "", web.ActivityFailed)
	events <- web.Event{Kind: web.Finished}
	p.until("the end", func(f frame) bool {
		return f.Conversation.Facts.Turn == nil && state(f, "Run /bin/bash -lc 'go test ./...'") == "failed"
	})
	feed()
	b.says(`document.querySelectorAll(".ct-tool").map(n => n.querySelector(".ct-symbol").textContent + n.querySelector(".ct-name").textContent + "|" + n.querySelector(".ct-toggle").classList.contains("ct-failed")).join("\n")`,
		"–Change a.go|false", "▲Run go test ./...|true")
	b.says(`document.querySelectorAll(".ct-note").map(n => n.textContent).join("\n")`, "Codex wants to run this command: go test ./... · Yes")
	b.calm()
}

// The same holds for a conversation that was kept.
func TestKeptNoIsNoFailure(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	step := func(title string) web.Part {
		return web.Part{Activity: &web.Activity{Title: title, State: web.ActivityFailed}}
	}
	no := wants("q", change).Question
	no.Answer = "n"
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{ID: "1", Text: "Old", About: "Shop", Engine: "codex", State: web.TurnFinished,
			Reply: []web.Part{step("Read b.go"), {Text: "Hm."}, step("Change a.go"), {Question: &no}, {Text: "Then not."}, step("Read c.go")}}}, nil
	}
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	f := p.until("the kept turn", func(f frame) bool { return len(f.Thread.Turns) == 1 })
	if state(f, "Read b.go") != "failed" || state(f, "Change a.go") != "declined" || state(f, "Read c.go") != "failed" {
		t.Errorf("the steps are %+v", f.Thread.Turns[0].Blocks)
	}
	p.shows("thread.turns.0.about", "Shop")
}

// The shell around a command goes only when it is certain what is left.
func TestAskIsRead(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.script("console-ask.js")
	for command, want := range map[string]string{
		`/bin/bash -lc 'go test ./...'`:     `go test ./...`,
		`bash -c "echo \"a b\""`:            `echo "a b"`,
		`/bin/zsh -lc 'echo '"'"'a'"'"' b'`: `echo 'a' b`,
		`sh -c ls`:                          `ls`,
		`/bin/bash -lc 'go build && go te…`: `go build && go te…`,
		`bash -lc "echo $HOME"`:             `bash -lc "echo $HOME"`,
		`bash -lc 'ls' extra`:               `bash -lc 'ls' extra`,
		`bash -lc 'ls`:                      `bash -lc 'ls`,
		`bash -lc 'ls' && rm a`:             `bash -lc 'ls' && rm a`,
		`git commit -m "bash -lc 'x'"`:      `git commit -m "bash -lc 'x'"`,
	} {
		b.js.Set("line", command)
		if got := b.run(`consoleAsk.bare(line)`).String(); got != want {
			t.Errorf("%s reads %q", command, got)
		}
	}
	b.js.Set("two", "Claude wants to change a.go, b/c.go:\n/p/a.go\n- 1\n+ 2\n/p/b/c.go\n+ - x\n… and 3 more lines")
	if got := b.run(`JSON.stringify([consoleAsk.read(two).lead, ...consoleAsk.read(two).changes])`).String(); got !=
		`["Claude wants to change 2 files",{"file":"a.go","rows":[{"kind":"del","text":"1"},{"kind":"add","text":"2"}]},{"file":"b/c.go","rows":[{"kind":"add","text":"- x"},{"kind":"more","text":"… and 3 more lines"}]}]` {
		t.Errorf("two files read %s", got)
	}
	b.says(`JSON.stringify(consoleAsk.read("Which one?\nA or B:\nC"))`, `"lead":"Which one?\nA or B:\nC"`)
}

// Engines that cannot be used stand beside the others, each with why and one press.
func TestEveryEngineIsNamed(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	var pressed atomic.Value
	needs.Team = web.TeamNeeds{
		Engines: func(context.Context) ([]web.TeamEngine, error) {
			return []web.TeamEngine{
				{ID: "codex", Installed: web.Yes, SignedIn: web.Yes},
				{ID: "claude", Installed: web.Yes, SignedIn: web.No, Ways: []web.SignInWay{{ID: "a", Name: "Sign in with Claude"}, {ID: "b", Name: "Use a key"}}},
				{ID: "agy", Installed: web.No, Button: web.TeamButton{Title: "Get Antigravity", Address: "https://example.org/agy"}}}, nil
		},
		SignIn: func(ctx context.Context, engine, way string) error {
			pressed.Store(engine + " " + way)
			<-ctx.Done()
			return ctx.Err()
		},
	}
	needs.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
		return []web.Engine{{ID: "codex", Model: "luna", Models: []web.Model{{ID: "luna", Name: "6 Luna"}}}}, nil
	}
	_, p := openWith(t, needs)
	p.shows("workers.2.provider", "agy")
	p.shows("conversation.facts.model.current", "luna")
	b := newBrowser(t)
	feed := b.whole(p)
	feed()
	feed()
	b.run(`document.querySelector(".cp-pick-model").click()`)
	b.says(`document.querySelectorAll(".cp-maker").map(n => n.getAttribute("aria-label") + "|" + n.classList.contains("cp-aside")).join("\n")`,
		"Claude, not signed in|true", "Codex|false", "Antigravity, not installed|true")
	b.run(`document.querySelectorAll(".cp-maker").find(n => n.title.startsWith("Antigravity")).click()`)
	b.says(`document.querySelector(".cp-models").textContent`, "Antigravity is not installed on this computer.", "Get Antigravity")
	b.says(`document.querySelector(".cp-help").getAttribute("href")`, "https://example.org/agy")
	b.says(`document.querySelectorAll(".cp-maker").map(n => n.textContent).join()`, "Claude,Codex,Antigravity")
	b.says(`document.querySelector(".cp-makers [aria-selected=true]").textContent`, "Antigravity")
	b.run(`const searchModels = document.querySelector(".cp-seek .cp-filter"); searchModels.value = "luna"; searchModels.dispatchEvent(new Event("input"))`)
	b.says(`document.querySelector(".cp-models").textContent`, "6 Luna")
	b.run(`document.querySelectorAll(".cp-maker").find(n => n.title.startsWith("Claude")).click()`)
	if got := b.says(`document.querySelector(".cp-models").textContent`, "You are not signed in to Claude.", "Sign in with Claude"); strings.Contains(got, "Use a key") {
		t.Errorf("more than one press: %s", got)
	}
	b.run(`document.querySelector(".cp-help").click()`)
	p.waitFor("the sign-in", func() bool { return pressed.Load() == "claude a" })
	b.calm()

	c := newBrowser(t)
	c.section("settings", "console-settings.js")
	c.run(`page.update({places: {team: {can: {signin: true}}, settings: {ready: true, can: {set: true}, groups: [{heading: "Work", settings: [
	    {id: "start", title: "New conversations start with", kind: "choose", default: true, parts: [{title: "Engine", options: [{id: "", name: "Marshal decides", chosen: false}, {id: "codex", name: "Codex", chosen: true}, {id: "claude-2", name: "Other Code", chosen: false}]}, {title: "Model", options: [{id: "luna", name: "6 Luna", chosen: true}]}]}]}]}},
	  settings: {engines: {codex: {model: {options: [{id: "luna"}]}}}},
	  workers: [{provider: "codex", installed: true, signedIn: true, reason: "At its limit", facts: {signIn: "signed in"}}, {provider: "claude", installed: true, facts: {signIn: "not signed in"}, ways: [{id: "a", name: "Sign in with Claude"}]},
	    {provider: "agy", installed: false, reason: "", button: {title: "Get Antigravity", address: "https://example.org/agy"}, facts: {}}, {provider: "opencode", facts: {signIn: "unknown"}}, {provider: "Other", installed: true, facts: {signIn: "unknown"}}, {provider: "Next", installed: true, facts: {signIn: "unknown"}}]}, view)`)
	c.says(`slot.querySelectorAll('[data-setting="start"] .cs-missing li').map(n => n.textContent).join("|")`,
		"ClaudeYou are not signed in to Claude.Sign in with Claude|AntigravityAntigravity is not installed on this computer.Get Antigravity|OpenCodeNobody knows yet", "NextInstalled. Its first use shows")
	if got := c.says(`slot.querySelector(".cs-missing").children.length`); got != "4" {
		t.Errorf("%s engines are called missing", got)
	}
	c.run(`press(slot, "Sign in with Claude: Claude")`)
	c.last(`"team","signin"`, `"engine":"claude"`, `"way":"a"`)
	c.calm()
}

// What was pointed at on the map stands with the message that took it along, also
// when the conversation is opened again.
func TestSentPartIsShown(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	sent := make(chan web.Message, 2)
	at0 := time.Now()
	needs.Conversation.Send = func(_ context.Context, m web.Message) <-chan web.Event {
		sent <- m
		out := make(chan web.Event, 2)
		out <- web.Event{Conversation: "kept-1", Kind: web.TextPiece, Text: "Because."}
		out <- web.Event{Conversation: "kept-1", Kind: web.Finished, Facts: web.Facts{Sent: at0}}
		close(out)
		return out
	}
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{ID: "0", Text: "Why?", Engine: "codex", State: web.TurnFinished, Facts: web.Facts{Sent: at0.Add(-time.Hour)}},
			{ID: "1", Text: "Why?", Engine: "codex", State: web.TurnFinished, Facts: web.Facts{Sent: at0}}}, nil
	}
	needs.Map = web.MapNeeds{
		Show: func(web.MapLook) (web.Drawing, error) {
			return web.Drawing{Revision: 1, Digest: "one", Parts: []web.MapBox{{ID: "shop", Name: "Shop"}, {ID: "store", Name: "Store"}},
				Lines: []web.MapLine{{ID: "l", From: "shop", To: "store", Label: "uses store.Product, store.Product, store.Open"}}}, nil
		},
		Point: func(context.Context, web.Selection, string) (web.Pointed, error) {
			return web.Pointed{Text: "the code of shop"}, nil
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.map.state", "map")
	if got := at(p.json("GET", "/api/architecture", nil), "connections.l.carries"); got != "uses store.Product, store.Open" {
		t.Errorf("the line says %v", got)
	}
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.says(p.do("map", "point", fields{"kind": "part", "id": "shop", "name": "Shop"}), "done")
	p.act(p.now(), "say", map[string]any{"action": "say", "text": "Why?"})
	if m := <-sent; m.About != "the code of shop" || m.AboutName != "Shop" || m.Text != "Why?" {
		t.Errorf("sent %+v", m)
	}
	p.until("the end", func(f frame) bool { return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].State == "complete" })
	p.shows("thread.turns.0.about", "Shop")
	b := newBrowser(t)
	feed := b.whole(p)
	feed()
	b.says(`document.querySelector(".ct-prompt .ct-about").textContent`, "About Shop")
	b.calm()

	p.rests()
	p.tell(map[string]any{"action": "new"})
	p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	board := p.shows("thread.turns.1.about", "Shop")
	if got := at(board, "thread.turns.0.about"); got != nil {
		t.Errorf("an earlier message is about %v", got)
	}
}

// One line of the journal counts once, and a build is a build from its beginning.
func TestLogsCountOnce(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("logs", "console-logs.js")
	b.run(`const host = document.createElement("div"); document.body.append(host);
	  logs.mountConsoleLogs(host, {activity: [["build", "Build finished."], ["build", "Build started."], ["turn", "The turn failed: no.", "bad"], ["turn", "The turn took long.", "warn"]].map(([kind, text, tone], i) =>
	    ({id: "l" + i, at: "2026-01-02T10:00:0" + i + "Z", last: "2026-01-02T10:00:0" + i + "Z", kind, text, tone: tone || ""}))});`)
	if got := b.says(`host.querySelectorAll("button").map(n => n.textContent).join("|")`, "Builds2", "Events2", "Warnings1", "Errors1"); strings.Contains(got, "Workers") {
		t.Errorf("no line is ever a worker's own, but the page counts them: %s", got) // they stand under Builds
	}
	b.calm()
}

// Every model brings its own thinking levels to Tasks.
func TestTasksThinkingOfEveryModel(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	low, high := web.Effort{ID: "low", Name: "Low"}, web.Effort{ID: "high", Name: "High"}
	needs.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
		return []web.Engine{{ID: "claude", Model: "a", Models: []web.Model{{ID: "a", Name: "First", Effort: "low", Efforts: []web.Effort{low}},
			{ID: "b", Name: "Second", Effort: "high", Efforts: []web.Effort{low, high}}, {ID: "c", Name: "Third"}}}}, nil
	}
	_, p := openWith(t, needs)
	board := p.shows("settings.engines.claude.model.options.1.efforts.1.name", "High")
	data, _ := json.Marshal(at(board, "settings.engines"))
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.again = () => page.update({places: {work: {ready: true, loaded: true, trouble: "", version: 1, can: {plan: true, build: true}, functions: [], tasks: [], runs: [], jobs: []}},
	    settings: {engines: ` + string(data) + `}, marshal: {provider: "claude", model: "a", effort: "low"}}, view); again();
	  globalThis.levels = () => { const box = slot.querySelector('[aria-label="Thinking"]'); return box && !box.hidden ? box.querySelectorAll("button").map(n => n.textContent + (n.getAttribute("aria-pressed") || n.getAttribute("aria-checked"))).join("|") : "none"; };`)
	b.says(`levels()`, "Lowtrue")
	b.run(`press(slot, "Second")`)
	b.says(`levels()`, "Lowtrue|Highfalse")
	b.run(`press(slot, "High"); press(slot, "First")`)
	b.says(`levels()`, "Lowfalse")
	b.run(`press(slot, "Third")`)
	if got := b.says(`levels()`); strings.Contains(got, "Low") {
		t.Errorf("a model without levels shows %s", got)
	}
	b.calm()
}

// The limits of an engine whose windows have other names reach the last line too.
func TestLimitsOfOtherWindows(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Limits.Limits = func(context.Context) ([]web.Account, error) {
		return []web.Account{{Engine: "claude", Name: "Work", InUse: true, Spans: []web.LimitSpan{
			{Name: "Daily", Used: 30, Length: 24 * time.Hour}, {Name: "Monthly", Used: 72, Length: 30 * 24 * time.Hour}, {Name: "5h limit", Model: "Opus", Used: 90, Length: 5 * time.Hour}}}}, nil
	}
	_, p := openWith(t, needs)
	board := p.shows("console.status.limits.full", "Monthly 72% used")
	if got := at(board, "limits.0.rows.0.percentLeft"); got != 70.0 {
		t.Errorf("the page shows %v", got)
	}
}

// A worker's question shows its change as well, and what was refused there has
// not failed either.
func TestWorkerAsks(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	events := make(chan web.WorkEvent)
	needs.Work.Runs = func() ([]web.Run, error) { return nil, nil }
	needs.Work.Build = func(context.Context, web.Task, web.WorkWith) <-chan web.WorkEvent { return events }
	needs.Work.AnswerJob = func(string, string, string) error { return nil }
	_, p := openWith(t, needs)
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.says(p.do("work", "build", fields{"text": "Change it"}), "done")
	events <- web.WorkEvent{Kind: web.WorkActivityStep, Job: "r1", Activity: web.WorkActivity{ID: "1", Title: "Change a.go", State: "started"}}
	events <- web.WorkEvent{Kind: web.WorkAsked, Job: "r1", Question: web.WorkQuestion{ID: "q", Text: change, Choices: []web.WorkChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No"}}}}
	p.shows("places.work.loaded", true)
	board := p.shows("places.work.jobs.0.question.text", change)
	data, _ := json.Marshal(at(board, "places.work"))
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`show({work: ` + string(data) + `})`)
	b.says(`slot.querySelector(".ck-change").textContent`, "a.go", "old := 1\nnow := 2")
	b.calm()
	job := at(board, "places.work.jobs.0").(map[string]any)
	p.says(p.do("work", "answer", fields{"id": job["id"], "question": at(job, "question.id"), "choice": "n"}), "done")
	events <- web.WorkEvent{Kind: web.WorkActivityStep, Job: "r1", Activity: web.WorkActivity{ID: "1", State: "failed"}}
	p.shows("places.work.jobs.0.steps.0.state", "declined")
	close(events)
}

// A Yes to a later question does not make a refused step a failed one.
func TestLaterYesKeepsTheNo(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	events := told(&needs)
	jobs := make(chan web.WorkEvent)
	needs.Work.Runs = func() ([]web.Run, error) { return nil, nil }
	needs.Work.Build = func(context.Context, web.Task, web.WorkWith) <-chan web.WorkEvent { return jobs }
	needs.Work.AnswerJob = func(string, string, string) error { return nil }
	_, p := openWith(t, needs)
	f := p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.act(p.now(), "say", map[string]any{"action": "say", "text": "Do both"})
	events <- step("a", "Change a.go", web.ActivityStarted)
	question := func(card string) frame {
		return p.until("the next question", func(f frame) bool { return f.Decision != nil && f.Decision.Revision != card })
	}
	events <- wants("1", "Codex wants to change a.go.")
	f = question("")
	p.choose(f, "ask:1")
	events <- step("b", "Change b.go", web.ActivityStarted)
	events <- wants("2", "Codex wants to change b.go.")
	p.choose(question(f.Decision.Revision), "ask:0")
	events <- step("a", "", web.ActivityFailed)
	events <- step("b", "", web.ActivityFailed)
	p.until("both ends", func(f frame) bool {
		return state(f, "Change a.go") == "declined" && state(f, "Change b.go") == "failed"
	})
	events <- web.Event{Kind: web.Finished}

	p.shows("places.work.can.build", true)
	p.says(p.do("work", "build", fields{"text": "Change it"}), "done")
	work := func(id, title, state string) {
		jobs <- web.WorkEvent{Kind: web.WorkActivityStep, Job: "r1", Activity: web.WorkActivity{ID: id, Title: title, State: state}}
	}
	work("a", "Change a.go", "started")
	for _, choice := range []string{"n", "y"} {
		if choice == "y" {
			work("b", "Change b.go", "started")
		}
		jobs <- web.WorkEvent{Kind: web.WorkAsked, Job: "r1", Question: web.WorkQuestion{ID: choice, Text: "May it, " + choice + "?", Choices: []web.WorkChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "Refuse", No: true}}}}
		job := at(p.shows("places.work.jobs.0.question.text", "May it, "+choice+"?"), "places.work.jobs.0")
		p.says(p.do("work", "answer", fields{"id": at(job, "id"), "question": at(job, "question.id"), "choice": choice}), "done")
	}
	work("a", "", "failed")
	work("b", "", "failed")
	board := p.shows("places.work.jobs.0.steps.1.state", "failed")
	if got := at(board, "places.work.jobs.0.steps.0.state"); got != "declined" {
		t.Errorf("the refused step of the worker is %v", got)
	}
	close(jobs)
}

// An account that gets its address later is one account, and its limits are seen.
func TestAccountGetsItsName(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	var asked atomic.Int32
	needs.Limits.Limits = func(context.Context) ([]web.Account, error) {
		if asked.Add(1) == 1 {
			return []web.Account{{Engine: "claude", Name: "Claude Code", InUse: true, Why: "It was not asked yet."}, {Engine: "codex", Name: "Codex"}}, nil
		}
		return []web.Account{{Engine: "claude", Name: "abc…@example.org", InUse: true, Spans: []web.LimitSpan{{Name: "5h limit", Used: 20, Length: 5 * time.Hour}}}}, nil
	}
	_, p := openWith(t, needs)
	p.shows("limits.0.label", "Claude Code")
	p.says(p.do("limits", "refresh", fields{}), "done")
	board := p.shows("console.status.limits.full", "5h 20% used")
	if all, _ := at(board, "limits").([]any); len(all) != 2 {
		t.Errorf("the accounts are %v", all)
	}
}

func TestActivityKeepsTheChosenAnswer(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	events := told(&needs)
	_, p := openWith(t, needs)
	p.tell(fields{"action": "send", "text": "Begin"})
	q := wants("q", "Greet by name?")
	q.Question.Choices[1].No = false
	q.Question.Choices = append(q.Question.Choices, web.Choice{ID: "skip", Label: "Skip this question", No: true})
	events <- q
	p.choose(p.until("the question", func(f frame) bool { return f.Decision != nil }), "ask:1")
	p.shows("requests.0.answer", "You answered “No”")
}

func TestWithdrawnChatCard(t *testing.T) {
	needs := newOutside().needs()
	events := told(&needs)
	_, p := openWith(t, needs)
	p.tell(fields{"action": "send", "text": "Begin"})
	events <- wants("one", "Continue?")
	shown := p.until("question", func(f frame) bool { return f.Decision != nil })
	events <- web.Event{Kind: web.Answered, Question: web.Question{ID: "one", Withdrawn: true}}
	p.until("withdrawal", func(f frame) bool { return f.Decision == nil })
	code, r := p.act(shown, "choice:card.choose/ask:0", fields{"action": "decide", "choice": "card.choose", "value": "ask:0"})
	if code != 409 || r.Text != "This question is no longer open." {
		t.Fatal(code, r.Text)
	}
	events <- web.Event{Kind: web.Finished}
}
