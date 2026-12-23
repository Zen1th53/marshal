package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
	"github.com/Zen1th53/marshal/internal/webboard"
)

const ownerSequenceStage = "owner-sequence"
const cancelOwnerSequenceStage = control.ManualCancelOwnerSequence

var ownerSequenceSentence = regexp.MustCompile(`(?i)^review (.+?),? (?:and )?then (?:merge|integrate) (.+?)(?:,? (?:and )?then build (.+))?$`)
var ownerSequenceBuildSeparator = regexp.MustCompile(`(?i),? (?:and )?then build `)
var ownerSequenceTaskWord = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]*$")
var ownerSequenceWords = regexp.MustCompile("[A-Za-z0-9]+")

type ownerSequence struct {
	Steps   []ownerSequenceStep
	Results []ownerSequenceResult
	Source  string
	Running bool
	// A launched build remains an ordinary Manual attempt after a restart.
	Launched bool
}

type ownerSequenceStep struct {
	app.MarshalChatMergeTarget
	Binding app.OwnerSequenceTask
	Stage   string
	// Reviewer is the provider the owner named for this review ("review
	// order-1 with Codex"); "" leaves the project's review preference.
	Reviewer string `json:",omitempty"`
	Refusal  string `json:",omitempty"`
}

type ownerSequenceResult struct {
	AcceptedAttempt int `json:",omitempty"`
	OK              bool
	Text            string
	At              time.Time
}

func parseOwnerSequence(text string) []string {
	if strings.ContainsAny(text, "\r\n") || utf8.RuneCountInString(text) > webboard.SayMax ||
		len(splitChatOrder(text, chatOrderBreak)) > 1 {
		return nil
	}
	m := ownerSequenceSentence.FindStringSubmatch(normalizeChatSentence(text))
	if m == nil || chatOrderStage.MatchString(m[1]) || chatOrderStage.MatchString(m[2]) {
		return nil
	}
	return m[1:]
}

func (w *Workspace) submitOwnerSequence(ctx context.Context, stage, text string) (string, error) {
	if isAutomaticProposalContext(ctx) {
		return "", app.ErrManualStageRequiresOwner
	}
	if w.executionClient != nil && w.executionHost == nil {
		if w.runtime == nil {
			return "", model.ErrUnavailable
		}
		target := ownerSequenceStage
		if stage == ownerSequenceStage {
			if current := w.selectedChatOrderRun(ctx); current != "" {
				target = current
			}
		}
		result, err := w.submitManualPlanning(ctx, app.CommandEnvelope{
			ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID,
			TargetID: target, IdempotencyKey: uuid.NewString(),
		}, stage, text)
		return result.Text, err
	}
	if _, err := w.manualOwner(ctx); err != nil {
		return "", err
	}
	if stage == cancelOwnerSequenceStage {
		return w.cancelOwnerSequence(ctx, text)
	}
	return w.saveOwnerSequence(ctx, text, w.selectedChatOrderRun(ctx))
}

func (w *Workspace) saveOwnerSequence(ctx context.Context, text, current string) (string, error) {
	parts := parseOwnerSequence(text)
	if len(parts) == 0 {
		return "", model.ErrInvalid
	}
	if manual, err := w.manualMode(ctx); err != nil || !manual {
		if err != nil {
			return "", err
		}
		return "", marshal.ErrManualWorkModeUnavailable
	}
	records, err := w.store.MarshalRuns(ctx, w.projectID)
	if err != nil {
		return "", err
	}
	if _, found := records[current]; !found {
		current = ""
	}
	runs := make(map[string]marshal.Run, len(records))
	for id, record := range records {
		if record.Value.State != marshal.Closed && record.Value.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
			runs[id] = record.Value
		}
	}
	seq, err := bindOwnerSequence(parts, current, runs)
	if err != nil {
		return "", err
	}
	seq.Source = sourceOfContext(ctx)
	payload, err := json.Marshal(seq)
	if err != nil {
		return "", err
	}
	// Refused steps have no run. Queue behind the first resolved step, or
	// use the order-only queue when there is nothing to execute.
	runID := ownerSequenceStage
	for _, step := range seq.Steps {
		if step.RunID != "" {
			runID = step.RunID
			break
		}
	}
	id, err := w.store.QueueDeferredOwnerOrder(ctx, w.projectID, store.DeferredOwnerOrder{
		RunID: runID, Kind: store.OwnerSequenceKind, Payload: string(payload),
	})
	if err != nil {
		return "", err
	}
	line := fmt.Sprintf("Chat order #%d saved. MARSHAL will wait for the reviews. Stop it with /marshal stop %d.", id, id)
	w.recordActivityFrom(ctx, line)
	w.requestRepaint()
	w.kickDeferredOwnerOrders(runID)
	return line, nil
}

