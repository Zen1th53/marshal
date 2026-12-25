package recall

import (
	"context"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/memory/recall/tools"
)

// toolLimit is how many characters of memories one memory_recall gives. The
// longest memory fits in it.
const toolLimit = 6000

// Engine is what the MCP server for an engine needs.
type Engine struct {
	Kept func() ([]Memory, error)
	// Propose leaves a candidate for the user and returns the sentence for the engine.
	// It gets the title of the memory that this one takes the place of, or "".
	Propose func(title, body, kind, replaces string) (string, error)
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

// ToolTitle says what a call of one of the two tools does; "" for another tool.
func ToolTitle(tool string, arguments []byte) string { return tools.Title(tool, arguments) }

const (
	nothingKept = "Nothing is kept so far, so there is nothing to look up yet."
	allGiven    = "All notes that are kept so far stand here, so there are no others to look up.\n"
)

// Introduce returns when to use the two tools, and after it the block of Block, at
// most limit characters together. Without room for both the notes go alone. When
// kept is known to be all, it also says when there is nothing to look up.
func Introduce(kept []Memory, all bool, limit int) string {
	text := introduce(tools.Guide, blockMore, kept, limit)
	more := ""
	switch {
	case !all:
	case len(kept) == 0 && text != "":
		more = "\n\n" + nothingKept
	case text == tools.Guide+"\n\n"+Block(kept, math.MaxInt):
		more = allGiven
	}
	if utf8.RuneCountInString(text+more) > limit {
		return text
	}
	return text + more
}

const withoutTools = "This project has a memory that outlasts conversations. You cannot save anything in it. " +
	"When the user asks you to remember something, say that the first model of this conversation can save it, and do not say that you will remember it."

// IntroduceWithoutTools is Introduce for the second of two models, which has neither
// of the two tools.
func IntroduceWithoutTools(kept []Memory, limit int) string {
	return introduce(withoutTools, blockMorePlain, kept, limit)
}

func introduce(guide, left string, kept []Memory, limit int) string {
	room := limit - utf8.RuneCountInString(guide+"\n\n")
	if room < 0 {
		return block(kept, limit, left)
	}
	notes := block(kept, room, left)
	if notes == "" {
		if alone := block(kept, limit, left); alone != "" {
			return alone
		}
		return guide
	}
	return guide + "\n\n" + notes
}

func (e Engine) recall(question string) (string, error) {
	kept, err := e.Kept()
	if err != nil && len(kept) == 0 {
		return "", err
	}
	if strings.TrimSpace(question) == "" { // some engines ask so; an error would only cost them another round
		if notes := Block(kept, toolLimit); notes != "" {
			return notes, nil
		}
		return nothingKept, nil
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
