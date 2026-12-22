package marshal

import "github.com/Zen1th53/marshal/internal/workerlaunch"

// OperatorFolderRefusal is what the owner and the agent read when an agent asks
// for the folder with the owner's credential. No approval changes it.
const OperatorFolderRefusal = "This folder has the owner's key to Marshal, so no agent opens it."

// ClaudeOperatorDenyRules are the Claude Code deny rules for that folder. They
// match the text of a command, so they stop the plain ways to it only.
func ClaudeOperatorDenyRules() []string {
	folder := "~/" + workerlaunch.OperatorFolder + "/**"
	return []string{"Read(" + folder + ")", "Edit(" + folder + ")", "Bash(*" + workerlaunch.OperatorFolder + "*)"}
}
