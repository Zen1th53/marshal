package web_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// written mounts a conversation whose clock the test moves. show gives it the text of the
// running reply, go moves the clock by frames of 16 ms and notes what can be read then.
func written(t *testing.T) *browser {
	t.Helper()
	b := newBrowser(t)
	b.module("consoleNames", "console-engines.js")
	b.script("console-marks.js", "console-ask.js", "console-particles.js", "console-living.js", "console-level.js", "console-thread-turn.js", "console-reading.js", "console-thread.js")
	b.run(`globalThis.begin = () => {
	    document.body.replaceChildren();
	    globalThis.thread = createConsoleThread();
	    document.body.append(thread.element);
	    globalThis.steps = [];
	    thread.update({turns: []});
	  };
	  globalThis.show = (text, more = {}) => {
	    const {state = "streaming", ...rest} = more;
	    thread.update({turns: [{id: "t1", state, prompt: "Tell", blocks: [{id: "b1", kind: "text", state, text}], ...rest}]});
	    note();
	  };
	  globalThis.read = () => document.querySelector(".ct-text .ct-body")?.textContent || "";
	  globalThis.note = () => { if (steps.at(-1)?.text !== read()) steps.push({at: clock, text: read()}); };
	  globalThis.go = (ms, each = () => {}) => { for (const to = clock + ms; clock < to;) { clock = Math.min(to, clock + 16); timers(); note(); each(); } };
	  begin();`)
	return b
}

// A reply that comes in blocks is written out in small steps, never far behind what has
// come, and is whole at its end.
func TestBlocksAreWrittenOut(t *testing.T) {
	t.Parallel()
	b := written(t)
	b.run(`const all = "Some words. ".repeat(50), block = 120, every = 150;
	  globalThis.behind = 0;
	  const late = () => {
	    for (let i = 1; i <= 5; i++) if (read().length < i * block) { behind = Math.max(behind, clock - (i - 1) * every); break; }
	  };
	  for (let i = 1; i <= 5; i++) {
	    show(all.slice(0, i * block));
	    const has = i * block;
	    go(every, () => { if (read().length < has) late(); });
	  }
	  globalThis.stepped = steps.length;
	  globalThis.largest = Math.max(...steps.map((s, i) => s.text.length - (steps[i - 1]?.text.length || 0)));
	  show(all, {state: "complete"});
	  globalThis.whole = read() === all;`)
	if n := b.run(`stepped`).ToInteger(); n < 30 {
		t.Errorf("only %d steps", n)
	}
	if ms := b.run(`behind`).ToInteger(); ms > 350 {
		t.Errorf("%d ms behind", ms)
	}
	if n := b.run(`largest`).ToInteger(); n > 40 {
		t.Errorf("%d letters came at once", n)
	}
	if !b.run(`whole`).ToBoolean() {
		t.Error("something is missing at the end")
	}

	// One block after a long silence is there after a quarter of a second, also when the
	// same text is drawn again meanwhile, and what a reader copies is always all of it.
	b.run(`begin(); go(1000); show(all.slice(0, 200)); go(96); show(all.slice(0, 200));
	  globalThis.half = read().length;
	  press(document.querySelector(".ct-text"), "Copy reply");
	  go(160);`)
	if n := b.run(`half`).ToInteger(); n < 40 || n > 160 {
		t.Errorf("%d letters of 200 after 96 ms", n)
	}
	if got := b.run(`read().length + " " + copied.length`).String(); got != "200 200" {
		t.Errorf("read and copied are %s", got)
	}
	b.calm()
}

// Wherever a block ends, what can be read only grows, and no sign is seen that shapes the
// words: a link is a link and code is code from its first letter on.
func TestNothingFlickersWhileItIsWritten(t *testing.T) {
	t.Parallel()
	b := written(t)
	text, _ := json.Marshal("## What I found in the shop\n\nThe **price of a cup** is in [price.go](file:///home/a/price.go#L3) and in `Total()`, see " +
		"[the page](https://example.org/a_(b)). It is wrong 👩‍🚀 twice.\n\n- first **the sum**\n- then [the tax](https://example.org/tax)\n\n1. Open it\n2. Read it\n\n" +
		"| Cup | Price |\n|---|---|\n| small | 3 |\n| large | 5 |\n\n```go\nfunc Total() int {\n\treturn 1 // `one`\n}\n```\n\nThat is all of it.")
	b.run(`const text = ` + string(text) + `;
	  begin(); show(text, {state: "complete"});
	  globalThis.end = read();
	  globalThis.wrong = [];
	  for (let cut = 81; cut < text.length; cut += 3) {
	    begin(); go(1000);
	    let code;
	    const look = () => {
	      if (!end.startsWith(read())) wrong.push(cut + ": " + read().slice(-30));
	      const pre = document.querySelector("pre");
	      if (code && pre !== code) wrong.push(cut + ": the code was drawn anew");
	      code = pre;
	    };
	    show(text.slice(0, cut)); look(); go(160, look);
	    show(text); look(); go(270, look);
	    if (read() !== end) wrong.push(cut + ": not whole");
	    if (steps.some((s, i) => i && s.text.length < steps[i - 1].text.length)) wrong.push(cut + ": something went away");
	  }`)
	if got := b.run(`wrong.length + " " + wrong.slice(0, 12).join("\n")`).String(); got != "0 " {
		t.Error(got)
	}
	b.calm()
}

