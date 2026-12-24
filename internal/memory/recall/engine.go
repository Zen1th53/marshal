package recall

import (
	"context"
	"fmt"
	"io"

	"github.com/Zen1th53/marshal/internal/memory/recall/tools"
)

// toolLimit is how many characters of memories one memory_recall gives. The
// longest memory fits in it.
const toolLimit = 6000

// Engine is what the MCP server for an engine needs.
type Engine struct {
	Kept func() ([]Memory, error)
	// Propose leaves a candidate for the user and returns the sentence for the engine.
	Propose func(title, body, kind string) (string, error)
}

// Answer answers one MCP message; nil when it needs no answer.
func (e Engine) Answer(ctx context.Context, message []byte) []byte {
	return e.server().Answer(ctx, message)
}

// Serve answers MCP messages, one per line, until in ends or ctx is cancelled.
func (e Engine) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	return e.server().Serve(ctx, in, out)
}

func (e Engine) server() tools.Server {
	return tools.Server{Kinds: kindOrder, Remember: e.Propose, Recall: e.recall}
}

func (e Engine) recall(question string) (string, error) {
	kept, err := e.Kept()
	if err != nil && len(kept) == 0 {
		return "", err
	}
	found := Fit(kept, question, toolLimit)
	switch {
	case len(found.Memories) == 0:
		return "Nothing that is kept fits this question.", nil
	case found.Left > 0:
		return fmt.Sprintf("%s%d more fit but are left out for length; ask a narrower question to get them.", found.Text, found.Left), nil
	}
	return found.Text, nil
}
