package web_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// soon is how late anything of a reply may be on its way through this window.
const soon = 250 * time.Millisecond

// The tests of times run alone, before those that run beside each other.

// Each piece of a reply is in the stream of the page soon after it came, and pieces that
// came apart are seen apart, in a short conversation and in a long one.
func TestEveryPieceIsPassedOnAtOnce(t *testing.T) {
	const pieces, every = 15, 150 * time.Millisecond
	for name, before := range map[string]string{"short": "", "long": strings.Repeat("What was said before. ", 7000)} {
		t.Run(name, func(t *testing.T) {
			sent := make([]time.Time, pieces+1)
			needs := newOutside().needs()
			begin := make(chan bool)
			needs.Conversation.Send = func(context.Context, web.Message) <-chan web.Event {
				out := make(chan web.Event)
				go func() {
					defer close(out)
					out <- web.Event{Conversation: "kept-1", Kind: web.TextPiece, Text: before + "|"}
					<-begin
					for i := 1; i <= pieces; i++ {
						sent[i] = time.Now()
						out <- web.Event{Kind: web.TextPiece, Text: "#"}
						time.Sleep(every)
					}
					out <- web.Event{Kind: web.Finished}
				}()
				return out
			}
			_, p := openWith(t, needs)
			told := func(f frame) int {
				if len(f.Thread.Turns) == 0 || len(f.Thread.Turns[0].Blocks) == 0 {
					return -1
				}
				return strings.Count(f.Thread.Turns[0].Blocks[0].Text, "#")
			}
			p.tell(fields{"action": "send", "text": "Tell me"})
			p.until("the beginning", func(f frame) bool { return told(f) == 0 })
			close(begin)
			var worst time.Duration
			for seen := 0; seen < pieces; {
				var now int
				p.until("the next piece", func(f frame) bool { now = told(f); return now > seen })
				at := time.Now()
				if now > seen+1 {
					t.Errorf("pieces %d to %d came together", seen+1, now)
				}
				for i := seen + 1; i <= now; i++ {
					late := at.Sub(sent[i])
					if worst = max(worst, late); late > soon {
						t.Errorf("piece %d was held for %v", i, late)
					}
				}
				seen = now
			}
			t.Logf("the latest piece came after %v", worst)
		})
	}
}

// From the press on the page says what really happens, and never that an engine thinks
// that has told nothing.
func TestThePageLivesFromTheFirstMoment(t *testing.T) {
	needs, play, _ := scripted()
	_, p := openWith(t, needs)
	p.shows("conversation.facts.provider", "claude")
	b, _ := drawn(t, p)
	since := time.Now()
	// step waits for the word beside the clock, and draws it once, without any timer.
	step := func(word string, rows ...string) {
		t.Helper()
		p.shows("thread.turns.0.does", word)
		if late := time.Since(since); late > soon {
			t.Errorf("%q came after %v", word, late)
		}
		b.run(`feed()`)
		line := b.says(`document.querySelector("#console-thread").querySelector(".ct-working").textContent`, word+" 00:")
		if word != "Thinking" && strings.Contains(line, "Thinking") {
			t.Errorf("it thinks: %s", line)
		}
		b.says(theThread, rows...)
		since = time.Now()
	}
	tell := func(e web.Event) { since = time.Now(); play <- e }

	p.tell(fields{"action": "send", "text": "Look"})
	step("Waiting for the first word", "Look") // the engine has told nothing at all
	tell(web.Event{Kind: web.Thinking, On: true})
	tell(web.Event{Kind: web.Progress, Text: "Sending your message…"})
	step("Sending your message")
	tell(web.Event{Kind: web.Progress, Text: "Starting Claude Code…"})
	step("Starting Claude Code")
	if n := b.run(`document.querySelectorAll("#console-thread .ct-note").length`).ToInteger(); n != 0 {
		t.Error("the start is told twice")
	}
	tell(web.Event{Kind: web.Progress, Text: "Installing what Claude Code needs…"})
	step("Getting ready", "Installing what Claude Code needs…")
	tell(web.Event{Kind: web.Thinking, On: true})
	step("Waiting for the first word")
	tell(web.Event{Kind: web.Progress, Text: "Waiting for the first word…"})
	step("Waiting for the first word")
	if waits := at(p.json("GET", "/api/board", nil), "thread.turns.0.waits"); waits != nil {
		t.Errorf("that is no limit: %v", waits)
	}
	tell(web.Event{Kind: web.Thinking, On: true})
	step("Thinking") // now it is the engine that says so
	tell(web.Event{Kind: web.Thinking, On: true, Text: "**A plan**\n\nFirst the tests"})
	step("Thinking", "Thinking · First the tests")
	tell(web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "a", Title: "Read notes.txt", State: web.ActivityStarted}})
	step("Working", "Read notes.txt", "Its thoughts")
	tell(web.Event{Kind: web.TextPiece, Text: "Here it is."})
	step("Working", "Here it is.")
	tell(web.Event{Kind: web.Progress, Text: "Waiting for Claude Code to go on…"})
	step("Waiting for Claude Code to go on", "Here it is.")
	tell(web.Event{Kind: web.TextPiece, Text: " And more."})
	step("Working", "Here it is. And more.")
	tell(web.Event{Kind: web.Progress, Text: "Stopping Claude Code…"})
	step("Stopping Claude Code")
	b.calm()
}