// What is not written out is there at once: small pieces, the text of another window, the
// text of a reply that was opened, and everything for a user who wants no motion.
func TestWhatIsThereAtOnce(t *testing.T) {
	t.Parallel()
	b := written(t)
	check := func(what, script string) {
		t.Helper()
		b.run(`begin(); go(1000);` + script)
		if got := b.run(`read().length`).ToInteger(); got != 300 {
			t.Errorf("%s: %d letters of 300", what, got)
		}
	}
	b.run(`const long = "Some words. ".repeat(25)`)
	check("small pieces", `for (let n = 60; n <= 300; n += 60) { show(long.slice(0, n)); if (read().length !== n) throw new Error("a small piece waits"); }`)
	check("another window", `show(long, {atOnce: true})`)
	check("a stopped one", `show(long.slice(0, 200)); show(long, {atOnce: true})`)
	check("a failed one", `show(long.slice(0, 200)); show(long, {state: "failed"})`)
	check("a lost connection", `show(long); thread.lost()`)
	check("a page that nobody sees", `document.hidden = true; show(long); document.hidden = false`)
	check("no motion", `const media = matchMedia; matchMedia = q => ({matches: q.includes("reduce")}); show(long); matchMedia = media`)
	check("one that was opened", `thread = createConsoleThread(); document.body.replaceChildren(thread.element); show(long)`)

	// While a button is held down nothing moves under it.
	b.run(`begin(); go(1000); show(long); createConsoleThread.held = () => true; globalThis.had = read().length; go(160)`)
	if !b.run(`had < 300 && read().length === had`).ToBoolean() {
		t.Error("the page moves under a press")
	}
	b.run(`createConsoleThread.held = null; go(112)`)
	if got := b.run(`read().length`).ToInteger(); got != 300 {
		t.Errorf("after the press %d letters", got)
	}
	b.calm()
}

// The press on Stop shows what has come, before anybody has answered it.
func TestStopShowsWhatHasCome(t *testing.T) {
	t.Parallel()
	needs, play, _ := scripted()
	needs.Conversation.Stop = func(string) {} // the engine takes its time
	_, p := openWith(t, needs)
	b, draw := drawn(t, p)
	p.tell(fields{"action": "send", "text": "Look"})
	draw()
	words := strings.Repeat("Some words. ", 20)
	play <- web.Event{Kind: web.TextPiece, Text: words}
	p.shows(lastBlocks+".0.text", words)
	draw()
	body := `document.querySelector(".ct-text .ct-body").textContent.length`
	if n := b.run(body).ToInteger(); n >= int64(len(words)) {
		t.Fatalf("%d letters at once", n)
	}
	b.run(`press(document.querySelector("#console-composer"), "Stop reply")`)
	if n := b.run(body).ToInteger(); n != int64(len(words)) {
		t.Errorf("%d letters after Stop, not %d", n, len(words))
	}
	p.shows("thread.turns.0.atOnce", true)
	b.calm()
}

// The text of a message that another window sent is not written out here; that of one that
// waited in this window is, although it comes the same way.
func TestWhoseReplyIsWrittenOut(t *testing.T) {
	t.Parallel()
	for name, mine := range map[string]bool{"another window": false, "a message that waited here": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := newOutside()
			needs := o.needs()
			turns := make(chan web.Turn, 1)
			var kept []web.Turn
			needs.Conversation.Open = func(string) ([]web.Turn, error) { return kept, nil }
			follow := make(chan (<-chan web.Event), 1)
			needs.Conversation.Follow = func(context.Context, string) (<-chan web.Event, bool) {
				select {
				case events := <-follow:
					kept = append(kept, <-turns)
					return events, true
				default:
					return nil, false
				}
			}
			_, p := openWith(t, needs)
			p.tell(fields{"action": "send", "text": "wait"})
			p.shows("thread.turns.0.thinking", true)
			if mine {
				p.tell(fields{"action": "send", "text": "then\n"})
			}
			o.stopped <- ""
			p.shows("console.run", "ready")
			events := make(chan web.Event, 1)
			events <- web.Event{Conversation: "kept-1", Kind: web.TextPiece, Text: "Yes."}
			turns <- web.Turn{ID: "t2", Text: "then", State: web.TurnRunning}
			follow <- events
			board := p.shows("thread.turns.1.blocks.0.text", "Yes.")
			if atOnce := at(board, "thread.turns.1.atOnce") == true; atOnce == mine {
				t.Errorf("at once: %v", atOnce)
			}
			close(events)
		})
	}
}

// So is that of a message that was cut off and is sent again from here.
func TestAReplyThatIsAskedForAgainIsWrittenOut(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	var again atomic.Bool
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		one := web.Turn{ID: "t1", Text: "Build it", Engine: "claude", State: web.TurnStopped, CutOff: true}
		if again.Load() {
			one.State, one.CutOff = web.TurnRunning, false
		}
		return []web.Turn{one}, nil
	}
	events := make(chan web.Event, 1)
	events <- web.Event{Conversation: "kept-1", Kind: web.TextPiece, Text: "Yes."}
	needs.Conversation.Follow = func(context.Context, string) (<-chan web.Event, bool) { return events, again.Load() }
	needs.Conversation.SendAgain = func(string, string) error { again.Store(true); return nil }
	needs.Conversation.Leave = func(string, string) error { return nil }
	_, p := openWith(t, needs)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.tell(fields{"action": "send-again", "message": "t1"})
	p.shows(lastBlocks+".0.text", "Yes.")
	p.shows("thread.turns.0.atOnce", nil)
	close(events)
}
