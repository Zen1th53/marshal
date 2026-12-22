package app

import (
	"encoding/json"
	"runtime"
	"strings"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// EngineBoundaryRefusal returns the owner's sentence when an engine could not
// work because the governed boundary refused its own sandbox or its name
// lookups, and "" otherwise. text is the CLI's own diagnostic, never what a
// model said. Without that boundary the same words have another cause.
func EngineBoundaryRefusal(provider, text string) string {
	if !workerlaunch.OSConfinement || runtime.GOOS != "linux" {
		return ""
	}
	return engineBoundaryRefusal(provider, text)
}

func engineBoundaryRefusal(provider, text string) string {
	if provider != "codex" {
		return ""
	}
	const instead = "; the default edition runs Codex without that boundary, and this step works there."
	for _, line := range strings.Split(strings.ToLower(text), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "bwrap: ") && (strings.Contains(line, "permission denied") || strings.Contains(line, "operation not permitted")):
			return "Codex could not start its own sandbox because the governed edition's boundary does not let one start inside it" + instead
		case strings.Contains(line, "workspace routing discovery"), strings.Contains(line, "failed to lookup address information"):
			return "Codex could not look up its server's address because the governed edition's boundary refuses the way it asks" + instead
		}
	}
	return ""
}

// codexDiagnostics is what the Codex CLI itself reported in its event stream:
// its errors and the output of commands that failed. Messages of the model are
// left out.
func codexDiagnostics(stdout []byte) string {
	var out []string
	for _, line := range strings.Split(string(stdout), "\n") {
		var event struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
			Item struct {
				Type     string `json:"type"`
				Output   string `json:"aggregated_output"`
				ExitCode *int   `json:"exit_code"`
			} `json:"item"`
		}
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		switch {
		case event.Type == "error":
			out = append(out, event.Message)
		case event.Type == "turn.failed":
			out = append(out, event.Error.Message)
		case event.Type == "item.completed" && event.Item.Type == "command_execution" && event.Item.ExitCode != nil && *event.Item.ExitCode != 0:
			out = append(out, event.Item.Output)
		}
	}
	return strings.Join(out, "\n")
}
