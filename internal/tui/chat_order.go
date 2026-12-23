package tui

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
	"github.com/Zen1th53/marshal/internal/webboard"
)

type chatOrderStep struct {
	stage            string
	reviewer         string
	name             string
	again            bool
	unboundReference bool
}

const chatOrderVerbs = `merge|integrate|build|rebuild|review|accept`

var (
	namedReviewOrder       = regexp.MustCompile(`(?i)^review (.+?) (?:with|using) ([a-z]+)$`)
	chatOrderStage         = regexp.MustCompile(`(?i)(\s*,\s*(?:and\s+)?(?:then\s+)?|\s+(?:and\s+)?then\s+|\s+and\s+)(?:please\s+)?(?:` + chatOrderVerbs + `)\s+`)
	chatOrderClause        = regexp.MustCompile(`(?i)^(` + chatOrderVerbs + `)\s+(.+?)(\s+(?:again|from scratch|without (?:the )?tests?|without (?:a )?review))?$`)
	chatOrderTaskSeparator = regexp.MustCompile(`(?i)\s*,\s*(?:and\s+)?|\s+and\s+`)
	chatMergeClause        = regexp.MustCompile(`(?i)^(?:merge|integrate)\s+(.+)$`)
	chatOrderBreak         = regexp.MustCompile(`[;\r\n]+|[.!?]\s+`)
	chatOrderThen          = regexp.MustCompile(`(?i),?\s+(?:and\s+)?then\s+`)
	chatOrderNegated       = regexp.MustCompile(`(?i)^(?:do not|don't|don’t|never)\s+`)
)

// splitChatOrder keeps quoted task titles intact across clause and list
// separators.
func splitChatOrder(text string, separators *regexp.Regexp) []string {
	var parts []string
	var quote byte
	start, scanned := 0, 0
	for _, match := range separators.FindAllStringSubmatchIndex(text, -1) {
		for ; scanned < match[0]; scanned++ {
			c := text[scanned]
			if c == quote {
				quote = 0
			} else if quote == 0 && (c == '"' || c == '`') {
				quote = c
			}
		}
		if quote == 0 {
			parts = append(parts, text[start:match[0]])
			start = match[1]
			if separators == chatOrderStage {
				// The first capture is the separator. Leave the verb with its clause.
				start = match[3]
			}
			scanned = start
		}
	}
	return append(parts, text[start:])
}

func chatOrderClauses(text string) []string {
	text = normalizeChatSentence(text)
	var clauses []string
	for _, part := range splitChatOrder(text, chatOrderThen) {
		if chatOrderNegated.MatchString(normalizeChatSentence(part)) {
			// In "don't review X and merge X", the conjunction is part of
			// the negative instruction. An explicit "then" starts a new one.
			clauses = append(clauses, part)
			continue
		}
		for _, clause := range splitChatOrder(part, chatOrderStage) {
			clauses = append(clauses, normalizeChatSentence(clause))
		}
	}
	return clauses
}

// chatMergeSteps binds pronouns to the preceding clause of this same order.
func chatMergeSteps(clause string, previous []string) ([]chatOrderStep, bool) {
	m := chatMergeClause.FindStringSubmatch(normalizeChatSentence(clause))
	if m == nil {
		return nil, false
	}
	var count int
	switch strings.ToLower(m[1]) {
	case "it":
		count = 1
	case "both":
		count = 2
	case "them":
		if len(previous) > 1 {
			count = len(previous)
		} else {
			return []chatOrderStep{{stage: "merge", name: m[1], unboundReference: true}}, true
		}
	}
	names := splitChatOrder(m[1], chatOrderTaskSeparator)
	if count != 0 {
		if len(previous) != count {
			return []chatOrderStep{{stage: "merge", name: m[1], unboundReference: true}}, true
		}
		names = previous
	}
	var steps []chatOrderStep
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			return nil, false
		}
		steps = append(steps, chatOrderStep{stage: "merge", name: strings.TrimSpace(name)})
	}
	return steps, true
}

