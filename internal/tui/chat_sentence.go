package tui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// Manual steps said in the chat. Every action of the Web's Manual button row
// (webManualCapabilities) can be asked for in a short plain sentence in the
// Web chat box and in the terminal chat. A sentence names no new power: it is
// matched to the capability the button would be offered with now, or, for a
// named task or the run's last steps whose button is not offered, to the typed
// command, whose own admission then accepts or refuses it
// (namedTaskSentenceCommand, runSentenceCommand).
//
//	Web       the capability becomes the button's own request (webManualCommand):
//	          full binding, goal key and revision, the request journal, the
//	          double-submit guard, the eligibility re-check in the background
//	          job and the manual-architecture-ready receipt.
//	Terminal  the capability is checked now, then the typed command the buttons
//	          stand for runs on the command lane.
//
// Only whole, short sentences match, and only in Manual mode. Anything else
// is the owner talking to the Marshal and goes there unchanged. merge, drop,
// accept-unreviewed and the delivery need their task or the run named: a
// pronoun alone never starts them. "Tell X: …" and "hand off to …" are not
// sentences: the typed /msg, /say and /handoff are the aliases the Web chat
// box folds in (webSlashChat). A goal with orders behind it is not a sentence
// either (goalOrdersMessage).
type manualSentence struct {
	op      string // the button's op, e.g. "manual/build"
	task    string // the task named
	pronoun bool   // "it", "that", "the next one": the one task the buttons offer
	text    string // the goal's words (manual/goal only)
}

const sentenceTarget = `(?P<target>it|that|this|the\s+task|the\s+next\s+(?:one|task)|(?:task\s+)?[A-Za-z0-9][A-Za-z0-9._-]*)`

func sentenceRule(pattern string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)^(?:` + pattern + `)$`)
}

// sentenceRules are tried in order; the first whole match wins.
var sentenceRules = []struct {
	op string
	re *regexp.Regexp
}{
	{"manual/tasks.import", sentenceRule(`import\s+(?:the\s+)?(?:published\s+|drafted\s+|bound\s+)?tasks(?:\s+draft)?`)},
	{"manual/tasks", sentenceRule(`(?:make|prepare|generate|write|draft|create)\s+(?:the\s+)?tasks(?:\s+for\s+(?:it|this|the\s+goal))?`)},
	{"manual/tasks", sentenceRule(`(?:break|split)\s+(?:it|this|the\s+goal|the\s+plan)\s+(?:in)?to\s+tasks`)},
	{"manual/plan", sentenceRule(`plan(?:\s+(?:it|this|that)(?:\s+out)?|\s+the\s+goal)?`)},
	{"manual/plan", sentenceRule(`(?:make|draft|write|prepare)\s+the\s+plan`)},
	{"manual/plan", sentenceRule(`(?:draft|write|prepare|save)\s+(?:the\s+)?requirements(?:\s+and\s+design)?`)},
	{"manual/architecture", sentenceRule(`(?:draw|draft|make|create|sketch|open|show|start|prepare|review)(?:\s+(?:me|up))?\s+(?:the|an?|our)\s+architecture(?:\s+(?:review|draft|proposal|diagram))?(?:\s+for\s+(?:it|this|the\s+goal))?`)},
	{"manual/approve", sentenceRule(`approve\s+(?:the|this|that|my)\s+plan`)},
	{"manual/use-plan", sentenceRule(`(?:use|bind)\s+(?:the\s+)?(?:approved\s+)?plan`)},
	{"manual/build.from-scratch", sentenceRule(`(?:re)?build\s+` + sentenceTarget + `\s+from\s+scratch`)},
	{"manual/build.skip-tests", sentenceRule(`build\s+` + sentenceTarget + `\s+without\s+(?:the\s+)?tests?`)},
	{"manual/build", sentenceRule(`(?:re)?build\s+` + sentenceTarget + `(?:\s+again)?`)},
	{"manual/review", sentenceRule(`review\s+` + sentenceTarget)},
	{"manual/retry", sentenceRule(`retry\s+` + sentenceTarget)},
	{"manual/accept-unreviewed", sentenceRule(`accept\s+` + sentenceTarget + `\s+without\s+(?:a\s+)?review`)},
	{"manual/merge", sentenceRule(`(?:merge|integrate)\s+` + sentenceTarget)},
	{"manual/drop", sentenceRule(`(?:drop|cancel|withdraw|remove)\s+` + sentenceTarget + `(?:\s+from\s+(?:this|the)\s+run)?`)},
	{"manual/check", sentenceRule(`(?:run|do|start)\s+the\s+final\s+check|final\s+check|(?:check|verify)\s+the\s+run`)},
	{"manual/close", sentenceRule(`(?:deliver|close)\s+the\s+run|deliver\s+the\s+work`)},
}

var (
	sentenceGoal    = regexp.MustCompile(`(?is)^(?:save|set|record)\s+(?:the|my|a)\s+goal\s*:\s*(.+)$`)
	sentenceLead    = regexp.MustCompile(`(?i)^(?:please|ok|okay|now|so|then|and|just|go ahead and|can you|could you|would you|will you|let'?s|you can|i want you to)[, ]+`)
	sentenceTrail   = regexp.MustCompile(`(?i)[, ]+(?:please|now|thanks|thank you)$`)
	sentenceNotTask = map[string]bool{"plan": true, "goal": true, "run": true, "tasks": true, "architecture": true, "requirements": true,
		"design": true, "code": true, "everything": true, "all": true, "again": true, "work": true, "now": true, "later": true,
		"next": true, "first": true, "those": true, "these": true, "a": true, "an": true, "the": true, "my": true, "our": true}
)

