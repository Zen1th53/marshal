package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/Zen1th53/marshal/internal/legacycentre"
)

// legacyChoice says how a start goes on after looking for a Marshal of an
// earlier version in the project.
type legacyChoice int

const (
	// legacyLeave: do not open the project here. The owner finishes in the
	// earlier Marshal, or something else holds the project.
	legacyLeave legacyChoice = iota
	// legacyOpen: nothing is in the way.
	legacyOpen
	// legacyOpenNewConversation: open, but do not continue the saved
	// conversation. A program of the earlier Marshal may still be in it.
	legacyOpenNewConversation
)

// Replaced in tests.
var (
	legacyDetect      = legacycentre.Detect
	legacyStop        = legacycentre.Centre.Stop
	legacyCommands    = legacycentre.Centre.AttachCommands
	legacyInteractive = func(c *command) bool { return c.isInteractiveTerminal() }
)

// chooseLegacyCentre looks for a Marshal of an earlier version in root and
// lets the owner decide. Call it only when no current background Marshal
// answers for the project. Without a terminal to ask on it changes nothing.
func (c *command) chooseLegacyCentre(ctx context.Context, root string) (legacyChoice, error) {
	centre, err := legacyDetect(root)
	if err != nil {
		return legacyLeave, fmt.Errorf("look for an earlier Marshal in this project: %w", err)
	}
	in := bufio.NewReader(c.stdin)
	if centre.State == legacycentre.Running {
		if !c.askLegacyStop(centre, in) {
			return legacyLeave, nil
		}
		fmt.Fprintln(c.stderr, "Stopping the older Marshal. This can take up to half a minute.")
		if err := legacyStop(centre, ctx); err != nil {
			return legacyLeave, fmt.Errorf("could not stop the older Marshal; nothing was opened here: %w", err)
		}
		fmt.Fprintln(c.stderr, "The older Marshal has stopped.")
		if centre, err = legacyDetect(root); err != nil {
			return legacyLeave, fmt.Errorf("check that the earlier Marshal ended: %w", err)
		}
	}
	switch centre.State {
	case legacycentre.Gone:
		return legacyOpen, nil
	case legacycentre.Leftover:
		return c.askLegacyLeftover(centre, in), nil
	default:
		fmt.Fprintln(c.stderr, "Another Marshal is working in this project, and this one cannot tell which. Close it where it is open, then run marshal again. Nothing was changed.")
		return legacyLeave, nil
	}
}

// askLegacyStop offers the two choices for a running earlier Marshal and
// reports whether the owner chose, and confirmed, to stop it.
func (c *command) askLegacyStop(centre legacycentre.Centre, in *bufio.Reader) bool {
	fmt.Fprintln(c.stderr, "An older version of Marshal is still running in this project.")
	fmt.Fprintln(c.stderr, "\n  1  Finish there. Nothing is stopped.")
	c.printLegacyCommands(centre, "     ", "Go to the terminal where it is open.")
	fmt.Fprintln(c.stderr, "  2  Stop it and continue here.")
	if os.Getenv(centreInstanceEnv) != "" {
		// This terminal is a window the older Marshal opened.
		fmt.Fprintln(c.stderr, "     This window belongs to it and closes too. Then run marshal in another terminal.")
	}
	if !legacyInteractive(c) {
		fmt.Fprintln(c.stderr, "\nNothing was changed. To choose, run marshal in a terminal.")
		return false
	}
	if askLegacy(c, in, "\nType 1 or 2 [1]: ", "1", "1", "2") != "2" {
		fmt.Fprintln(c.stderr, "The older Marshal keeps running. When you have finished there, run marshal here again.")
		return false
	}
	answer := askLegacy(c, in, "Stop the older Marshal now? Its chat and any running work stop; what is saved is kept. [y/N] ", "n", "y", "yes", "n", "no")
	if !strings.HasPrefix(answer, "y") {
		fmt.Fprintln(c.stderr, "Nothing was stopped. The older Marshal keeps running.")
		return false
	}
	return true
}

// askLegacyLeftover tells what an earlier Marshal may have left running. Only
// a possible conversation needs a decision.
func (c *command) askLegacyLeftover(centre legacycentre.Centre, in *bufio.Reader) legacyChoice {
	for _, process := range centre.Processes {
		fmt.Fprintln(c.stderr, legacyProcessLine(process))
	}
	if !centre.ConversationMayRun() {
		return legacyOpen
	}
	fmt.Fprintln(c.stderr, "The saved conversation is not continued while it may be open there: two programs in one conversation would damage it.")
	if !legacyInteractive(c) {
		fmt.Fprintln(c.stderr, "\nNothing was changed. To choose, run marshal in a terminal.")
		return legacyLeave
	}
	fmt.Fprintln(c.stderr, "\n  1  Start a new conversation here.")
	fmt.Fprintln(c.stderr, "  2  Not now. Close the old one first, then run marshal again.")
	c.printLegacyCommands(centre, "     ", "")
	if askLegacy(c, in, "\nType 1 or 2 [1]: ", "1", "1", "2") != "1" {
		return legacyLeave
	}
	return legacyOpenNewConversation
}

func legacyProcessLine(process legacycentre.Process) string {
	what := "A program"
	switch process.Kind {
	case legacycentre.Chat:
		what = "The chat"
	case legacycentre.Worker:
		what = "A worker"
	}
	if process.Provider != "" {
		what += " (" + process.Provider + ")"
	}
	state := "may still be running"
	if process.Proven {
		state = "is still running"
	}
	return fmt.Sprintf("%s of an older Marshal %s: process %d.", what, state, process.PID)
}

func (c *command) printLegacyCommands(centre legacycentre.Centre, indent, none string) {
	commands := legacyCommands(centre)
	switch len(commands) {
	case 0:
		if none != "" {
			fmt.Fprintln(c.stderr, indent+none)
		}
		return
	case 1:
		fmt.Fprintln(c.stderr, indent+"To open it, type this in a terminal:")
	default:
		fmt.Fprintln(c.stderr, indent+"To open it, type one of these in a terminal:")
	}
	for _, command := range commands {
		fmt.Fprintln(c.stderr, indent+"  "+command)
	}
}

// askLegacy asks until the answer is one of the allowed ones. An empty line
// takes the default. When the input ends, the answer is "", which no caller
// takes as consent.
func askLegacy(c *command, in *bufio.Reader, question, byDefault string, allowed ...string) string {
	for {
		fmt.Fprint(c.stderr, question)
		line, err := in.ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		if answer == "" && err == nil {
			return byDefault
		}
		for _, word := range allowed {
			if answer == word {
				return answer
			}
		}
		if err != nil {
			fmt.Fprintln(c.stderr)
			return ""
		}
	}
}
