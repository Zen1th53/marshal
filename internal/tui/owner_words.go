package tui

import (
	"fmt"
	"regexp"
	"strings"
)

// Words the owner reads in place of the runtime's internal ones. Stored
// records and codes keep the internal form; only what is shown is reworded.

// runActionDoneWords is what a run action that was applied says on the run's
// panel.
func runActionDoneWords(operation string) string {
	switch operation {
	case "return":
		return "task sent back for another build"
	case "retry":
		return "task starts again"
	case "reassign":
		return "task given to another worker"
	case "cancel":
		return "task cancelled"
	case "accept":
		return "task accepted"
	case "stop":
		return "run stopped"
	}
	return "your command was applied"
}

// runActionResultText is the Web Board's answer to a run action: the same
// owner words as the run's panel, as a sentence.
func runActionResultText(operation, state string) string {
	words := runActionDoneWords(operation)
	if state == "queued" {
		return "Your command is queued and waits for the run's current work."
	}
	return strings.ToUpper(words[:1]) + words[1:] + "."
}

// returnedTaskText is the Web Board's answer to a send-back. A Manual run parks
// the task until the owner orders its build, so the answer must not promise one.
func returnedTaskText(task string, manual bool) string {
	if !manual {
		return runActionResultText("return", "")
	}
	return task + " is sent back with your note. Nothing builds it yet: open Tasks and press Build again."
}

var (
	staleBaseCode    = regexp.MustCompile(`\bstale_base\b(:?)`)
	ownerRebuildText = regexp.MustCompile(`(?i)\bthe owner ordered another build\b`)
	fullRunIDText    = regexp.MustCompile(`\bRUN-[0-9]{6,}\b`)
)

// ownerWords words text for the owner: no internal codes, no full run ids.
// A run id the owner could type back (inside a /marshal line, or as the
// RUN/task form a build command takes) keeps its whole form.
func ownerWords(text string) string {
	if !strings.Contains(text, "stale_base") && !strings.Contains(text, "RUN-") && !strings.Contains(text, "ordered another build") {
		return text
	}
	text = staleBaseCode.ReplaceAllString(text, "the base moved; build it again$1")
	text = ownerRebuildText.ReplaceAllString(text, "sent back for another build")
	var out strings.Builder
	last := 0
	for _, at := range fullRunIDText.FindAllStringIndex(text, -1) {
		lineStart := strings.LastIndex(text[:at[0]], "\n") + 1
		typed := strings.Contains(text[lineStart:at[0]], "/marshal ")
		qualified := strings.HasPrefix(text[at[1]:], "/")
		if typed || qualified {
			continue
		}
		out.WriteString(text[last:at[0]])
		short := shortRunID(text[at[0]:at[1]])
		if strings.HasSuffix(strings.ToLower(text[:at[0]]), "run ") {
			short = strings.TrimPrefix(short, "run ")
		}
		out.WriteString(short)
		last = at[1]
	}
	out.WriteString(text[last:])
	return out.String()
}

// sessionOrdersWords is the Plan line of a run when other runs of this
// session exist: "this run: 1 task · 5 orders this session". "" when this run
// is the session's only one.
func sessionOrdersWords(in flowIn, thisRunTasks int) string {
	total := thisRunTasks
	others := 0
	for _, saved := range in.otherManualRuns() {
		if saved.thisSession {
			others++
			// The run's own tasks, as the home line counts them: Board rows
			// can undercount.
			total += max(len(saved.panel.run.Tasks), countTasks(saved.panel.Board.Tasks).total)
		}
	}
	if others == 0 || total <= thisRunTasks {
		return ""
	}
	return fmt.Sprintf("this run: %s · %s this session", countOf(thisRunTasks, "task"), countOf(total, "order"))
}
