package recall

import (
	"context"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/memory/recall/tools"
)

// toolLimit is how many characters of memories one memory_recall gives. The
// longest memory fits in it.
const toolLimit = 6000

// Engine is what the MCP server for an engine needs.
type Engine struct {
	// Kept returns the notes that may be told. whole is false when others are withheld.
	Kept func() (kept []Memory, whole bool, err error)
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
	nothingKept   = "Nothing is kept so far, so there is nothing to look up yet."
	nothingShared = "No kept note can be shared with you now."
	allGiven      = "All notes that are kept so far stand here, so there are no others to look up.\n"
)

// Introduce returns when to use the two tools, and after it the kept memories, at
// most limit characters together. Without room for both the notes go alone. When
// kept is known to be all, it also says when there is nothing to look up.
func Introduce(kept []Memory, all bool, limit int) Found {
	return introduce(tools.Guide, kept, all, limit)
}

// IntroduceToSecond is Introduce for the second of two models, which can save nothing and
// may have no tool to look with.
func IntroduceToSecond(kept []Memory, all bool, limit int) string {
	return introduce(tools.ReadingGuide, kept, all, limit).Text
}

func introduce(guide string, kept []Memory, all bool, limit int) Found {
	room := limit - utf8.RuneCountInString(guide+"\n\n")
	if room < 0 {
		return block(kept, limit)
	}
	notes := block(kept, room)
	more := allGiven
	if len(notes.Memories) == 0 {
		if alone := block(kept, limit); len(alone.Memories) > 0 {
			return alone
		}
		notes.Text = guide
		more = "\n\n" + nothingKept
	} else {
		notes.Text = guide + "\n\n" + notes.Text
	}
	if all && notes.Left == 0 && utf8.RuneCountInString(notes.Text+more) <= limit {
		notes.Text += more
	}
	return notes
}

func (e Engine) recall(question string) (string, error) {
	kept, whole, err := e.Kept()
	if err != nil && len(kept) == 0 {
		return "", err
	}
	if strings.TrimSpace(question) == "" { // some engines ask so; an error would only cost them another round
		if notes := block(kept, toolLimit).Text; notes != "" {
			return notes, nil
		}
		if !whole {
			return nothingShared, nil
		}
		return nothingKept, nil
	}
	found := fillSaying(fitting(kept, question), toolLimit, "More notes fit. Ask a narrower question to find them.")
	if len(found.Memories) == 0 && !whole {
		return "No note that can be shared with you fits this question.", nil
	}
	if len(found.Memories) == 0 {
		return "Nothing that is kept fits this question.", nil
	}
	return found.Text, nil
}
