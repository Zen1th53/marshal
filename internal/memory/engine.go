package memory

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/Zen1th53/marshal/internal/memory/recall"
)

// startWord is the first argument of this program when an engine starts it for
// the memory tools. No user types it.
const startWord = "memory-tools"

// ToolsStart returns how an engine starts the MCP server for one conversation.
// The folder is the project's, as an absolute path.
func (h *Head) ToolsStart(folder, conversation string) (Start, error) {
	program, err := os.Executable()
	if err != nil {
		return Start{}, fmt.Errorf("Marshal could not find its own program: %w", err)
	}
	return Start{Name: "marshal-memory", Command: program, Args: []string{startWord, folder, conversation}}, nil
}

// ToolsStarted reports whether this program was started with the arguments of
// ToolsStart, and gives back what was in them.
func ToolsStarted(args []string) (folder, conversation string, ok bool) {
	if len(args) != 3 || args[0] != startWord {
		return "", "", false
	}
	return args[1], args[2], true
}

// ToolTitle is what a user reads for a call of a memory tool, for example
// "Remember: Deployment schedule"; "" when the tool is not of this branch. The tool
// is its bare name, and the arguments are the call's as JSON, or nil when they are
// not known yet. Every result of the server carries the same title in
// _meta["marshal/title"], but an engine tells of a call before there is a result.
func ToolTitle(tool string, arguments []byte) string { return recall.ToolTitle(tool, arguments) }

// ServeTools is the MCP server over stdio. It ends when in ends or ctx is cancelled.
func (h *Head) ServeTools(ctx context.Context, conversation string, in io.Reader, out io.Writer) error {
	return h.engine(conversation).Serve(ctx, in, out)
}

// AnswerTools is the same server inside this process: one MCP message in, its
// answer out, nil when the message needs none.
func (h *Head) AnswerTools(ctx context.Context, conversation string, message []byte) []byte {
	return h.engine(conversation).Answer(ctx, message)
}

func (h *Head) engine(conversation string) recall.Engine {
	return recall.Engine{
		Kept: func() ([]recall.Memory, error) {
			kept, _, err := h.kept()
			return kept, err
		},
		Propose: func(title, body, kind string) (string, error) {
			m, err := h.Propose(Text{title, body, Kind(kind)}, Agent, conversation)
			if err != nil {
				return "", err
			}
			if m.Kept {
				return "The project already remembers this.", nil
			}
			return "Proposed. It is not remembered yet: it waits for the user to keep or drop it. Tell them so in a few words.", nil
		},
	}
}