// sentenceMax bounds a sentence: longer text is a message, not a step.
const sentenceMax = 120

const ownerDecisionGuidanceCode = "owner_decision_guidance"

// parseManualSentence reads text as one Manual step. ok is false for anything
// that is not exactly such a sentence.
func parseManualSentence(text string) (manualSentence, bool) {
	text = strings.TrimSpace(text)
	if text == "" || strings.HasPrefix(text, "/") {
		return manualSentence{}, false
	}
	if m := sentenceGoal.FindStringSubmatch(text); m != nil {
		if goal := strings.TrimSpace(m[1]); goal != "" && utf8.RuneCountInString(goal) <= webboard.SayMax {
			return manualSentence{op: "manual/goal", text: goal}, true
		}
		return manualSentence{}, false
	}
	if utf8.RuneCountInString(text) > sentenceMax || strings.ContainsAny(text, "\n\r") {
		return manualSentence{}, false
	}
	s := normalizeChatSentence(text)
	for _, rule := range sentenceRules {
		m := rule.re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		out := manualSentence{op: rule.op}
		if i := rule.re.SubexpIndex("target"); i > 0 {
			name := strings.Join(strings.Fields(m[i]), " ")
			switch strings.ToLower(name) {
			case "it", "that", "this", "the task", "the next one", "the next task":
				out.pronoun = true
			default:
				if len(name) > 5 && strings.EqualFold(name[:5], "task ") {
					name = strings.TrimSpace(name[5:])
				}
				if sentenceNotTask[strings.ToLower(name)] {
					continue
				}
				out.task = name
			}
			if sentencePronounOnly(rule.op) && out.pronoun {
				// A pronoun alone never integrates, drops or accepts work.
				return manualSentence{}, false
			}
		}
		return out, true
	}
	return manualSentence{}, false
}

// sentencePronounOnly is the steps that need their task named.
func sentencePronounOnly(op string) bool {
	switch op {
	case "manual/merge", "manual/drop", "manual/accept-unreviewed", "manual/retry":
		return true
	}
	return false
}

// sentenceLabel says each step the way the button row does.
var sentenceLabel = map[string]string{
	"manual/goal": "save the goal", "manual/plan": "draft the requirements and design", "manual/architecture": "open the architecture review",
	"manual/tasks": "prepare the tasks", "manual/tasks.import": "import the published tasks", "manual/approve": "approve the plan",
	"manual/use-plan": "bind the approved plan", "manual/build": "build", "manual/build.skip-tests": "build without tests", "manual/build.from-scratch": "build from scratch",
	"manual/review": "review", "manual/accept-unreviewed": "accept without review", "manual/merge": "integrate", "manual/drop": "drop",
	"manual/check": "run the final check", "manual/close": "deliver the run",
}