// What is asked outside because of a reply does not hold the reply.
func TestNothingOutsideHoldsAReply(t *testing.T) {
	o := &pairs{}
	needs := o.needs()
	keep, free := needs.Conversation.Two.Keep, make(chan struct{})
	needs.Conversation.Two.Keep = func(id string, lead web.Voice, second *web.Voice) error {
		<-free
		return keep(id, lead, second)
	}
	_, p := openWith(t, needs)
	p.shows("conversation.facts.can.two", true)
	p.sendTo(o, "Look")
	time.AfterFunc(time.Second, func() { close(free) }) // it ends, also when it holds the reply
	// The conversation has no number yet, so the second is kept at the first word.
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	since := time.Now()
	o.say(words("One, ", false), words("two.", false))
	p.shows(lastBlocks+".0.text", "One, two.")
	if late := time.Since(since); late > soon {
		t.Errorf("the reply was held for %v", late)
	}
	p.waitFor("the second to be kept", func() bool { o.mu.Lock(); defer o.mu.Unlock(); return o.keeps == 1 && o.second != nil })
	o.say(finished(false))
	o.end()
	p.shows("console.run", "ready")
}

// A page that draws more slowly than frames come draws the newest, and none that a newer
// one has overtaken.
func TestASlowPageDoesNotFallBehind(t *testing.T) {
	needs, play, _ := scripted()
	_, p := openWith(t, needs)
	b := newBrowser(t)
	b.run(`globalThis.rests = []; globalThis.MessageChannel = class {
	  port1 = {}; port2 = {postMessage: () => rests.push(this.port1)}; }
	  globalThis.rested = () => { for (const port of rests.splice(0)) port.onmessage(); }`)
	feed := b.whole(p)
	for range 4 {
		feed()
		b.run(`rested(); timers()`)
	}
	p.tell(fields{"action": "send", "text": "Look"})
	b.run(`globalThis.seen = []; const read = JSON.parse; JSON.parse = text => { const f = read(text), b = f?.thread?.turns?.[0]?.blocks?.[0]; if (f?.v) seen.push(b?.text || ""); return f; }`)
	for i := range 5 {
		play <- web.Event{Kind: web.TextPiece, Text: fmt.Sprint(i)}
		p.shows(lastBlocks+".0.text", "01234"[:i+1])
		b.run(`feed()`)
	}
	b.run(`rested()`)
	if got := b.run(`seen.join(" ")`).String(); got != "01234" {
		t.Errorf("the page drew %q", got)
	}
	b.says(theThread, "01234")
	b.calm()
}

func TestLongWaitForFirstWord(t *testing.T) {
	t.Parallel()
	needs, play, _ := scripted()
	_, p := openWith(t, needs)
	p.shows("conversation.facts.provider", "claude")
	b, draw := drawn(t, p)
	b.run(`globalThis.ticks = []; setInterval = (fn, ms) => { if (ms === 1000) ticks.push(fn); return ticks.length; }`)
	p.tell(fields{"action": "send", "text": "Look"})
	play <- web.Event{Kind: web.Progress, Text: "Waiting for the first word of Claude Code…"}
	p.shows("thread.turns.0.does", "Waiting for the first word of Claude Code")
	draw()
	const line = `document.querySelector(".ct-working .ct-sweep").textContent`
	b.says(line, "Waiting for the first word")
	b.run(`const now = Date.now(); Date.now = () => now + 45000; ticks.forEach(fn => fn())`)
	b.says(line, "Claude Code has not answered for", "The engine or the network may be slow.")
	play <- web.Event{Kind: web.TextPiece, Text: "Here it is."}
	p.shows("thread.turns.0.does", "Working")
	b.run(`Date.now = () => now`) // the word came now
	draw()
	b.says(line, "Working")
	b.calm()
}

