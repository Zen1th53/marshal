package web_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// exchanged tells that an exchange begins, or how it ended.
func exchanged(number int, kind web.ExchangeKind, result web.ExchangeResult) web.Event {
	second := !slices.Contains([]web.ExchangeKind{web.ExchangeToAdviser, web.ExchangeRepair}, kind)
	return web.Event{Kind: web.Exchanged, Second: second, Exchange: web.Exchange{Number: number, Kind: kind, Result: result}}
}

// discussing is a window in which a message has gone out with the adviser.
func discussing(t *testing.T) (*pairs, *page) {
	t.Helper()
	o := &pairs{}
	_, p := openWith(t, o.needs())
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.sendTo(o, "Round every price to whole cents")
	return o, p
}

// lines are what stands in the reply of one of the two, from the top down.
func (p *page) lines(second bool) string {
	p.t.Helper()
	of := "thread.turns.0"
	if second {
		of += ".second"
	}
	var all []string
	blocks, _ := at(p.json("GET", "/api/board", nil), of+".blocks").([]any)
	for _, b := range blocks {
		all = append(all, fmt.Sprint(at(b, "kind"), ": ", at(b, "text")))
	}
	return strings.Join(all, "\n")
}

func (p *page) reads(what string, second bool, want ...string) {
	p.t.Helper()
	if got := p.lines(second); got != strings.Join(want, "\n") {
		p.t.Errorf("%s:\n%s\nnot:\n%s", what, got, strings.Join(want, "\n"))
	}
}

// wholeDiscussion is a talk with two objections, as the conversation tells it.
func wholeDiscussion() []web.Event {
	step := web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "c", Title: "Change shop/total.go", State: web.ActivityDone}}
	return []web.Event{
		exchanged(1, web.ExchangeGuidance, ""), words("Round the ", true), words("sum once.", true), exchanged(1, web.ExchangeGuidance, web.ResultGiven),
		exchanged(2, web.ExchangeToAdviser, ""), words("Each line is rounded already.", false), exchanged(2, web.ExchangeToAdviser, web.ResultAsked),
		exchanged(3, web.ExchangeAnswer, ""), words("Then take that away.", true), exchanged(3, web.ExchangeAnswer, web.ResultObjected),
		exchanged(4, web.ExchangeToAdviser, ""), step, words("Done.", false), exchanged(4, web.ExchangeToAdviser, web.ResultWentOn),
		exchanged(5, web.ExchangeLook, ""), words("The lines are still rounded.", true), exchanged(5, web.ExchangeLook, web.ResultObjected),
		exchanged(6, web.ExchangeRepair, ""), words("The export needs that.", false), exchanged(6, web.ExchangeRepair, web.ResultWentOn),
		exchanged(7, web.ExchangeSecondLook, ""), words("Still open: 0.99.", true), exchanged(7, web.ExchangeSecondLook, web.ResultObjected),
	}
}

var (
	leadSays = []string{"note: 2 · To the adviser", "text: Each line is rounded already.",
		"note: 4 · The lead goes on", "tool_use: Change shop/total.go", "text: Done.",
		"note: 6 · Answer to the objection", "text: The export needs that."}
	adviserSays = []string{"note: 1 · Guidance for the lead", "text: Round the sum once.",
		"note: 3 · Answer to the lead", "text: Then take that away.", "note: The adviser objects.",
		"note: 5 · Look at the result", "text: The lines are still rounded.", "note: The adviser objects.",
		"note: 7 · Second look at the result", "text: Still open: 0.99.", "note: They do not agree."}
)

// The user sees who says what to whom, while it is said and afterwards.
func TestADiscussionIsSeen(t *testing.T) {
	t.Parallel()
	o, p := discussing(t)
	o.say(wholeDiscussion()...)
	p.shows("thread.turns.0.second.blocks.10.text", "They do not agree.")
	p.reads("the adviser while it runs", true, adviserSays...)
	p.reads("the lead while it runs", false, leadSays...)
	o.say(finished(false), finished(true))
	o.end()
	p.shows("console.run", "ready")
	p.reads("the adviser", true, adviserSays...)
	p.reads("the lead", false, leadSays...)
}

