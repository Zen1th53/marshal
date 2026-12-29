package web_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// What Codex had said when it fell silent, as the page was told it: the last line is not whole.
const earlierJobs = "Marshal lists three earlier jobs, all by Codex 6.3 Astra.\n\n| Job | Changes | Outcome |\n|---|---|---|\n| Oldest | 3 files, +20 −11 | Continued in the newest job |\n| Second | 3 files, +7 −5 | Merged into main |\n| Newest | 5 files, +39 −19 | Merged into main"

const olderWork = "Look up the older work of the workers in this project: which orders did they get, and what did each report?"

const sendAgain = `[...document.querySelector(".cc-send").querySelectorAll("button")].some(x => !x.hidden && !x.disabled && x.textContent === "Stop and send again")`

// silentMidway plays that reply up to where it stood still.
func silentMidway(t *testing.T) (*page, chan web.Event, *outside) {
	t.Helper()
	_, p, play, o := silentWindow(t)
	return p, play, o
}

func silentWindow(t *testing.T) (*web.Window, *page, chan web.Event, *outside) {
	t.Helper()
	needs, play, o := scripted()
	needs.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
		return []web.Engine{{ID: "codex", Model: "gpt-6.3-astra", Models: []web.Model{{ID: "gpt-6.3-astra", Name: "6.3 Astra"}}}}, nil
	}
	w, p := openWith(t, needs)
	p.shows("conversation.facts.provider", "codex")
	p.tell(fields{"action": "send", "text": olderWork})
	play <- web.Event{Kind: web.TextPiece, Text: "I’ll check Marshal’s worker history for the original orders and reports."}
	play <- step("a", "Look at the work", web.ActivityStarted)
	play <- step("a", "Look at the work", web.ActivityDone)
	play <- web.Event{Kind: web.TextPiece, Text: earlierJobs}
	play <- web.Event{Kind: web.Progress, Text: "Waiting for Codex to go on…"}
	return w, p, play, o
}

// An engine can fall silent in the middle of a reply as well as before it. The page says for how
// long, and offers to send the message again.
func TestAReplyThatStandsStill(t *testing.T) {
	t.Parallel()
	p, play, o := silentMidway(t)
	alive := true
	play <- web.Event{Kind: web.Progress, SilentFor: 3*time.Minute + 41*time.Second, ProcessAlive: &alive}
	board := p.shows("thread.turns.0.processAlive", true)
	b, draw := drawn(t, p)
	b.run(`Date.now = () => Date.parse("` + at(board, "thread.turns.0.silentSince").(string) + `") + 221000`)
	draw()
	b.says(`document.querySelector(".ct-working .ct-sweep").textContent`, "Codex has said nothing for 03:41", "The engine is still running.")
	b.run(`press(document.querySelector(".cc-send"), "Stop and send again")`)
	p.waitFor("one repeat", func() bool { return o.texts() == olderWork+" | "+olderWork })
	p.shows("thread.turns.0.state", "interrupted")
	b.calm()
}

// What goes on is no silence: a long command, a thought, new words, a question.
func TestWorkIsNoSilence(t *testing.T) {
	t.Parallel()
	p, play, _ := silentMidway(t)
	still := func() { play <- web.Event{Kind: web.Progress, SilentFor: 3 * time.Minute} }
	still()
	p.shows("thread.turns.0.does", "Waiting for Codex to go on")
	b, draw := drawn(t, p)
	const line = `document.querySelector(".ct-working .ct-sweep").textContent`
	quiet := func(what string) {
		t.Helper()
		draw()
		if said := b.run(line).String(); strings.Contains(said, "said nothing") || strings.Contains(said, "has not answered") {
			t.Errorf("%s: %s", what, said)
		}
		if b.run(sendAgain).ToBoolean() {
			t.Errorf("%s: still offering to send again", what)
		}
	}
	b.says(line, "Codex has said nothing for")
	play <- web.Event{Kind: web.TextPiece, Text: " |"}
	p.shows("thread.turns.0.does", "Working")
	quiet("new words")
	play <- step("b", "Run go test ./...", web.ActivityStarted)
	still()
	p.shows("thread.turns.0.blocks.3.kind", "tool_use")
	quiet("a command that runs")
	play <- step("b", "Run go test ./...", web.ActivityDone)
	play <- web.Event{Kind: web.Thinking, On: true}
	still()
	p.shows("thread.turns.0.does", "Thinking")
	quiet("a thought")
	play <- web.Event{Kind: web.Thinking}
	still()
	play <- web.Event{Kind: web.Asked, Question: web.Question{ID: "q", Text: "Change it?", Choices: []web.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
	p.shows("decision.lines.0.text", "Change it?")
	quiet("a question")
	b.calm()
}

// The clock of the page runs on by itself: 20 seconds without a word are told.
func TestAReplyThatStandsStillIsNoticed(t *testing.T) {
	t.Parallel()
	p, _, _ := silentMidway(t)
	p.shows("thread.turns.0.does", "Waiting for Codex to go on")
	b := newBrowser(t)
	b.run(`globalThis.ticks = []; setInterval = (fn, ms) => { if (ms === 1000) ticks.push(fn); return ticks.length; }`)
	b.atOnce(func() {
		feed := b.whole(p)
		for range 4 {
			feed()
			b.run(`timers()`)
		}
	})
	const line = `document.querySelector(".ct-working .ct-sweep").textContent`
	b.says(line, "Waiting for Codex to go on")
	b.run(`const now = Date.now(); Date.now = () => now + 25000; ticks.forEach(fn => fn())`)
	b.says(line, "Codex has said nothing for")
	b.calm()
}