func bindOwnerSequence(parts []string, current string, runs map[string]marshal.Run) (ownerSequence, error) {
	var seq ownerSequence
	reviews := make(map[app.MarshalChatMergeTarget]ownerSequenceStep)
	refs, reviewer := splitNamedReviewer(parts[0])
	for _, ref := range splitChatOrder(refs, chatOrderTaskSeparator) {
		step, err := resolveOwnerSequenceTask(current, runs, ref)
		if err != nil {
			seq.Steps = append(seq.Steps, refusedOwnerSequenceStep("review", ref, err))
			continue
		}
		step.Reviewer = reviewer
		step.Binding.Reviewer = reviewer
		if _, duplicate := reviews[step.MarshalChatMergeTarget]; duplicate {
			return seq, fmt.Errorf("the order names %s twice for review", step.TaskID)
		}
		step.Stage = "review"
		reviews[step.MarshalChatMergeTarget] = step
		seq.Steps = append(seq.Steps, step)
	}
	mergeClause := strings.TrimSpace(parts[1])
	var mergeRefs []string
	switch strings.ToLower(mergeClause) {
	case "it":
		if len(seq.Steps) != 1 {
			return seq, errors.New("merge it needs exactly one named review task")
		}
	case "both":
		if len(seq.Steps) != 2 {
			return seq, errors.New("merge both needs exactly two named review tasks")
		}
	case "them":
	default:
		mergeRefs = splitChatOrder(mergeClause, chatOrderTaskSeparator)
	}
	if len(mergeRefs) == 0 {
		for _, review := range seq.Steps {
			review.Stage, review.Reviewer = "merge", ""
			seq.Steps = append(seq.Steps, review)
		}
	}
	merged := make(map[app.MarshalChatMergeTarget]bool)
	for _, ref := range mergeRefs {
		step, err := resolveOwnerSequenceTask(current, runs, ref)
		if err != nil {
			seq.Steps = append(seq.Steps, refusedOwnerSequenceStep("merge", ref, err))
			continue
		}
		if merged[step.MarshalChatMergeTarget] {
			return seq, fmt.Errorf("name %s once for merge", step.TaskID)
		}
		merged[step.MarshalChatMergeTarget] = true
		step.Stage = "merge"
		review, reviewed := reviews[step.MarshalChatMergeTarget]
		step.Binding.Reviewer = review.Reviewer
		step.Binding.DirectMerge = !reviewed
		seq.Steps = append(seq.Steps, step)
	}
	if parts[2] == "" {
		return seq, nil
	}
	builds := make(map[app.MarshalChatMergeTarget]bool)
	for _, clause := range ownerSequenceBuildSeparator.Split(parts[2], -1) {
		for _, ref := range splitChatOrder(clause, chatOrderTaskSeparator) {
			build, err := bindOwnerSequenceBuild(current, runs, reviews, builds, ref)
			if err != nil {
				return seq, err
			}
			if build.Refusal == "" {
				builds[build.MarshalChatMergeTarget] = true
			}
			seq.Steps = append(seq.Steps, build)
		}
	}
	return seq, nil
}

