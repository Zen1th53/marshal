package hostlog

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func fillTest(t *testing.T, s *Store) {
	t.Helper()
	for {
		if _, err := s.Append(context.Background(), "filler", entry(strings.Repeat("x", 10_000))); errors.Is(err, ErrFull) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	for { // up to the last page
		if _, err := s.Append(context.Background(), "filler", entry("x")); errors.Is(err, ErrFull) {
			return
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

func TestFullJournalTakesTheOwnersAnswer(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{MaxBytes: 2 << 20})
	l := decisionsTest(t, s)
	q := decisionAsked(DecisionMarshal, "waits")
	decisionOpen(t, l, q)
	fillTest(t, s)
	if _, err := s.SaveMessage(ctx, "s", Message{ID: "new", Text: Payload("text")}); !errors.Is(err, ErrFull) {
		t.Fatalf("a new message: %v", err)
	}
	a := decisionReply(q, "allow", "web")
	a.Message = Payload(strings.Repeat("y", 20_000))
	if d, err := l.Answer(ctx, a, decisionNow); err != nil || d.Choice != "allow" {
		t.Fatalf("the owner's answer: %+v, %v", d, err)
	}
}

func TestOnlyASettledSessionIsCut(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	l := decisionsTest(t, s)
	head := func() uint64 {
		r, err := s.Read(ctx, Cursor{Session: "s"}, 1)
		if err != nil {
			t.Fatal(err)
		}
		return r.Head
	}
	stays := func(why string) {
		t.Helper()
		if err := s.CutSettled(ctx, "s", head(), Payload("{}")); !errors.Is(err, ErrUnsettled) {
			t.Fatalf("%s: %v", why, err)
		}
	}
	process := func(state CheckpointState) {
		t.Helper()
		if _, _, err := s.SaveCheckpoint(ctx, "s", 1, state, ""); err != nil {
			t.Fatal(err)
		}
	}
	appendTest(t, s, "s", "a")
	stays("nothing is known about its process")
	process(CheckpointStarting)
	process(CheckpointRunning)
	stays("its process runs")
	process(CheckpointEnded)

	q := decisionAsked(DecisionMarshal, "waits")
	decisionOpen(t, l, q)
	stays("a question waits for the owner")
	if _, err := l.Answer(ctx, decisionReply(q, "allow", "web"), decisionNow); err != nil {
		t.Fatal(err)
	}
	m, err := s.AddQueued(ctx, "s", "m", false, Payload("text"))
	if err != nil {
		t.Fatal(err)
	}
	stays("a message waits")
	if _, err := s.RemoveQueued(ctx, "s", "m", m.Revision); err != nil {
		t.Fatal(err)
	}
	old := head()
	appendTest(t, s, "s", "b")
	if err := s.CutSettled(ctx, "s", old, Payload("{}")); !errors.Is(err, ErrUnsettled) {
		t.Fatalf("it changed since the caller looked: %v", err)
	}
	if err := s.CutSettled(ctx, "s", head(), Payload("{}")); err != nil {
		t.Fatal(err)
	}
}

// What a cut leaves must not grow with what it removed, or the journal would
// fill up with nothing that can be cut.
func TestRepeatedCutsLeaveNoResidue(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	var first int64
	var place uint64
	for round := range 6 {
		for range 20 {
			entries := make([]TranscriptEntry, 100)
			for i := range entries {
				entries[i] = shown("x")
			}
			for _, r := range showTest(t, s, "s", entries...) {
				if place++; r.TranscriptSeq != place {
					t.Fatalf("place %d, want %d", r.TranscriptSeq, place)
				}
			}
		}
		if err := s.Cut(ctx, "s", place, Payload("{}")); err != nil {
			t.Fatal(err)
		}
		used, _, err := s.Room(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if round == 0 {
			first = used
		} else if used > first {
			t.Fatalf("round %d leaves %d bytes, the first one %d", round, used, first)
		}
	}
}