func TestFirstWordStatus(t *testing.T) {
	t.Parallel()
	needs, play, _ := scripted()
	_, p := openWith(t, needs)
	p.shows("conversation.facts.provider", "claude")
	b, draw := drawn(t, p)
	p.tell(fields{"action": "send", "text": "Check the basket"})
	for _, alive := range []bool{true, false} {
		play <- web.Event{Kind: web.Progress, Text: "Waiting for the first word of Claude Code…", SilentFor: 45 * time.Second, ProcessAlive: &alive}
		board := p.shows("thread.turns.0.processAlive", alive)
		since := at(board, "thread.turns.0.silentSince").(string)
		b.run(`Date.now = () => Date.parse("` + since + `") + 45000`)
		draw()
		want := "The engine is still running."
		if !alive {
			want = "The engine has stopped."
		}
		b.says(`document.querySelector(".ct-working .ct-sweep").textContent`, "Claude Code has not answered for 00:45", want)
	}
	b.calm()
}

func TestStopAndSendAgain(t *testing.T) {
	t.Parallel()
	needs, play, o := scripted()
	_, p := openWith(t, needs)
	p.shows("conversation.facts.provider", "claude")
	b, draw := drawn(t, p)
	p.tell(fields{"action": "send", "text": "Check the basket"})
	play <- web.Event{Kind: web.Progress, Text: "Waiting for the first word of Claude Code…", SilentFor: 45 * time.Second}
	first := p.shows("thread.turns.0.does", "Waiting for the first word of Claude Code")
	draw()
	b.run(`press(document.querySelector(".cc-send"), "Stop and send again")`)
	p.waitFor("one repeat", func() bool { return o.texts() == "Check the basket | Check the basket" })
	p.shows("thread.turns.0.state", "interrupted")
	if o.last().Conversation != "kept-1" {
		t.Fatal("the retry left the conversation")
	}
	play <- web.Event{Kind: web.TextPiece, Text: "Here it is."}
	p.shows("thread.turns.1.blocks.0.text", "Here it is.")
	draw()
	if b.run(`[...document.querySelector(".cc-send").querySelectorAll("button")].some(x=>!x.hidden && x.textContent==="Stop and send again")`).ToBoolean() {
		t.Fatal("still offering to resend")
	}
	p.says(p.press(fields{"action": "resend", "turn": at(first, "conversation.facts.turn.id")}), "refused")
	b.calm()
}

func TestSilentFirstTree(t *testing.T) {
	needs, play, o := scripted()
	_, p := openWith(t, needs)
	p.shows("conversation.facts.provider", "claude")
	b, draw := drawn(t, p)
	p.tell(fields{"action": "send", "text": "Please be silent for a while"})
	play <- web.Event{Kind: web.Progress, Text: "Played / Played Large plans the first branches."}
	p.shows("thread.turns.0.does", "Getting ready")
	b.run(`const now = Date.now(); Date.now = () => now + 48000`)
	draw()
	b.says(theThread, "plans the first branches", "has not answered for")
	// Advance the server's wait too, so the click is due on both clocks.
	alive := true
	play <- web.Event{Kind: web.Progress, SilentFor: 48 * time.Second, ProcessAlive: &alive}
	p.shows("thread.turns.0.processAlive", true)
	draw()
	b.run(`press(document.querySelector(".cc-send"), "Stop and send again")`)
	p.waitFor("the first message twice", func() bool { return o.texts() == "Please be silent for a while | Please be silent for a while" })
	b.calm()
}

func TestLongWaitDuringStartup(t *testing.T) {
	needs, play, _ := scripted()
	_, p := openWith(t, needs)
	p.shows("conversation.facts.provider", "claude")
	b, draw := drawn(t, p)
	p.tell(fields{"action": "send", "text": "Look"})
	for _, step := range []struct {
		kind         web.EventKind
		text, status string
	}{
		{web.Progress, "Sending your message…", "Sending your message"},
		{web.Progress, "Starting Claude Code…", "Starting Claude Code"},
		{web.TriesAgain, "Retrying", "Trying again"},
		{web.Progress, "Waiting for the limit until 17:56.", "Getting ready"},
	} {
		play <- web.Event{Kind: step.kind, Text: step.text, SilentFor: 48 * time.Second}
		p.shows("thread.turns.0.does", step.status)
		draw()
		b.says(`document.querySelector(".ct-working .ct-sweep").textContent`, "has not answered for")
		if !b.run(`[...document.querySelector(".cc-send").querySelectorAll("button")].some(x=>!x.hidden && !x.disabled && x.textContent==="Stop and send again")`).ToBoolean() {
			t.Errorf("no retry during %s", step.text)
		}
	}
	b.says(theThread, "Waiting for the limit until 17:56.")
	b.calm()
}
