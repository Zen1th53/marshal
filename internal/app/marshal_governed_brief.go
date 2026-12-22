package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// governedBriefBytes bounds the approved plan note and return reasons added
// to a Process 05 worker's provider context. The accepted architecture slice
// has its own bound in archconform.TaskBriefLimit.
const governedBriefBytes = 4096

var errGovernedBriefTooLarge = errors.New("governed worker brief exceeds its bound")

// governedNoteHeader introduces the approved plan note. Approved instructions
// refer to it as tasks/<id>.md, a file of the private plan pack that the
// worker's worktree never contains, so its text is delivered here instead.
func governedNoteHeader(taskID string) string {
	return fmt.Sprintf("\nApproved plan note tasks/%s.md (the file is not in your worktree; this is its full approved text):\n", taskID)
}

const governedReturnedHeader = "\nEarlier attempts at this task were returned for these reasons. Address each one:\n"

// governedPlanNoteBlock renders the whole approved note or fails closed: a
// note is never cut or dropped, because its required paths and its "leave
// alone" list are what the worker is held to.
func governedPlanNoteBlock(taskID, note string) (string, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return "", nil
	}
	block := governedNoteHeader(taskID) + note + "\n"
	if len(block) > governedBriefBytes {
		return "", model.NewLimitError(
			fmt.Errorf("%w: approved plan note tasks/%s.md needs %d bytes, a governed worker brief carries at most %d; shorten the note and amend the plan", errGovernedBriefTooLarge, taskID, len(block), governedBriefBytes),
			model.Limit{
				Kind:        "worker_brief",
				Subject:     "approved plan note tasks/" + taskID + ".md",
				ActualBytes: int64(len(block)),
				CapBytes:    governedBriefBytes,
				Action:      "Shorten tasks/" + taskID + ".md and amend the plan, approve it, then /marshal use-plan.",
			},
		)
	}
	return block, nil
}

// renderGovernedBrief adds the newest return reasons that fit after the note.
// Older reasons that do not fit are counted with a pointer to the task's
// durable review history, never silently lost.
func renderGovernedBrief(taskID, note string, returned []string) (string, error) {
	block, err := governedPlanNoteBlock(taskID, note)
	if err != nil {
		return "", err
	}
	var reasons []string
	for _, reason := range returned {
		if reason = strings.TrimSpace(reason); reason != "" {
			reasons = append(reasons, reason)
		}
	}
	if len(reasons) == 0 {
		return block, nil
	}
	omittedLine := func(n int) string {
		return fmt.Sprintf("- (%d older reasons omitted; inspect task %s durable review history for earlier attempts)\n", n, taskID)
	}
	room := governedBriefBytes - len(block) - len(governedReturnedHeader) - len(omittedLine(len(reasons)))
	var kept []string
	used := 0
	for i := len(reasons) - 1; i >= 0; i-- {
		line := "- " + reasons[i] + "\n"
		if used+len(line) > room {
			break
		}
		kept = append([]string{line}, kept...)
		used += len(line)
	}
	if len(kept) == 0 {
		// Even if the newest return reason alone exceeds the remaining space,
		// keep a valid-UTF-8 summary or pointer to the durable review history
		// when room permits rather than dropping return feedback silently.
		pointer := fmt.Sprintf("\n(%d return reasons omitted to keep the approved plan note whole; inspect task %s durable review history)\n", len(reasons), taskID)
		if len(block)+len(pointer) <= governedBriefBytes {
			newest := reasons[len(reasons)-1]
			suffix := fmt.Sprintf("... [trimmed; inspect task %s durable review history]\n", taskID)
			older := ""
			if len(reasons) > 1 {
				older = omittedLine(len(reasons) - 1)
			}
			prefix := governedReturnedHeader + older + "- "
			if avail := governedBriefBytes - len(block) - len(prefix) - len(suffix); avail > 0 {
				return block + prefix + trimUTF8Prefix(newest, avail) + suffix, nil
			}
			return block + pointer, nil
		}
		return block, nil
	}
	block += governedReturnedHeader
	if omitted := len(reasons) - len(kept); omitted > 0 {
		block += omittedLine(omitted)
	}
	return block + strings.Join(kept, ""), nil
}