func chatOrderNames(steps []chatOrderStep) []string {
	names := make([]string, 0, len(steps))
	for _, step := range steps {
		if step.unboundReference {
			return nil
		}
		names = append(names, step.name)
	}
	return names
}

// namedReviewerSuffix is a review clause's trailing "with <provider>".
var namedReviewerSuffix = regexp.MustCompile(`(?i)^(.+?)\s+(?:with|using)\s+([a-z]+)$`)

// splitNamedReviewer splits "order-1 with Codex" into the task words and the
// reviewer the owner named. Words that name no known provider stay part of
// the task reference, and reviewer is "".
func splitNamedReviewer(ref string) (task, reviewer string) {
	m := namedReviewerSuffix.FindStringSubmatch(strings.TrimSpace(ref))
	if m == nil {
		return ref, ""
	}
	if provider := strings.ToLower(m[2]); providerspec.IsWorker(provider) {
		return m[1], provider
	}
	return ref, ""
}

func chatOrderClauseSteps(clause string, previous []string, mergeOrder bool) []chatOrderStep {
	if steps, merge := chatMergeSteps(clause, previous); merge {
		return steps
	}
	m := chatOrderClause.FindStringSubmatch(clause)
	if m == nil {
		return nil
	}
	names, reviewer := m[2], ""
	if strings.EqualFold(m[1], "review") && m[3] == "" {
		// "review order-1 with Codex": the reviewer is the owner's, never
		// part of the task name, so a following "merge it" binds too.
		names, reviewer = splitNamedReviewer(names)
	}
	var steps []chatOrderStep
	for _, name := range splitChatOrder(names, chatOrderTaskSeparator) {
		s, ok := parseManualSentence(m[1] + " " + name + m[3])
		if (!ok || s.task == "") && mergeOrder && m[3] == "" {
			// Merge orders can refer to tasks by title as well as by ID.
			switch strings.ToLower(m[1]) {
			case "review", "build":
				s = manualSentence{op: "manual/" + strings.ToLower(m[1]), task: strings.TrimSpace(name)}
			}
		}
		if s.task == "" {
			return nil
		}
		steps = append(steps, chatOrderStep{
			stage:    strings.TrimPrefix(s.op, "manual/"),
			reviewer: reviewer,
			name:     s.task,
			again:    strings.EqualFold(m[1], "rebuild") || strings.EqualFold(m[3], " again"),
		})
	}
	return steps
}

// parseChatOrder recognizes a whole order for local execution. A turn that
// also contains prose can go to the provider with its merge targets bound.
func parseChatOrder(text string) []chatOrderStep {
	if utf8.RuneCountInString(text) > webboard.SayMax {
		return nil
	}
	// A single named review can run locally. Leave titles, pronouns and
	// longer requests to the live chat's review proposal.
	if m := namedReviewOrder.FindStringSubmatch(normalizeChatSentence(text)); m != nil && !strings.ContainsAny(text, "\r\n") {
		provider := strings.ToLower(m[2])
		if step, ok := parseManualSentence("review " + m[1]); ok && step.op == "manual/review" && step.task != "" && providerspec.IsWorker(provider) {
			return []chatOrderStep{{stage: "review", name: step.task, reviewer: provider}}
		}
	}
	sentences := splitChatOrder(text, chatOrderBreak)
	var clauses []string
	for _, part := range sentences {
		if strings.TrimSpace(part) != "" {
			clauses = append(clauses, chatOrderClauses(part)...)
		}
	}
	mergeOrder := false
	for _, clause := range clauses {
		mergeOrder = mergeOrder || chatMergeClause.MatchString(clause)
	}
	if !mergeOrder && (strings.ContainsAny(text, "\r\n") || len(sentences) > 1) {
		return nil
	}
	var steps []chatOrderStep
	var previous []string
	for _, clause := range clauses {
		part := chatOrderClauseSteps(clause, previous, mergeOrder)
		if len(part) == 0 {
			return nil
		}
		previous = chatOrderNames(part)
		steps = append(steps, part...)
	}
	if len(steps) < 2 {
		// Leave single ID commands on their existing command path.
		if _, simple := parseManualSentence(text); !mergeOrder || simple {
			return nil
		}
	}
	return steps
}

