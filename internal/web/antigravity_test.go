package web_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// A plan that an engine waits for has two buttons: one to approve it, and one that asks
// what should change, for a change says nothing without its words.
func TestAPlanIsApprovedOrChanged(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ way, want string }{
		"approved": {`press(card, "Approve")`, "yes: "},
		"changed": {`press(card, "Change it"); globalThis.area = card.querySelector("textarea");
			said = card.textContent; area.value = "Leave the menu"; area.oninput?.(); press(card, "Send this change")`, "no: Leave the menu"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			needs, play, _ := scripted()
			got := make(chan string, 2)
			needs.Conversation.Answer = func(_, _, choice string) error { got <- choice + ": "; return nil }
			needs.Conversation.AnswerWith = func(_, _, choice, words string) error { got <- choice + ": " + words; return nil }
			_, p := openWith(t, needs)
			p.tell(fields{"action": "send", "text": "Look"})
			play <- web.Event{Kind: web.Asked, Question: web.Question{ID: "q", Text: "Antigravity wants to go on with this plan:\nA new page What changes web.go",
				Plan:    "# A new page\n\n## What changes\n- [web.go](web.go)",
				Choices: []web.Choice{{ID: "yes", Label: "Approve"}, {ID: "no", Label: "Change it", No: true}}}}
			p.until("the question", func(f frame) bool { return f.Decision != nil })
			b, _ := drawn(t, p)
			b.run(`performance.now = () => 60000; globalThis.said = ""; globalThis.card = document.querySelector(".ca-face")`)
			b.says(`card.querySelectorAll(".ck-plan .rd-head").map(n => n.textContent).join()`, "A new page,What changes")
			if said := b.says(`document.body.textContent`); strings.Contains(said, "A new page What changes") {
				t.Errorf("the plan stands there twice: %s", said)
			}
			buttons := b.says(`card.querySelectorAll("button").map(n => n.textContent).join("|")`, "Approve")
			if strings.Count(buttons, "Change it") != 1 || strings.Contains(buttons, "say why") {
				t.Errorf("the buttons are %s", buttons)
			}
			b.run(c.way)
			if name == "changed" {
				b.says(`said`, "What should change in the plan?")
			}
			select {
			case sent := <-got:
				if sent != c.want {
					t.Errorf("sent was %q", sent)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("nothing was sent: %s", b.run(`card.textContent`))
			}
			b.calm()
		})
	}
}

// A link to lines of a file says which, and copies the path alone. What an engine keeps
// in a folder of its own is nothing to go to.
func TestALinkSaysItsLines(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.script("console-reading.js")
	for raw, want := range map[string]string{
		"[web.go](file:///home/a/web.go#L9-L10)":                       "button|web.go, lines 9–10|/home/a/web.go",
		"[web.go](file:///home/a/web.go#L9)":                           "button|web.go, line 9|/home/a/web.go",
		"[web.go:9](/home/a/web.go#L9)":                                "button|web.go:9|/home/a/web.go",
		"[web.go](/home/a/a%20b.go)":                                   "button|web.go|/home/a/a b.go",
		"[The plan](file:///home/a/.gemini/antigravity-cli/x/plan.md)": "span|The plan|",
	} {
		b.js.Set("raw", raw)
		got := b.run(`(function look(list) { for (const n of list) { if (n.copy !== undefined || n.tag === "span") return [n.tag, n.children.map(c => c.text).join(""), n.copy || ""].join("|"); const in_ = look(n.children || []); if (in_) return in_; } return ""; })(consoleReading(raw))`).String()
		if got != want {
			t.Errorf("%s reads %q", raw, got)
		}
	}
}

