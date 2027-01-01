package web_test

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// pairs plays the other side of a conversation with two models.
type pairs struct {
	mu      sync.Mutex
	got     []web.Message
	out     chan web.Event // the replies to the last message
	lead    web.Voice
	second  *web.Voice
	known   bool
	keeps   int
	looks   int
	trouble error
	stops   []string
	answers []string
}

func (o *pairs) needs() web.Needs {
	needs := newOutside().needs()
	needs.Conversation.Send = func(_ context.Context, m web.Message) <-chan web.Event {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.got, o.out = append(o.got, m), make(chan web.Event)
		o.lead, o.second, o.known = web.Voice{Engine: m.Engine, Model: m.Model, Effort: m.Effort}, m.Second, true
		return o.out
	}
	needs.Conversation.Stop = func(string) { o.stop("all") }
	needs.Conversation.Answer = func(_, question, choice string) error {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.answers = append(o.answers, question+" "+choice)
		return nil
	}
	engines := needs.Conversation.Engines
	needs.Conversation.Engines = func(ctx context.Context) ([]web.Engine, error) {
		all, err := engines(ctx)
		all[0].Models = append(all[0].Models, web.Model{ID: "sonnet", Name: "Sonnet"})
		return all, err
	}
	needs.Conversation.Two = &web.Two{
		Keep: func(_ string, lead web.Voice, second *web.Voice) error {
			o.mu.Lock()
			defer o.mu.Unlock()
			if o.trouble != nil {
				return o.trouble
			}
			o.lead, o.second, o.known, o.keeps = lead, second, true, o.keeps+1
			return nil
		},
		Kept: func(string) (web.Voice, *web.Voice, bool) {
			o.mu.Lock()
			defer o.mu.Unlock()
			o.looks++
			return o.lead, o.second, o.known
		},
		Stop: func(_ string, who web.Who) error { o.stop(string(who)); return nil },
	}
	return needs
}

func (o *pairs) stop(what string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.stops = append(o.stops, what)
}

func (o *pairs) last() web.Message {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.got) == 0 {
		return web.Message{}
	}
	return o.got[len(o.got)-1]
}

func (o *pairs) say(all ...web.Event) {
	o.mu.Lock()
	out := o.out
	o.mu.Unlock()
	for _, e := range all {
		e.Conversation = "kept-1"
		out <- e
	}
}

func (o *pairs) end() { o.mu.Lock(); defer o.mu.Unlock(); close(o.out) }

// press is one press of the page about the conversation.
func (p *page) press(more fields) fields {
	p.t.Helper()
	more["conversation"] = at(p.json("GET", "/api/board", nil), "conversation.id")
	return p.json("POST", "/api/conversation/provider", more)
}

func (p *page) sendTo(o *pairs, text string) web.Message {
	p.t.Helper()
	p.rests()
	p.says(p.press(fields{"action": "send", "text": text}), "done")
	p.waitFor("the message "+text, func() bool { return strings.HasSuffix(o.last().Text, text) })
	return o.last()
}

func words(text string, second bool) web.Event {
	return web.Event{Kind: web.TextPiece, Text: text, Second: second}
}
func finished(second bool) web.Event { return web.Event{Kind: web.Finished, Second: second} }

