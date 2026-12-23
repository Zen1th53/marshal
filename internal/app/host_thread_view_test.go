package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

type recordedProcess struct {
	*io.PipeReader
	bytes.Buffer
}

func (p *recordedProcess) Output(context.Context, string, ...string) ([]byte, error) {
	return []byte(ct.ClaudeRange.Min + " --json"), nil
}
func (p *recordedProcess) Start(context.Context, string, string, []string, []string) (ct.Process, error) {
	return p, nil
}
func (p *recordedProcess) Stdin() io.WriteCloser { return p }
func (p *recordedProcess) Stdout() io.Reader     { return p.PipeReader }
func (p *recordedProcess) Close() error          { return nil }
func (p *recordedProcess) Wait() error           { return nil }
func (p *recordedProcess) Kill() error           { return p.PipeReader.Close() }

// A recorded provider session goes through the driver and the journal and gives
// the same thread as the recording itself.
func TestThreadOfARecordedConversation(t *testing.T) {
	data, err := os.ReadFile("../chattransport/testdata/claude-v1.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	r, w := io.Pipe()
	d := ct.NewClaudeSession(ct.DriverOptions{Runner: &recordedProcess{PipeReader: r}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := d.Start(ctx, ct.Session{Binary: "claude"}); err != nil {
		t.Fatal(err)
	}
	j, s := openViewJournal(t)
	if _, err := j.Append(ctx, "s", hostlog.Entry{Kind: "outbox"}); err != nil {
		t.Fatal(err)
	}
	turn := ct.Turn{ID: "a", Text: "Hello", Owner: true}
	if _, err := s.RecordTurn(ctx, 1, turn, TranscriptRunning); err != nil {
		t.Fatal(err)
	}
	if err := d.Send(ctx, turn, ct.Delivery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	for done := false; !done; {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case o := <-d.Events():
			if _, err := j.Append(ctx, "s", hostlog.Entry{Kind: "receipt"}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Observe(ctx, o); err != nil {
				t.Fatal(err)
			}
			done = o.Event != nil && o.Event.Kind == ct.EventExit
		}
	}
	go func() { _ = d.Close() }()
	want, err := os.ReadFile("../board/vm/testdata/console/thread/complete.json")
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, want); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(vm.ProjectThread(viewRecords(t, j)))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != compact.String() {
		t.Fatalf("got %s want %s (%+v)", got, compact.String(), viewRecords(t, j))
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
