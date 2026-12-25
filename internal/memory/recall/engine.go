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
	// It gets the title of the memory that this one takes the place of, or "". When it is
	// nil, the engine can only look.
	Propose func(title, body, kind, replaces string) (string, error)
}

// Serve answers MCP messages, one per line, until in ends or ctx is cancelled.
func (e Engine) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	return tools.Server{Kinds: kindOrder, Remember: e.Propose, Recall: e.recall}.Serve(ctx, in, out)
}

// ToolTitle says what a call of one of the two tools does; "" for another tool.
func ToolTitle(tool string, arguments []byte) string { return tools.Title(tool, arguments) }

const (
	nothingKept = "Nothing is kept so far, so there is nothing to look up yet."
	allGiven    = "All notes that are kept so far stand here, so there are no others to look up.\n"
)

// Introduce returns when to use the two tools, and after it the kept memories, at
// most limit characters together. Without room for both the notes go alone. When
// kept is known to be all, it also says when there is nothing to look up.
func Introduce(kept []Memory, all bool, limit int) string {
	return introduce(tools.Guide, kept, all, limit)
}

// IntroduceToSecond is Introduce for the second of two models, which can save nothing and
// may have no tool to look with.
func IntroduceToSecond(kept []Memory, all bool, limit int) string {
	return introduce(tools.ReadingGuide, kept, all, limit)
}

func introduce(guide string, kept []Memory, all bool, limit int) string {
	text := guided(guide, kept, limit)
	more := ""
	switch {
	case !all:
	case len(kept) == 0 && text != "":
		more = "\n\n" + nothingKept
	case text == guide+"\n\n"+block(kept, math.MaxInt):
		more = allGiven
	}
	if utf8.RuneCountInString(text+more) > limit {
		return text
	}
	return text + more
}

// guided puts the notes that have room after the guide.
func guided(guide string, kept []Memory, limit int) string {
	room := limit - utf8.RuneCountInString(guide+"\n\n")
	if room < 0 {
		return block(kept, limit)
	}
	notes := block(kept, room)
	if notes == "" {
		if alone := block(kept, limit); alone != "" {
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
		if notes := block(kept, toolLimit); notes != "" {
			return notes, nil
		}
		return nothingKept, nil
	}
	found := fill(fitting(kept, question), toolLimit)
	switch {
	case len(found.Memories) == 0:
		return "Nothing that is kept fits this question.", nil
	case found.Left > 0:
		return fmt.Sprintf("%s%d more fit but are left out for length; ask a narrower question to get them.", found.Text, found.Left), nil
	}
	return found.Text, nil
}
