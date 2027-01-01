package web_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// scripted is an outside whose reply is played step by step.
func scripted() (web.Needs, chan web.Event, *outside) {
	o := newOutside()
	needs, play := o.needs(), make(chan web.Event)
	needs.Conversation.Send = func(ctx context.Context, m web.Message) <-chan web.Event {
		o.mu.Lock()
		o.got = append(o.got, m)
		o.kept["kept-1"] = "First words"
		o.mu.Unlock()
		out := make(chan web.Event)
		go func() {
			defer close(out)
			for {
				select {
				case <-ctx.Done():
					return
				case e := <-play:
					e.Conversation, e.Turn = "kept-1", "turn-"+m.Text
					out <- e
					if e.Kind == web.Finished || e.Kind == web.Failed || e.Kind == web.FailedWithButton {
						return
					}
				}
			}
		}()
		return out
	}
	return needs, play, o
}

const (
	lastBlocks = "thread.turns.0.blocks"
	theThread  = `document.querySelector("#console-thread").textContent`
)

func TestListRetryAndSilentCommand(t *testing.T) {
	t.Parallel()
	needs, play, _ := scripted()
	_, p := openWith(t, needs)
	p.tell(fields{"action": "send", "text": "Look"})
	b := newBrowser(t)
	feed := b.whole(p)
	draw := func() {
		for range 3 {
			feed()
			b.run(`timers()`)
		}
	}

	play <- web.Event{Kind: web.TextPiece, Text: "One, "}
	play <- web.Event{Kind: web.StepsTold, Steps: []web.Step{{Text: "Read it", State: web.ActivityDone}, {Text: "Change it", State: web.ActivityStarted}, {Text: "Test it", State: web.StepWaiting}}}
	play <- web.Event{Kind: web.TextPiece, Text: "two."}
	p.shows(lastBlocks+".0.text", "One, two.") // the list does not cut the text
	p.shows("thread.turns.0.steps.1.state", "started")
	play <- web.Event{Kind: web.TriesAgain, Text: "The line broke."}
	p.shows(lastBlocks+".1.note", "retry")
	draw()
	b.says(theThread, "To do · Change it", "1 of 3 done", "Test it, not done", "Retrying · The line broke.")
	play <- web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "a", Title: "Run make", State: web.ActivityStarted}}
	p.shows(lastBlocks+".1.kind", "tool_use") // the reply went on
	play <- web.Event{Kind: web.CommandQuiet, Quiet: web.Quiet{Activity: "a", Title: "Run make", For: 2 * time.Minute}}
	play <- web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "b", Title: "Read a.txt", State: web.ActivityStarted}}
	board := p.shows(lastBlocks+".2.text", "Read a.txt")
	if said, _ := at(board, lastBlocks+".1.quiet").(string); !strings.Contains(said, "more than 2 minutes") {
		t.Errorf("another step took the silence away: %v", at(board, lastBlocks))
	}
	draw()
	b.says(theThread, "It may wait for an input")
	play <- web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "a", Output: "ok", State: web.ActivityStarted}}
	p.shows(lastBlocks+".1.hasOutput", true)
	if quiet := at(p.shows(lastBlocks+".1.hasOutput", true), lastBlocks+".1.quiet"); quiet != nil {
		t.Errorf("a command that prints is still silent: %v", quiet)
	}
	play <- web.Event{Kind: web.Finished}
	// Nothing is under way any more.
	p.shows("thread.turns.0.steps.1.state", "waiting")
	draw()
	if got := b.says(`document.querySelector(".ct-plan .ct-toggle").getAttribute("aria-expanded")`, "false"); got != "false" {
		t.Error("the list stays open after the end")
	}
	b.calm()
}

