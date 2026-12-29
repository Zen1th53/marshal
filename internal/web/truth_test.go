package web_test

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// drawn starts the page on the window p; draw brings what is new to it.
func drawn(t *testing.T, p *page) (b *browser, draw func()) {
	b = newBrowser(t)
	var feed func()
	four := func() {
		t.Helper()
		for range 4 {
			feed()
			b.run(`timers()`)
		}
	}
	b.atOnce(func() { feed = b.whole(p); four() })
	return b, func() { t.Helper(); b.atOnce(four) }
}

const planCame = "Claude Code wants to use ExitPlanMode:\nplan: # Add a file ## Context You want one. ## Steps 1. Write it. 2. Test it.\nplanFilePath: /home/a/.claude/plans/a-b.md"

// A plan to approve has its headings and lists, and nothing of the engine's own.
func TestPlanToApproveIsReadable(t *testing.T) {
	t.Parallel()
	for name, q := range map[string]web.Question{
		"whole":  {Text: "Claude Code wants to use ExitPlanMode:", Plan: "# Add a file\n\n## Context\nYou want one.\n\n## Steps\n1. Write it.\n2. Test it."},
		"in one": {Text: planCame},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			needs, play, _ := scripted()
			needs.Conversation.AnswerWith = func(_, _, _, _ string) error { return nil }
			_, p := openWith(t, needs)
			p.tell(fields{"action": "send", "text": "Look"})
			q.ID, q.Choices = "q", []web.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}
			play <- web.Event{Kind: web.Asked, Question: q}
			p.until("the question", func(f frame) bool { return f.Decision != nil })
			b, _ := drawn(t, p)
			b.says(`document.querySelectorAll(".ck-plan .rd-head").map(n => n.textContent).join()`, "Add a file,Context,Steps")
			b.says(`String(document.querySelectorAll(".ck-plan li").length)`, "2")
			said := b.says(`document.body.textContent`, "asks you to approve its plan", "You want one.")
			if name == "whole" {
				b.says(`document.querySelector(".ca-face").querySelectorAll("button").map(n => n.textContent).join("|")`, "Approve", "No", "Change it")
			}
			for _, raw := range []string{"ExitPlanMode", "planFilePath", ".claude", "## "} {
				if strings.Contains(said, raw) {
					t.Errorf("the page shows %q", raw)
				}
			}
			b.calm()
		})
	}
}

func TestToolsHavePlainNames(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.script("console-ask.js")
	b.module("names", "console-engines.js")
	for raw, want := range map[string]string{"ToolSearch": "Look for a tool", "Terminal": "Run a command", "ExitPlanMode": "Ask you to approve its plan",
		"Write /home/a/.claude/plans/a-b.md": "Write its plan", "Read a.go": "Read a.go", "constructor": "constructor"} {
		b.js.Set("raw", raw)
		if got := b.run(`consoleAsk.title(raw)`).String(); got != want {
			t.Errorf("%s reads %q", raw, got)
		}
	}
	b.run(`globalThis.sign = document.createElement("i"); names.engineMark(sign, {provider: "Claude Code"})`)
	b.says(`names.engineName("Claude Code") + sign.textContent`, "ClaudeC")
}

// The map is drawn by the engine of the open conversation, and the page says so.
func TestWhoDrawsTheMap(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	by := make(chan web.MapBuilder, 2)
	draw := func(ctx context.Context, _ string, who web.MapBuilder) <-chan web.MapEvent {
		by <- who
		out := make(chan web.MapEvent)
		context.AfterFunc(ctx, func() { close(out) })
		return out
	}
	needs.Map.Show = func(web.MapLook) (web.Drawing, error) { return web.Drawing{}, nil }
	needs.Map.CreateWith = draw
	_, p := openWith(t, needs)
	p.shows("places.map.draws.model", "opus")
	p.says(p.do("map", "create", fields{"words": ""}), "done")
	if who := <-by; who.Engine != "claude" || who.Model != "opus" {
		t.Errorf("it is drawn by %+v", who)
	}
	p.shows("places.map.drawing.who.engine", "claude")

	b := mountMap(t, fields{}, fields{})
	b.run(`code = 204; const who = {engine: "claude", model: "opus"};
	  show({ready: true, state: "none", can: all})`)
	if got := b.says(`slot.textContent`, "Draw it from the code"); strings.Contains(got, "draws it, as") {
		t.Errorf("the page names somebody it does not know: %s", got)
	}
	b.run(`show({ready: true, state: "none", can: all, draws: who})`)
	b.says(`slot.textContent`, "draws it, as in the open conversation.", "Claude")
	b.run(`show({ready: true, state: "none", can: all, drawing: {state: "running", who, steps: []}})`)
	b.says(`slot.textContent`, "Claude", "reads the project and draws its parts")
	b.calm()
}

