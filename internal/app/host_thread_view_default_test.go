//go:build governed

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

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