func TestReasonOfAQuestion(t *testing.T) {
	t.Parallel()
	needs, play, _ := scripted()
	_, p := openWith(t, needs)
	p.tell(fields{"action": "send", "text": "Look"})
	play <- web.Event{Kind: web.Asked, Question: web.Question{ID: "q", Text: "Codex wants to run this command:\nrm a.txt", Reason: "The file is not used.",
		Choices: []web.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
	p.shows("decision.lines.1.text", "The file is not used.")
	b := newBrowser(t)
	feed := b.whole(p)
	for range 4 {
		feed()
		b.run(`timers()`)
	}
	b.says(`document.body.textContent`, "The engine says · The file is not used.", "rm a.txt")
	b.calm()
}

// A sign-in is started at the reply that failed, tells how it stands, and a later
// failure offers it anew.
func TestSignInAtAFailedReply(t *testing.T) {
	t.Parallel()
	needs, play, _ := scripted()
	asked, end := make(chan string, 1), make(chan error)
	needs.Team = web.TeamNeeds{SignInTo: func(ctx context.Context, engine, account string) error {
		asked <- engine + " " + account
		select {
		case err := <-end:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	_, p := openWith(t, needs)
	p.tell(fields{"action": "send", "text": "Look"})
	failure := web.Event{Kind: web.FailedWithButton, Text: "Codex is not signed in.", Button: web.Button{Title: "How to sign in", Address: "https://example.org/in"},
		SignIn: &web.SignIn{Engine: "codex", Account: "two"}}
	play <- failure
	board := p.shows("thread.turns.0.signIn.account", "two")
	if at(board, "thread.turns.0.button") != nil {
		t.Error("two buttons do the same")
	}
	b := newBrowser(t)
	feed := b.whole(p)
	draw := func() {
		for range 4 {
			feed()
			b.run(`timers()`)
		}
	}
	draw()
	b.says(theThread, "Sign in to Codex")
	b.run(`press(document.querySelector("#console-thread"), "Sign in to Codex")`)
	if got := <-asked; got != "codex two" {
		t.Errorf("signed in to %s", got)
	}
	p.shows("thread.turns.0.signIn.state", "running")
	draw()
	b.says(theThread, "Finish the sign-in", "Stop the sign-in")
	end <- errors.New("The page was closed.")
	p.shows("thread.turns.0.signIn.why", "The page was closed.")
	p.shows("thread.turns.0.button.title", "How to sign in")
	p.says(p.do("team", "signinto", fields{"engine": "codex", "account": "two"}), "done")
	<-asked
	end <- nil
	p.shows("thread.turns.0.signIn.state", "done")
	p.tell(fields{"action": "send", "text": "Again"})
	play <- failure
	board = p.shows("thread.turns.1.signIn.state", "")
	if at(board, "thread.turns.0.signIn") != nil {
		t.Error("an old failure still offers a sign-in")
	}
	b.calm()
}

// A mode that the engine took between two replies goes out with the next message.
// One that the user picked stays, and so does the mode when the news is old.
func TestModeMovedBetweenReplies(t *testing.T) {
	t.Parallel()
	needs, play, o := scripted()
	moves := make(chan web.ModeMoved)
	needs.Conversation.ModesMoved = func(context.Context) <-chan web.ModeMoved { return moves }
	needs.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
		return []web.Engine{{ID: "antigravity", Model: "neon", Models: []web.Model{{ID: "neon", Name: "Neon"}},
			Modes: []web.Mode{{ID: "ask", Name: "Ask", Start: true}, {ID: "plan", Name: "Plan"}, {ID: "free", Name: "Free"}}}}, nil
	}
	_, p := openWith(t, needs)
	mode := "conversation.facts.mode.current"
	p.shows(mode, "ask")
	say := func(text, want string) {
		t.Helper()
		p.tell(fields{"action": "send", "text": text})
		play <- web.Event{Kind: web.Finished}
		p.shows("console.run", "ready")
		p.rests()
		o.mu.Lock()
		defer o.mu.Unlock()
		if got := o.got[len(o.got)-1]; got.Mode != want || got.Engine != "antigravity" {
			t.Errorf("%s went out with %q to %q", text, got.Mode, got.Engine)
		}
	}
	say("one", "")
	moves <- web.ModeMoved{Conversation: "kept-1", Turn: "turn-one", Mode: "free"}
	p.shows(mode, "free")
	say("two", "free")
	moves <- web.ModeMoved{Conversation: "kept-1", Turn: "turn-one", Mode: "ask"} // it is about an earlier turn
	moves <- web.ModeMoved{Conversation: "another", Mode: "ask"}
	say("three", "free")
	p.talk("/api/conversation/provider", fields{"conversation": at(p.json("GET", "/api/board", nil), "conversation.id"), "action": "mode", "provider": "antigravity", "value": "plan"})
	moves <- web.ModeMoved{Conversation: "kept-1", Turn: "turn-three", Mode: "ask"}
	say("four", "plan")
}

func TestInstallAtFailedReply(t *testing.T) {
	needs, play, _ := scripted()
	needs.Team.Engines = func(context.Context) ([]web.TeamEngine, error) {
		return []web.TeamEngine{{ID: "claude", Installed: web.No, Button: web.TeamButton{Title: "Install Claude Code"}, Install: func(context.Context, func(string)) error {
			return errors.New("Could not install Claude Code. Try again.")
		}}}, nil
	}
	_, p := openWith(t, needs)
	p.shows("workers.0.canInstall", true)
	p.tell(fields{"action": "send", "text": "Look"})
	play <- web.Event{Kind: web.FailedWithButton, Missing: true, Text: "Claude Code is not installed.", Button: web.Button{Title: "Install Claude Code", Address: "https://example.org/claude"}}
	p.shows("thread.turns.0.state", "failed")
	b := newBrowser(t)
	feed := b.whole(p)
	feed()
	b.run(`timers(); press(document.querySelector("#console-thread"), "Install Claude Code")`)
	p.shows("workers.0.reason", "Could not install Claude Code. Try again.")
	feed()
	b.says(theThread, "Could not install Claude Code. Try again.")
}