const chatOrderStarted = "Manual order started. Follow each step in Activity."
const orderedChatStagePrefix = "chat:ordered:"

type orderedChatStepKey struct{}

func isOrderedChatStep(ctx context.Context) bool {
	ordered, _ := ctx.Value(orderedChatStepKey{}).(bool)
	return ordered
}

func pickNamedTaskRun(runs map[string]marshal.Run, current, name string) (string, string) {
	// Prefer the selected run, then use the normal Manual lookup across
	// stored runs. Preserve the exact spelling from the run row for binding.
	canonical := func(run marshal.Run) string {
		if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
			return ""
		}
		if manualTaskIndex(run, name) >= 0 {
			return name
		}
		match := ""
		for _, task := range run.Tasks {
			if strings.EqualFold(task.PlanTaskID, name) {
				if match != "" {
					return ""
				}
				match = task.PlanTaskID
			}
		}
		return match
	}
	if task := canonical(runs[current]); task != "" {
		return current, task
	}
	if run, ok := pickTaskRun(runs, current, name); ok {
		return run, name
	}
	var task string
	for _, run := range runs {
		if match := canonical(run); match != "" {
			if task != "" && match != task {
				return "", ""
			}
			task = match
		}
	}
	run, _ := pickTaskRun(runs, current, task)
	return run, task
}

func (w *Workspace) chatOrderRuns(ctx context.Context) (map[string]marshal.Run, error) {
	records, err := w.store.MarshalRuns(ctx, w.runtime.ProjectID())
	if err != nil {
		return nil, err
	}
	runs := make(map[string]marshal.Run, len(records))
	for id, record := range records {
		if record.Value.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
			runs[id] = record.Value
		}
	}
	return runs, nil
}

func chatOrderTarget(runs map[string]marshal.Run, current, name string, resolvePhrase bool) app.MarshalChatMergeTarget {
	if resolvePhrase {
		step, err := resolveOwnerSequenceTask(current, runs, name)
		if err == nil {
			return step.MarshalChatMergeTarget
		}
		return app.MarshalChatMergeTarget{}
	}
	run, task := pickNamedTaskRun(runs, current, name)
	return app.MarshalChatMergeTarget{RunID: run, TaskID: task}
}

// chatTurnMergeTargets binds only the merge clauses in the owner's text.
// An unrelated sentence can go to the provider without granting it authority.
func (w *Workspace) chatTurnMergeTargets(text string) []app.MarshalChatMergeTarget {
	if !marshal.ManualSafeguardsOptional || w.runtime == nil || w.store == nil ||
		utf8.RuneCountInString(text) > webboard.SayMax {
		return nil
	}
	var steps []chatOrderStep
	var previous []string
	for _, sentence := range splitChatOrder(text, chatOrderBreak) {
		for _, clause := range chatOrderClauses(sentence) {
			part := chatOrderClauseSteps(clause, previous, true)
			if len(part) == 0 {
				previous = nil
				continue
			}
			if part[0].stage == "merge" {
				steps = append(steps, part...)
			}
			previous = chatOrderNames(part)
		}
	}
	if len(steps) == 0 {
		return nil
	}
	ctx := w.workers.context()
	runs, err := w.chatOrderRuns(ctx)
	if err != nil {
		return nil
	}
	current := w.selectedChatOrderRun(ctx)
	var targets []app.MarshalChatMergeTarget
	for _, step := range steps {
		if !step.unboundReference {
			if target := chatOrderTarget(runs, current, step.name, true); target.RunID != "" {
				targets = append(targets, target)
			}
		}
	}
	return targets
}

func (w *Workspace) startChatOrder(ctx context.Context, text string) (string, bool, error) {
	run, err := w.prepareChatOrder(ctx, text)
	if run == nil {
		return "", err != nil, err
	}
	reply, err := run()
	return reply, true, err
}