func TestTwoModels(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	_, p := openWith(t, o.needs())
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.shows("conversation.facts.second.provider", "codex")
	p.says(p.press(fields{"action": "level", "value": "high", "seat": "second"}), "done")
	p.shows("conversation.facts.second.level.current", "high")
	p.shows("conversation.facts.level.current", "low")
	p.shows("marshal.second.model", "gpt")

	// Both answer. The second ends while the question of the lead is open.
	m := p.sendTo(o, "Look at it")
	if m.Engine != "claude" || m.Who != web.Both || m.Second == nil || *m.Second != (web.Voice{Engine: "codex", Model: "gpt", Effort: "high"}) {
		t.Fatalf("sent %+v", m)
	}
	ask := web.Question{ID: "q", Text: "Change it?", Choices: []web.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}
	o.say(words("I will ", false), words("I would ", true), words("look.", false), words("wait.", true),
		web.Event{Kind: web.Asked, Question: ask},
		web.Event{Kind: web.Asked, Second: true, Question: web.Question{ID: "other", Text: "Run it?"}},
		web.Event{Kind: web.ContextFigure, Second: true, Facts: web.Facts{ContextUsed: 9, ContextSize: 10}},
		web.Event{Kind: web.Finished, Second: true, Facts: web.Facts{Engine: "codex", Model: "gpt", TokensOut: 7, Duration: time.Second}})
	f := p.shows("thread.turns.0.second.state", "complete")
	p.shows("thread.turns.0.second.rate", 7)
	if at(f, "thread.turns.0.blocks.0.text") != "I will look." || at(f, "thread.turns.0.second.blocks.0.text") != "I would wait." || at(f, "thread.turns.0.second.outputTokens") != 7.0 {
		t.Errorf("the replies are mixed up: %v", at(f, "thread.turns.0"))
	}
	if at(f, "decision.lines.0.text") != "Change it?" || at(f, "conversation.facts.context") != nil {
		t.Errorf("the second touched the conversation: %v", at(f, "decision"))
	}
	if at(f, "thread.turns.0.second.act") != true || at(f, "thread.turns.0.second.swap") != true {
		t.Errorf("no buttons under the second: %v", at(f, "thread.turns.0.second"))
	}
	q := p.until("the question", func(f frame) bool { return f.Decision != nil })
	if _, done := p.act(q, "choice:card.choose/ask:0", map[string]any{"action": "decide", "choice": "card.choose", "value": "ask:0"}); done.Status != "done" || !slices.Equal(o.answers, []string{"q y"}) {
		t.Errorf("not answered: %+v %v", done, o.answers)
	}
	o.say(finished(false))
	o.end()
	p.shows("console.run", "ready")

	// The second keeps answering until the choice changes.
	p.says(p.press(fields{"action": "who", "value": "second"}), "done")
	p.shows("conversation.facts.who", "second")
	if m := p.sendTo(o, "And you?"); m.Who != web.OnlySecond || m.Engine != "claude" {
		t.Errorf("sent %+v", m)
	}
	p.shows("conversation.facts.who", "second")
	o.say(words("Leave it.", true), finished(true))
	o.end()
	f = p.shows("thread.turns.1.second.state", "complete")
	if at(f, "thread.turns.1.absent") != true || at(f, "thread.turns.0.second.act") != nil {
		t.Errorf("the turn of the second alone is %v", at(f, "thread.turns.1"))
	}
	p.shows("console.run", "ready")

	// Its reply goes to the lead by one press, and the two change places by another.
	p.rests()
	p.says(p.press(fields{"action": "act-on", "turn": at(f, "thread.turns.1.second.id")}), "done")
	p.waitFor("the order", func() bool { return strings.HasPrefix(o.last().Text, "Act on this") })
	if m := o.last(); m.Who != web.OnlyLead || m.Text != "Act on this reply of Codex:\n\nLeave it." {
		t.Errorf("sent %+v", m)
	}
	o.say(finished(false))
	o.end()
	p.shows("console.run", "ready")
	p.says(p.press(fields{"action": "swap"}), "done")
	f = p.shows("conversation.facts.provider", "codex")
	if at(f, "conversation.facts.second.provider") != "claude" || at(f, "conversation.facts.level.current") != "high" || o.lead.Engine != "codex" {
		t.Errorf("not swapped: %v, kept %+v", at(f, "conversation.facts.second"), o.lead)
	}

	p.shows("conversation.facts.who", "lead")
	p.says(p.press(fields{"action": "who", "value": "both"}), "done")

	// The lead ends first. The other one still runs and can be stopped.
	p.sendTo(o, "Once more")
	o.say(words("Yes.", false), words("Hm", true), finished(false))
	p.shows("thread.turns.3.state", "complete")
	p.shows("console.run", "working")
	p.says(p.press(fields{"action": "stop"}), "done")
	o.say(web.Event{Kind: web.Finished, Second: true, Stopped: true})
	o.end()
	p.shows("thread.turns.3.second.cut", "Stopped by you")
	p.shows("console.run", "ready")

	// One of two is stopped, the other one goes on.
	p.sendTo(o, "Again")
	o.say(words("A", false), words("B", true))
	p.shows("thread.turns.4.second.state", "streaming")
	p.says(p.press(fields{"action": "stop", "value": "lead"}), "done")
	o.say(web.Event{Kind: web.Finished, Stopped: true}, words("C", true))
	f = p.shows("thread.turns.4.second.blocks.0.text", "BC")
	if at(f, "thread.turns.4.state") != "interrupted" || !slices.Equal(o.stops, []string{"all", "lead"}) {
		t.Errorf("stopped %v: %v", o.stops, at(f, "thread.turns.4"))
	}
	o.say(finished(true))
	o.end()
	p.shows("console.run", "ready")
}

