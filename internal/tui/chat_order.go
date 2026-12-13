package tui

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
	"github.com/Zen1th53/marshal/internal/webboard"
)

type chatOrderStep struct {
	stage string
	name  string
	again bool
}

const chatOrderVerbs = `merge|integrate|build|rebuild|review|accept`

var (
	chatOrderStage         = regexp.MustCompile(`(?i)(\s*,\s*(?:and\s+)?(?:then\s+)?|\s+(?:and\s+)?then\s+|\s+and\s+)(?:` + chatOrderVerbs + `)\s+`)
	chatOrderClause        = regexp.MustCompile(`(?i)^(` + chatOrderVerbs + `)\s+(.+?)(\s+(?:again|from scratch|without (?:the )?tests?|without (?:a )?review))?$`)
	chatOrderTaskSeparator = regexp.MustCompile(`(?i)\s*,\s*(?:and\s+)?|\s+and\s+`)
)

// parseChatOrder recognizes a whole order. Every clause must name its tasks
// explicitly and each expanded step must be a recognized Manual sentence.
func parseChatOrder(text string) []chatOrderStep {
	if strings.ContainsAny(text, "\r\n") || utf8.RuneCountInString(text) > webboard.SayMax {
		return nil
	}
	text = normalizeChatSentence(text)
	var clauses []string
	start := 0
	for _, match := range chatOrderStage.FindAllStringSubmatchIndex(text, -1) {
		clauses = append(clauses, text[start:match[0]])
		start = match[3]
	}
	clauses = append(clauses, text[start:])
	var steps []chatOrderStep
	for _, clause := range clauses {
		m := chatOrderClause.FindStringSubmatch(clause)
		if m == nil {
			return nil
		}
		for _, name := range chatOrderTaskSeparator.Split(m[2], -1) {
			s, ok := parseManualSentence(m[1] + " " + name + m[3])
			if !ok || s.task == "" {
				return nil
			}
			steps = append(steps, chatOrderStep{
				stage: strings.TrimPrefix(s.op, "manual/"),
				name:  s.task,
				again: strings.EqualFold(m[3], " again"),
			})
		}
	}
	if len(steps) < 2 {
		return nil
	}
	return steps
}

const chatOrderStarted = "Manual order started. Results for each task appear in Activity."

// startChatOrder binds the targets before launching the sequence. Each step
// enters the same runtime admission as a single owner order.
func (w *Workspace) startChatOrder(ctx context.Context, text string) (bool, error) {
	if isAutomaticProposalContext(ctx) {
		return false, nil
	}
	steps := parseChatOrder(text)
	if len(steps) == 0 {
		return false, nil
	}
	if manual, err := w.manualMode(ctx); err != nil || !manual {
		return err != nil, err
	}
	current, _, err := w.manualCommandTarget(ctx, "")
	if err != nil {
		return true, err
	}
	records, err := w.store.MarshalRuns(ctx, w.runtime.ProjectID())
	if err != nil {
		return true, err
	}
	runs := make(map[string]marshal.Run, len(records))
	for id, record := range records {
		runs[id] = record.Value
	}
	targets := make([]app.MarshalChatMergeTarget, len(steps))
	var merges []app.MarshalChatMergeTarget
	for i, step := range steps {
		name := step.name
		for _, task := range runs[current].Tasks {
			if strings.EqualFold(task.PlanTaskID, name) {
				name = task.PlanTaskID
				break
			}
		}
		run, found := pickTaskRun(runs, current, name)
		if !found {
			continue
		}
		targets[i] = app.MarshalChatMergeTarget{RunID: run, TaskID: name}
		if step.stage == "merge" {
			merges = append(merges, targets[i])
		}
	}
	ctx = app.WithMarshalChatMergeOrders(ctx, merges...)
	if !w.startBoardManualCommand(ctx, text, func(ctx context.Context) (string, error) {
		return w.runChatOrder(ctx, steps, targets)
	}) {
		return true, errors.New("the Board is closing")
	}
	return true, nil
}

