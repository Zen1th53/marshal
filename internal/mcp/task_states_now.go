package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// The planner kept saying a task "isn't merged yet" right after it was merged,
// because it answered from memory. Every reply the Marshal's tools give
// therefore carries one line of the tasks' states as they are when the reply
// is made, so the planner has them without anything typed into the CLI.

const (
	// maxStatesNowTasks and maxStatesNowRunes cap the line, however many tasks
	// the run has.
	maxStatesNowTasks = 24
	maxStatesNowRunes = 600
	// statesNowWait bounds the read of the run for the line.
	statesNowWait = 3 * time.Second
)

// statesNowTool reports whether a tool's reply carries the line: the status
// and run digest reads and the order, merge and build tools (proposals and
// their receipts). Reads with their own wire budget (memory, knowledge,
// architecture, project contract) keep their single block.
func statesNowTool(name string) bool {
	switch name {
	case "marshal_status", "run_digest", "marshal_proposal_submit", "marshal_proposal_receipt":
		return true
	}
	return false
}

// marshalReplyContent is marshalResultContent with the "Task states now" line
// for those replies.
func (s *Server) marshalReplyContent(ctx context.Context, name, text string) []map[string]any {
	content := s.marshalResultContent(name, text)
	if s.role != "marshal" || !statesNowTool(name) {
		return content
	}
	line := map[string]any{"type": "text", "text": s.taskStatesNowLine(ctx)}
	// After the summary sentence when there is one, before the data.
	if len(content) > 1 {
		return append([]map[string]any{content[0], line}, content[1:]...)
	}
	return append([]map[string]any{line}, content...)
}

// taskStatesNowLine is the one-line "Task states now: …" for the run this
// server is bound to (the current run when unbound). It is always a line: with
// no run, or a run that cannot be read now, it says so.
func (s *Server) taskStatesNowLine(ctx context.Context) string {
	if s.runtime == nil {
		return "Task states now: unknown (no run is attached). Do not state a task's merge state from memory."
	}
	bare := s.runtime.Marshal()
	if bare == nil || bare.ProjectID == "" {
		return "Task states now: no run yet."
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), statesNowWait)
	defer cancel()
	var run marshal.Run
	runID := s.boundRunID
	if runID != "" {
		rec, err := s.runtime.Store().GetMarshalRun(ctx, bare.ProjectID, runID)
		if err != nil {
			return "Task states now: not readable at this moment; call marshal_status. Do not state a task's merge state from memory."
		}
		run = rec.Value
	} else {
		id, r, err := s.runtime.CurrentMarshalRun(ctx)
		if err != nil {
			return "Task states now: no run yet."
		}
		runID, run = id, r
	}
	var refused map[string]string
	if history, err := s.runtime.Store().MarshalDecisions(ctx, runID); err == nil {
		refused = app.MergeRefusals(history)
	}
	return taskStatesNow(run, refused)
}

// taskStatesNow words each task of run in the owner's terms, as one line. A
// task whose merge was refused says so with the reason, whatever its state is
// now: "order-3: merge refused (conflict with order-2), rebuilt, merged".
func taskStatesNow(run marshal.Run, refused map[string]string) string {
	if len(run.Tasks) == 0 {
		return "Task states now: no tasks yet."
	}
	parts := make([]string, 0, len(run.Tasks))
	for i, t := range run.Tasks {
		if i == maxStatesNowTasks {
			parts = append(parts, fmt.Sprintf("and %d more", len(run.Tasks)-i))
			break
		}
		words := taskNowWords(t)
		if reason := refused[t.PlanTaskID]; reason != "" {
			parts = append(parts, t.PlanTaskID+": "+app.RefusedMergeWords(reason, t.State == marshal.Merged, words))
			continue
		}
		parts = append(parts, t.PlanTaskID+" "+words)
	}
	text := redaction.RedactContent(strings.Join(strings.Fields(strings.Join(parts, "; ")), " "), nil)
	if r := []rune(text); len(r) > maxStatesNowRunes {
		text = string(r[:maxStatesNowRunes]) + "…"
	}
	return "Task states now: " + text + ". Do not state a task's merge state from memory."
}

// taskNowWords is a task's state in the owner's words: handed in, merged,
// dropped, failed its check. Fixed words only: a check's reason is tool output.
func taskNowWords(t marshal.Task) string {
	switch t.State {
	case marshal.Merged:
		return "merged"
	case marshal.Cancelled:
		return "dropped"
	case marshal.Queued:
		return "not started"
	case marshal.Dispatched:
		return "being built"
	case marshal.Returned:
		return "sent back for rework"
	case marshal.Reassigned:
		return "given to another worker"
	case marshal.Escalated:
		return "stopped, waits for the owner"
	case marshal.HandedIn, marshal.Accepted:
		if t.DoesNotCompile() != "" {
			return "handed in, does not compile"
		}
		if t.OwnerCheckOutcome() != "" {
			if state, _ := t.CheckStatus(); state == marshal.OwnerCheckFailed {
				return "handed in, failed its check"
			}
		}
		return "handed in"
	}
	return "state not known"
}