func sentenceTaskOp(op string) bool {
	switch op {
	case "manual/build", "manual/build.skip-tests", "manual/build.from-scratch", "manual/review", "manual/accept-unreviewed", "manual/merge", "manual/drop":
		return true
	}
	return false
}

// manualSentenceKnownTask is whether the current Manual run has a task so named.
func (w *Workspace) manualSentenceKnownTask(ctx context.Context, task string) bool {
	if w.runtime == nil || w.store == nil {
		return false
	}
	m := w.marshalSession()
	m.mu.Lock()
	runID := m.runID
	m.mu.Unlock()
	record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), runID)
	if err != nil {
		return false
	}
	for _, t := range record.Value.Tasks {
		if strings.EqualFold(t.PlanTaskID, task) {
			return true
		}
	}
	return false
}

// resolveManualSentence matches s to the capability the buttons offer now.
// handled is false when the words do not name a step the run has (an unknown
// task name), so they go on to the Marshal as a message. A refusal names why
// nothing was started, in the button row's own terms.
func (w *Workspace) resolveManualSentence(ctx context.Context, s manualSentence) (c webboard.SettingCapability, refusal string, handled bool) {
	if w.runtime == nil || w.store == nil {
		return c, "", false
	}
	if s.op != "manual/drop" {
		if manual, err := w.manualMode(ctx); err != nil || !manual {
			return c, "", false
		}
	}
	var candidates []webboard.SettingCapability
	for _, have := range w.manualSteps(ctx) {
		if have.Op == s.op {
			candidates = append(candidates, have)
		}
	}
	label := sentenceLabel[s.op]
	if !sentenceTaskOp(s.op) {
		if len(candidates) == 0 && s.op == "manual/check" {
			// After the last standalone merge the run is closed: say how it
			// ended and where to check, not a generic refusal.
			if reply, closed := w.runtime.ManualClosedRunCheckReply(ctx, w.selectedChatOrderRun(ctx)); closed {
				return c, reply, true
			}
		}
		if len(candidates) == 0 {
			return c, "Not now: the Board offers “" + label + "” only when the goal, plan and run allow it.", true
		}
		return candidates[0], "", true
	}
	if s.pronoun {
		switch len(candidates) {
		case 0:
			return c, "Not now: no task is ready to " + label + ".", true
		case 1:
			return candidates[0], "", true
		}
		var ids []string
		for _, have := range candidates {
			ids = append(ids, have.TaskID)
		}
		return c, "More than one task is ready to " + label + ": " + strings.Join(ids, ", ") + ". Say which one, for example “" + label + " " + ids[0] + "”.", true
	}
	for _, have := range candidates {
		if strings.EqualFold(have.TaskID, s.task) {
			return have, "", true
		}
	}
	if !w.manualSentenceKnownTask(ctx, s.task) {
		if !marshal.ManualSafeguardsOptional && chatOrderName.MatchString(s.task) {
			// The chat of this edition has no orders of its own to name, and the
			// Marshal behind it cannot carry out the step.
			return c, w.noSuchOrder(ctx, s), true
		}
		return c, "", false
	}
	return c, "Not now: " + s.task + " cannot " + label + " at this point of the run. The Work page shows what each task allows.", true
}

var chatOrderName = regexp.MustCompile(`(?i)^order-\d+$`)

// noSuchOrder names the tasks that the step could be meant for, and its command.
func (w *Workspace) noSuchOrder(ctx context.Context, s manualSentence) string {
	var tasks []string
	if record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), w.selectedChatOrderRun(ctx)); err == nil {
		for _, t := range record.Value.Tasks {
			if t.State != marshal.Merged && t.State != marshal.Cancelled {
				tasks = append(tasks, t.PlanTaskID)
			}
		}
	}
	if len(tasks) == 0 {
		return "There is no " + s.task + ": the governed edition takes no work orders in the chat. Type /goal and a sentence for new work, then /marshal plan."
	}
	line := sentenceCommandLine(webboard.SettingCapability{Op: s.op, TaskID: tasks[0]}, s)
	return "There is no " + s.task + ". Open tasks: " + strings.Join(tasks, ", ") + ". Type " + line + "."
}