// keptOf is the turn that such a talk is kept as: one part before the words, with its end.
func keptOf(events []web.Event) web.Turn {
	turn := web.Turn{ID: "1", Text: "Round every price to whole cents", Engine: "claude", Model: "opus", Who: web.Both, State: web.TurnFinished,
		Second: &web.Turn{Engine: "codex", Model: "gpt", State: web.TurnFinished}}
	parts := map[int]*web.Exchange{}
	for _, e := range events {
		of := &turn
		if e.Second {
			of = turn.Second
		}
		switch e.Kind {
		case web.Exchanged:
			if known := parts[e.Exchange.Number]; known != nil {
				*known = e.Exchange
				continue
			}
			one := e.Exchange
			parts[one.Number] = &one
			of.Reply = append(of.Reply, web.Part{Exchange: &one})
		case web.ActivityStep:
			step := e.Activity
			of.Reply = append(of.Reply, web.Part{Activity: &step})
		case web.TextPiece:
			if n := len(of.Reply); n > 0 && of.Reply[n-1].Text != "" {
				of.Reply[n-1].Text += e.Text
			} else {
				of.Reply = append(of.Reply, web.Part{Text: e.Text})
			}
		}
	}
	return turn
}

// restarted is a window that opens what is kept.
func restarted(t *testing.T, turn web.Turn) (*pairs, *page) {
	t.Helper()
	o := &pairs{lead: web.Voice{Engine: "claude", Model: "opus"}, second: &web.Voice{Engine: "codex", Model: "gpt"}, known: true}
	needs := o.needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) { return []web.Turn{turn}, nil }
	_, p := openWith(t, needs)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.0.prompt", turn.Text)
	return o, p
}

// After a restart the same lines stand in the same places.
func TestAKeptDiscussionIsSeen(t *testing.T) {
	t.Parallel()
	_, p := restarted(t, keptOf(wholeDiscussion()))
	p.reads("the adviser", true, adviserSays...)
	p.reads("the lead", false, leadSays...)
}

// What became of an exchange is told as it was: silence, a stop or an adviser that was not
// reached never reads like agreement.
func TestHowAnExchangeEnded(t *testing.T) {
	t.Parallel()
	for _, one := range []struct {
		kind   web.ExchangeKind
		result web.ExchangeResult
		says   string
	}{
		{web.ExchangeGuidance, web.ResultNothingToAdd, "The adviser has nothing to add."},
		{web.ExchangeGuidance, web.ResultNotReached, "The adviser was not reached. The lead goes on without it."},
		{web.ExchangeAnswer, web.ResultAnswered, ""},
		{web.ExchangeAnswer, web.ResultStopped, "This was not finished."},
		{web.ExchangeLook, web.ResultAgreed, "The adviser agrees."},
		{web.ExchangeLook, web.ResultNoVerdict, "The adviser did not say whether it agrees."},
		{web.ExchangeLook, web.ResultNotReached, "Nobody looked at this result."},
		{web.ExchangeLook, web.ResultStopped, "The look was not finished."},
		{web.ExchangeSecondLook, web.ResultNotReached, "Nobody looked at this result a second time."},
		{web.ExchangeLook, "", ""},
	} {
		_, p := restarted(t, keptOf([]web.Event{exchanged(1, one.kind, ""), words("Words.", true), exchanged(1, one.kind, one.result)}))
		lines := strings.Split(p.lines(true), "\n")
		got := ""
		if len(lines) == 3 {
			got = strings.TrimPrefix(lines[2], "note: ")
		}
		if len(lines) < 2 || lines[1] != "text: Words." || got != one.says {
			t.Errorf("%s %s: %q", one.kind, one.result, lines)
		}
	}
}

