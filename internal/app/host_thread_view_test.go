package app

import (
	"context"
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

func openViewJournal(t testing.TB) (*hostlog.Store, *SessionTranscript) {
	t.Helper()
	j, err := hostlog.Open(context.Background(), filepath.Join(t.TempDir(), "j.db"), hostlog.Options{Project: "p"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })
	return j, reopenViewTranscript(t, j)
}

func reopenViewTranscript(t testing.TB, j *hostlog.Store) *SessionTranscript {
	s, err := OpenSessionTranscript(context.Background(), j, "s", nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func viewRecords(t testing.TB, j *hostlog.Store) []vm.ThreadRecord {
	t.Helper()
	var out []vm.ThreadRecord
	c := hostlog.TranscriptCursor{Session: "s"}
	for {
		p, err := ReadSessionTranscript(context.Background(), j, c, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Records {
			out = append(out, vm.ThreadRecord{SessionID: r.Session, Seq: r.Seq, Turn: r.Turn, State: vm.ThreadState(r.State), FromMarshal: r.State != "" && !r.Turn.Owner, Event: r.Event})
		}
		if c = p.Next; c.Seq >= p.Head {
			return out
		}
	}
}

// Random conversations, sensible or not, never make the view lose its place.
func TestThreadOfRandomConversations(t *testing.T) {
	kinds := []ct.EventKind{ct.EventSession, ct.EventTextDelta, ct.EventTextDelta, ct.EventText, ct.EventText, ct.EventToolUse, ct.EventToolUse, ct.EventToolResult, ct.EventToolResult, ct.EventError, ct.EventResult, ct.EventExit, "odd"}
	states := []TranscriptTurnState{TranscriptQueued, TranscriptRunning, TranscriptRunning, TranscriptRefused, TranscriptInterrupted}
	ids := []string{"", "m1", "m2", "with space", strings.Repeat("x", 300), "ю"}
	texts := []string{"", "word", "\x1b", strings.Repeat("some line\n", 150), "password=abcdefgh\n", "\xff\xfe"}
	shown, blocks := 0, 0
	for seed := int64(0); seed < 60; seed++ {
		rnd := rand.New(rand.NewSource(seed)) // the same conversations in every run
		j, s := openViewJournal(t)
		gen, last := uint64(1), 0
		for step := 0; step < 400; step++ {
			switch {
			case rnd.Intn(60) == 0:
				gen++
			case rnd.Intn(80) == 0:
				s = reopenViewTranscript(t, j)
			case rnd.Intn(5) == 0:
				if rnd.Intn(2) == 0 {
					last++
				}
				id := fmt.Sprint(max(0, last-rnd.Intn(3)))
				_, _ = s.RecordTurn(context.Background(), gen, ct.Turn{ID: id, Text: "text " + id, Owner: rnd.Intn(10) > 0}, states[rnd.Intn(len(states))])
			default:
				id := ""
				if rnd.Intn(12) > 0 {
					id = fmt.Sprint(max(0, last-rnd.Intn(3)))
				}
				g := gen
				if rnd.Intn(10) == 0 {
					g--
				}
				k := kinds[rnd.Intn(len(kinds))]
				if (k == ct.EventResult || k == ct.EventExit) && rnd.Intn(3) > 0 {
					continue
				}
				e := ct.Event{TurnID: id, Kind: k, MessageID: ids[rnd.Intn(len(ids))], ToolID: ids[rnd.Intn(len(ids))] + fmt.Sprint(rnd.Intn(4)), ToolName: ids[rnd.Intn(len(ids))], Text: texts[rnd.Intn(len(texts))], IsError: rnd.Intn(8) == 0}
				if _, err := s.Observe(context.Background(), ct.Observation{Generation: g, Turn: ct.TurnID(id), Event: &e}); err != nil {
					t.Fatal(err)
				}
			}
		}
		rs := viewRecords(t, j)
		got := vm.ProjectThread(rs)
		if got.Resync {
			for n := range rs {
				if vm.ProjectThread(rs[:n+1]).Resync {
					t.Fatalf("seed %d: the view lost its place at %+v", seed, rs[n])
				}
			}
		}
		if len(rs) > 0 && !got.Available {
			for _, r := range rs {
				if r.State != "" {
					t.Fatalf("seed %d: nothing available", seed)
				}
			}
		}
		shown += len(rs)
		for _, u := range got.Turns {
			blocks += len(u.Blocks)
		}
		_ = j.Close()
	}
	if shown < 1000 || blocks < 200 {
		t.Fatal("the random conversations say too little")
	}
}