func (w *Workspace) runChatOrder(ctx context.Context, steps []chatOrderStep, targets []app.MarshalChatMergeTarget) (string, error) {
	refusedMerges := make(map[app.MarshalChatMergeTarget]bool)
	refusedPreparation := make(map[app.MarshalChatMergeTarget]string)
	var results []string
	for i, step := range steps {
		if err := ctx.Err(); err != nil {
			return strings.Join(results, "\n"), err
		}
		target := targets[i]
		prior := refusedPreparation[target]
		line, complete := w.runChatOrderStep(ctx, step, target, refusedMerges, prior)
		switch {
		case step.stage == "merge":
			refusedMerges[target] = !complete
		case complete:
			delete(refusedPreparation, target)
		case prior == "" || manualBuildStage(step.stage):
			refusedPreparation[target] = step.stage + " " + step.name
		}
		line = w.redactedLabel(line)
		results = append(results, line)
		w.recordActivityFrom(ctx, line)
		if sourceOfContext(ctx) == commandSourceChat {
			w.chatNote(chat.Note, textForSource(commandSourceChat, line))
		}
	}
	return strings.Join(results, "\n"), nil
}

func (w *Workspace) runChatOrderStep(ctx context.Context, step chatOrderStep, target app.MarshalChatMergeTarget, refusedMerges map[app.MarshalChatMergeTarget]bool, prior string) (string, bool) {
	label := step.stage + " " + step.name
	if target.RunID == "" {
		return label + " refused: no Manual run has that task.", false
	}
	record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), target.RunID)
	if err != nil {
		return label + " refused: " + manualPlainError(err).Error(), false
	}
	if !manualBuildStage(step.stage) && prior != "" {
		return label + " skipped: the earlier step (" + prior + ") did not complete.", false
	}
	if manualBuildStage(step.stage) || step.stage == "merge" {
		if dep := chatOrderRefusedDependency(record.Value, target, refusedMerges); dep != "" {
			return label + " skipped: it needs " + dep + ", whose merge did not complete.", false
		}
	}
	qualified := target.RunID + "/" + target.TaskID
	if step.stage == "build" && !step.again && marshal.ManualSafeguardsOptional {
		if line, built := w.manualBuiltAlready(ctx, qualified); built {
			return line, true
		}
	}
	verb, args := step.stage, []string{qualified}
	switch verb {
	case "build.from-scratch":
		verb, args = "build", append(args, "--from-scratch")
	case "build.skip-tests":
		verb, args = "build", append(args, "--skip-tests")
	}
	reply, err := w.manualRunCommand(ctx, verb, args)
	complete := err == nil && reply != "Manual "+verb+" stopped."
	if step.stage == "merge" {
		// A failed check can leave a hand-in intact and return its reason as
		// a reply. Use the recorded state to decide whether dependencies can run.
		after, readErr := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), target.RunID)
		j := manualTaskIndex(after.Value, target.TaskID)
		complete = readErr == nil && j >= 0 && after.Value.Tasks[j].State == marshal.Merged
		if err == nil && readErr != nil {
			return label + ": " + reply + "\nCould not confirm the merge of " + step.name + ": " + manualPlainError(readErr).Error(), false
		}
	}
	if err != nil {
		return label + " refused: " + manualPlainError(err).Error(), complete
	}
	return label + ": " + reply, complete
}

func chatOrderRefusedDependency(run marshal.Run, target app.MarshalChatMergeTarget, refused map[app.MarshalChatMergeTarget]bool) string {
	if len(refused) == 0 {
		return ""
	}
	seen := make(map[string]bool)
	var blocked func(string) string
	blocked = func(id string) string {
		i := manualTaskIndex(run, id)
		if i < 0 || seen[id] || run.Tasks[i].State == marshal.Merged || marshal.TaskDropped(run, run.Tasks[i]) {
			return ""
		}
		seen[id] = true
		if id != target.TaskID && refused[app.MarshalChatMergeTarget{RunID: target.RunID, TaskID: id}] {
			return id
		}
		for _, dep := range run.Tasks[i].DependsOn {
			if cause := blocked(dep); cause != "" {
				return cause
			}
		}
		return ""
	}
	return blocked(target.TaskID)
}