// validateGovernedPlanNotes refuses a draft whose governed task note could
// never be delivered, before anything is approved or dispatched.
func validateGovernedPlanNotes(pack *marshal.PlanPack, tasks []marshal.Task) error {
	if pack == nil {
		return nil
	}
	for _, t := range tasks {
		if t.Mode != marshal.Governed {
			continue
		}
		if _, err := governedPlanNoteBlock(t.PlanTaskID, pack.Tasks[t.PlanTaskID]); err != nil {
			return err
		}
	}
	return nil
}

type process05WorkerChoiceKey struct{}

type process05WorkerChoice struct {
	canonicalTaskID string
	choice          marshal.WorkerChoice
}

func process05BoundWorkerChoice(ctx context.Context, task execution.TaskExecution) marshal.WorkerChoice {
	bound, ok := ctx.Value(process05WorkerChoiceKey{}).(process05WorkerChoice)
	if !ok || bound.canonicalTaskID == "" || bound.canonicalTaskID != task.CanonicalTaskID ||
		bound.choice.Provider != marshal.WorkerProviderID(task.AssignedHarness) ||
		bound.choice.ModelArg != "" && bound.choice.ModelArg != task.AssignedModel {
		return marshal.WorkerChoice{}
	}
	return bound.choice
}

func process05WorkerEffort(ctx context.Context, task execution.TaskExecution) string {
	return process05BoundWorkerChoice(ctx, task).EffortArg
}

func process05WorkerModelEffort(ctx context.Context, task execution.TaskExecution, model string) string {
	return process05BoundWorkerChoice(ctx, task).ModelStartEffort(model)
}

type process05BriefKey struct{}

type process05Brief struct {
	taskID string
	text   string
}

// withProcess05Brief binds a rendered brief to one plan task of the governed
// dispatch; a provider turn for any other task never receives it.
func withProcess05Brief(ctx context.Context, taskID, text string) context.Context {
	if text == "" {
		return ctx
	}
	return context.WithValue(ctx, process05BriefKey{}, process05Brief{taskID: taskID, text: text})
}

func process05BriefFor(ctx context.Context, task execution.TaskExecution) string {
	brief, ok := ctx.Value(process05BriefKey{}).(process05Brief)
	if !ok || brief.taskID == "" || brief.taskID != task.TaskID {
		return ""
	}
	return brief.text
}

func process05WorkspaceBrief(ctx context.Context, task execution.TaskExecution) (string, error) {
	brief := process05BriefFor(ctx, task)
	if task.RebuildReplay == nil {
		return brief, nil
	}
	conflicts, err := worktree.ConflictBrief(ctx, task.WorktreePath)
	if err != nil {
		return "", err
	}
	return "\n" + task.RebuildReplay.Brief() + conflicts + brief, nil
}

// process05Brief renders the governed brief for a Process 05 dispatch from
// the plan pack stored with the approved run and the task's durable return
// reasons. The pack digest is checked; the note passes the evidence
// sanitizer so a known secret never reaches a provider.
func (r *Runtime) process05Brief(ctx context.Context, s *MarshalService, runID string, run marshal.Run, task marshal.Task) (string, error) {
	pack, err := s.refreshPlanPack(runID, run)
	if err != nil {
		return "", err
	}
	note := ""
	if pack != nil {
		note = pack.Tasks[task.PlanTaskID]
	}
	returned, err := s.taskReturnReasons(ctx, runID, task)
	if err != nil {
		return "", err
	}
	text, err := renderGovernedBrief(task.PlanTaskID, note, returned)
	if err != nil {
		return "", err
	}
	// Architecture has its own bound (archconform.TaskBriefLimit), so it does
	// not displace the full approved note or the bounded return reasons.
	// A task whose rules do not fit whole is not sent with part of them;
	// only Manual work carries on with the refusal as its architecture text.
	architecture, required, err := s.taskArchitectureSlice(ctx, task)
	if err != nil {
		if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
			return "", fmt.Errorf("process 05: task %s: %w", task.PlanTaskID, err)
		}
		architecture = "ARCHITECTURE FOR THIS TASK: refused: " + err.Error() + "\n"
	}
	if required {
		if s.defersArchitecture(ctx, run) {
			architecture = advisoryTaskArchitecture(architecture)
		}
		text += "\n" + architecture
	}
	if text == "" {
		return "", nil
	}
	clean, err := r.sanitizeProviderOutput(ctx, []byte(text))
	if err != nil {
		return "", fmt.Errorf("process 05: governed brief for task %s rejected by the evidence sanitizer: %w", task.PlanTaskID, err)
	}
	return string(clean), nil
}