func TestOneOfTwoFallsSilent(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	needs := o.needs()
	_, p := openWith(t, needs)
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.sendTo(o, "Hello")
	o.say(words("Hi", true), web.Event{Kind: web.Failed, Text: "The limit of Claude is reached."})
	p.shows("thread.turns.0.advice", "The limit of Claude is reached. Claude fell silent; Codex goes on.")
	o.say(finished(true))
	o.end()
	p.shows("console.run", "ready")
	p.shows("thread.turns.0.alone.who", "second")
	if w := p.waits(); w != "" {
		t.Errorf("the message waits to go to both again: %s", w)
	}
	// The next one goes to both all the same, until the user goes on with one.
	p.sendTo(o, "Still there?")
	o.say(finished(false), web.Event{Kind: web.Failed, Second: true, Text: "Codex stopped"})
	o.end()
	p.shows("thread.turns.1.second.advice", "Codex stopped. Codex fell silent; Claude answered.")
	p.shows("thread.turns.1.second.alone.who", "lead")
	// What cannot be kept is not changed.
	o.mu.Lock()
	o.trouble = errors.New("The disk is full.")
	o.mu.Unlock()
	p.says(p.press(fields{"action": "swap"}), "refused", "The disk is full.")
	p.shows("conversation.facts.provider", "claude")
	o.mu.Lock()
	o.trouble = nil
	o.mu.Unlock()
	p.says(p.press(fields{"action": "alone", "value": "second"}), "done")
	f := p.shows("conversation.facts.provider", "codex")
	if at(f, "conversation.facts.second") != nil || at(f, "thread.turns.1.second.alone") != nil || o.second != nil {
		t.Errorf("not alone: %v", at(f, "conversation.facts"))
	}
	if m := p.sendTo(o, "Alone"); m.Second != nil || m.Who != "" || m.Engine != "codex" {
		t.Errorf("sent %+v", m)
	}
	o.say(finished(false))
	o.end()
}

// Two models of one engine, and a change that another window makes.
func TestTwoModelsKept(t *testing.T) {
	t.Parallel()
	o := &pairs{lead: web.Voice{Engine: "claude", Model: "opus"}, second: &web.Voice{Engine: "claude", Model: "sonnet"}, known: true}
	needs := o.needs()
	live := web.Turn{ID: "2", Text: "Now", Engine: "claude", Model: "opus", Who: web.Both, State: web.TurnFinished, Second: &web.Turn{Engine: "claude", Model: "sonnet", State: web.TurnRunning}}
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{
			{ID: "1", Text: "Old words", Engine: "claude", Model: "opus", Mode: "x", Who: web.OnlySecond, Second: &web.Turn{Engine: "claude", Model: "sonnet", State: web.TurnFinished, Reply: []web.Part{{Text: "Advice"}}}}, live}, nil
	}
	follow := make(chan web.Event)
	var once sync.Once
	needs.Conversation.Follow = func(context.Context, string) (out <-chan web.Event, runs bool) {
		once.Do(func() { out, runs = follow, true })
		return out, runs
	}
	queued := make(chan web.Message, 1)
	needs.Conversation.Queue = &web.Queue{
		Add: func(m web.Message) error { queued <- m; return nil },
		List: func(string) ([]web.Queued, error) {
			return []web.Queued{{ID: "w", Text: "later", Who: web.OnlyLead}}, nil
		},
	}
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.0.second.blocks.0.text", "Advice")
	p.shows("conversation.facts.leads", "Opus")
	f := p.shows("conversation.facts.second.name", "Sonnet")
	if at(f, "conversation.facts.mode.current") != "" {
		t.Errorf("the two are %v", at(f, "conversation.facts"))
	}
	follow <- words("One", false)
	follow <- words("Two", true)
	p.shows("thread.turns.1.second.blocks.0.text", "Two")
	p.shows("conversation.queue.0.text", "later · Only to Opus")
	p.says(p.press(fields{"action": "who", "value": "second"}), "done")
	p.says(p.press(fields{"action": "send", "text": "wait"}), "done")
	if m := <-queued; m.Who != web.OnlySecond || m.Second == nil || m.Second.Model != "sonnet" {
		t.Errorf("queued %+v", m)
	}
	follow <- finished(false)
	follow <- finished(true)
	close(follow)
	p.shows("console.run", "ready")
	p.says(p.press(fields{"action": "model", "value": "sonnet"}), "refused", "Swap")
	p.says(p.press(fields{"action": "model", "value": "opus", "seat": "second"}), "refused", "lead")
	o.mu.Lock()
	o.lead, o.second = web.Voice{Engine: "codex", Model: "gpt"}, nil
	o.mu.Unlock()
	f = p.shows("conversation.facts.provider", "codex")
	if at(f, "conversation.facts.second") != nil {
		t.Error("the second is still there")
	}
}