func bindOwnerSequenceBuild(current string, runs map[string]marshal.Run, reviews map[app.MarshalChatMergeTarget]ownerSequenceStep, builds map[app.MarshalChatMergeTarget]bool, ref string) (ownerSequenceStep, error) {
	buildRef := strings.TrimSpace(ref)
	if strings.EqualFold(buildRef, "the remaining task") {
		buildRef = ""
		for _, task := range runs[current].Tasks {
			target := app.MarshalChatMergeTarget{RunID: current, TaskID: task.PlanTaskID}
			if _, reviewed := reviews[target]; reviewed || builds[target] || task.State == marshal.Merged || task.State == marshal.Cancelled {
				continue
			}
			if buildRef != "" {
				return refusedOwnerSequenceStep("build", ref, errors.New("more than one task remains in the current run. Name the build task")), nil
			}
			buildRef = task.PlanTaskID
		}
		if buildRef == "" {
			return refusedOwnerSequenceStep("build", ref, errors.New("no task remains in the current run. Name the build task")), nil
		}
	}
	build, err := resolveOwnerSequenceTask(current, runs, buildRef)
	if err != nil {
		return refusedOwnerSequenceStep("build", ref, err), nil
	}
	if _, reviewed := reviews[build.MarshalChatMergeTarget]; reviewed {
		return build, fmt.Errorf("name a separate build task. %s is already in the review clause", build.TaskID)
	}
	if builds[build.MarshalChatMergeTarget] {
		return build, fmt.Errorf("the order names %s twice for build", build.TaskID)
	}
	build.Stage = "build"
	return build, nil
}

func refusedOwnerSequenceStep(stage, ref string, err error) ownerSequenceStep {
	return ownerSequenceStep{
		MarshalChatMergeTarget: app.MarshalChatMergeTarget{TaskID: strings.TrimSpace(ref)},
		Stage:                  stage, Refusal: err.Error(),
	}
}

func resolveOwnerSequenceTask(current string, runs map[string]marshal.Run, ref string) (ownerSequenceStep, error) {
	ref = strings.TrimSpace(ref)
	name := strings.Trim(ref, "\x60\"")
	if runID, taskID, qualified := strings.Cut(name, "/"); qualified {
		if run, ok := runs[runID]; ok && ownerSequenceTaskWord.MatchString(taskID) {
			return resolveOwnerSequenceTask(runID, map[string]marshal.Run{runID: run}, taskID)
		}
	}
	words := strings.Fields(name)
	alias := len(words) >= 3 && strings.EqualFold(words[0], "the") && strings.EqualFold(words[len(words)-1], "task")
	if alias {
		name = strings.Join(words[1:len(words)-1], " ")
	} else if len(words) == 2 && strings.EqualFold(words[0], "task") {
		name = words[1]
	}
	match := func(task marshal.Task, byAlias bool) bool {
		if !byAlias {
			return ownerSequenceTaskWord.MatchString(name) && strings.EqualFold(task.PlanTaskID, name)
		}
		if strings.EqualFold(task.Title, name) || strings.EqualFold(task.PlanTaskID, name) {
			return true
		}
		if alias && ownerSequenceTaskWord.MatchString(name) {
			for _, word := range ownerSequenceWords.FindAllString(task.Title+" "+task.PlanTaskID, -1) {
				if strings.EqualFold(word, name) {
					return true
				}
			}
			if !task.OpenScope {
				for _, file := range task.Files {
					base := path.Base(file)
					if strings.EqualFold(base, name) || strings.EqualFold(strings.TrimSuffix(base, path.Ext(base)), name) {
						return true
					}
				}
			}
		}
		return false
	}
	switch strings.ToLower(name) {
	case "it", "them", "both", "all", "everything", "anything", "those", "these", "the remaining task":
		return ownerSequenceStep{}, fmt.Errorf("name a task for %q", ref)
	}
	find := func(scope map[string]marshal.Run, byAlias bool) (ownerSequenceStep, int) {
		var step ownerSequenceStep
		n := 0
		for id, run := range scope {
			for _, task := range run.Tasks {
				if !match(task, byAlias) {
					continue
				}
				observed := task.HandInSnapshot()
				step = ownerSequenceStep{
					MarshalChatMergeTarget: app.MarshalChatMergeTarget{RunID: id, TaskID: task.PlanTaskID},
					Binding: app.OwnerSequenceTask{PlanID: run.PlanID, PlanVersion: run.PlanVersion, Digest: app.TaskCommandDigest(observed),
						Commit: task.ResultCommit, Attempt: app.MarshalReviewAttempt(task)},
				}
				n++
			}
		}
		return step, n
	}
	for _, byAlias := range []bool{false, true} {
		for _, scope := range []map[string]marshal.Run{{current: runs[current]}, runs} {
			step, n := find(scope, byAlias)
			if n == 1 {
				return step, nil
			}
			if n > 1 {
				return step, fmt.Errorf("more than one task matches %q. Name its task ID", ref)
			}
		}
	}
	return ownerSequenceStep{}, fmt.Errorf("no open Manual task matches %q", ref)
}

