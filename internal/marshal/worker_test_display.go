package marshal

import "github.com/Zen1th53/marshal/internal/redaction"

// DisplayWorkerTestCommand masks the saved prefix for owner-facing text and records.
func DisplayWorkerTestCommand(command string) string {
	if _, err := ParseWorkerTestPrefix(command); err != nil {
		return "[configured]"
	}
	return redaction.Private(command)
}
