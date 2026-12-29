package terminal

import (
	"testing"
	"time"
)

// What the engine gives up and writes anew stands once in the window.
func TestWrittenAnewIsShownOnce(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: TextPiece, Text: "First. The hole is dee"}
	s.sees("The hole is dee")
	w.stream <- Event{Kind: Retry, Text: "The line broke."}
	s.sees("The line broke.")
	w.stream <- Event{Kind: WrittenAnew, Text: "The hole is dee"}
	s.loses("The hole is dee")
	w.stream <- Event{Kind: TextPiece, Text: "The hole is dug."}
	s.sees("First. The hole is dug.")
	w.stream <- Event{Kind: Activity, Title: "Run dig", State: ActivityDone}
	w.stream <- Event{Kind: TextPiece, Text: "Now plan"}
	s.sees("Now plan")
	w.stream <- Event{Kind: Thinking, On: true, Text: "Beans?"}
	w.stream <- Event{Kind: Thinking}
	w.stream <- Event{Kind: WrittenAnew, Text: "Now plan"}
	s.loses("Now plan")
	w.stream <- Event{Kind: TextPiece, Text: "Plant now."}
	s.sees("Plant now.")
	w.stream <- Event{Kind: Finished}
	close(w.stream)
	s.lastHas("Ready")
	s.sees("First. The hole is dug.")
}

// So it does after the silence of five minutes, which is told in the window meanwhile.
func TestWrittenAnewAfterASilence(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: TextPiece, Text: "The hole is dee"}
	s.sees("The hole is dee")
	w.stream <- Event{Kind: Progress, Text: "Waiting for Engine One to go on"}
	s.sees("Waiting for Engine One to go on")
	s.pass(5*time.Minute + 3*time.Second)
	s.sees("Waiting for Engine One to go on")
	w.stream <- Event{Kind: WrittenAnew, Text: "The hole is dee"}
	w.stream <- Event{Kind: TextPiece, Text: "The hole is dug."}
	s.sees("The hole is dug.")
	s.loses("The hole is dee")
	s.loses("Waiting for Engine One to go on")
	w.stream <- Event{Kind: Finished}
	close(w.stream)
	s.lastHas("Ready")
}