// Only one of the two is at work at a time. The other one waits for it: nothing may say
// that its engine is slow, and its own clock of silence begins only when its turn comes.
func TestTheOtherOneWaits(t *testing.T) {
	t.Parallel()
	o, p := discussing(t)
	b, draw := drawn(t, p)
	// An empty text stands for the one that is at work.
	tells := func(when, lead, second string) {
		t.Helper()
		since := time.Now()
		p.shows("thread.turns.0.waits", orNil(lead))
		board := p.shows("thread.turns.0.second.waits", orNil(second))
		draw()
		for i, want := range []string{lead, second} {
			of := []string{"thread.turns.0", "thread.turns.0.second"}[i]
			silent, _ := at(board, of+".silentSince").(string)
			if begun, _ := time.Parse(time.RFC3339Nano, silent); (want == "") != (silent != "") || silent != "" && since.Sub(begun) > 40*time.Millisecond {
				t.Errorf("%s, column %d is silent since %q, %s before now", when, i, silent, since.Sub(begun))
			}
			b.says(`document.querySelector(".`+[]string{"ct-lead-column", "ct-second-column"}[i]+` .ct-working").textContent`, want)
		}
		time.Sleep(60 * time.Millisecond)
	}
	o.say(exchanged(1, web.ExchangeGuidance, ""))
	tells("in the guidance", "Waiting for the adviser", "")
	o.say(words("Round the sum.", true), exchanged(1, web.ExchangeGuidance, web.ResultGiven))
	tells("after the guidance", "", "Waiting for the lead")
	o.say(exchanged(2, web.ExchangeToAdviser, ""), words("Why?", false), exchanged(2, web.ExchangeToAdviser, web.ResultAsked), exchanged(3, web.ExchangeAnswer, ""))
	tells("in the answer", "Waiting for the adviser", "")
	o.say(exchanged(3, web.ExchangeAnswer, web.ResultObjected), web.Event{Kind: web.Asked, Question: whoseWay})
	p.shows("thread.turns.0.waits", "Waiting for your answer")
	p.shows("thread.turns.0.second.waits", "Waiting for your answer")
	o.say(web.Event{Kind: web.Answered, Question: web.Question{ID: "way", Answer: "lead"}}, finished(false), finished(true))
	o.end()
	p.shows("console.run", "ready")
	if board := p.json("GET", "/api/board", nil); at(board, "thread.turns.0.waits") != nil || at(board, "thread.turns.0.second.waits") != nil {
		t.Error("one of them still waits after the end")
	}
}

// The question of the conversation when the two have not come together before the work.
var whoseWay = web.Question{ID: "way", Text: "The two do not agree. Which way shall it go?", Choices: []web.Choice{
	{ID: "lead", Label: "Go the lead's way"}, {ID: "adviser", Label: "Go the adviser's way"}}}

func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// A message whose adviser never says a word can be sent again, although the lead only waits.
func TestASilentGuidanceIsSentAgain(t *testing.T) {
	t.Parallel()
	o, p := discussing(t)
	o.say(exchanged(1, web.ExchangeGuidance, ""), web.Event{Kind: web.Progress, Second: true, Text: "Waiting for the first word…", SilentFor: time.Minute})
	f := p.shows("thread.turns.0.second.does", "Waiting for the first word")
	if at(f, "conversation.facts.turn.retryAt") == nil {
		t.Error("the message cannot be sent again")
	}
	p.says(p.press(fields{"action": "resend", "turn": at(f, "conversation.facts.turn.id")}), "done")
	o.end() // the reply that was given up
	p.waitFor("the message again", func() bool { o.mu.Lock(); defer o.mu.Unlock(); return len(o.got) == 2 })
	if m := o.last(); m.Who != web.Both {
		t.Errorf("sent again %+v", m)
	}
	o.say(finished(false), finished(true))
	o.end()
}

