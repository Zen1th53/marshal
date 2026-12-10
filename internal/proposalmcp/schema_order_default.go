//go:build governed

package proposalmcp

var editionManualChatStages []string

// orderActionKeys: the governed edition keeps the written scope and check
// required when the owner names a worker.
var orderActionKeys = []string{"title", "instructions", "acceptance", "files", "check", "provider?", "model?", "effort?"}
