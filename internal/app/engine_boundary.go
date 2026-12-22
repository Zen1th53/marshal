package app

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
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

// confinedCommandError is a command the task boundary cannot start.
type confinedCommandError string

func (e confinedCommandError) Error() string { return string(e) }

// confinedNodeScriptRefusal refuses a command the task boundary cannot start:
// a Node.js script needs an interpreter outside the folders a task sees, and
// npm's Codex command also needs the package beside it. Neither is mounted.
func confinedNodeScriptRefusal(provider, binary string) error {
	if !workerlaunch.OSConfinement || runtime.GOOS != "linux" {
		return nil
	}
	return nodeScriptRefusal(provider, binary, []string{"/usr/bin", "/bin"})
}

func nodeScriptRefusal(provider, binary string, visible []string) error {
	resolved, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return nil // the launch itself reports a missing command
	}
	file, err := os.Open(resolved)
	if err != nil {
		return nil
	}
	defer file.Close()
	line, _ := bufio.NewReaderSize(file, 256).ReadSlice('\n')
	words := strings.Fields(strings.TrimPrefix(string(line), "#!"))
	if !strings.HasPrefix(string(line), "#!") || len(words) == 0 || filepath.Base(words[len(words)-1]) != "node" {
		return nil
	}
	if provider == "codex" {
		return confinedCommandError("this Codex was installed with npm, and the governed edition's boundary does not show a task the Node.js files that command needs; use Codex's native program instead, or the default edition")
	}
	for _, dir := range visible {
		if _, err := os.Stat(filepath.Join(dir, "node")); err == nil {
			return nil
		}
	}
	return confinedCommandError("the " + provider + " command is a Node.js script, and the governed edition's boundary does not show a task the Node.js it needs; use " + provider + "'s native program instead, or the default edition")
}
