package tui

import (
	"fmt"
)

const chatMCPRepairInstructions = "Close the old chat window, then run /marshal chat to continue the conversation with a fresh connection."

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