// A reply that ended with Marshal was not stopped by the user, and took no 0 ms.
func TestEndedWithMarshalIsNotStoppedByYou(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{ID: "t1", Text: "Build it", Engine: "claude", State: web.TurnStopped, EndedByMarshal: true, Facts: web.Facts{Sent: time.Now()}}}, nil
	}
	_, p := openWith(t, needs)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.0.cut", "Marshal was closed before the reply was done")
	b, _ := drawn(t, p)
	if got := b.says(`document.body.textContent`, "Marshal was closed before"); strings.Contains(got, "Stopped by you") || strings.Contains(got, "0 ms") {
		t.Error("the page says that the user stopped it, or that it took no time")
	}
	b.calm()
}

func TestAFollowedReplyEndsWithItsWindow(t *testing.T) {
	t.Parallel()
	needs, play, _ := scripted()
	_, p := openWith(t, needs)
	p.tell(fields{"action": "send", "text": "Look"})
	play <- web.Event{Kind: web.Finished, Stopped: true, EndedByMarshal: true}
	board := p.shows("thread.turns.0.cut", "Marshal was closed before the reply was done")
	if got := at(board, "thread.turns.0.finishedAt"); got != nil {
		t.Errorf("it ended at %v", got)
	}
}

// Models that are still asked for are not called missing.
func TestModelsThatAreStillComing(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
		return []web.Engine{{ID: "claude", Coming: "Its connection is being installed."}, {ID: "codex", Models: []web.Model{}}}, nil
	}
	_, p := openWith(t, needs)
	board := p.shows("conversation.facts.coming", "Its connection is being installed.")
	if at(board, "conversation.facts.model.options") != nil || at(board, "conversation.facts.level.options") != nil {
		t.Errorf("the page gets a list: %v", at(board, "conversation.facts"))
	}
	b, _ := drawn(t, p)
	b.run(`document.querySelector(".cp-pair button").click()`)
	if got := b.says(`document.body.textContent`, "are not here yet. Its connection is being installed."); strings.Contains(got, "Claude does not offer") {
		t.Error("the page says that there is no choice")
	}
	b.calm()
}

func TestThoughtsAreShown(t *testing.T) {
	t.Parallel()
	needs, play, _ := scripted()
	_, p := openWith(t, needs)
	p.tell(fields{"action": "send", "text": "Look"})
	play <- web.Event{Kind: web.Thinking, On: true}
	p.shows("thread.turns.0.thinking", true)
	b, draw := drawn(t, p)
	if got := b.says(theThread, "Waiting for the first word"); strings.Contains(got, "Thinking") {
		t.Errorf("it thinks before anything came of the engine: %s", got)
	}
	play <- web.Event{Kind: web.Thinking, On: true, Text: "First I "}
	play <- web.Event{Kind: web.Thinking, On: true, Text: "count."}
	p.shows(lastBlocks+".0.text", "First I count.")
	draw()
	if got := b.says(theThread, "Thinking · First I count."); !regexp.MustCompile(`Thinking \d\d:\d\d`).MatchString(got) {
		t.Errorf("it does not say for how long it thinks: %s", got)
	}
	play <- web.Event{Kind: web.TextPiece, Text: "Three."}
	board := p.shows(lastBlocks+".1.text", "Three.")
	if at(board, "thread.turns.0.thinking") != nil || at(board, lastBlocks+".0.state") != "complete" {
		t.Errorf("it thinks while it writes: %v", at(board, "thread.turns.0"))
	}
	draw()
	b.run(`document.querySelector(".ct-thought .ct-toggle").click()`)
	b.says(`document.querySelector(".ct-thought").textContent + document.querySelector(".ct-thought .ct-detail").hidden`, "Its thoughts", "First I count.", "false")
	b.calm()
}

