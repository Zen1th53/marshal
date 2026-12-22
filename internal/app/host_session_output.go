package app

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
)

func init() {
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.ReadOutput) (control.SessionReply, error) {
		read := h.Sessions().output
		if op.Record == 0 {
			read = h.Sessions().newestDiff
		}
		out, err := read(ctx, c.Session, op.Record)
		if err != nil {
			return control.SessionReply{}, hostSessionError(err)
		}
		return control.SessionReply{Output: &out}, nil
	})
}

// output finds the end of what the call of one record printed.
func (s *HostSessions) output(ctx context.Context, id string, record uint64) (control.CallOutput, error) {
	journal, err := s.readable(ctx, id)
	if err != nil {
		return control.CallOutput{}, err
	}
	none := fmt.Errorf("%w: no output of this call is kept", model.ErrNotFound)
	var call *SessionTranscriptRecord
	for cursor := (hostlog.TranscriptCursor{Session: id, HostEpoch: journal.HostEpoch(), Seq: record - 1}); ; {
		page, err := ReadSessionTranscript(ctx, journal, cursor, 200)
		if err != nil {
			return control.CallOutput{}, err
		}
		for i, r := range page.Records {
			switch {
			case call == nil:
				if r.Seq != record || r.Event.Kind != chattransport.EventToolUse {
					return control.CallOutput{}, none
				}
				call = &page.Records[i]
			case r.State != "" && r.Turn.ID == call.Event.TurnID, r.Event.Kind == chattransport.EventResult && r.Event.TurnID == call.Event.TurnID:
				return control.CallOutput{}, none // the turn ended without it
			case r.Event.Kind == chattransport.EventToolResult && r.Event.TurnID == call.Event.TurnID && r.Event.ToolID == call.Event.ToolID:
				if !r.HasOutput {
					return control.CallOutput{}, none
				}
				return control.CallOutput{Turn: journalRef(r.Event.TurnID), Text: r.Output, Shortened: r.Shortened}, nil
			}
		}
		if len(page.Records) == 0 || page.Next == cursor || page.Next.Seq >= page.Head {
			return control.CallOutput{}, none
		}
		cursor = page.Next
	}
}

// sessionDiff is what the newest turn has changed in the files so far. It is in
// memory only, and masked when somebody reads it.
type sessionDiff struct {
	turn string
	chattransport.EventRecord
}

func (c *HostSession) keepDiff(seen chattransport.Observation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turn.ID != "" && c.turn.ID == string(seen.Turn) {
		c.diff = &sessionDiff{turn: c.shownAs, EventRecord: seen.Event.EventRecord}
	}
}

func (s *HostSessions) newestDiff(ctx context.Context, id string, _ uint64) (control.CallOutput, error) {
	if _, err := s.readable(ctx, id); err != nil {
		return control.CallOutput{}, err
	}
	none := fmt.Errorf("%w: the provider sent no changes of the newest turn", model.ErrNotFound)
	s.mu.Lock()
	c := s.open[id]
	s.mu.Unlock()
	if c == nil {
		return control.CallOutput{}, none
	}
	c.mu.Lock()
	diff := c.diff
	c.mu.Unlock()
	if diff == nil || diff.Output == "" && !diff.OutputCut {
		return control.CallOutput{}, none
	}
	text, cut := c.transcript.maskWithin(diff.Output, chattransport.DiffBytes)
	return control.CallOutput{Turn: journalRef(diff.turn), Text: control.Text(text), Shortened: cut || diff.OutputCut}, nil
}
