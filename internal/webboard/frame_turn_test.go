package webboard

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// The page counts the seconds of a running turn itself, so the Board sends no
// frame for them. The first words and the end of the turn are sent.
func TestChangeKeyFollowsTheTurn(t *testing.T) {
	at := func(d time.Duration) vm.Board {
		b := limitsBoard(false)
		started := b.Now
		b.Now, b.Top.Clock = b.Now.Add(d), b.Top.Clock.Add(d)
		b.Marshal.Turn = &vm.TurnTime{StartedAt: started}
		return b
	}
	running := at(5 * time.Second)
	key := string(frameKey(t, running))
	f := FromBoard(running)
	if f.Console == nil || f.Console.Status.Turn == nil || f.Console.Status.Turn.EndedAt != "" {
		t.Fatalf("the frame has no running turn: %+v", f.Console)
	}
	for _, d := range []time.Duration{6 * time.Second, time.Minute, time.Hour - time.Second} {
		if string(frameKey(t, at(d))) != key {
			t.Errorf("the turn at %v changed the frame key", d)
		}
	}
	words := at(6 * time.Second)
	words.Marshal.Turn.FirstWords = new(1200 * time.Millisecond)
	withWords := string(frameKey(t, words))
	if withWords == key {
		t.Error("the first words did not change the frame key")
	}
	ended := at(9 * time.Second)
	ended.Marshal.Turn.FirstWords = words.Marshal.Turn.FirstWords
	ended.Marshal.Turn.EndedAt = ended.Now
	if k := string(frameKey(t, ended)); k == key || k == withWords {
		t.Error("the end of the turn did not change the frame key")
	}
}
