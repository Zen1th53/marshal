package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// statesHookBudget is how long the hook may run before it gives up silently.
const statesHookBudget = 150 * time.Millisecond

// maxStatesHookRunes bounds what the hook prints, whatever the file holds.
const maxStatesHookRunes = 800

// isStatesHook reports whether args are `mcp states-hook …`. It is checked
// first in Execute so the hook skips crash reporting, telemetry and every
// store open: it only reads the cache file the running Marshal keeps.
func isStatesHook(args []string) bool {
	return len(args) >= 2 && args[0] == "mcp" && args[1] == "states-hook"
}

// runStatesHook is Claude Code's UserPromptSubmit hook for the planner: it
// prints the "Task states now: …" line as additional context. It never blocks
// the owner's prompt: on any problem (no file, a stale file, a dead Marshal,
// bad flags, a panic, running late) it prints nothing and exits 0. It does not
// read stdin and writes nothing to stderr.
//
// Flags: --project <root>; --owner-pid <pid> of the Marshal that started the
// planner (once that process is gone the session is over); --not-before <unix
// ms>, when that Marshal started (a cache file written earlier is older than
// the run and is not printed).
func runStatesHook(args []string, stdout io.Writer) int {
	defer func() { _ = recover() }()
	ctx, cancel := context.WithTimeout(context.Background(), statesHookBudget)
	defer cancel()
	done := make(chan string, 1)
	go func() {
		defer func() {
			if recover() != nil {
				done <- ""
			}
		}()
		done <- statesHookOutput(args)
	}()
	select {
	case out := <-done:
		if out != "" {
			_, _ = io.WriteString(stdout, out)
		}
	case <-ctx.Done():
	}
	return 0
}

func statesHookOutput(args []string) string {
	root, ownerPID, notBefore := "", 0, int64(0)
	for i := 2; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--project" && i+1 < len(args):
			i++
			root = args[i]
		case strings.HasPrefix(a, "--project="):
			root = strings.TrimPrefix(a, "--project=")
		case a == "--owner-pid" && i+1 < len(args):
			i++
			ownerPID, _ = strconv.Atoi(args[i])
		case strings.HasPrefix(a, "--owner-pid="):
			ownerPID, _ = strconv.Atoi(strings.TrimPrefix(a, "--owner-pid="))
		case a == "--not-before" && i+1 < len(args):
			i++
			notBefore, _ = strconv.ParseInt(args[i], 10, 64)
		case strings.HasPrefix(a, "--not-before="):
			notBefore, _ = strconv.ParseInt(strings.TrimPrefix(a, "--not-before="), 10, 64)
		}
	}
	if root == "" {
		return ""
	}
	if ownerPID > 0 {
		proc, err := os.FindProcess(ownerPID)
		if err != nil {
			return ""
		}
		// EPERM means the process exists (another user's): not gone.
		if err := proc.Signal(syscall.Signal(0)); err != nil && !errors.Is(err, syscall.EPERM) {
			return ""
		}
	}
	data, err := os.ReadFile(statepath.Path(root, app.TaskStatesCacheFile))
	if err != nil {
		return ""
	}
	var cache app.TaskStatesCache
	if json.Unmarshal(data, &cache) != nil || !strings.HasPrefix(cache.Line, "Task states now:") {
		return ""
	}
	// A file written before the Marshal that started the planner was not
	// written by it: nothing is better than another session's states.
	if cache.At < notBefore {
		return ""
	}
	line := cache.Line
	if r := []rune(line); len(r) > maxStatesHookRunes {
		line = string(r[:maxStatesHookRunes]) + "…"
	}
	out, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":     "UserPromptSubmit",
		"additionalContext": line,
	}})
	if err != nil {
		return ""
	}
	return string(out) + "\n"
}
