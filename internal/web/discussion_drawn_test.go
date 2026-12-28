//go:build external

package web_test

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// TestDiscussionDrawn draws a discussion of the two models: when it is over, while the
// adviser reads, and while the user has to decide.
func TestDiscussionDrawn(t *testing.T) {
	facts := web.Facts{TokensIn: 27500, TokensOut: 902, Duration: 95 * time.Second, Sent: time.Now().Add(-time.Hour)}
	step := func(s string) web.Event {
		return web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: s, Title: s, State: web.ActivityDone}}
	}
	second := func(e web.Event) web.Event { e.Second = true; return e }
	before := []web.Event{
		exchanged(1, web.ExchangeGuidance, ""), words("Round in shop/total.go, not where the price is shown. PRICES.md says that sums are rounded once, at the end.", true), exchanged(1, web.ExchangeGuidance, web.ResultGiven),
		exchanged(2, web.ExchangeToAdviser, ""), words("shop/total.go already rounds each line. Shall I round there and drop the rounding of the sum?", false), exchanged(2, web.ExchangeToAdviser, web.ResultAsked),
		exchanged(3, web.ExchangeAnswer, ""), words("Not each line: PRICES.md rounds the sum once. Three lines of 0.333 give 1.00, not 0.99.", true), exchanged(3, web.ExchangeAnswer, web.ResultObjected),
	}
	all := append(append([]web.Event{}, before...),
		exchanged(4, web.ExchangeToAdviser, ""), step("Change shop/total.go"), words("Each line is rounded now, and the sum is not rounded a second time.", false), exchanged(4, web.ExchangeToAdviser, web.ResultWentOn),
		exchanged(5, web.ExchangeLook, ""), second(step("Read shop/total.go")), words("shop/total.go still rounds each line, against PRICES.md. Round only the sum.", true), exchanged(5, web.ExchangeLook, web.ResultObjected),
		exchanged(6, web.ExchangeRepair, ""), words("I left it as it is: the export needs rounded lines.", false), exchanged(6, web.ExchangeRepair, web.ResultWentOn),
		exchanged(7, web.ExchangeSecondLook, ""), words("Still open: three lines of 0.333 give 0.99. Rounding only the sum in shop/total.go repairs it.", true), exchanged(7, web.ExchangeSecondLook, web.ResultObjected))
	agreed := append(append([]web.Event{}, all[:14]...), exchanged(5, web.ExchangeLook, ""), second(step("Read shop/total.go")), words("I read shop/total.go and PRICES.md. The sum is rounded once.", true), exchanged(5, web.ExchangeLook, web.ResultAgreed))
	needsOf := func(turn web.Turn) web.Needs {
		turn.Text, turn.Facts, turn.Second.Facts = "Round every price to whole cents.", facts, facts
		o := &pairs{lead: web.Voice{Engine: "claude", Model: "opus"}, second: &web.Voice{Engine: "codex", Model: "gpt"}, known: true}
		needs := o.needs()
		needs.Conversation.Open = func(string) ([]web.Turn, error) { return []web.Turn{turn}, nil }
		return needs
	}
	for name, events := range map[string][]web.Event{"after-discussion": all, "after-agreed": agreed} {
		eachSize(t, name, func(t *testing.T, name string, phone bool) {
			drawnIn(t, name, needsOf(keptOf(events)), "kept-1", phone, nil)
		})
	}
	for name, events := range map[string][]web.Event{
		"after-guidance": before[:2],
		"after-question": append(append([]web.Event{}, before...), web.Event{Kind: web.Asked, Question: whoseWay}),
	} {
		eachSize(t, name, func(t *testing.T, name string, phone bool) {
			turn := keptOf(nil)
			turn.State, turn.Second.State = web.TurnRunning, web.TurnRunning
			needs := needsOf(turn)
			live := make(chan web.Event, len(events))
			for _, e := range events {
				live <- e
			}
			needs.Conversation.Follow = func(ctx context.Context, _ string) (<-chan web.Event, bool) {
				context.AfterFunc(ctx, func() { close(live) })
				return live, true
			}
			r := drawnIn(t, name, needs, "kept-1", phone, nil)
			if len(events) > 2 && r.Answers != 2 {
				t.Errorf("%d of 2 answers can be pressed where they stand", r.Answers)
			}
		})
	}
}