// With one model there is no new word, but for the button in the model window.
func TestOneModelStaysAsItWas(t *testing.T) {
	t.Parallel()
	_, p := open(t, newOutside())
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	f := p.json("GET", "/api/board", nil)
	facts, can := at(f, "conversation.facts").(fields), at(f, "conversation.facts.can").(fields)
	for _, one := range []struct {
		in   fields
		name string
	}{{facts, "second"}, {facts, "who"}, {facts, "leads"}, {can, "two"}, {at(f, "marshal").(fields), "second"}} {
		if _, there := one.in[one.name]; there {
			t.Errorf("%s is there with one model", one.name)
		}
	}
	p.says(p.press(fields{"action": "second", "value": "add"}), "refused", "not offered")
}

func TestTwoModelsOnThePage(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	_, p := openWith(t, o.needs())
	p.shows("conversation.facts.can.two", true)
	b := newBrowser(t)
	feed := b.whole(p)
	for range 3 {
		feed()
	}
	seen := func(selector string) string {
		return `document.querySelectorAll("` + selector + `").filter(n => !n.closest("[hidden]")).map(n => n.textContent).join("|")`
	}
	b.says(seen(".cp-who, .cp-two, .cp-adviser, .ct-voice")+` + "."`, ".")
	if got := b.says(seen(".cp-who, .cp-two, .cp-adviser, .ct-voice")); got != "" {
		t.Errorf("with one model there is %q", got)
	}
	b.run(`document.querySelector(".cp-pick-model").click(); press(document.querySelector(".cp-dialog"), "+ Add a model that advises")`)
	b.says(seen(".cp-adviser"), "Choose the model that advises")
	b.says(`document.querySelector(".cp-models .cp-row").textContent`, "Nobody")
	b.says(`document.querySelector(".cp-models .cp-at").textContent`, "GPT", "Suggested")
	feed()
	p.shows("conversation.facts.can.two", true)
	b.run(`press(document.querySelector(".cp-makers"), "Claude"); document.querySelectorAll(".cp-models .cp-row").find(n => n.textContent.includes("Sonnet")).click()`)
	p.shows("conversation.facts.second.model.current", "sonnet")
	feed()
	b.says(seen(".cp-adding"), "Advises: Sonnet · change", "Swap", "remove")
	b.run(`press(document.querySelector(".cp-adding"), "remove")`)
	p.shows("conversation.facts.can.two", true)
	feed()
	b.run(`document.querySelector(".cp-add").click(); document.querySelector(".cp-models .cp-at").click()`)
	p.shows("conversation.facts.second.model.current", "gpt")
	feed()
	b.says(seen(".cp-two"), "GPT")
	b.run(`press(document.querySelector(".cp-adding"), "Advises: GPT · change"); press(document.querySelector(".cp-makers"), "Claude")
	  document.querySelectorAll(".cp-models .cp-row").find(n => n.textContent.includes("Sonnet")).click()`)
	p.shows("conversation.facts.second.model.current", "sonnet")
	feed()
	b.says(seen(".cp-adding"), "Advises: Sonnet · change")
	b.says(seen(".cp-two"), "Sonnet")
	if got := b.says(seen(".cp-two")); strings.Contains(got, "setting") {
		t.Errorf("the pick never ends: %s", got)
	}
	b.says(`document.querySelector(".cp-models [aria-selected=true]").textContent`, "Opus")
	b.says(seen(".cp-who"), "with the adviser")
	b.run(`document.querySelector(".cp-dialog").dispatchEvent(new Event("cancel")); document.querySelector(".cp-who").click()`)
	b.says(seen(".cp-who-one"), "with the adviser", "only Opus", "only Sonnet")

	// Who answers is told before the message goes.
	b.run(`globalThis.write2 = text => { const box = document.querySelector(".cc-input"); box.value = text; box.dispatchEvent(new Event("input", {bubbles: true})); };
	  press(document.querySelector(".cp-dialog"), "only Sonnet"); write2("Hello"); press(document.getElementById("console-composer"), "Send")`)
	p.waitFor("the message", func() bool { return o.last().Text == "Hello" })
	if m := o.last(); m.Who != web.OnlySecond {
		t.Errorf("sent %+v", m)
	}
	o.say(words("Advice.", true), finished(true))
	o.end()
	p.shows("console.run", "ready")
	feed()
	b.says(seen(".cp-who"), "only Sonnet")
	b.says(`document.getElementById("console-thread").textContent`, "Hello", "Claude / Sonnet", "advises", "Advice.", "Let the lead act on this", "Swap")

	b.run(`document.querySelector(".cp-who").click(); press(document.querySelector(".cp-dialog"), "with the adviser")`)
	p.shows("conversation.facts.who", "both")
	p.sendTo(o, "Both now")
	o.say(words("One.", false), words("Two.", true))
	p.shows("thread.turns.1.second.state", "streaming")
	feed()
	b.run(`globalThis.split = document.querySelector(".ct-split");
	  globalThis.left = split.querySelector(".ct-lead-column"); globalThis.right = split.querySelector(".ct-second-column");`)
	b.says(`split.querySelectorAll(".ct-voice-name").map(n => n.textContent).join()`, "Opus,Sonnet")
	b.says(`left.textContent`, "leads", "One.")
	b.says(`right.textContent`, "advises", "Two.")
	b.says(`[left.querySelector("#console-attention") != null, split.querySelectorAll(".ct-working .ct-voice-stop").length, split.querySelectorAll(".ct-streaming.ct-lead").length].join()`, "true,2,2")
	// The script moves Stop from the heading to the clock as each reply starts.
	style, err := fs.ReadFile(web.New().Describe().Nodes, "sections/conversation/pair/console-pair.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{1440, 1100, 960, 390} {
		b.run(`innerWidth = ` + strconv.Itoa(width) + `; dispatchEvent(new Event("resize"))`)
		feed()
		b.says(`left.querySelector(".ct-working .ct-voice-stop").textContent`, "Stop")
		for selector, want := range map[string]string{
			".ct-voice-stop":         "white-space:nowrap",
			".ct-column .ct-working": "flex-wrap:wrap",
		} {
			_, rest, _ := strings.Cut(string(style), ".console-thread "+selector+" {")
			rule, _, _ := strings.Cut(rest, "}")
			if !strings.Contains(strings.ReplaceAll(rule, " ", ""), want) {
				t.Errorf("%dpx: Stop can break or leave its column: %s %s", width, selector, rule)
			}
		}
	}
	o.say(web.Event{Kind: web.Asked, Question: web.Question{ID: "q", Text: "Change it?", Choices: []web.Choice{{ID: "y", Label: "Yes"}}}})
	p.shows("decision.lines.0.text", "Change it?")
	feed()
	b.says(`left.querySelector(".ca-card").textContent`, "Change it?")
	b.run(`globalThis.clock += 600; press(left.querySelector(".ca-card"), "Yes")`)
	p.shows("decision", nil)
	b.run(`press(right, "Stop Claude / Sonnet")`)
	p.waitFor("the stop of one", func() bool { o.mu.Lock(); defer o.mu.Unlock(); return slices.Equal(o.stops, []string{"second"}) })
	o.say(web.Event{Kind: web.Finished, Second: true, Stopped: true})
	p.shows("thread.turns.1.second.state", "interrupted")
	feed()
	b.says(`[split.classList.contains("ct-split"), split.querySelectorAll(".ct-working").length].join()`, "true,1")
	o.say(web.Event{Kind: web.Failed, Text: "It broke."})
	o.end()
	p.shows("console.run", "ready")
	feed()
	b.says(`[split.classList.contains("ct-split"), left.isConnected, right.isConnected, split.contains(document.getElementById("console-attention"))].join()`, "false,true,true,false")
	b.says(`document.getElementById("console-thread").textContent`, "One.", "Two.", "Stopped by you", "Opus fell silent", "Go on with Sonnet only")
	b.run(`press(document.getElementById("console-thread"), "Swap")`)
	p.shows("conversation.facts.leads", "Sonnet")
	feed()
	b.run(`press(document.getElementById("console-thread"), "Go on with Sonnet only")`)
	p.shows("conversation.facts.second", nil)
	feed()
	if got := b.says(seen(".cp-who, .cp-two, .ct-presses")); got != "" {
		t.Errorf("with one model there is %q", got)
	}

	// The mark on its chip takes the second away in one press.
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	feed()
	b.says(seen(".cp-two"), "GPT")
	b.run(`document.querySelector(".cp-two-off").click()`)
	p.shows("conversation.facts.second", nil)
	feed()
	if got := b.says(seen(".cp-who, .cp-two, .cp-two-off")); got != "" {
		t.Errorf("after the mark there is %q", got)
	}
	b.calm()
}