// prepareChatOrder resolves the order before the caller takes it out of the
// composer. A nil command and nil error leave the entire turn for the provider.
func (w *Workspace) prepareChatOrder(ctx context.Context, text string) (func() (string, error), error) {
	if isAutomaticProposalContext(ctx) {
		return nil, nil
	}
	if strings.EqualFold(normalizeChatSentence(text), marshal.FinalFixOrder) {
		return w.prepareFinalFix(ctx)
	}
	parts := parseOwnerSequence(text)
	steps := parseChatOrder(text)
	// The saved review sequence and the general ordered steps share this
	// entry point. Keep explicit rebuild options in the general parser.
	saved := len(parts) > 0
	for _, step := range steps {
		if step.again || manualBuildStage(step.stage) && step.stage != "build" {
			saved = false
		}
	}
	if len(steps) == 0 && !saved {
		return nil, nil
	}
	if manual, err := w.manualMode(ctx); err != nil || !manual {
		return nil, err
	}
	runs, err := w.chatOrderRuns(ctx)
	if err != nil {
		return nil, err
	}
	current := w.selectedChatOrderRun(ctx)
	targets := make([]app.MarshalChatMergeTarget, len(steps))
	var merges []app.MarshalChatMergeTarget
	resolvePhrase := false
	for _, step := range steps {
		resolvePhrase = resolvePhrase || step.stage == "merge"
	}
	for i, step := range steps {
		if step.unboundReference {
			continue
		}
		targets[i] = chatOrderTarget(runs, current, step.name, resolvePhrase)
		if step.reviewer != "" && targets[i].RunID == "" {
			return nil, nil
		}
		if resolvePhrase && targets[i].RunID == "" {
			_, simple := parseManualSentence(step.stage + " " + step.name)
			// A phrase that names no existing task can be a request for the
			// provider. The saved sequence also has a relative build target.
			relative := saved && step.stage == "build" && strings.EqualFold(step.name, "the remaining task")
			if !simple && !ownerSequenceTaskWord.MatchString(step.name) && !relative {
				return nil, nil
			}
		}
		if step.stage == "merge" && targets[i].RunID != "" {
			merges = append(merges, targets[i])
		}
	}
	if saved {
		return func() (string, error) {
			return w.submitOwnerSequence(ctx, ownerSequenceStage, text)
		}, nil
	}
	ctx = context.WithValue(app.WithMarshalChatMergeOrders(ctx, merges...), orderedChatStepKey{}, true)
	return func() (string, error) {
		if !w.startBoardManualCommand(ctx, text, func(ctx context.Context) (string, error) {
			return w.runChatOrder(ctx, steps, targets)
		}) {
			return "", errors.New("the Board is closing")
		}
		return chatOrderStarted, nil
	}, nil
}

func (w *Workspace) selectedChatOrderRun(ctx context.Context) string {
	m := w.marshalSession()
	m.mu.Lock()
	current := m.runID
	m.mu.Unlock()
	if current != "" {
		return current
	}
	// Recovery supplies a preference. Failure to recover an unrelated run
	// does not veto an order for a readable saved run.
	current, _, _ = w.latestAdmittedMarshalRun(ctx)
	return current
}

