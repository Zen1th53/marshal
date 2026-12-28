//go:build external

package web_test

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// TestWhoseWayIsInSight draws the question of the two models in the words of a real walk, after
// a message that was answered. On a phone it was wholly out of sight under the longer column.
func TestWhoseWayIsInSight(t *testing.T) {
	const keeps = "No. The file docs/NOTES.md says whole cents, so I keep to my advice."
	said := []web.Event{
		exchanged(1, web.ExchangeGuidance, ""), words("Count in whole cents, as docs/NOTES.md asks.", true), exchanged(1, web.ExchangeGuidance, web.ResultGiven),
		exchanged(2, web.ExchangeToAdviser, ""), words("The user asked for euros. Why cents?", false), exchanged(2, web.ExchangeToAdviser, web.ResultAsked),
		exchanged(3, web.ExchangeAnswer, ""), words(keeps, true), exchanged(3, web.ExchangeAnswer, web.ResultObjected),
		exchanged(4, web.ExchangeToAdviser, ""), words("The user asked for euros. I still think that is right.", false), exchanged(4, web.ExchangeToAdviser, web.ResultAsked),
		exchanged(5, web.ExchangeAnswer, ""), words(keeps, true), exchanged(5, web.ExchangeAnswer, web.ResultObjected),
		{Kind: web.Asked, Question: whoseWay},
	}
	eachSize(t, "way", func(t *testing.T, name string, phone bool) {
		before := keptOf([]web.Event{exchanged(1, web.ExchangeGuidance, web.ResultGiven), words("Count in whole cents, as docs/NOTES.md asks.", true), exchanged(2, web.ExchangeToAdviser, web.ResultWentOn), words("A small shop.", false)})
		turn := keptOf(nil)
		before.ID, turn.ID, turn.Text = "0", "1", "way please, in euros"
		turn.State, turn.Second.State = web.TurnRunning, web.TurnRunning
		needs, _, _ := workerWanted() // the question about the tree is open too
		o := &pairs{lead: web.Voice{Engine: "claude", Model: "opus"}, second: &web.Voice{Engine: "codex", Model: "gpt"}, known: true}
		tree := needs.Tree
		needs = o.needs()
		needs.Tree = tree
		needs.Conversation.Open = func(string) ([]web.Turn, error) { return []web.Turn{before, turn}, nil }
		live := make(chan web.Event, len(said))
		for _, e := range said {
			live <- e
		}
		needs.Conversation.Follow = func(ctx context.Context, _ string) (<-chan web.Event, bool) {
			context.AfterFunc(ctx, func() { close(live) })
			return live, true
		}
		r := drawnIn(t, name, needs, "kept-1", phone, nil)
		if r.Question == 0 || r.Seen < r.Question-4 || r.Answers != 2 {
			t.Errorf("%d of %d pixels of the question can be seen, and %d of 2 answers can be pressed", r.Seen, r.Question, r.Answers)
		}
	})
}