// Two columns stand side by side only where the conversation is wide enough: on a phone
// both are under each other from the start, each with its bar.
func TestColumnsOfANarrowPage(t *testing.T) {
	t.Parallel()
	style, err := fs.ReadFile(web.New().Describe().Nodes, "sections/conversation/pair/console-pair.css")
	if err != nil {
		t.Fatal(err)
	}
	before, wide, found := strings.Cut(string(style), "@container (min-width:640px) {")
	if !found || !strings.Contains(before, ".ct-frame { container-type:inline-size; }") || !strings.Contains(before, ".ct-pair { display:grid; gap:22px; align-items:start; grid-template-columns:minmax(0,1fr); }") {
		t.Errorf("the narrow page has no single column:\n%s", before)
	}
	wide, after, _ := strings.Cut(wide, "\n}\n")
	if !strings.Contains(wide, ".ct-split { grid-template-columns:repeat(2,minmax(0,1fr)); }") {
		t.Errorf("the wide page has no two columns:\n%s", wide)
	}
	if strings.Contains(before+after, "repeat(2") {
		t.Error("two columns stand on a narrow page too")
	}
	if !strings.Contains(after, ".ct-column { --voice:var(--ct-accent); min-width:0; border-left:3px solid var(--voice);") {
		t.Error("a column has no bar of its own")
	}
}

