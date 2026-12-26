package web_test

import (
	"cmp"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// replying opens a window with one reply on its way, whose events the test tells.
func replying(t *testing.T, change func(*web.Needs)) (chan web.Event, *page) {
	t.Helper()
	needs := newOutside().needs()
	events := make(chan web.Event, 8)
	needs.Conversation.Send = func(context.Context, web.Message) <-chan web.Event { return events }
	if change != nil {
		change(&needs)
	}
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "send", "text": "Begin"})
	return events, p
}

func (b *browser) turns(feed func()) {
	for range 4 {
		feed()
		b.run(`timers()`)
	}
}

// While the user or a limit is waited for, nothing says that the engine works or thinks,
// and the clock of the step that was asked about stands still.
func TestAReplyThatWaitsSaysSo(t *testing.T) {
	t.Parallel()
	events, p := replying(t, nil)
	events <- web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "1", Title: "Change a.md", State: web.ActivityStarted}}
	events <- web.Event{Kind: web.Asked, Question: web.Question{ID: "q", Text: "May I?", At: time.Now(), Choices: []web.Choice{{ID: "y", Label: "Yes"}}}}
	board := p.shows("thread.turns.0.waits", "Waiting for your answer")
	stands := at(board, "thread.turns.0.blocks.0.tookMs")
	b := newBrowser(t)
	feed := b.whole(p)
	b.turns(feed)
	line := `document.querySelector("#console-thread").querySelector(".ct-working").textContent`
	if said := b.says(line, "Waiting for your answer"); strings.Contains(said, "Working") {
		t.Errorf("it works and waits: %s", said)
	}
	time.Sleep(400 * time.Millisecond)
	if now := at(p.json("GET", "/api/board", nil), "thread.turns.0.blocks.0.tookMs"); stands == nil || now != stands {
		t.Errorf("the clock of the step went from %v to %v", stands, now)
	}
	answered := time.Now()
	events <- web.Event{Kind: web.Answered, Question: web.Question{ID: "q", Answer: "y"}}
	events <- web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "1", State: web.ActivityDone}}
	board = p.shows("thread.turns.0.blocks.0.state", "complete")
	before, _ := stands.(float64)
	if took, _ := at(board, "thread.turns.0.blocks.0.tookMs").(float64); took > before+float64(time.Since(answered).Milliseconds())+1 {
		t.Errorf("the wait for the answer counts as work: %v ms, and %v before it", took, before)
	}
	if at(board, "thread.turns.0.waits") != nil {
		t.Error("it still waits")
	}

	events <- web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "2", Title: "Run it", State: web.ActivityDone, Took: 4 * time.Second}}
	p.shows("thread.turns.0.blocks.2.tookMs", 4000)
	events <- web.Event{Kind: web.Thinking, On: true}
	events <- web.Event{Kind: web.Progress, Text: "Waiting for the limit until 17:56."}
	p.shows("thread.turns.0.waits", "Waiting")
	b.turns(feed)
	if said := b.says(line, "Waiting"); strings.Contains(said, "Thinking") || strings.Contains(said, "answer") {
		t.Errorf("it thinks and waits: %s", said)
	}
	b.says(`document.querySelector("#console-lead").textContent`, "Marshal is waiting.")
	events <- web.Event{Kind: web.TextPiece, Text: "On I go."}
	p.shows("thread.turns.0.waits", nil)
	b.calm()
	close(events)
}

// An opened step shows what it changed, line by line and with its colours.
func TestAStepShowsItsChange(t *testing.T) {
	t.Parallel()
	const change = "  # Page\n- grey\n+ blue"
	events, p := replying(t, nil)
	events <- web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "1", Title: "Change a.md", State: web.ActivityDone, Output: change, Change: change}}
	board := p.shows("thread.turns.0.blocks.0.change", true)
	got := p.json("GET", "/api/conversation/output?conversation="+at(board, "conversation.id").(string)+"&block="+at(board, "thread.turns.0.blocks.0.id").(string), nil)
	if got["change"] != change || got["text"] != "" {
		t.Errorf("the step tells %v", got)
	}
	close(events)

	b := newBrowser(t)
	b.module("consoleNames", "console-engines.js")
	b.script("console-marks.js", "console-ask.js", "console-particles.js", "console-living.js", "console-level.js", "console-thread-turn.js", "console-reading.js", "console-thread.js",
		"console-composer.js", "console-provider.js", "console-conversation.js")
	b.run(talkPage)
	b.run(`createConsoleThread.readOutput = async () => ({text: "", cut: false, change: "  # Page\n- grey\n+ blue"});
		talk.update(frame([{id: "t1", state: "complete", prompt: "Hello", blocks: [{id: "b1", kind: "tool_use", state: "complete", text: "Change a.md", hasOutput: true, change: true}]}]));
		at.thread.querySelector(".ct-tool").querySelector("button").click()`)
	b.says(`at.thread.querySelector(".cd-del").textContent + at.thread.querySelector(".cd-add").textContent`, "grey", "blue")
	b.calm()
}

// To send a message again to an engine that is not here cannot help.
func TestAMissingEngineIsNotTriedAgain(t *testing.T) {
	t.Parallel()
	events, p := replying(t, nil)
	events <- web.Event{Kind: web.Failed, Text: "Codex is not installed on this computer. Choose another engine, or install this one.", Missing: true}
	close(events)
	board := p.shows("thread.turns.0.state", "failed")
	if got := at(board, "thread.turns.0.advice"); got != "Codex is not installed on this computer. Choose another engine, or install this one." {
		t.Errorf("the advice is %v", got)
	}
}