type ownerSequenceKey struct {
	project string
	seq     int64
}

var ownerSequenceCancels sync.Map

var errOwnerSequenceStopped = errors.New("chat order stopped by owner")

// stopUsage answers a /marshal stop that names neither one task nor one
// chat order.
const stopUsage = "Name one task or one chat order, for example /marshal stop order-5 to stop the work or /marshal stop 3 to stop chat order 3."

// chatOrderNumber reports whether ref is written as a chat order number
// ("3" or "#3") rather than as a task.
func chatOrderNumber(ref string) bool {
	// An overflowing number is still an order reference. Cancellation
	// rejects it without falling through to the Board's Stop.
	_, err := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64)
	return err == nil || errors.Is(err, strconv.ErrRange)
}

func (w *Workspace) cancelOwnerSequence(ctx context.Context, text string) (string, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(text, "#"), 10, 64)
	if err != nil || id <= 0 {
		return "", errors.New(stopUsage)
	}
	payload, changed, err := w.store.CancelOwnerSequence(ctx, w.projectID, id)
	if err != nil {
		return "", err
	}
	if !changed {
		return "", fmt.Errorf("chat order #%d is no longer active", id)
	}
	if cancel, ok := ownerSequenceCancels.Load(ownerSequenceKey{w.projectID, id}); ok {
		cancel.(context.CancelFunc)()
	}
	w.requestRepaint()
	return cancelledOwnerSequenceReply(id, payload), nil
}

func cancelledOwnerSequenceReply(id int64, payload string) string {
	var seq ownerSequence
	json.Unmarshal([]byte(payload), &seq)
	return ownerSequenceReply(id, seq, true)
}

func ownerSequenceReply(id int64, seq ownerSequence, cancelled bool) string {
	status := "finished"
	if cancelled {
		status = "cancelled"
	}
	lines := []string{fmt.Sprintf("Chat order #%d %s.", id, status)}
	for i, step := range seq.Steps {
		outcome := "skipped because the owner stopped the order"
		if i < len(seq.Results) {
			outcome = seq.Results[i].Text
		} else if i == len(seq.Results) && seq.Running {
			outcome = "stopped before the order recorded a result"
		}
		lines = append(lines, fmt.Sprintf("%d. %s %s — %s", i+1, step.Stage, step.TaskID, outcome))
	}
	return strings.Join(lines, "\n")
}

func (w *Workspace) reportOwnerSequence(source string, id int64, reply string) {
	if source == commandSourceChat {
		w.chatNote(chat.Note, textForSource(source, reply))
	}
	w.recordCommandResultFrom(source, "chat order", reply, nil)
	// The first answer to the order only said that it was saved.
	_, order := w.saidOrder(context.WithValue(context.Background(), commandSourceKey{}, source), fmt.Sprintf("Chat order #%d", id))
	order.answer(reply, false)
}