// A sign-in helps the one that failed. The other one has the message, so it is not sent again.
func TestSignInOfOneOfTwo(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	needs := o.needs()
	needs.Team = web.TeamNeeds{SignInTo: func(context.Context, string, string) error { return nil }}
	_, p := openWith(t, needs)
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	in := &web.SignIn{Engine: "codex", Account: "two"}
	p.sendTo(o, "Do it")
	o.say(finished(false), web.Event{Kind: web.Failed, Second: true, Text: "Signed out", SignIn: in})
	o.end()
	p.shows("thread.turns.0.second.signIn.beside", true)
	p.shows("console.run", "ready")
	p.says(p.do("team", "signinto", fields{"engine": "codex", "account": "two"}), "done")
	p.shows("thread.turns.0.second.signIn.state", "done")
	if len(o.got) != 1 {
		t.Errorf("the message went out %d times", len(o.got))
	}
	p.sendTo(o, "Again")
	in = &web.SignIn{Engine: "claude", Account: "one"}
	o.say(web.Event{Kind: web.Failed, Text: "Signed out", SignIn: in}, finished(true))
	o.end()
	p.shows("thread.turns.1.signIn.beside", true)
}

// Another window sent the message, and the kept turn names no second yet.
func TestSecondOfAnotherWindowHasItsName(t *testing.T) {
	t.Parallel()
	o := &pairs{lead: web.Voice{Engine: "claude", Model: "opus"}, second: &web.Voice{Engine: "codex", Model: "gpt"}, known: true}
	needs := o.needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{ID: "1", Text: "Now", Engine: "claude", Model: "opus", State: web.TurnRunning}}, nil
	}
	follow := make(chan web.Event)
	var once sync.Once
	needs.Conversation.Follow = func(context.Context, string) (out <-chan web.Event, runs bool) {
		once.Do(func() { out, runs = follow, true })
		return out, runs
	}
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	p.shows("conversation.facts.second.provider", "codex")
	follow <- words("Hm", true)
	p.shows("thread.turns.0.second.engine", "codex")
	follow <- finished(false)
	follow <- finished(true)
	close(follow)
	p.shows("console.run", "ready")
}

// With one model a press counts in every window at once, not only with the next message.
func TestOneModelIsKnownInEveryWindow(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	_, p := openWith(t, o.needs())
	p.sendTo(o, "Hello")
	o.say(words("Hello.", false), finished(false))
	o.end()
	p.shows("console.run", "ready")
	// To look what is kept does not make it the choice of the user.
	looks := func() int { o.mu.Lock(); defer o.mu.Unlock(); return o.looks }
	first := looks()
	p.waitFor("two looks", func() bool { return looks() > first+1 })
	p.shows("conversation.facts.model.chosenBy", "default")

	p.says(p.press(fields{"action": "model", "provider": "claude", "value": "sonnet"}), "done")
	o.mu.Lock()
	if o.keeps != 1 || o.lead.Model != "sonnet" || o.second != nil {
		t.Errorf("kept %d times: %+v %+v", o.keeps, o.lead, o.second)
	}
	// Another window picks another one.
	o.lead = web.Voice{Engine: "codex", Model: "gpt", Effort: "high"}
	o.mu.Unlock()
	p.shows("marshal.model", "gpt")
	p.shows("conversation.facts.level.current", "high")

	// What cannot be kept goes with the next message all the same.
	o.mu.Lock()
	o.trouble = errors.New("The disk is full.")
	o.mu.Unlock()
	p.says(p.press(fields{"action": "model", "provider": "claude", "value": "sonnet"}), "done")
	if m := p.sendTo(o, "Go on"); m.Engine != "claude" || m.Model != "sonnet" || m.Second != nil {
		t.Errorf("sent %+v", m)
	}
	o.say(finished(false))
	o.end()
}

