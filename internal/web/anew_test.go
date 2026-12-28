package web_test

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// What the engine gives up and writes anew stands once on the page.
func TestWrittenAnewIsShownOnce(t *testing.T) {
	t.Parallel()
	needs, play, _ := scripted()
	_, p := openWith(t, needs)
	p.tell(fields{"action": "send", "text": "Look"})
	play <- web.Event{Kind: web.TextPiece, Text: "First. The pa"}
	p.shows(lastBlocks+".0.text", "First. The pa")
	play <- web.Event{Kind: web.TriesAgain, Text: "The line broke."}
	p.shows(lastBlocks+".1.note", "retry")
	play <- web.Event{Kind: web.WrittenAnew, Text: "The pa"}
	play <- web.Event{Kind: web.TextPiece, Text: "The page."}
	p.shows(lastBlocks+".0.text", "First. The page.")

	play <- web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "a", Title: "Run make", State: web.ActivityDone}}
	play <- web.Event{Kind: web.TextPiece, Text: "It is rea"}
	p.shows(lastBlocks+".2.text", "It is rea")
	play <- web.Event{Kind: web.WrittenAnew, Text: "It is rea"}
	play <- web.Event{Kind: web.TextPiece, Text: "It is ready."}
	p.shows(lastBlocks+".2.text", "It is ready.")
	play <- web.Event{Kind: web.Finished}
	board := p.shows("thread.turns.0.state", "complete")
	if blocks, _ := at(board, lastBlocks).([]any); len(blocks) != 3 {
		t.Errorf("not three parts: %v", blocks)
	}
}

// So it does after the silence of five minutes, which is told on the page meanwhile.
func TestWrittenAnewAfterASilence(t *testing.T) {
	t.Parallel()
	needs, play, _ := scripted()
	_, p := openWith(t, needs)
	p.tell(fields{"action": "send", "text": "Look"})
	play <- web.Event{Kind: web.TextPiece, Text: "| Newest | Merged into main"}
	play <- web.Event{Kind: web.Progress, Text: "Waiting for Codex to go on…"}
	p.shows(lastBlocks+".1.note", "progress")
	alive := true
	play <- web.Event{Kind: web.Progress, SilentFor: 5*time.Minute + 3*time.Second, ProcessAlive: &alive}
	p.shows("thread.turns.0.processAlive", true)
	play <- web.Event{Kind: web.WrittenAnew, Text: "| Newest | Merged into main"}
	play <- web.Event{Kind: web.TextPiece, Text: "| Newest | Merged into main |"}
	board := p.shows(lastBlocks+".0.text", "| Newest | Merged into main |")
	if blocks, _ := at(board, lastBlocks).([]any); len(blocks) != 1 {
		t.Errorf("more than the new text: %v", blocks)
	}
	if since, _ := at(board, "thread.turns.0.processAlive").(bool); since {
		t.Error("the silence is still told")
	}
}
