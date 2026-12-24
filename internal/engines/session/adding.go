package session

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session/wire"
)

// addLimit is how long an engine may take to say what became of an added message.
const addLimit = 15 * time.Second

// Add gives the engine a message while it answers another one, so that it takes it into
// account at its next step; what it says to it belongs to the same answer. An error is a
// *Problem and means that the engine surely did not get the message. Where that is not
// known there is no error, because the message must not go twice.
func (s *Session) Add(ctx context.Context, text string, files []File) error {
	s.mu.Lock()
	can, t, id := s.can, s.turn, s.id
	s.mu.Unlock()
	idle := &Problem{Text: s.kind.title + " is not answering any more."}
	switch {
	case !can.adds:
		return &Problem{Text: s.kind.title + " does not take a message while it answers."}
	case t == nil:
		return idle
	}
	prompt, problem := content(text, files, can)
	if problem != "" {
		return &Problem{Text: problem}
	}
	s.mu.Lock()
	written := t.written
	s.mu.Unlock()
	select {
	case <-written: // or it would come before the message that it is added to
	case <-ctx.Done():
		return &Problem{Text: "You stopped this message."}
	}
	s.mu.Lock()
	over := t.over || t.stopped
	s.mu.Unlock()
	if over {
		return idle
	}
	// A message cannot be taken back half written, so the end of ctx does not count now.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), addLimit)
	defer cancel()
	raw, err := s.client.Call(ctx, "_session/steering", map[string]any{"sessionId": id, "prompt": prompt,
		"_meta": map[string]any{"steering": map[string]string{"idleBehavior": "promptRequired"}}})
	var refused *wire.Error
	switch {
	case errors.As(err, &refused):
		return &Problem{Text: s.refusal(refused).text}
	case errors.Is(err, wire.ErrNotSent):
		return idle
	case err != nil:
		return nil
	}
	var in struct {
		Outcome string `json:"outcome"`
	}
	_ = json.Unmarshal(raw, &in)
	switch in.Outcome {
	case "promptRequired":
		return idle
	case "failed":
		return &Problem{Text: s.kind.title + " did not take the message."}
	}
	return nil
}