// A model picked during the very first reply is kept as soon as the conversation is.
func TestOneModelPickedInTheFirstReply(t *testing.T) {
	t.Parallel()
	for name, trouble := range map[string]error{"kept": nil, "not kept": errors.New("The disk is full.")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := &pairs{trouble: trouble}
			_, p := openWith(t, o.needs())
			p.shows("conversation.facts.can.two", true)
			p.sendTo(o, "Hello")
			p.says(p.press(fields{"action": "model", "provider": "claude", "value": "sonnet"}), "done")
			o.say(words("Hello.", false), finished(false))
			o.end()
			p.shows("console.run", "ready")
			// It stays, also when the window looks what is kept.
			looks := func() int { o.mu.Lock(); defer o.mu.Unlock(); return o.looks }
			first := looks()
			p.waitFor("two looks", func() bool { return looks() > first+2 })
			p.shows("marshal.model", "sonnet")
			o.mu.Lock()
			if trouble == nil && (o.keeps != 1 || o.lead.Model != "sonnet" || o.second != nil) {
				t.Errorf("kept %d times: %+v %+v", o.keeps, o.lead, o.second)
			}
			// The window still hears of a choice made in another one.
			o.lead = web.Voice{Engine: "codex", Model: "gpt"}
			o.mu.Unlock()
			p.shows("marshal.model", "gpt")
		})
	}
}

func TestMessageBoxFilesAndLimits(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.script("console-composer.js", "console-box.js", "console-provider.js", "console-functions.js", "console-level.js", "console-pair.js")
	b.run(`
	  const box = createConsoleComposer(), menu = createConsoleFunctions(box), sent = [];
	  const provider = createConsoleProvider(box, {
	    id: () => "1", attach: async () => ({status: "done", file: "attached"}),
	    post: async body => { sent.push(body); return {status: "done", place: {folder: "/project/demo", branch: "main"}}; }
	  }, () => () => {});
	  document.body.append(box.element, menu.element);
	  const state = {send: text => provider.take(text)};
	  const voice = provider => ({provider, model: {current: "test"}, level: {}, can: {find: true}});
	  const lead = voice("codex");
	  lead.second = voice("claude");
	  provider.update({act: {}, conversation: {id: "chat", facts: lead}, console: {status: {contextPct: 4, load: "9 workers · 3 active helpers reported"}}, limits: [
	    {provider: "codex", rows: [{label: "5h", percentLeft: 12}]},
	    {provider: "codex", dispatch: true, rows: [{label: "5h", percentLeft: 92}]},
	    {provider: "claude", rows: [{label: "weekly", percentLeft: 28, resetsAt: "2099-01-01T00:00:00Z"}]}
	  ]}, state);
	  menu.update(state, true);
	  const arrow = box.element.querySelector(".cc-submit"), line = box.element.querySelector(".cp-facts");
	  press(box.element, "+")`)
	b.says(`menu.element.textContent`, "Attach a file", "Name a file")
	b.says(`line.querySelector("[data-part=folder]").title`, "/project/demo")
	b.says(`line.textContent`, "demo", "main", "ctx 4%", "Codex", "5h 92%", "Claude", "week 28%")
	b.says(`line.querySelector(".cp-low").parentElement.title`, "resets")
	b.says(`String(arrow.disabled)`, "true")
	b.run(`provider.take("short")`)
	b.says(`sent.find(body => body.action === "send" && body.text === "short").conversation`, "chat")
	b.run(`sent.length = 0; press(menu.element, "Attach a file"); const picker = box.element.querySelector(".cp-bar input");
	  picker.files = [{name: "note.txt", type: "text/plain", size: 12}]; picker.dispatchEvent(new Event("change"))`)
	b.says(`String(arrow.disabled)`, "false")
	b.run(`arrow.click()`)
	b.says(`sent.find(body => body.action === "send").files.join()`, "attached")
	b.says(`String(arrow.disabled)`, "true")
	b.run(`line.click()`)
	b.says(`document.body.textContent`, "9 workers · 3 active helpers reported")
	b.calm()
}

