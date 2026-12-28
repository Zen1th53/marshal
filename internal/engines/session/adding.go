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
// account at its next step. A *Problem with Uncertain set rules out an automatic retry.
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
	if ctx.Err() != nil {
		return &Problem{Text: "You stopped this message."}
	}
	s.mu.Lock()
	over := t.over || t.stopped
	t.coming.whole() // the engine can answer it with another message
	s.mu.Unlock()
	if over {
		return idle
	}
	// A message cannot be taken back half written, so the end of ctx does not count now.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), addLimit)
	defer cancel()
	raw, err := s.client.CallWhile(ctx, "_session/steering", map[string]any{"sessionId": id, "prompt": prompt,
		"_meta": map[string]any{"steering": map[string]string{"idleBehavior": "promptRequired"}}}, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !t.stopped && !t.over && !t.idle && t.written == written
	}, nil)
	uncertain := &Problem{Text: s.kind.title + " did not confirm whether it took the message.", Uncertain: true}
	var refused *wire.Error
	switch {
	case errors.As(err, &refused):
		return &Problem{Text: s.refusal(refused).text}
	case errors.Is(err, wire.ErrNotSent):
		return idle
	case err != nil:
		return uncertain
	}
	var in struct {
		Outcome string `json:"outcome"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return uncertain
	}
	switch in.Outcome {
	case "injected":
		return nil
	case "promptRequired":
		return idle
	case "failed":
		return &Problem{Text: s.kind.title + " did not take the message."}
	}
	return uncertain
}