func (w *Workspace) applyOwnerSequence(ctx context.Context, order store.DeferredOwnerOrder) error {
	var seq ownerSequence
	if err := json.Unmarshal([]byte(order.Payload), &seq); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	key := ownerSequenceKey{w.projectID, order.Seq}
	ownerSequenceCancels.Store(key, cancel)
	defer ownerSequenceCancels.Delete(key)
	ctx = context.WithValue(ctx, commandSourceKey{}, seq.Source)
	var merges []app.MarshalChatMergeTarget
	for _, step := range seq.Steps {
		if step.Stage == "merge" && step.Refusal == "" {
			merges = append(merges, step.MarshalChatMergeTarget)
		}
	}
	ctx = app.WithDeferredOwnerApply(app.WithMarshalChatMergeOrders(ctx, merges...))
	checkpoint := func(state string) error {
		payload, err := json.Marshal(seq)
		if err != nil {
			return err
		}
		changed, err := w.store.CheckpointOwnerSequence(ctx, w.projectID, order.Seq, string(payload), state)
		if err == nil && !changed {
			cancel()
			return context.Canceled
		}
		if err == nil {
			w.requestRepaint()
		}
		return err
	}
	ctx = app.WithDeferredBoardStart(ctx, func() error {
		if err := checkpoint("applying"); err != nil {
			return errors.Join(errBoardOrderJournal, err)
		}
		return nil
	})
	for i := len(seq.Results); i < len(seq.Steps); i++ {
		recovering := seq.Running
		seq.Running = true
		if err := checkpoint("applying"); err != nil {
			return err
		}
		request := fmt.Sprintf("chat-order-%d-%d", order.Seq, i+1)
		result, err := w.runOwnerSequenceStep(ctx, seq, i, recovering, request)
		if errors.Is(err, errOwnerSequenceStopped) {
			reply, err := w.cancelOwnerSequence(ctx, strconv.FormatInt(order.Seq, 10))
			if err == nil {
				w.reportOwnerSequence(seq.Source, order.Seq, reply)
			}
			return err
		}
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		result.Text = w.redactedLabel(result.Text)
		result.At = time.Now().UTC()
		seq.Results = append(seq.Results, result)
		seq.Running = false
		seq.Launched = false
		state := "applying"
		if len(seq.Results) == len(seq.Steps) {
			state = "applied"
		}
		if err := checkpoint(state); err != nil {
			return err
		}
		if state == "applied" {
			w.reportOwnerSequence(seq.Source, order.Seq, ownerSequenceReply(order.Seq, seq, false))
		}
	}
	return nil
}