// Only an objection to the finished work that nobody has settled goes to the lead with one
// press, and only that objection.
func TestOnlyAnOpenObjectionIsPassedOn(t *testing.T) {
	t.Parallel()
	all := wholeDiscussion()
	upTo := func(number int) []web.Event {
		n := slices.IndexFunc(all, func(e web.Event) bool { return e.Exchange.Number > number })
		return slices.Clone(all[:n])
	}
	look := func(number int, kind web.ExchangeKind, result web.ExchangeResult) []web.Event {
		return []web.Event{exchanged(number, kind, ""), words("My words.", true), exchanged(number, kind, result)}
	}
	refused := exchanged(5, web.ExchangeLook, web.ResultObjected)
	refused.Exchange.Refused, refused.Exchange.Why = true, "The journal is full."
	alone := exchanged(1, web.ExchangeDirect, web.ResultNoVerdict)
	alone.Exchange.Refused, alone.Exchange.Why = true, "The journal is full."
	for name, one := range map[string]struct {
		events []web.Event
		passes string
	}{
		"an objection that was refused":      {append(upTo(4), exchanged(5, web.ExchangeLook, ""), words("My words.", true), refused), ""},
		"a refused answer to the user":       {[]web.Event{alone, words("My words.", true)}, ""},
		"the second look objects":            {all, "Still open: 0.99."},
		"the first look objects":             {upTo(5), "The lines are still rounded."},
		"nobody looked at the repair":        {append(upTo(6), look(7, web.ExchangeSecondLook, web.ResultNotReached)...), ""},
		"the second look agrees":             {append(upTo(6), look(7, web.ExchangeSecondLook, web.ResultAgreed)...), ""},
		"an objection before the work":       {upTo(3), ""},
		"the look after an objection agrees": {append(upTo(4), look(5, web.ExchangeLook, web.ResultAgreed)...), ""},
		"only guidance":                      {upTo(1), ""},
		"an objection without a word":        {append(upTo(4), exchanged(5, web.ExchangeLook, ""), exchanged(5, web.ExchangeLook, web.ResultObjected)), ""},
	} {
		o, p := restarted(t, keptOf(one.events))
		f := p.shows("thread.turns.0.second.act", one.passes != "")
		answer := p.press(fields{"action": "act-on", "turn": at(f, "thread.turns.0.second.id")})
		if one.passes == "" {
			if o.last().Text != "" || at(answer, "status") != "refused" {
				t.Errorf("%s: %v, sent %q", name, answer, o.last().Text)
			}
			continue
		}
		p.waitFor("the order", func() bool { return o.last().Text != "" })
		if m := o.last(); m.Who != web.OnlyLead || m.Text != "Act on this reply of Codex:\n\n"+one.passes {
			t.Errorf("%s: sent %+v", name, m)
		}
		o.end()
	}
}

// An answer that the adviser gave the user alone, and that may not go on, says why and asks
// for no verdict.
func TestARefusedAnswerToTheUser(t *testing.T) {
	t.Parallel()
	alone := exchanged(1, web.ExchangeDirect, web.ResultNoVerdict)
	alone.Exchange.Refused, alone.Exchange.Why = true, "The journal is full."
	_, p := restarted(t, keptOf([]web.Event{exchanged(1, web.ExchangeDirect, ""), words("Round once.", true), alone}))
	p.reads("the adviser", true, "note: 1 · Answer to you", "text: Round once.", "note: The journal is full.")
}

// When the two do not come together, the work waits for one click of the user.
func TestTheUserDecidesWithOneClick(t *testing.T) {
	t.Parallel()
	o, p := discussing(t)
	b, draw := drawn(t, p)
	o.say(wholeDiscussion()[:10]...)
	o.say(web.Event{Kind: web.Asked, Question: whoseWay})
	p.shows("decision.lines.0.text", whoseWay.Text)
	draw()
	b.says(`document.querySelector(".ct-lead-column .ca-card").textContent`, whoseWay.Text, "Go the lead's way", "Go the adviser's way")
	// In a narrow window the columns stand below each other. There the question stays below
	// both, where the reader is, and goes back when there is room.
	b.run(`document.querySelector(".ct-frame").offsetWidth = 362`)
	draw()
	b.says(`String(document.getElementById("console-attention").parentNode.className)`, "console-column")
	b.says(`document.querySelector(".ca-card").textContent`, "Go the adviser's way")
	b.run(`document.querySelector(".ct-frame").offsetWidth = 900`)
	draw()
	b.run(`globalThis.clock += 600; press(document.querySelector(".ct-lead-column .ca-card"), "Go the adviser's way")`)
	p.waitFor("the answer", func() bool { o.mu.Lock(); defer o.mu.Unlock(); return slices.Equal(o.answers, []string{"way adviser"}) })
	o.say(exchanged(4, web.ExchangeToAdviser, ""), words("Done.", false), finished(false), finished(true))
	o.end()
	p.shows("console.run", "ready")
	p.reads("the lead", false, "note: 2 · To the adviser", "text: Each line is rounded already.",
		"note: The two do not agree. Which way shall it go? · Go the adviser's way", "note: 4 · The lead goes on", "text: Done.")
	draw()
	text := b.says(`document.getElementById("console-thread").textContent`, "2 · To the adviser", "The adviser objects.")
	if strings.Contains(text, "Let the lead act on this") {
		t.Errorf("what the user has decided is offered again: %s", text)
	}
	b.calm()
}