// sentenceCommandLine is the typed command the capability's button stands for.
func sentenceCommandLine(c webboard.SettingCapability, s manualSentence) string {
	switch c.Op {
	case "manual/goal":
		return "/goal " + s.text
	case "manual/plan":
		return "/marshal plan"
	case "manual/architecture":
		return "/marshal architecture"
	case "manual/tasks":
		return "/marshal tasks"
	case "manual/tasks.import":
		return "/marshal tasks import"
	case "manual/approve":
		return "/marshal approve"
	case "manual/use-plan":
		return "/marshal use-plan"
	case "manual/build.from-scratch":
		return "/marshal build " + c.TaskID + " --from-scratch"
	case "manual/build.skip-tests":
		return "/marshal build " + c.TaskID + " --skip-tests"
	case "manual/build", "manual/review", "manual/accept-unreviewed", "manual/merge", "manual/drop":
		return "/marshal " + strings.TrimPrefix(c.Op, "manual/") + " " + c.TaskID
	case "manual/check", "manual/close":
		return "/marshal " + strings.TrimPrefix(c.Op, "manual/")
	}
	return ""
}

// ownerDecisionReply points a chat request at the choices the Boards expose
// now. Asking for a decision never enters the provider chat or a card writer.
func (w *Workspace) ownerDecisionReply(text string) (string, bool) {
	if len(text) > sentenceMax || strings.ContainsAny(text, "\n\r") {
		return "", false
	}
	words := strings.TrimPrefix(strings.ToLower(normalizeChatSentence(text)), "you ")
	switch words {
	case "yes", "no", "y", "n", "allow", "deny":
		if len(w.pendingInboxRequests()) != 0 {
			return "Nothing sent. To answer a permission card, click a button or press the key shown on it.", true
		}
		return "", false
	case "decide", "decide it", "decide this", "decide for me", "decide yourself", "make the decision", "make the call", "your call",
		"approve", "approve it", "approve this", "approve the restart", "confirm", "confirm it", "confirm this", "confirm the restart",
		"restart", "restart the run", "resume", "resume the run", "continue the run", "decide whether to restart":
	default:
		return "", false
	}

	var b vm.Board
	b.NowLine.ChatAsked = w.boardChatAsked()
	w.collectV2Cards(&b)
	var label string
	if d := b.Decision; d != nil {
		for _, c := range d.Choices {
			if !c.Local {
				label = webboard.CardButtonLabel(c.Label)
				break
			}
		}
	} else if p := b.Paused; p != nil && len(p.Actions) > 0 {
		label = webboard.CardButtonLabel(p.Actions[0].Label)
	}
	if label == "" {
		return "No decision card is open on the Board.", true
	}
	return "This is your decision. On the terminal Board, press Ctrl+K and choose “decide the waiting card”. On Web Board Home, click “" + label + "”.", true
}

// workModeSaid takes "Manual" or "Auto" as the answer while the project still
// asks for its work mode. Later the word is a message like any other.
func (w *Workspace) workModeSaid(ctx context.Context, text string) (reply string, err error, handled bool) {
	mode := strings.TrimSuffix(strings.ToLower(normalizeChatSentence(text)), " mode")
	if mode != "auto" && mode != "manual" || !w.workModeChoicePending(ctx) {
		return "", nil, false
	}
	reply, err = w.applyMarshalSettings(ctx, []string{"work-mode", mode}, true)
	return reply, err, true
}

func normalizeChatSentence(text string) string {
	s := strings.Join(strings.Fields(text), " ")
	for {
		before := s
		s = strings.TrimRight(s, ".!? ")
		s = sentenceLead.ReplaceAllString(s, "")
		s = sentenceTrail.ReplaceAllString(s, "")
		if s == before {
			return s
		}
	}
}