// What going back put into the box, and what the user made of it, stays with the
// conversation it began.
func TestANewConversationBeginsWithAnEmptyBox(t *testing.T) {
	t.Parallel()
	for _, wrote := range []string{"", "Old words, and mine"} {
		needs := newOutside().needs()
		needs.Conversation.Copy = func(string, string) (web.Copied, error) { return web.Copied{ID: "kept-3", Text: "Old words"}, nil }
		open := needs.Conversation.Open
		needs.Conversation.Open = func(id string) ([]web.Turn, error) {
			if id == "kept-3" {
				return nil, nil // it was the first message
			}
			return open(id)
		}
		_, p := openWith(t, needs)
		p.json("POST", "/api/conversation", fields{"action": "resume", "target": "kept-1"})
		p.shows("thread.turns.0.prompt", "Old words")
		b := newBrowser(t)
		feed := b.whole(p)
		b.turns(feed)
		b.run(`{ const kept = {}; sessionStorage.setItem = (k, v) => { kept[k] = v; }; sessionStorage.removeItem = k => { delete kept[k]; };
			sessionStorage.getItem = k => k in kept ? kept[k] : k.includes("draft") ? "" : "session"; }
			{ const box = document.querySelector("#console-composer").querySelector("textarea"); box.value = ""; box.dispatchEvent(new Event("input", {bubbles: true})); }
			press(document.querySelector("#console-thread"), "Begin anew from here")`)
		feed()
		box := `document.querySelector("#console-composer").querySelector("textarea")`
		b.says(box+`.value`, "Old words")
		if wrote != "" {
			b.run(`{ const box = ` + box + `; box.value = "` + wrote + `"; box.dispatchEvent(new Event("input", {bubbles: true})); }`)
		}
		before := at(p.json("GET", "/api/board", nil), "conversation.id")
		p.json("POST", "/api/conversation", fields{"action": "new", "request": "r-new"})
		if after := at(p.json("GET", "/api/board", nil), "conversation.id"); after == before {
			t.Error("the press for a new conversation did nothing")
		}
		b.turns(feed)
		if got := b.says(box + `.value`); got != "" {
			t.Errorf("the new conversation begins with %q", got)
		}
		// Back in the one before, it stands there again.
		p.json("POST", "/api/conversation", fields{"action": "resume", "target": "kept-3"})
		b.turns(feed)
		if got := b.says(box + `.value`); got != cmp.Or(wrote, "Old words") {
			t.Errorf("the conversation that was left has %q", got)
		}
		b.calm()
	}
}

// What is read out has none of the signs that only shape the words.
func TestAReplyIsReadOutWithoutMarks(t *testing.T) {
	t.Parallel()
	events, p := replying(t, nil)
	b := newBrowser(t)
	feed := b.whole(p)
	b.turns(feed)
	events <- web.Event{Kind: web.TextPiece, Text: "## Done\nThe **page** is in `web.go`, 2 * 3."}
	events <- web.Event{Kind: web.Finished}
	close(events)
	p.shows("thread.turns.0.state", "complete")
	b.turns(feed)
	if said := b.says(`document.querySelector(".ct-live").textContent`, "The page is in web.go, 2 * 3."); strings.ContainsAny(said, "#`") {
		t.Errorf("signs are read out: %s", said)
	}
}

// Stop is done when the mouse goes down, also while something else is on its way. The
// click that follows does nothing more, although the button can send by then.
func TestStopIsDoneWithThePress(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.script("console-composer.js")
	b.run(`globalThis.did = []; globalThis.stopped = null;
		const box = createConsoleComposer(), state = streaming => ({mode: "manual", streaming, stop: streaming ? () => { did.push("stop"); return new Promise(r => { stopped = r; }); } : null,
			later: "Send after this reply", send: text => { did.push("send " + text); return new Promise(() => {}); }});
		document.body.append(box.element);
		const area = box.element.querySelector("textarea"), key = box.element.querySelector(".cc-submit");
		const down = more => { const e = new Event("pointerdown", {bubbles: true}); Object.assign(e, {button: 0, pointerType: "mouse", ...more}); key.dispatchEvent(e); };
		const click = detail => { const e = new Event("click", {bubbles: true}); e.detail = detail; key.dispatchEvent(e); };
		area.value = "And then this"; box.update(state(true));
		box.act(() => new Promise(() => {}));
		down({button: 2}); down({pointerType: "touch"});`)
	if got := b.says(`did.join()`); got != "" {
		t.Errorf("another button or a finger that only touches did %s", got)
	}
	b.run(`down()`)
	b.says(`did.join() + key.disabled`, "stoptrue")
	b.run(`stopped({accepted: true, message: ""})`)
	b.run(`box.update(state(false)); click(1)`)
	if got := b.says(`did.join()`); got != "stop" {
		t.Errorf("one press did %s", got)
	}
	// The next one counts, and a key needs no press before it.
	b.run(`box.update(state(true)); click(0); stopped({accepted: false, message: "It could not be stopped."})`)
	b.says(`did.join()`, "stop,stop")
	b.says(`box.element.textContent`, "It could not be stopped.")
	b.run(`down({pointerType: "touch"}); click(1)`)
	b.says(`did.join()`, "stop,stop,stop")
	b.calm()
}