func (w *Workspace) runOwnerSequenceStep(ctx context.Context, seq ownerSequence, i int, recovering bool, request string) (ownerSequenceResult, error) {
	mergeAttempt := seq.Steps[i].Binding.Attempt
	step := seq.Steps[i]
	// Saved orders from before the binding carried the provider retain
	// the named review on their review and corresponding merge steps.
	if step.Stage == "review" {
		step.Binding.Reviewer = step.Reviewer
	}
	if step.Stage == "merge" && !step.Binding.DirectMerge {
		for k, prior := range seq.Steps[:i] {
			if prior.Stage == "review" && prior.MarshalChatMergeTarget == step.MarshalChatMergeTarget {
				step.Binding.Reviewer = prior.Reviewer
				if accepted := seq.Results[k].AcceptedAttempt; accepted != 0 {
					mergeAttempt = accepted
				}
			}
		}
	}
	refused := func(why string) ownerSequenceResult {
		return ownerSequenceResult{Text: step.Stage + " " + step.TaskID + ": " + why}
	}
	if step.Refusal != "" {
		return refused("refused: " + step.Refusal), nil
	}
	record, err := w.store.GetMarshalRun(ctx, w.projectID, step.RunID)
	if errors.Is(err, model.ErrNotFound) {
		return refused("the saved run is missing"), nil
	}
	if err != nil {
		return ownerSequenceResult{}, err
	}
	run := record.Value
	j := manualTaskIndex(run, step.TaskID)
	if j < 0 {
		return refused("the saved task is missing"), nil
	}
	task := run.Tasks[j]
	if step.Binding.PlanID != run.PlanID || step.Binding.PlanVersion != run.PlanVersion {
		return refused("the saved plan changed"), nil
	}
	reviewResult := func() (ownerSequenceResult, error) {
		line, ok, attempt, err := w.runtime.OwnerSequenceReviewAttempt(ctx, step.RunID, step.TaskID, step.Binding)
		result := ownerSequenceResult{OK: ok, Text: line}
		if ok {
			result.AcceptedAttempt = attempt
		}
		return result, err
	}
	if step.Stage == "review" {
		if step.Binding.Commit == "" {
			return refused("the task had no hand-in when the order was saved"), nil
		}
		if result, err := reviewResult(); result.Text != "" || err != nil {
			return result, err
		}
	}
	if step.Stage == "merge" && task.State == marshal.Merged && task.ResultCommit == step.Binding.Commit &&
		app.MarshalReviewAttempt(task) == mergeAttempt {
		return ownerSequenceResult{OK: true, Text: step.TaskID + " is already merged."}, nil
	}
	blocked := make(map[app.MarshalChatMergeTarget]bool)
	for k, result := range seq.Results {
		prior := seq.Steps[k]
		if result.OK || prior.Refusal != "" {
			continue
		}
		if step.Stage == "merge" && prior.Stage == "review" && prior.MarshalChatMergeTarget == step.MarshalChatMergeTarget {
			return refused("skipped because its review did not accept the hand-in"), nil
		}
		blocked[prior.MarshalChatMergeTarget] = true
	}
	if dep := chatOrderRefusedDependency(run, step.MarshalChatMergeTarget, blocked); dep != "" {
		return refused("skipped because it needs " + dep + ", whose review or merge did not succeed"), nil
	}
	if step.Stage == "build" && recovering {
		if seq.Launched {
			return ownerSequenceResult{OK: true, Text: "The build of " + step.TaskID + " already started. Work shows its outcome."}, nil
		}
		attempts, err := w.store.ManualAttempts(ctx, w.projectID, step.RunID)
		if err != nil {
			return ownerSequenceResult{}, err
		}
		for _, attempt := range attempts {
			if (attempt.RequestID == request || strings.HasPrefix(attempt.RequestID, request+"-")) && attempt.Outcome != "waiting for worker capacity" {
				if attempt.Phase == "collecting worker result" || attempt.Outcome == "completed" {
					return ownerSequenceResult{OK: true, Text: "The build of " + step.TaskID + " already started. Work shows its outcome."}, nil
				}
				// Startup has reconciled the launch journal. An interrupted
				// admission can resume on the same untouched queued task.
				if attempt.Phase == "starting worker" && attempt.Outcome == "interrupted" &&
					task.State == marshal.Queued && step.Binding.Matches(run, task, step.Stage) {
					break
				}
				return refused("the previous build attempt was interrupted. Work shows its outcome"), nil
			}
		}
	}
	if task.State == marshal.Escalated || !step.Binding.Matches(run, task, step.Stage) {
		return refused("the task changed or needs a fresh owner decision"), nil
	}
	if step.Stage == "build" && marshal.ManualSafeguardsOptional {
		if line, built := w.manualBuiltAlready(ctx, step.RunID+"/"+step.TaskID); built {
			return ownerSequenceResult{OK: true, Text: line}, nil
		}
	}
	bare := w.runtime.Marshal()
	stageCtx := context.WithValue(app.WithOwnerSequenceTask(ctx, step.Binding), orderedChatStepKey{}, true)
	if step.Stage == "review" {
		stageCtx = app.WithManualReviewTarget(stageCtx, step.Binding.Digest)
		if step.Reviewer != "" {
			stageCtx = app.WithManualReviewProvider(stageCtx, step.Reviewer)
		}
	}
	if step.Stage == "build" {
		stageCtx = app.WithManualBuildQueue(stageCtx, step.Binding.Digest, nil)
	}
	for {
		// Only this task's own review is waited for, not those of other tasks.
		if err := bare.WaitManualTaskReview(ctx, step.RunID, step.TaskID); err != nil {
			return ownerSequenceResult{}, err
		}
		if step.Stage == "review" {
			// Another owner action may have reviewed or replaced the hand-in
			// while this sequence was waiting for admission.
			record, err = w.store.GetMarshalRun(ctx, w.projectID, step.RunID)
			if err != nil {
				return ownerSequenceResult{}, err
			}
			k := manualTaskIndex(record.Value, step.TaskID)
			if k < 0 {
				return refused("the saved task is missing"), nil
			}
			current := record.Value.Tasks[k]
			if result, err := reviewResult(); result.Text != "" || err != nil {
				return result, err
			}
			if !step.Binding.Matches(record.Value, current, step.Stage) {
				return refused("the task changed or needs a fresh owner decision"), nil
			}
		}
		reply, stageErr := w.runOwnerSequenceStage(stageCtx, step, record.Revision, request)
		if ctx.Err() != nil {
			return ownerSequenceResult{}, ctx.Err()
		}
		if errors.Is(stageErr, errBoardOrderJournal) {
			return ownerSequenceResult{}, stageErr
		}
		if reply == "Manual "+step.Stage+" stopped." {
			return ownerSequenceResult{}, errOwnerSequenceStopped
		}
		var reviewWait *app.ManualReviewWait
		if errors.As(stageErr, &reviewWait) || errors.Is(stageErr, app.ErrManualRunBusy) || errors.Is(stageErr, errMarshalBusy) {
			select {
			case <-ctx.Done():
				return ownerSequenceResult{}, ctx.Err()
			case <-time.After(time.Second):
				continue
			}
		}
		saved, err := w.store.GetMarshalRun(ctx, w.projectID, step.RunID)
		if err != nil {
			return ownerSequenceResult{}, err
		}
		k := manualTaskIndex(saved.Value, step.TaskID)
		if k < 0 {
			return refused("the saved task is missing"), nil
		}
		current := saved.Value.Tasks[k]
		state := current.State
		switch step.Stage {
		case "review":
			result, err := reviewResult()
			if result.Text != "" || err != nil {
				return result, err
			}
			if saved.Value.State != marshal.Closed && step.Binding.Matches(saved.Value, current, step.Stage) {
				// A pending admission or a review that ended without a verdict
				// leaves the bound hand-in pending. Recheck normal admission.
				select {
				case <-ctx.Done():
					return ownerSequenceResult{}, ctx.Err()
				case <-time.After(15 * time.Second):
					continue
				}
			}
		case "merge":
			if state == marshal.Merged && saved.Value.Tasks[k].ResultCommit == step.Binding.Commit &&
				app.MarshalReviewAttempt(current) == mergeAttempt {
				return ownerSequenceResult{OK: true, Text: step.TaskID + " is merged."}, nil
			}
		}
		if stageErr != nil {
			return refused(manualPlainError(stageErr).Error()), nil
		}
		if reply == "" {
			reply = "the step did not complete"
		}
		return ownerSequenceResult{OK: step.Stage == "build" && !strings.HasPrefix(reply, "Manual build stopped"), Text: reply}, nil
	}
}