// Marshal was closed in the middle of the look: the reply of the lead is finished, so there
// is nothing to send again, and one line says what became of the look.
func TestALookThatWasCutOffIsNotSentAgain(t *testing.T) {
	t.Parallel()
	turn := keptOf([]web.Event{exchanged(1, web.ExchangeGuidance, ""), words("Round once.", true), exchanged(1, web.ExchangeGuidance, web.ResultGiven),
		words("Done.", false), exchanged(2, web.ExchangeLook, ""), words("I am rea", true), exchanged(2, web.ExchangeLook, web.ResultStopped)})
	turn.Second.State, turn.Second.CutOff, turn.Second.EndedByMarshal = web.TurnStopped, true, true
	for _, flagged := range []bool{false, true} { // CutOff of the turn can stand for either of the two
		turn.CutOff = flagged
		c := &cutOff{turn: turn}
		needs := c.needs()
		needs.Conversation.Two = (&pairs{}).needs().Conversation.Two
		_, p := openWith(t, needs)
		p.tell(fields{"action": "resume", "target": "kept-1"})
		p.shows("thread.turns.0.second.cut", "Marshal was closed before the reply was done")
		p.shows("thread.turns.0.state", "complete")
		if w := p.waits(); w != "" {
			t.Errorf("it is asked what becomes of the message: %s", w)
		}
		if lines := p.lines(true); !strings.HasSuffix(lines, "note: The look was not finished.") {
			t.Errorf("the adviser says %s", lines)
		}
	}
	// Before that, the whole message was cut off and can go again.
	turn.State, turn.CutOff, turn.EndedByMarshal = web.TurnStopped, true, true
	c := &cutOff{turn: turn}
	needs := c.needs()
	needs.Conversation.Two = (&pairs{}).needs().Conversation.Two
	_, p := openWith(t, needs)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.shows("conversation.queue.0.state", "uncertain")
	p.shows("conversation.queue.0.onlySecond", false)
}

// Each of the two can be stopped through the whole discussion, also while it only waits.
func TestStopInADiscussion(t *testing.T) {
	t.Parallel()
	o, p := discussing(t)
	b, draw := drawn(t, p)
	o.say(exchanged(1, web.ExchangeGuidance, ""), words("Round once.", true), exchanged(1, web.ExchangeGuidance, web.ResultGiven),
		words("Done.", false), exchanged(2, web.ExchangeLook, ""))
	p.shows("thread.turns.0.waits", "Waiting for the adviser")
	draw()
	b.says(`document.querySelectorAll(".ct-split .ct-working .ct-voice-stop:not([hidden])").length`, "2")
	p.says(p.press(fields{"action": "stop", "value": "lead"}), "done")
	p.waitFor("the stop", func() bool { o.mu.Lock(); defer o.mu.Unlock(); return slices.Equal(o.stops, []string{"lead"}) })
	o.say(exchanged(2, web.ExchangeLook, web.ResultStopped), web.Event{Kind: web.Finished, Second: true, Stopped: true}, finished(false))
	o.end()
	p.shows("console.run", "ready")
	p.shows("thread.turns.0.state", "complete")
	p.shows("thread.turns.0.second.cut", "Stopped by you")
	p.reads("the adviser", true, "note: 1 · Guidance for the lead", "text: Round once.", "note: 2 · Look at the result", "note: The look was not finished.")
}

// What a round of the lead was is known only at its end: until then it is at work.
func TestTheLeadAsksItsAdviser(t *testing.T) {
	t.Parallel()
	o, p := discussing(t)
	o.say(exchanged(1, web.ExchangeGuidance, ""), exchanged(1, web.ExchangeGuidance, web.ResultNothingToAdd), exchanged(2, web.ExchangeToAdviser, ""), words("Why?", false))
	p.shows("thread.turns.0.blocks.1.text", "Why?")
	p.reads("the lead at first", false, "note: 2 · The lead goes on", "text: Why?")
	o.say(exchanged(2, web.ExchangeToAdviser, web.ResultAsked))
	p.shows("thread.turns.0.blocks.0.text", "2 · To the adviser")
	// A lead that fails says it as with one model, and nothing of its adviser.
	failed := exchanged(3, web.ExchangeToAdviser, web.ResultNotReached)
	failed.Exchange.Why = "Claude stopped."
	o.say(exchanged(3, web.ExchangeToAdviser, ""), failed, web.Event{Kind: web.Failed, Text: "Claude stopped."}, finished(true))
	o.end()
	p.shows("console.run", "ready")
	p.reads("the lead", false, "note: 2 · To the adviser", "text: Why?", "note: 3 · The lead goes on")
}

