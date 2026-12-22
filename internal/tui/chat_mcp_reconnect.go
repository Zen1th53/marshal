package tui

import (
	"context"
	"errors"
	"fmt"
)

// errChatMCPBindingMismatch is still compared by the recovery of windows; no
// chat reports it. The last caller's change removes it.
var errChatMCPBindingMismatch = errors.New("saved MCP conversation belongs to another project, provider or window")

const chatMCPRepairInstructions = "Close the old chat window, then run /marshal chat to continue the conversation with a fresh connection."

// restoreRecoveredChatMCP gives a chat window of an earlier version no
// connection: only the chat Marshal launches itself can propose or decide. It
// is no failure either, so the chat can still be started here. The last
// caller's change removes it.
func (w *Workspace) restoreRecoveredChatMCP(context.Context, string, any, chatBinding) error {
	return nil
}

// The chat inbox is file-backed so the repair note remains readable even when
// the chat's MCP transport is the part that has failed.
func (w *Workspace) chatMCPRecoveryFailed(root string, cause error) {
	message := fmt.Sprintf("Marshal chat MCP restore failed: %s. Conversation preserved. %s", RedactContent(cause.Error(), nil), chatMCPRepairInstructions)
	w.RecordActivity(message)
	w.noteMCPFailure("The Marshal chat lost its MCP connection. " + chatMCPRepairInstructions)
	view, err := openMarshalInbox(root)
	if err == nil {
		err = view.write("\n## runtime · chat MCP recovery\n\n" + message + "\n")
	}
	if err != nil {
		w.RecordActivity("Marshal chat recovery note could not be written: " + RedactContent(err.Error(), nil))
	}
}