// terminalSentence handles local guidance and Manual steps typed at the terminal.
// Other text goes to the Marshal as a message.
func (w *Workspace) terminalSentence(ctx context.Context, text string) (reply string, err error, handled bool) {
	ctx, order := w.saidOrder(w.stampCommandSource(ctx), text)
	defer func() { order.settle(reply, err, handled) }()
	if reply, handled := w.ownerDecisionReply(text); handled {
		return reply, nil, true
	}
	if reply, err, handled := w.workModeSaid(ctx, text); handled {
		return reply, err, true
	}
	if reply, handled, err := w.startChatOrder(ctx, text); handled {
		if err != nil {
			return "", err, true
		}
		return reply, nil, true
	}
	if ours, err := w.goalOrdersMessage(ctx, text); ours {
		return "", err, err != nil
	}
	s, ok := parseManualSentence(text)
	if !ok {
		return "", nil, false
	}
	line, refusal, handled := w.terminalSentenceCommand(ctx, s)
	if line != "" {
		w.runCommand(ctx, line)
	}
	if refusal != "" {
		return "", plainSentence(refusal, nil), handled
	}
	return "", nil, handled
}

func (w *Workspace) terminalSentenceCommand(ctx context.Context, s manualSentence) (line, refusal string, handled bool) {
	if line := w.namedTaskSentenceCommand(ctx, s); line != "" {
		return line, "", true
	}
	if line, refusal := w.runSentenceCommand(ctx, s); line != "" || refusal != "" {
		return line, refusal, true
	}
	if s.op == "manual/retry" {
		return "", "", false
	}
	c, refusal, handled := w.resolveManualSentence(ctx, s)
	if !handled || refusal != "" {
		return "", refusal, handled
	}
	line = sentenceCommandLine(c, s)
	if line == "" {
		return "", "Not now: that step has no command.", true
	}
	return line, "", true
}

// typedRunStep is the final check or the delivery typed as its command. The page's
// box runs it as the button, which has its own confirmation and receipt.
func typedRunStep(fields []string) (manualSentence, bool) {
	if len(fields) == 2 && strings.EqualFold(fields[0], "/marshal") {
		switch stage := strings.ToLower(fields[1]); stage {
		case "check", "close":
			return manualSentence{op: "manual/" + stage}, true
		}
	}
	return manualSentence{}, false
}