// Why the adviser was not reached is told at once, and once.
func TestWhyTheAdviserWasNotReached(t *testing.T) {
	t.Parallel()
	o, p := discussing(t)
	why := exchanged(1, web.ExchangeGuidance, web.ResultNotReached)
	why.Exchange.Why = "The limit of Codex is reached."
	o.say(exchanged(1, web.ExchangeGuidance, ""), why, exchanged(2, web.ExchangeToAdviser, ""), words("Done.", false))
	p.shows("thread.turns.0.second.waits", "Waiting for the lead")
	p.reads("the adviser", true, "note: 1 · Guidance for the lead", "note: The limit of Codex is reached. The adviser was not reached. The lead goes on without it.")
	o.say(exchanged(2, web.ExchangeToAdviser, web.ResultWentOn), finished(false), web.Event{Kind: web.Failed, Second: true, Limited: true, Text: "The limit of Codex is reached."})
	o.end()
	f := p.shows("console.run", "ready")
	if at(f, "thread.turns.0.second.alone.who") != "lead" {
		t.Error("to go on with the lead only is not offered")
	}

	short := exchanged(1, web.ExchangeGuidance, web.ResultGiven)
	short.Exchange.CutShort = true
	_, p = restarted(t, keptOf([]web.Event{exchanged(1, web.ExchangeGuidance, ""), words("Round once.", true), short}))
	p.reads("the short guidance", true, "note: 1 · Guidance for the lead", "text: Round once.", "note: Its time was over, so this is only a beginning.")
}

// While the adviser looks at finished work the message is not offered again, however long it
// says nothing: the work would be done twice.
func TestFinishedWorkIsNotSentAgain(t *testing.T) {
	t.Parallel()
	o, p := discussing(t)
	o.say(exchanged(1, web.ExchangeGuidance, ""), exchanged(1, web.ExchangeGuidance, web.ResultNothingToAdd), exchanged(2, web.ExchangeToAdviser, ""),
		web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "c", Title: "Change shop/total.go", State: web.ActivityDone}}, exchanged(2, web.ExchangeToAdviser, web.ResultWentOn),
		exchanged(3, web.ExchangeLook, ""), web.Event{Kind: web.Progress, Second: true, Text: "Waiting for the first word…", SilentFor: time.Minute})
	f := p.shows("thread.turns.0.second.does", "Waiting for the first word")
	if again := at(f, "conversation.facts.turn.retryAt"); again != nil {
		t.Errorf("it is offered from %v on", again)
	}
	p.says(p.press(fields{"action": "resend", "turn": at(f, "conversation.facts.turn.id")}), "refused")
	o.say(finished(false), finished(true))
	o.end()
	p.shows("console.run", "ready")
}

