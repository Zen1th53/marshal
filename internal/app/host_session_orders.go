package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// The conversation has more in it than what a provider says: orders that Marshal
// carried out itself, and messages that the owner added to a running turn. Both
// stand in the journal like everything else, so that they are there after a
// restart too.

// orderEngine is who answers an order. A turn of a provider has its name there.
const orderEngine = "Marshal"

func init() {
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.NoteOrder) (control.SessionReply, error) {
		session, err := h.Sessions().Session(c.Session)
		if err != nil {
			return control.SessionReply{}, err
		}
		if err := session.transcript.RecordOrder(ctx, session.State().Conversation.Generation, c.RequestID, op); err != nil {
			return control.SessionReply{}, hostSessionError(err)
		}
		session.publish()
		return control.SessionReply{}, nil
	})
}

// RecordOrder records an order of the owner with Marshal's answer. It is one
// whole turn, written at once, so that nothing can come between and no crash
// leaves it open. Another turn may be running. The same request is recorded once.
func (s *SessionTranscript) RecordOrder(ctx context.Context, generation uint64, request string, op control.NoteOrder) error {
	// The ID is hidden wherever a text repeats it, so it must be no word of one.
	sum := sha256.Sum256([]byte("order\x00" + request))
	id := hex.EncodeToString(sum[:16])
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turns[id] != nil {
		return nil
	}
	said := op.Said.UTC()
	begin := transcriptPayload{Turn: id, State: TranscriptRunning, Own: true, At: &said}
	begin.Text, begin.Shortened = s.mask(op.Text)
	if strings.TrimSpace(begin.Text) == "" {
		return fmt.Errorf("%w: it has no text", ErrTranscriptTurn)
	}
	generation = max(generation, s.generation, 1)
	entries := []hostlog.TranscriptEntry{transcriptEntry(begin, generation, true)}
	answer := transcriptPayload{Turn: id, Event: string(chattransport.EventText), Own: true, Message: id}
	if answer.Text, answer.Shortened = s.mask(op.Answer); strings.TrimSpace(answer.Text) != "" {
		entries = append(entries, transcriptEntry(answer, generation, true))
	}
	end := transcriptPayload{Turn: id, Event: string(chattransport.EventResult), Own: true, Failed: op.Failed, Engine: orderEngine}
	_, err := s.append(ctx, append(entries, transcriptEntry(end, generation, true)))
	return err
}

// addedLead begins the note of an added message.
const addedLead = "You added: "

// transcriptAddedBytes is how much its turn shows of an added message or of a
// helper's report.
const transcriptAddedBytes = 4000

// NoteAdded records under a turn what the owner added to it. The turn can have
// ended in the meantime.
func (s *SessionTranscript) NoteAdded(ctx context.Context, turn, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.turns[turn]
	if t == nil {
		return nil
	}
	p := transcriptPayload{Turn: turn, Event: string(chattransport.EventSession), Note: control.NoteAdded,
		Detail: addedLead + transcriptLine(s.mask, text, transcriptAddedBytes)}
	_, err := s.append(ctx, []hostlog.TranscriptEntry{transcriptEntry(p, t.generation, true)})
	return err
}

// noteAdded is called when the provider has taken the message, so a failure to
// record it says nothing about the message.
func (c *HostSession) noteAdded(ctx context.Context, into string, added chattransport.Turn) {
	if into == "" || !added.Owner {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	c.fail(c.transcript.NoteAdded(ctx, into, added.Text))
	c.publish()
}