// Wait for normal build admission. After launch the worker belongs to the
// runtime and the owner order can advance to its next step.
func (w *Workspace) runOwnerSequenceStage(ctx context.Context, step ownerSequenceStep, revision int64, request string) (string, error) {
	if step.Stage != "build" {
		return w.runManualStageRetrying(ctx, step.RunID, revision, step.Stage, step.TaskID)
	}
	return w.startOrderedChatBuild(ctx, step.TaskID, func(ctx context.Context) (string, error) {
		ctx = app.WithManualAttemptRequest(ctx, request+"-"+uuid.NewString())
		return w.runManualStageRetrying(ctx, step.RunID, revision, step.Stage, step.TaskID)
	})
}

func (w *Workspace) startOrderedChatBuild(ctx context.Context, taskID string, build func(context.Context) (string, error)) (string, error) {
	type outcome struct {
		reply string
		err   error
	}
	launched := make(chan struct{})
	done := make(chan outcome, 1)
	if !w.startBackground(context.WithoutCancel(ctx), func(bg context.Context) {
		bg, cancel := context.WithCancel(bg)
		defer cancel()
		stopWaiting := context.AfterFunc(ctx, cancel)
		defer stopWaiting()
		var started sync.Once
		bg = app.WithManualBuildHooks(bg, func() {
			started.Do(func() {
				stopWaiting()
				close(launched)
			})
		}, nil)
		reply, err := build(bg)
		select {
		case <-launched:
			if err != nil {
				reply = manualPlainError(err).Error()
			}
			w.recordActivityFrom(bg, reply)
		default:
		}
		done <- outcome{reply, err}
	}) {
		return "", context.Canceled
	}
	started := "Build of " + taskID + " started. Work shows its outcome."
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-launched:
		return started, nil
	case result := <-done:
		select {
		case <-launched:
			return started, nil
		default:
			return result.reply, result.err
		}
	}
}