// The No beside the written words sends them, and so does Enter. The question waits
// since it was asked.
func TestWrittenWordsGoWithTheNo(t *testing.T) {
	t.Parallel()
	for name, way := range map[string]string{
		"the plain No": `press(card, "No")`,
		"Enter":        `area.onkeydown({key: "Enter", preventDefault() {}})`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			needs, play, _ := scripted()
			got := make(chan string, 1)
			needs.Conversation.AnswerWith = func(_, _, choice, words string) error { got <- choice + ": " + words; return nil }
			_, p := openWith(t, needs)
			p.tell(fields{"action": "send", "text": "Look"})
			asked := time.Now().Add(-50 * time.Second)
			play <- web.Event{Kind: web.Asked, Question: web.Question{ID: "q", Text: "Change it?", At: asked, Choices: []web.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
			p.until("the question", func(f frame) bool { return f.Decision != nil })
			since, _ := at(p.json("GET", "/api/board", nil), "decision.since").(string)
			if when, err := time.Parse(time.RFC3339, since); err != nil || when.Sub(asked).Abs() > time.Second {
				t.Errorf("it waits since %q", since)
			}
			b, _ := drawn(t, p)
			b.run(`performance.now = () => 60000; globalThis.card = document.querySelector(".ca-face"); press(card, card.querySelectorAll("button").map(n => n.textContent).find(n => /say why/.test(n)));
			  globalThis.area = card.querySelector("textarea"); area.value = "Not that file"; area.oninput?.(); ` + way)
			select {
			case words := <-got:
				if words != "n: Not that file" {
					t.Errorf("sent was %q", words)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("nothing was sent: %s", b.run(`card.textContent`))
			}
			b.calm()
		})
	}
}

// Of work that went on in another run only the last one waits for a word.
func TestOnlyTheLastVersionWaits(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	work := `globalThis.can = Object.fromEntries("plan build review diff accept decline goon tell check".split(" ").map(x => [x, true]));
	  globalThis.run = (id, state, more) => ({id, title: id, engine: "Claude Code", model: "opus", state, button: {}, started: "2026-01-02T09:00:00Z", ended: "2026-01-02T09:05:00Z", branch: "work/" + id, into: "main", ...more});
	  globalThis.job = (id, more) => ({id, kind: "review", title: id, state: "done", engine: "claude", model: "opus", text: "", steps: [], button: {}, started: "2026-01-02T09:00:00Z", ended: "2026-01-02T09:01:00Z", ...more});
	  globalThis.work = {ready: true, loaded: true, version: 1, can, functions: [], tasks: [],
	    runs: [run("Third", "finished"), run("Second", "finished", {next: "Third", reviewed: true, conflict: ["a.go"]}), run("First", "accepted", {next: "Second"}), run("Kept", "finished", {next: "Empty"}), run("Empty", "failed", {empty: true})],
	    jobs: [job("Your folder", {own: true, text: "I read it.\nFinding: medium | a.txt:1 | It is empty.\nFinding: | b.txt | No end."}), job("Broken", {state: "failed", failure: "It ended."})]};
	  show({work});
	  globalThis.lane = title => slot.querySelectorAll(".ct-lane, section").find(n => n.querySelector("h2, h3")?.textContent.startsWith(title));
	  globalThis.rowOf = name => slot.querySelectorAll(".ct-row").find(n => n.querySelector(".ct-name")?.textContent === name)`
	b.run(work)
	for name, waits := range map[string]bool{"Third": true, "Second": false, "First": false, "Kept": true} {
		got := b.says(`rowOf("` + name + `").textContent`)
		if strings.Contains(got, "Accept into") != waits || strings.Contains(got, "An earlier version") == waits {
			t.Errorf("%s says %s", name, got)
		}
	}
	b.says(`rowOf("Third").textContent`, "brought together with other changes at the same places in a.go")
	b.says(`rowOf("Kept").textContent`, "went on with it in “Empty”, but that failed. This one counts again.", "Claude")
	b.calm()

	// A review that came to its end did not end early, and its findings can be read.
	b.section("reviews", "console-tasks.js")
	b.run(work)
	said := b.says(`slot.querySelector(".ct-lanes").textContent`, "Ended early", "Reviewed", "Earlier versions")
	if early, read := strings.Index(said, "Ended early"), strings.Index(said, "Reviewed"); !strings.Contains(said[early:read], "Broken") || strings.Contains(said[early:read], "Your folder") {
		t.Errorf("the groups are wrong: %s", said)
	}
	b.run(`rowOf("Your folder").querySelector(".ct-toggle").click()`)
	if got := b.says(`rowOf("Your folder").textContent`, "What the reviewer found", "Medium · a.txt:1", "It is empty.", "No end.", "I read it."); strings.Contains(got, "Finding:") || strings.Contains(got, "|") {
		t.Errorf("a finding stands there as it was written: %s", got)
	}
	// The lines that Marshal made of the findings say the same once more.
	b.run(`show({work: {...work, runs: [], jobs: [
	  job("Twice", {own: true, text: "I read both files.\n- a.go:10: It rounds down, so 5 is too little. (medium)\n- It has no test. (low)\n- a.go:10: It is long.",
	    findings: [{place: "a.go:10", wrong: "It rounds down, so 5 is too little.", serious: "medium"}, {place: "", wrong: "It has no test.", serious: "low"}]}),
	  job("Whole", {own: true, text: "It is wrong.\nAll of it.", findings: [{place: "", wrong: "It is wrong.\nAll of it.", serious: ""}]}),
	  job("Clean", {own: true, text: "The reviewer found nothing wrong.", findings: []})]}})`)
	for name, once := range map[string][]string{
		"Twice": {"It rounds down, so 5 is too little.", "It has no test.", "What it wrote", "I read both files.", "a.go:10: It is long."},
		"Whole": {"All of it."}, "Clean": {"The reviewer found nothing wrong."}} {
		b.run(`rowOf("` + name + `").querySelector(".ct-toggle").click()`)
		got := b.says(`rowOf("`+name+`").textContent`, once...)
		for _, words := range once {
			if strings.Count(got, words) != 1 {
				t.Errorf("%s: %q does not stand there once: %s", name, words, got)
			}
		}
		if name != "Twice" && strings.Contains(got, "What it wrote") {
			t.Errorf("%s: it wrote nothing else: %s", name, got)
		}
	}
	b.calm()
}

// Enter sends the words to a worker, and what a press did goes with the next one.
func TestWordsToAWorkerAndOldNews(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.work = {ready: true, loaded: true, version: 1, can: {accept: true, tell: true, build: true, review: true}, functions: [], tasks: [],
	    runs: [{id: "r", title: "Page", engine: "claude", state: "finished", yours: true, button: {}, started: "2026-01-02T09:00:00Z", branch: "work/r", into: "main"}],
	    jobs: [{id: "j1", kind: "build", title: "Worker", state: "running", engine: "claude", text: "", steps: [], button: {}, started: "2026-01-02T09:00:00Z", tell: true}]};
	  show({work}); press(slot, "Accept into main")`)
	b.says(`slot.textContent`, "“Page” is in main now.")
	b.run(`press(slot, "Tell it something"); const area = slot.querySelector(".ct-note textarea"); area.value = "Use tabs"; area.oninput();
	  area.onkeydown({key: "Enter", shiftKey: true, preventDefault() {}})`)
	if got := b.says(`sent.at(-1)`); strings.Contains(got, "tell") {
		t.Error("a new line was sent")
	}
	b.run(`area.onkeydown({key: "Enter", preventDefault() {}})`)
	b.last(`"tell"`, `"text":"Use tabs"`)
	b.run(`timers()`)
	if got := b.says(`slot.textContent`); strings.Contains(got, "is in main now") {
		t.Errorf("the old news stays: %s", got)
	}
	b.calm()
}

// Going back in the open conversation keeps who answers and what it may do.
func TestGoingBackKeepsTheChoice(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := modesOutside(o)
	needs.Conversation.Copy = func(conversation, _ string) (web.Copied, error) {
		return web.Copied{ID: "kept-3", GoesOn: web.GoesOn{Engine: "codex", Model: "gpt", Mode: "auto"}}, nil
	}
	_, p := openWith(t, needs)
	p.until("the engines", modeIs("default"))
	p.tell(fields{"action": "resume", "target": "kept-1"})
	id := at(p.shows("thread.turns.0.prompt", "Old words"), "conversation.id")
	pick := func(what, value string) {
		p.talk("/api/conversation/provider", fields{"conversation": id, "action": what, "provider": "claude", "value": value})
	}
	pick("model", "opus")
	pick("mode", "plan")
	p.until("the mode", modeIs("plan"))
	p.tell(fields{"action": "copy", "target": id})
	f := p.until("the copy", func(f frame) bool { return f.Conversation.ID != id })
	if facts := f.Conversation.Facts; facts.Model.Current != "opus" || facts.Mode.Current != "plan" {
		t.Errorf("it goes on with %+v", facts)
	}
	// Of another one the copy itself tells it.
	p.tell(fields{"action": "copy", "target": "kept-2"})
	p.shows("conversation.facts.mode.current", "auto")
	p.shows("conversation.facts.model.current", "gpt")
}

func TestEveryLimitIsShown(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Limits.Limits = func(context.Context) ([]web.Account, error) {
		return []web.Account{{Engine: "claude", InUse: true, Read: time.Now(), Spans: []web.LimitSpan{
			{Name: "Weekly", Used: 30, Length: 7 * 24 * time.Hour}, {Name: "Fable weekly", Model: "Fable", Used: 41, Length: 7 * 24 * time.Hour}, {Name: "Extra usage", Used: 12}}}}, nil
	}
	_, p := openWith(t, needs)
	p.shows("limits.0.rows.1.label", "Fable weekly")
	p.shows("limits.0.rows.2.label", "Extra usage")

	// The page asks anew when it is opened with an old reading, and only then.
	b := newBrowser(t)
	b.module("made", "console-health-adapter.js")
	for read, want := range map[string]string{"2026-01-02T09:59:30Z": "", "2026-01-02T09:50:00Z": "limits/refresh"} {
		b.js.Set("read", read)
		b.run(`globalThis.sent = []; { const slot = document.createElement("div"), now = Date.parse("2026-01-02T10:00:00Z");
		  const pane = made.mountConsoleHealth(slot, "limits", {press: (b, ...what) => sent.push(what.join("/"))});
		  const frame = {places: {limits: {ready: true}}, limits: [{provider: "claude", readAt: read, rows: []}]};
		  pane.update(frame, now); pane.update(frame, now + 120000); pane.dispose(); }`)
		if got := b.run(`sent.join()`).String(); got != want {
			t.Errorf("with a reading of %s it asks %q", read, got)
		}
	}
	b.calm()
}

// The entry for an engine's default does not hide which model answered.
func TestTheDefaultHasAName(t *testing.T) {
	t.Parallel()
	needs, play, _ := scripted()
	needs.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
		return []web.Engine{{ID: "claude", Model: "default", Models: []web.Model{{ID: "default", Name: "Default (recommended)", Meaning: "Opus 5.6 · For hard work"}, {ID: "opus", Name: "Opus 5.6"}}}}, nil
	}
	_, p := openWith(t, needs)
	p.shows("conversation.facts.model.current", "default")
	p.tell(fields{"action": "send", "text": "Look"})
	play <- web.Event{Kind: web.Finished, Facts: web.Facts{Engine: "claude", Model: "Default (recommended)"}}
	p.shows("thread.turns.0.state", "complete")
	p.shows("thread.turns.0.model", "Opus 5.6")
	b, _ := drawn(t, p)
	if got := b.says(`document.querySelector("#console-composer").textContent`, "Opus 5.6"); strings.Contains(got, "recommended") {
		t.Errorf("under the message box stands %q", got)
	}
}

// Of two models the one that advises is called by its name too.
func TestTheDefaultHasANameBesideAnother(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	needs := o.needs()
	needs.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
		return []web.Engine{{ID: "claude", Model: "haiku", Models: []web.Model{{ID: "default", Name: "Default (recommended)", Meaning: "Opus 5.6 · For hard work"}, {ID: "opus", Name: "Opus 5.6"}, {ID: "haiku", Name: "Haiku 5.5"}}}}, nil
	}
	_, p := openWith(t, needs)
	p.shows("conversation.facts.model.current", "haiku")
	p.says(p.press(fields{"action": "second", "value": "add", "provider": "claude", "target": "default"}), "done")
	p.shows("conversation.facts.second.model.current", "default")
	b, _ := drawn(t, p)
	if got := b.says(`document.querySelector("#console-composer").textContent`, "Haiku 5.5", "Opus 5.6"); strings.Contains(got, "recommended") {
		t.Errorf("under the message box stands %q", got)
	}
}
