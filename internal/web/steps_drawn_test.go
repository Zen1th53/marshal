//go:build external

package web_test

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// TestWhatChangedDrawn draws the choice at the message box, a discussion whose adviser was not
// reached, one with the figures of each model, and a worker that stands still.
func TestWhatChangedDrawn(t *testing.T) {
	sent := time.Now().Add(-time.Hour)
	two := func(turn web.Turn) web.Needs {
		o := &pairs{lead: web.Voice{Engine: "claude", Model: "opus"}, second: &web.Voice{Engine: "codex", Model: "gpt"}, known: true}
		needs := o.needs()
		needs.Conversation.Open = func(string) ([]web.Turn, error) { return []web.Turn{turn}, nil }
		return needs
	}
	const signedOut = "Codex is not signed in on this computer."
	away := exchanged(1, web.ExchangeGuidance, web.ResultNotReached)
	away.Exchange.Why = signedOut
	alone := keptOf([]web.Event{away, exchanged(2, web.ExchangeToAdviser, web.ResultWentOn), words("two.txt is there.", false)})
	alone.Second.State, alone.Second.Failure = web.TurnFailed, signedOut
	both := keptOf(wholeDiscussion())
	both.Facts = web.Facts{Sent: sent, Duration: 26 * time.Second, TokensOut: 520}
	both.Second.Facts = web.Facts{Sent: sent, Duration: 26 * time.Second, TokensOut: 160}
	both.Facts.Worked, both.Second.Facts.Worked = 21*time.Second, 5*time.Second
	for name, c := range map[string]struct {
		turn  web.Turn
		place string
	}{"send-to": {both, ".cp-who"}, "not-reached": {alone, ""}, "figures": {both, "end"}} {
		eachSize(t, name, func(t *testing.T, name string, phone bool) {
			drawnAt(t, name, two(c.turn), "kept-1", c.place, phone, nil)
		})
	}
	eachSize(t, "discuss", func(t *testing.T, name string, phone bool) { // what the next message will ask for
		w, p := openWith(t, two(both))
		p.tell(fields{"action": "resume", "target": "kept-1"})
		p.shows("conversation.facts.who", "both")
		p.says(p.press(fields{"action": "who", "value": "discuss"}), "done")
		drawnPage(t, name, w, "", phone, nil)
	})
	eachSize(t, "still", func(t *testing.T, name string, phone bool) {
		since := time.Now().Add(-140 * time.Second)
		run := web.Run{ID: "r1", Task: web.Task{Title: "Take a percent off the total"}, Engine: "codex", Model: "gpt", State: web.RunRunning, Started: since.Add(-9 * time.Second)}
		run.Still = since
		events := make(chan web.WorkEvent, 1)
		events <- web.WorkEvent{Job: "r1", Kind: web.WorkTextPiece, Text: "I’ll compare both versions of price/price.go and check the existing discount work before resolving the conflict."}
		needs := newOutside().needs()
		needs.Work = web.WorkNeeds{
			Runs: func() ([]web.Run, error) { return []web.Run{run}, nil },
			Watch: func(ctx context.Context, _ string) (<-chan web.WorkEvent, bool) {
				context.AfterFunc(ctx, func() { close(events) })
				return events, true
			},
			Pause: func(string, bool) error { return nil }, Talk: func(string, bool) error { return nil }, TellJob: func(string, string) error { return nil },
		}
		needs.Work.SendAgain = func(string) error { return nil }
		drawnAt(t, name, needs, "", "tasks", phone, nil)
	})
}