// In a discussion one of the two waits while the other one speaks, so that one of them fell
// silent and the other one answered is not what happened. The page says the real reason, once,
// while it happens and after a restart.
func TestNobodyFellSilentInADiscussion(t *testing.T) {
	t.Parallel()
	unread := func(why string) web.Event {
		e := exchanged(1, web.ExchangeGuidance, web.ResultNotReached)
		e.Exchange.Why = why
		return e
	}
	failed := func(second bool, why string) web.Event {
		return web.Event{Kind: web.Failed, Second: second, Text: why}
	}
	const (
		forgotten = "Marshal could not reuse this message, possibly because you forgot a memory — you can send your request as a new message."
		signedOut = "Codex is not signed in on this computer."
		usedUp    = "The usage limit of your Played account is reached. It is free again at 14:23."
	)
	for name, one := range map[string]struct {
		events []web.Event
		second bool // it is the adviser that failed
		why    string
		alone  string
	}{
		"the message of the lead went nowhere": {[]web.Event{exchanged(1, web.ExchangeGuidance, ""), exchanged(1, web.ExchangeGuidance, web.ResultNothingToAdd),
			exchanged(2, web.ExchangeToAdviser, ""), exchanged(2, web.ExchangeToAdviser, web.ResultNotReached), failed(false, forgotten), finished(true)}, false, forgotten, "second"},
		"the adviser is signed out": {[]web.Event{exchanged(1, web.ExchangeGuidance, ""), unread(signedOut),
			exchanged(2, web.ExchangeToAdviser, ""), words("Done.", false), exchanged(2, web.ExchangeToAdviser, web.ResultWentOn), finished(false), failed(true, signedOut)}, true, signedOut, "lead"},
		"the adviser is at its limit": {[]web.Event{exchanged(1, web.ExchangeGuidance, ""), unread(usedUp),
			exchanged(2, web.ExchangeToAdviser, ""), words("Done.", false), exchanged(2, web.ExchangeToAdviser, web.ResultWentOn), finished(false), failed(true, usedUp)}, true, usedUp, "lead"},
		"the adviser failed without a reason below its words": {[]web.Event{exchanged(1, web.ExchangeGuidance, ""), exchanged(1, web.ExchangeGuidance, web.ResultNotReached),
			exchanged(2, web.ExchangeToAdviser, ""), words("Done.", false), exchanged(2, web.ExchangeToAdviser, web.ResultWentOn), finished(false), failed(true, signedOut)}, true, signedOut, "lead"},
	} {
		check := func(p *page) {
			t.Helper()
			of := "thread.turns.0"
			if one.second {
				of += ".second"
			}
			b := newBrowser(t)
			feed := b.whole(p)
			for range 3 {
				feed()
			}
			text := b.run(`document.querySelectorAll(".ct-lead-column, .ct-second-column").map(n => n.textContent).join("|")`).String()
			for _, not := range []string{"fell silent", "Claude answered", "Codex answered", "The engine stopped"} {
				if strings.Contains(text, not) {
					t.Errorf("%s: the page says %q:\n%s", name, not, text)
				}
			}
			if strings.Count(text, one.why) != 1 {
				t.Errorf("%s: the reason is not said once:\n%s", name, text)
			}
			if who := at(p.json("GET", "/api/board", nil), of+".alone.who"); who != one.alone {
				t.Errorf("%s: to go on with one only is %v", name, who)
			}
		}
		o, p := discussing(t)
		o.say(one.events...)
		o.end()
		p.shows("console.run", "ready")
		check(p)

		kept := keptOf(one.events)
		failing := &kept
		if one.second {
			failing = kept.Second
		}
		failing.State, failing.Failure = web.TurnFailed, one.why
		_, p = restarted(t, kept)
		check(p)
	}
}

// Marshal itself kept a message back: no engine was asked, so none fell silent, nothing is
// broken, and to send the same message again does not help. That is so in a discussion, where
// two answered side by side, and with one model.
func TestAMessageThatMarshalHeldBack(t *testing.T) {
	t.Parallel()
	const why = "Marshal could not reuse this message, possibly because you forgot a memory — you can send your request as a new message."
	check := func(name string, p *page, of string) {
		t.Helper()
		if got := p.shows(of+".advice", why); at(got, of+".limited") != true {
			t.Errorf("%s: it is offered as a fault to report", name)
		}
		if got := p.shows(of+".advice", why); at(got, of+".alone") != nil {
			t.Errorf("%s: there is nothing to go on with, and it is offered: %v", name, at(got, of+".alone"))
		}
	}
	held := web.Event{Kind: web.Failed, Text: why, Held: true}
	o, p := discussing(t)
	o.say(words("Round once.", true), held, finished(true))
	o.end()
	check("the lead", p, "thread.turns.0")
	held.Second = true
	o, p = discussing(t)
	o.say(held, words("Done.", false), finished(false))
	o.end()
	check("the adviser", p, "thread.turns.0.second")
	kept := keptOf([]web.Event{words("Done.", false)})
	kept.Second.State, kept.Second.Failure, kept.Second.Held = web.TurnFailed, why, true
	_, p = restarted(t, kept)
	check("the adviser after a restart", p, "thread.turns.0.second")
	alone := web.Turn{ID: "1", Text: "Hello", Engine: "claude", State: web.TurnFailed, Failure: why, Held: true}
	_, p = restarted(t, alone)
	check("one model", p, "thread.turns.0")
}