func (w *Workspace) runChatOrder(ctx context.Context, steps []chatOrderStep, targets []app.MarshalChatMergeTarget) (string, error) {
	refusedMerges := make(map[app.MarshalChatMergeTarget]bool)
	refusedPreparation := make(map[app.MarshalChatMergeTarget]string)
	// After the last merge and its accompanying stages, independent builds
	// advance on worker launch. Earlier builds may feed a review or merge.
	lastNonBuild, hasMerge := -1, false
	for i, step := range steps {
		if !manualBuildStage(step.stage) {
			lastNonBuild = i
		}
		hasMerge = hasMerge || step.stage == "merge"
	}
	var results []string
	for i, step := range steps {
		if err := ctx.Err(); err != nil {
			return strings.Join(results, "\n"), err
		}
		target := targets[i]
		prior := refusedPreparation[target]
		startOnly := marshal.ManualSafeguardsOptional && hasMerge && i > lastNonBuild &&
			!slices.Contains(targets[i+1:], target)
		line, complete := w.runChatOrderStep(ctx, step, target, refusedMerges, prior, startOnly)
		switch {
		case step.stage == "merge":
			refusedMerges[target] = !complete
		case complete:
			if manualBuildStage(step.stage) || step.stage == prior {
				delete(refusedPreparation, target)
			}
		case prior == "" || manualBuildStage(step.stage):
			refusedPreparation[target] = step.stage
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

func (w *Workspace) runChatOrderStep(ctx context.Context, step chatOrderStep, target app.MarshalChatMergeTarget, refusedMerges map[app.MarshalChatMergeTarget]bool, prior string, startOnly bool) (string, bool) {
	label := step.stage + " " + step.name
	if step.unboundReference {
		return label + " refused: name the tasks to merge in this clause or the preceding clause.", false
	}
	if target.RunID == "" {
		return label + " refused: no Manual run has that task.", false
	}
	record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), target.RunID)
	if err != nil {
		return label + " refused: " + manualPlainError(err).Error(), false
	}
	if prior != "" && (step.stage == "merge" || !manualBuildStage(step.stage) && manualBuildStage(prior)) {
		return label + " skipped: the earlier " + prior + " of " + target.TaskID + " did not complete.", false
	}
	if manualBuildStage(step.stage) || step.stage == "merge" {
		if dep := chatOrderRefusedDependency(record.Value, target, refusedMerges); dep != "" {
			return label + " skipped: it needs " + dep + ", whose merge did not complete.", false
		}
	}
	if manualBuildStage(step.stage) {
		if i := manualTaskIndex(record.Value, target.TaskID); i >= 0 && record.Value.Tasks[i].State == marshal.Escalated {
			return label + " refused: the task is escalated and needs a fresh owner decision.", false
		}
	}
	qualified := target.RunID + "/" + target.TaskID
	if step.stage == "build" && !step.again && marshal.ManualSafeguardsOptional {
		if service := w.runtime.Marshal(); service != nil {
			if line, built := service.ManualBuiltUnreviewed(ctx, target.RunID, target.TaskID); built {
				return line, true
			}
		}
	}
	if step.reviewer != "" {
		ctx = app.WithManualReviewProvider(ctx, step.reviewer)
	}
	verb, args := step.stage, []string{qualified}
	switch verb {
	case "build.from-scratch":
		verb, args = "build", append(args, "--from-scratch")
	case "build.skip-tests":
		verb, args = "build", append(args, "--skip-tests")
	}
	run := func(ctx context.Context) (string, error) { return w.manualRunCommand(ctx, verb, args) }
	var reply string
	if startOnly {
		reply, err = w.startOrderedChatBuild(ctx, target.TaskID, run)
	} else {
		reply, err = run(ctx)
	}
	complete := err == nil && !strings.HasSuffix(reply, "Manual "+verb+" stopped.")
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
	if step.stage == "review" && (strings.Contains(reply, target.TaskID+" review waits (") || strings.Contains(reply, target.TaskID+" review stopped:")) {
		complete = false
	}
	if !complete {
		return label + " did not complete: " + reply, false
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

func (w *Workspace) prepareFinalFix(ctx context.Context) (func() (string, error), error) {
	// A refused final check waits for its owner. Auto has already added the
	// fixes it may add by itself (MarshalService.addFinalFix).
	if isAutomaticProposalContext(ctx) {
		return nil, errors.New("the owner can order the fix in chat")
	}
	m, service, id, provider, err := w.marshalActive(ctx)
	if err != nil {
		return nil, err
	}
	r, err := service.Snapshot(ctx, id)
	if err != nil {
		return nil, err
	}
	if !r.CanFixFinalCheck() {
		return nil, errors.New("this run has no final check points available for another fix")
	}
	return func() (string, error) {
		owner, err := w.manualOwner(ctx)
		if err != nil {
			return "", err
		}
		next, err := service.FixFinalCheck(owner, id, r.Pause.NoticeID)
		if err != nil {
			return "", err
		}
		text := "Added Final check fix (" + next.FinalFixTask + ") to this run."
		w.marshalPublish(m, id, newMarshalPanel(id, provider, next, text))
		return text, nil
	}, nil
}