// webSentence runs a Manual sentence or build command from the Web chat box
// through the same request wrapper the buttons use (webManualCommand): the capability's
// full binding and goal key and revision, the request journal and its
// receipt, the double-submit guard and the eligibility re-check inside the
// background job. request is the journal id of the started step, which the
// page follows to its receipt (for the architecture, the
// manual-architecture-ready one that opens the review). handled is false when
// text is neither a Manual sentence nor a build command.
func (w *Workspace) webSentence(text string) (res webboard.Result, request string, handled bool) {
	ctx, order := w.saidOrder(context.WithValue(w.workers.context(), commandSourceKey{}, commandSourceWeb), text)
	defer func() { order.settleWeb(res, request, handled) }()
	if reply, handled := w.ownerDecisionReply(text); handled {
		return webboard.Result{Status: "done", Text: reply, Code: ownerDecisionGuidanceCode}, "", true
	}
	if reply, err, handled := w.workModeSaid(ctx, text); handled {
		if err != nil {
			return refusedErr(err), "", true
		}
		return webboard.Result{Status: "done", Text: reply}, "", true
	}
	if reply, handled, err := w.startChatOrder(ctx, text); handled {
		if err != nil {
			return refusedErr(err), "", true
		}
		return webboard.Result{Status: "done", Text: reply}, "", true
	}
	if ours, err := w.goalOrdersMessage(ctx, text); err != nil {
		return refusedErr(err), "", true
	} else if ours {
		return res, "", false
	}
	fields := strings.Fields(text)
	typedBuild := len(fields) >= 2 && strings.EqualFold(fields[0], "/marshal") && strings.EqualFold(fields[1], "build")
	var s manualSentence
	if typedBuild {
		if len(fields) != 3 {
			return refused("Usage: /marshal build <task>"), "", true
		}
		s = manualSentence{op: "manual/build", task: fields[2]}
	} else if step, ok := typedRunStep(fields); ok {
		if manual, err := w.manualMode(ctx); err != nil {
			return refusedErr(err), "", true
		} else if !manual {
			return refused("This Board command needs Manual work mode."), "", true
		}
		s = step
	} else {
		var ok bool
		s, ok = parseManualSentence(text)
		if !ok {
			return res, "", false
		}
	}
	if line := w.namedTaskSentenceCommand(ctx, s); line != "" {
		return w.webChatCommandIn(ctx, line), "", true
	}
	if line, refusal := w.runSentenceCommand(ctx, s); refusal != "" {
		return refused(refusal), "", true
	} else if line != "" {
		// The final check can take minutes: its answer comes to the Board.
		if !w.startBoardManualCommand(ctx, line, func(ctx context.Context) (string, error) {
			return w.handleCommand(ctx, line)
		}) {
			return refused("The Board is closing."), "", true
		}
		return webboard.Result{Status: "done", Text: webCommandSubmitted}, "", true
	}
	if s.op == "manual/retry" {
		return res, "", false
	}
	c, refusal, handled := w.resolveManualSentence(ctx, s)
	if !handled {
		if typedBuild {
			return refused("The Work page shows which tasks you can build."), "", true
		}
		return res, "", false
	}
	if refusal != "" {
		return refused(refusal), "", true
	}
	payload := webboard.SettingPayload{}
	if c.Op == "manual/goal" {
		payload.Text = s.text
	}
	raw, _ := json.Marshal(payload)
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return refused("The Manual request could not be recorded, so nothing was started."), "", true
	}
	w.mu.RLock()
	project, epoch := w.settingsProjectLocked(), webboard.SettingsEpoch(w.webSettingsFenceLocked())
	w.mu.RUnlock()
	i := store.WebIntent{ProjectID: project, ProjectEpoch: epoch, Owner: "owner", Session: "browser", RequestID: hex.EncodeToString(id[:]),
		Digest: webBindingHash(c.AttemptID, string(raw)), TargetKind: c.Target.Kind, Op: c.Op, Key: c.Target.ID, Value: string(raw),
		Revision: c.Revision, RunID: c.RunID, AttemptID: c.AttemptID}
	if _, err := w.store.AdmitWebSetting(ctx, i); err != nil {
		if errors.Is(err, model.ErrConflict) {
			return refused("That step is already waiting for its answer. Wait for it before asking again."), "", true
		}
		return refused("The Manual request could not be recorded, so nothing was started."), "", true
	}
	execute, result := w.webManualCommand(i, payload)
	if execute == nil {
		_, _ = w.store.RefuseWebSetting(context.WithoutCancel(ctx), i, "writer_refused")
		return result, "", true
	}
	order.answersFor(i.RequestID)
	if started := execute(); started.Status == "refused" {
		return started, "", true
	}
	what := sentenceWhat(c)
	return webboard.Result{Status: "done", Text: "Started: " + what + ". Its answer appears in the Activity and on the Board.", Request: i.RequestID}, i.RequestID, true
}

// namedTaskSentenceCommand is the typed command for a step on a named task
// when that command must decide: its own admission says whether the task can
// take the step now, whatever the run's other tasks do. Retry has only this
// admission. A task under review goes there because the command can wait for
// the review. So does a task whose button is not offered: the command says why.
func (w *Workspace) namedTaskSentenceCommand(ctx context.Context, s manualSentence) string {
	stage := strings.TrimPrefix(s.op, "manual/")
	if s.task == "" || w.runtime == nil || w.store == nil {
		return ""
	}
	if manual, err := w.manualMode(ctx); err != nil || !manual {
		return ""
	}
	runs, err := w.chatOrderRuns(ctx)
	if err != nil {
		return ""
	}
	run, task := pickNamedTaskRun(runs, w.selectedChatOrderRun(ctx), s.task)
	if run == "" {
		return ""
	}
	if stage == "retry" {
		return "/marshal retry " + run + "/" + task
	}
	bare := w.runtime.Marshal()
	reviewing := deferrableBoardStage(stage) && bare != nil && bare.ReviewingManualTask(run, task)
	if !reviewing {
		for _, c := range w.webManualCapabilities(ctx) {
			if c.Op == s.op && c.RunID == run && c.TaskID == task {
				return ""
			}
		}
	}
	return sentenceCommandLine(webboard.SettingCapability{Op: s.op, TaskID: run + "/" + task}, s)
}