func TestResendOnlyToTheSecond(t *testing.T) {
	t.Parallel()
	needs, play, sent := scripted()
	pair := new(pairs).needs()
	needs.Conversation.Two = pair.Conversation.Two
	_, p := openWith(t, needs)
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.says(p.press(fields{"action": "who", "value": "second"}), "done")
	p.tell(fields{"action": "send", "text": "Any advice?"})
	play <- web.Event{Kind: web.Progress, Second: true, SilentFor: 45 * time.Second, Text: "Waiting for the first word of Codex…"}
	frame := p.shows("thread.turns.0.second.does", "Waiting for the first word of Codex")
	p.says(p.press(fields{"action": "resend", "turn": at(frame, "conversation.facts.turn.id")}), "done")
	p.shows("thread.turns.1.second.state", "running")
	p.waitFor("the second model", func() bool { return sent.texts() == "Any advice? | Any advice?" })
	if sent.last().Who != web.OnlySecond {
		t.Fatal("also sent to the lead")
	}
}

func TestFinishedColumns(t *testing.T) {
	o := &pairs{}
	n := o.needs()
	_, p := openWith(t, n)
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	b, draw := drawn(t, p)
	p.sendTo(o, "Compare")
	o.say(words("Left", false), words("Right", true))
	p.shows("thread.turns.0.second.state", "streaming")
	draw()
	o.say(finished(false), finished(true))
	o.end()
	p.shows("console.run", "ready")
	draw()
	style, err := fs.ReadFile(web.New().Describe().Nodes, "sections/conversation/pair/console-pair.css")
	if err != nil {
		t.Fatal(err)
	}
	_, wide, _ := strings.Cut(string(style), "@container (min-width:640px) {")
	wide, _, _ = strings.Cut(wide, "\n}\n")
	check := func(b *browser) {
		t.Helper()
		b.says(`document.querySelector(".ct-pair .ct-lead-column").textContent`, "Opus", "Left")
		b.says(`document.querySelector(".ct-pair .ct-second-column").textContent`, "GPT", "Right")
		b.says(`document.querySelectorAll(".ct-pair .ct-column").filter(c=>!c.hidden && c.querySelector(".ct-time")).length`, "2")
		if b.says(`String(!!document.querySelector(".ct-split"))`) == "false" && !strings.Contains(wide, ".ct-pair:has(> .ct-lead-column:not([hidden])) { grid-template-columns:repeat(2,minmax(0,1fr)); }") {
			t.Error("the finished replies stack in a wide conversation")
		}
	}
	check(b)
	reloaded, _ := drawn(t, p)
	check(reloaded)
	n.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{ID: "1", Text: "Compare", Engine: "claude", Model: "opus", Who: web.Both, State: web.TurnFinished, Reply: []web.Part{{Text: "Left"}}, Second: &web.Turn{Engine: "codex", Model: "gpt", State: web.TurnFinished, Reply: []web.Part{{Text: "Right"}}}}}, nil
	}
	_, again := openWith(t, n)
	again.tell(fields{"action": "resume", "target": "kept-1"})
	again.shows("thread.turns.0.second.blocks.0.text", "Right")
	restarted, _ := drawn(t, again)
	check(restarted)
}

func TestAdviserRetryKeepsLeadMode(t *testing.T) {
	n, play, sent := scripted()
	n.Conversation.Two = new(pairs).needs().Conversation.Two
	n.Conversation.Engines = func(ctx context.Context) ([]web.Engine, error) {
		all, err := modesOutside(sent).Conversation.Engines(ctx)
		all[0].Models = append(all[0].Models, web.Model{ID: "sonnet", Name: "Sonnet"})
		return all, err
	}
	n.Conversation.StartModes = func() map[string]string { return map[string]string{"claude": "auto"} }
	_, p := openWith(t, n)
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.says(p.press(fields{"action": "model", "provider": "claude", "seat": "second", "value": "sonnet"}), "done")
	p.says(p.press(fields{"action": "who", "value": "second"}), "done")
	p.tell(fields{"action": "send", "text": "Any advice?"})
	play <- web.Event{Kind: web.Progress, Second: true, SilentFor: time.Minute, Text: "Waiting for the first word…"}
	f := p.shows("thread.turns.0.second.does", "Waiting for the first word")
	p.says(p.press(fields{"action": "resend", "turn": at(f, "conversation.facts.turn.id")}), "done")
	p.shows("thread.turns.1.second.state", "running")
	play <- web.Event{Kind: web.ModeChanged, Mode: "plan", Second: true}
	play <- words("I agree.", true)
	play <- finished(true)
	p.shows("console.run", "ready")
	check := func() {
		t.Helper()
		if mode := at(p.json("GET", "/api/board", nil), "conversation.facts.mode.current"); mode != "auto" {
			t.Errorf("lead mode is %v", mode)
		}
	}
	check()
	p.talk("/api/conversation", map[string]any{"action": "new"})
	check()
}
