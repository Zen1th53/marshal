package app

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// EngineBoundaryRefusal returns the owner's sentence when an engine could not
// work because the governed boundary refused its own sandbox or its name
// lookups, and "" otherwise. own is the CLI's own diagnostic, commands the
// output of commands it ran that failed; neither is what a model said. Without
// that boundary the same words have another cause.
func EngineBoundaryRefusal(provider, own, commands string) string {
	if !workerlaunch.OSConfinement || runtime.GOOS != "linux" || provider != "codex" {
		return ""
	}
	const instead = "; the default edition runs Codex without that boundary, and this step works there."
	for _, line := range strings.Split(strings.ToLower(own+"\n"+commands), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "bwrap: ") && (strings.Contains(line, "permission denied") || strings.Contains(line, "operation not permitted")) {
			return "Codex could not start its own sandbox because the governed edition's boundary does not let one start inside it" + instead
		}
	}
	// A download or a request that a command could not resolve is that
	// command's failure, not Codex's.
	own = strings.ToLower(own)
	if strings.Contains(own, "workspace routing discovery") || strings.Contains(own, "failed to lookup address information") {
		return "Codex could not look up its server's address. Either this computer has no network connection now, or the governed edition's boundary refuses the way Codex asks" + instead
	}
	return ""
}

// codexDiagnostics is what the Codex CLI itself reported in its event stream,
// and apart from it the output of commands that failed. Messages of the model
// are left out.
func codexDiagnostics(stdout []byte) (string, string) {
	var own, commands []string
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
			own = append(own, event.Message)
		case event.Type == "turn.failed":
			own = append(own, event.Error.Message)
		case event.Type == "item.completed" && event.Item.Type == "command_execution" && event.Item.ExitCode != nil && *event.Item.ExitCode != 0:
			commands = append(commands, event.Item.Output)
		}
	}
	return strings.Join(own, "\n"), strings.Join(commands, "\n")
}

// confinedCommandError is a command the task boundary cannot start.
type confinedCommandError string

func (e confinedCommandError) Error() string { return string(e) }

// confinedNodeScriptRefusal refuses a Node.js script the task boundary cannot
// start. A task sees the system folders, PATH /usr/bin:/bin and the command's
// own folder (internal/sandbox, cliInstallationMount): Node.js from anywhere
// else is missing there, and so is a package beside npm's Codex command.
func confinedNodeScriptRefusal(provider, binary string) error {
	if !workerlaunch.OSConfinement || runtime.GOOS != "linux" {
		return nil
	}
	return nodeScriptRefusal(provider, binary, []string{"/usr/bin", "/bin"}, []string{"/usr"})
}

func nodeScriptRefusal(provider, binary string, path, visible []string) error {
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
	node := slices.ContainsFunc(path, func(dir string) bool {
		_, err := os.Stat(filepath.Join(dir, "node"))
		return err == nil
	})
	packages := provider != "codex" || slices.ContainsFunc(visible, func(dir string) bool {
		return strings.HasPrefix(resolved, dir+string(filepath.Separator))
	})
	if node && packages {
		return nil
	}
	return confinedCommandError("the installed " + provider + " command is a Node.js script, and the governed edition's boundary does not show a task the Node.js files it needs; use the native " + provider + " program instead, or the default edition")
}
