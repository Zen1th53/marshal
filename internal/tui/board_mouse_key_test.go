//go:build linux

package tui

import (
	"context"
	"testing"
	"time"
)

// A click on the place of a key sends that key to its handler, once the place
// was on screen for a moment, and it does not cancel the question it answers.
func TestClickOnThePlaceOfAKey(t *testing.T) {
	w, _ := boardWorkspace(t)
	defer w.Close()
	var got []rune
	take := func(_ context.Context, e KeyEvent) { got = append(got, e.Rune) }
	at := func(id string, row int) boardHit {
		return boardHit{kind: hitKey, row: row, x0: 2, x1: 8, id: id, key: KeyEvent{Type: KeyRune, Rune: rune(id[0])}, to: take}
	}
	press := func(row int, when time.Time) {
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: row + 1, MouseColumn: 4, At: when})
	}
	paint := func(hits ...boardHit) { w.boardHits.set(hits) }

	paint(at("yes", 3))
	since := w.boardHits.hits[0].since
	press(3, since.Add(handCardSettles/2))
	if len(got) != 0 {
		t.Fatal("a place that has just come took the click")
	}
	w.stopAsk.Store(true)
	paint(at("yes", 3)) // the next frame keeps the time
	press(3, since.Add(handCardSettles))
	if string(got) != "y" || !w.stopAsk.Load() {
		t.Fatalf("got %q, the question stands: %v", string(got), w.stopAsk.Load())
	}
	w.stopAsk.Store(false)

	// Another answer under the mouse waits again, also one seen before.
	time.Sleep(time.Millisecond)
	paint(at("yes", 3), at("no", 4))
	paint(at("no", 3))
	if now := w.boardHits.hits[0].since; !now.After(since) {
		t.Fatal("an answer that moved under the mouse did not wait")
	}
	free := at("open", 5)
	free.free = true
	paint(free)
	press(5, time.Now())
	if string(got) != "yo" {
		t.Fatalf("a place that decides nothing waited: %q", string(got))
	}
}
