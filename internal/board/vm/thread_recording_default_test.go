//go:build governed

package vm

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"
	"time"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

// Feed the checked-in recordings through the transport's own parsers.
// The pipe stays empty until Send has registered the turn ID.
type threadRecording struct {
	*io.PipeReader
	bytes.Buffer
}

func (p *threadRecording) Output(context.Context, string, ...string) ([]byte, error) {
	return []byte(ct.ClaudeRange.Min + " --json"), nil
}
func (p *threadRecording) Start(context.Context, string, string, []string, []string) (ct.Process, error) {
	return p, nil
}
func (p *threadRecording) Stdin() io.WriteCloser { return p }
func (p *threadRecording) Stdout() io.Reader     { return p.PipeReader }
func (p *threadRecording) Close() error          { return nil }
func (p *threadRecording) Wait() error           { return nil }
func (p *threadRecording) Kill() error           { return p.PipeReader.Close() }

func TestThreadRecordings(t *testing.T) {
	for _, provider := range []string{"claude"} {
		t.Run(provider, func(t *testing.T) {
			data, err := os.ReadFile("../../chattransport/testdata/" + provider + "-v1.jsonl")
			if err != nil {
				t.Fatal(err)
			}
			reader, writer := io.Pipe()
			defer reader.Close()
			defer writer.Close()
			tr := ct.NewClaude(&threadRecording{PipeReader: reader})
			defer tr.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if err := tr.Start(ctx, ct.Session{Binary: provider}); err != nil {
				t.Fatal(err)
			}
			records := []ThreadRecord{ownerRecord(1, "a", ThreadRunning)}
			if err := tr.Send(ctx, records[0].Turn); err != nil {
				t.Fatal(err)
			}
			if _, err := writer.Write(data); err != nil {
				t.Fatal(err)
			}
			writer.Close()
			for {
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case e, ok := <-tr.Events():
					if !ok {
						t.Fatal("missing result")
					}
					records = append(records, eventRecord(uint64(len(records)+1), e))
					if e.Kind == ct.EventExit {
						if e.TurnID != "" {
							t.Fatal("expected idle exit")
						}
						threadGolden(t, "complete", ProjectThread(records))
						got := ProjectThread(append(records, ownerRecord(uint64(len(records)+1), "b", ThreadRunning)))
						if got.Resync || len(got.Turns) != 2 || got.Turns[1].State != ThreadRunning {
							t.Fatal("resume after exit")
						}
						return
					}
					if e.Kind == ct.EventResult {
						threadGolden(t, "complete", ProjectThread(append(records, records...)))
					}
				}
			}
		})
	}
}