func (w *Workspace) boardOwnerSequences() (lines []string, activity []vm.Event) {
	if w.store == nil || w.projectID == "" {
		return nil, nil
	}
	orders, err := w.store.OwnerSequences(w.workers.context(), w.projectID)
	if err != nil {
		return nil, nil
	}
	for _, order := range orders {
		var seq ownerSequence
		if json.Unmarshal([]byte(order.Payload), &seq) != nil || len(seq.Results) > len(seq.Steps) {
			continue
		}
		if order.State == "queued" || order.State == "applying" {
			if line := ownerSequenceProgress(order.Seq, seq); line != "" {
				lines = append(lines, cleanBoard(w.redactedLabel(line)))
			}
		}
		if order.State == "cancelled" || order.State == "applied" && len(seq.Results) > 0 {
			at := order.At
			if order.State == "applied" {
				at = seq.Results[len(seq.Results)-1].At
			}
			activity = append(activity, vm.Event{At: at, Last: at, Count: 1, Kind: "chat-order", Text: ownerSequenceReply(order.Seq, seq, order.State == "cancelled")})
		}
		for i := len(seq.Results) - 1; i >= 0; i-- {
			result := seq.Results[i]
			tone := vm.ToneOK
			if !result.OK {
				tone = vm.ToneWarn
			}
			activity = append(activity, vm.Event{At: result.At, Last: result.At, Count: 1, Kind: "chat-order", Tone: tone, Text: fmt.Sprintf("Chat order #%d · %s", order.Seq, result.Text)})
		}
	}
	return lines, activity
}

func ownerSequenceProgress(id int64, seq ownerSequence) string {
	i := len(seq.Results)
	if i >= len(seq.Steps) {
		return ""
	}
	step := seq.Steps[i]
	action := "next " + step.Stage
	if seq.Running {
		action = map[string]string{"review": "waiting for review of", "merge": "merging", "build": "starting build of"}[step.Stage]
	}
	if step.Stage == "build" && seq.Launched {
		action = "building"
	}
	return fmt.Sprintf("Chat order #%d · %d/%d · %s %s · /marshal stop %d", id, i+1, len(seq.Steps), action, step.TaskID, id)
}