// runSentenceCommand is the typed command for the final check and the delivery
// when no button offers them: a run made of chat orders has no saved goal, so
// it has none of the buttons, but the card asks for these very sentences. The
// run decides, as it does for the command. A sentence never does what its words
// do not say: /marshal close also ends a run without delivering it, so then the
// sentence is refused and names that command. Both are "" when the buttons
// decide.
func (w *Workspace) runSentenceCommand(ctx context.Context, s manualSentence) (line, refusal string) {
	if s.op != "manual/check" && s.op != "manual/close" || w.runtime == nil || w.store == nil {
		return "", ""
	}
	if manual, err := w.manualMode(ctx); err != nil || !manual {
		return "", ""
	}
	for _, c := range w.manualSteps(ctx) {
		if c.Op == s.op {
			return "", ""
		}
	}
	record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), w.selectedChatOrderRun(ctx))
	if err != nil || record.Value.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return "", ""
	}
	run := record.Value
	command := sentenceCommandLine(webboard.SettingCapability{Op: s.op}, s)
	override := run.FinalCheckOverride()
	switch {
	case run.Operation != nil:
		return "", "Not now: the run is in the middle of another step. Say it again when that step has ended."
	case run.State == marshal.Verifying,
		override != nil && (s.op == "manual/close" || !run.Pause.SafetyDecision()):
		return command, ""
	case run.State == marshal.Closed:
		if s.op == "manual/check" {
			return "", "" // answered with how the run ended
		}
		return command, ""
	case run.State == marshal.AwaitingUser:
		if s.op == "manual/check" {
			return "", "Not now: the run is paused. Answer its card first."
		}
		return "", "Not now: the run is paused, so there is nothing to deliver yet. Answer its card first, or type /marshal close to end the run without delivering it."
	}
	var open []string
	for _, t := range run.Tasks {
		if t.State != marshal.Merged && t.State != marshal.Cancelled {
			open = append(open, t.PlanTaskID)
		}
	}
	if len(open) == 0 {
		return "", ""
	}
	return "", "Not now: merge or drop the open tasks first: " + strings.Join(open, ", ") + "."
}

// sentenceWhat is the step in the owner's words, with its task.
func sentenceWhat(c webboard.SettingCapability) string {
	what := sentenceLabel[c.Op]
	if c.TaskID != "" {
		what += " " + c.TaskID
	}
	return what
}

// webSlashChat reports whether the Web chat box runs the line as a typed
// command: /goal, /say, /msg, /handoff, /sessions and steps of /marshal.
func webSlashChat(text string) bool {
	if boardManualCommand(text) {
		return true
	}
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false
	}
	switch strings.ToLower(fields[0]) {
	case "/goal", "/msg", "/say", "/handoff", "/sessions":
		return true
	case "/marshal":
		return len(fields) > 1 && (oneOf(strings.ToLower(fields[1]), "retry", "drop", "cancel") ||
			len(fields) > 2 && strings.EqualFold(fields[1], "stop"))
	}
	return false
}

// webChatCommand runs such a line as the typed command, under the local owner.
func (w *Workspace) webChatCommand(text string) webboard.Result {
	return w.webChatCommandIn(context.WithValue(w.workers.context(), commandSourceKey{}, commandSourceWeb), text)
}

func (w *Workspace) webChatCommandIn(ctx context.Context, text string) webboard.Result {
	manual, ordered := false, boardManualCommand(text)
	if ordered {
		var err error
		if manual, err = w.manualMode(ctx); err != nil {
			return refusedErr(err)
		}
		// A retry works in both modes, as in the terminal.
		if !manual && !strings.EqualFold(strings.Fields(text)[1], "retry") {
			return refused("This Board command needs Manual work mode.")
		}
	}
	if manual {
		if saved, err := w.saveWaitingWebCommand(ctx, text); err != nil {
			return refusedErr(err)
		} else if saved != "" {
			w.takeGoalCancel()
			w.cmd.commandSequence.Add(1)
			return webboard.Result{Status: "done", Text: saved}
		}
		if !w.startBoardManualCommand(ctx, text, func(ctx context.Context) (string, error) {
			return w.handleCommand(ctx, text)
		}) {
			return refused("The Board is closing.")
		}
		return webboard.Result{Status: "done", Text: webCommandSubmitted}
	}
	out, err := w.cmd.Handle(ctx, text)
	if err != nil {
		return refusedErr(err)
	}
	w.requestRepaint()
	return webboard.Result{Status: "done", Text: out}
}