// The steps of Antigravity in a conversation that was kept have the names of its tools
// and long paths of its own. Neither is shown, also not when the step is opened.
func TestKeptStepsOfAntigravityAreReadable(t *testing.T) {
	t.Parallel()
	const own = "/home/a/.gemini/antigravity-cli/"
	steps := []struct{ raw, plain string }{
		{"Edit " + own + "brain/1-2/implementation_plan.md", "Write down the plan"},
		{"Read " + own + "brain/1-2/implementation_plan.md", "Read the plan"},
		{"Read " + own + "mcp/marshal/project_map.json", "Read how a tool is used"},
		{"Create " + own + "brain/1-2/task.md", "Write a note of its own"},
		{"MCP Tool memory_recall", "Look in the memory"},
		{"Read /home/a/shop/web.go", "Read /home/a/shop/web.go"},
	}
	var reply []web.Part
	for _, s := range steps {
		reply = append(reply, web.Part{Activity: &web.Activity{Title: s.raw, State: web.ActivityDone}})
	}
	needs := newOutside().needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{ID: "1", Text: "Old", Engine: "antigravity", State: web.TurnFinished, Reply: reply}}, nil
	}
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	p.until("the kept turn", func(f frame) bool { return len(f.Thread.Turns) == 1 })
	b, draw := drawn(t, p)
	b.run(`document.querySelectorAll(".ct-toggle").forEach(n => n.click())`)
	draw()
	for _, s := range steps {
		b.says(`document.querySelector("#console-thread").textContent`, s.plain)
	}
	for _, raw := range []string{".gemini", "MCP Tool", "memory_recall"} {
		if said := b.says(`document.querySelector("#console-thread").textContent`); strings.Contains(said, raw) {
			t.Errorf("the page shows %q: %s", raw, said)
		}
	}
	b.calm()
}

// The answer to a plan is one line with the word of the button, whichever window gave it.
func TestTheAnswerToAPlanIsOneLine(t *testing.T) {
	t.Parallel()
	for _, here := range []bool{true, false} {
		events, p := replying(t, func(n *web.Needs) { n.Conversation.Answer = func(_, _, _ string) error { return nil } })
		q := web.Question{ID: "q", Text: "Codex wants to go on with this plan:\nA new page", Plan: "# A new page",
			Choices: []web.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}
		events <- web.Event{Kind: web.TextPiece, Conversation: "kept-1", Text: "Here it is."}
		events <- web.Event{Kind: web.Asked, Conversation: "kept-1", Question: q}
		asked := p.until("the question", func(f frame) bool { return f.Decision != nil })
		if here {
			p.choose(asked, "ask:0")
		}
		q.Answer = "y"
		events <- web.Event{Kind: web.Answered, Conversation: "kept-1", Question: q}
		events <- web.Event{Kind: web.Finished, Conversation: "kept-1"}
		close(events)
		f := p.until("the end", func(f frame) bool { return f.Decision == nil && f.Conversation.Facts.Turn == nil })
		var notes []string
		for _, b := range f.Thread.Turns[0].Blocks {
			if strings.Contains(b.Text, "plan") {
				notes = append(notes, b.Text)
			}
		}
		if got := strings.Join(notes, "|"); got != "Codex wants to go on with this plan · Approve" {
			t.Errorf("answered here %v: it says %q", here, got)
		}
	}
}

// A reply that fails or is stopped says which model it was and what it has used.
func TestAReplyThatBreaksOffSaysItsTokens(t *testing.T) {
	t.Parallel()
	facts := web.Facts{Engine: "antigravity", Model: "neon", TokensIn: 1200, TokensOut: 34}
	for _, end := range []web.Event{{Kind: web.Failed, Text: "It broke off.", Facts: facts}, {Kind: web.Finished, Stopped: true, Facts: facts}} {
		events, p := replying(t, nil)
		events <- end
		close(events)
		p.shows("thread.turns.0.inputTokens", 1200.0)
		p.shows("thread.turns.0.outputTokens", 34.0)
		p.shows("thread.turns.0.model", "neon")
		b, _ := drawn(t, p)
		b.says(`document.querySelector("#console-thread").textContent`, "1.2k in", "34 out")
	}
}
