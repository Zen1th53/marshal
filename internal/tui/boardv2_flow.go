package tui

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// flowIn is everything the flow collector reads for one frame. The
// builders below are pure over it, so each is tested without a terminal.
type flowIn struct {
	now                time.Time
	version, project   string
	credentialActivity []vm.Event
	hasRun             bool
	lastRun            bool
	manualRuns         []finishedRun
	deliveryNotice     string
	panel              *MarshalPanel
	run                marshal.Run
	// v is the Board as the classic paint sees it: the run's Board with the
	// live inbox, the owner gates and the open cards. Its own rules (the
	// run word, the inbox count, the stop) are reused so both Boards agree.
	v                   boardVisual
	planning, goalGiven bool
	lateAnswer          bool // matching receipt seen at card selection after inbox capture
	// ownerGoalSent: the owner's message after a closed run is the turn
	// the planner runs now (ownerGoalSent in boardv2_collect_flow.go).
	ownerGoalSent   bool
	chatStartFailed bool
	plannerError    string
	goal            model.GoalContract
	goalSince       time.Time
	goalText        string // the goal the Marshal works on, before a run
	milestone       *planningMark
	// manual is set in Manual work mode: stages the owner did not ask for
	// show as skipped, and nothing is said to run unless a command does.
	manual bool
	// manualTurn is the owner's next command in a Manual run with nothing
	// running (marshal_manual_turn.go), nil otherwise.
	manualTurn      *manualTurn
	manualStop      *manualRefusal
	reviewProviders []string
	archRev         int64
	// memoryAwaiting is how many saved records wait for the owner's
	// confirmation; From you names them calmly when nothing else waits.
	memoryAwaiting int
	archPending    bool
	// archReviewFailed is From you for a stored revision whose review is not
	// up ("" otherwise): why (failed, being prepared, not open since a
	// restart) and the key that opens it. No Accept is offered for it.
	archReviewFailed string
	archAnswering    bool
	archAccepted     bool
	archReviewReady  bool
	notes            []foldedNote
	steps            []marshalStep
	lastCall         time.Time
	stepsProvider    string
	stepsModel       string
	chatProvider     string
	chatModel        string
	marshalProvider  string
	marshalModel     string // as the top bar names it ("Opus 5.5")
	chatWaiting      int
	// chatAsked is set when the Marshal's last chat turn asked the owner
	// something and the chat's input sits idle (chatAskedIn).
	chatPrompt  string
	chatStartup string
	// chatSetup: chatPrompt is the CLI's own setup dialog (folder trust,
	// hooks), not a permission or question dialog.
	chatSetup    bool
	chatAsked    bool
	limits       map[string]int
	globalCap    int
	selectedLane string
	// draftRejected is the Marshal's plan draft the runtime refused and no
	// imported draft has replaced yet; nil for none.
	draftRejected *draftRejectMark
	// signInExpired asks for a new sign-in while a worker needs it; "" for none.
	signInExpired string
	// stall is how the run on the Board does not move, and since when
	// (marshal_plan_stall.go); nil while it moves.
	stall *planStall
}

// fixingPlan reports whether the refused draft is what the Board shows: for
// the run it was refused on, while that run has no stored plan to run. A
// superseding draft refused during a run leaves that run on the Board (the
// refusal is in Activity), so an abandoned replan never hides live work.
func (in flowIn) fixingPlan() bool {
	r := in.draftRejected
	if r == nil {
		return false
	}
	if !in.hasRun {
		return true
	}
	if r.runID != "" && in.panel != nil && in.panel.RunID != "" && r.runID != in.panel.RunID {
		return false
	}
	state := runState(in.run, in.v.board)
	return state == "" || state == marshal.Drafting
}

// stageNames are the Plan pipeline's stages as the Board names them.
var stageNames = []string{"goal", "reqs", "design", "arch", "tasks", "build", "review", "merge"}

const plannerBlockedText = "planning blocked by a provider error"

const (
	stageArch  = 3
	stageTasks = 4
	stageBuild = 5
	stageRev   = 6
	stageMerge = 7
)

// staleSignal is how long a lane may go without a heartbeat before Board v2
// calls it stale. Workers beat every 30 s, so this is two missed beats; the
// classic Board calls a lane lost later, at boardmodel.WorkerBeatGrace.
const staleSignal = 60 * time.Second

// taskCounts are a run's tasks by what they wait on.
type taskCounts struct {
	working, review, queued, parked, merged, cancelled, total int
	// owner is how many of review wait for the owner, not for a reviewer
	// (set by countBoardTasks only).
	owner int
}

func countTasks(tasks []boardmodel.TaskRow) taskCounts {
	c := taskCounts{total: len(tasks)}
	for _, t := range tasks {
		switch t.State {
		case boardmodel.TaskWorking:
			c.working++
		case boardmodel.TaskReview, boardmodel.TaskAccepted:
			c.review++
		case boardmodel.TaskQueued, boardmodel.TaskRework:
			c.queued++
		case boardmodel.TaskParked:
			c.parked++
		case boardmodel.TaskMerged:
			c.merged++
		case boardmodel.TaskCancelled:
			c.cancelled++
		}
	}
	return c
}

// countBoardTasks is countTasks with owner: the built or accepted tasks of a
// Manual run that no review is working on, which wait for the owner's merge.
// They are counted in review too; the run line moves them to waiting.
func countBoardTasks(b boardmodel.Board) taskCounts {
	c := countTasks(b.Tasks)
	if b.Run.PauseCode == marshal.CodePlanCheckFix && slices.ContainsFunc(b.Tasks, func(t boardmodel.TaskRow) bool {
		return t.ID == b.Run.PauseTask && t.State == boardmodel.TaskReview
	}) {
		c.owner++
	}
	if b.ManualReviewing == nil {
		return c
	}
	for _, t := range b.Tasks {
		if (t.State == boardmodel.TaskReview || t.State == boardmodel.TaskAccepted) && !b.ManualReviewing[t.ID] &&
			(b.Run.PauseCode != marshal.CodePlanCheckFix || b.Run.PauseTask != t.ID) {
			c.owner++
		}
	}
	return c
}

func ownerDroppedTasks(evs []events.Event) map[string]bool {
	dropped := make(map[string]bool)
	for _, e := range evs {
		if boardmodel.OwnerDroppedTask(e) {
			dropped[e.TaskID] = true
		}
	}
	return dropped
}

func endedTaskWords(b boardmodel.Board, ended int) string {
	dropped := ownerDroppedTasks(b.Events)
	n := 0
	for _, task := range b.Tasks {
		if task.State == boardmodel.TaskCancelled && dropped[task.ID] {
			n++
		}
	}
	switch {
	case n == 0:
		return fmt.Sprintf("%d cancelled", ended)
	case n == ended:
		return fmt.Sprintf("%d dropped", n)
	default:
		return fmt.Sprintf("%d dropped, %d cancelled", n, ended-n)
	}
}

// flowTop is the top bar.
func flowTop(in flowIn) vm.TopBar {
	t := vm.TopBar{Version: in.version, Project: in.project, Clock: in.now}
	if in.hasRun {
		b := in.v.board
		t.Run = shortRunID(firstSet(firstLine(b.Run.Title), b.Run.ID))
		counts := boardWorkCounts(b)
		t.Workers, t.Reviewing, t.Built, t.Failed = counts.Workers, counts.Reviewing, counts.Built, counts.Failed
	}
	t.State, t.StateTone = flowState(in)
	t.Finalization = in.v.finalization
	t.Inbox = in.inboxCount()
	// The CLI's own setup prompt (folder trust, hooks) is not an inbox entry;
	// the one-line hint says where to answer it.
	if t.State == "YOUR TURN" && t.Inbox == 0 && !in.cliSetupPrompt() {
		t.Inbox = 1
	}
	return t
}

// flowState is the top bar's state word and its tone. With a run it is the
// classic header's run word (board_stop.go runWord) in capitals.
func flowState(in flowIn) (string, vm.Tone) {
	if in.chatPrompt != "" {
		return "YOUR TURN", vm.ToneWarn
	}
	if in.archPending && !in.archAnswering {
		return "YOUR TURN", vm.ToneWarn
	}
	if in.lastRun {
		if in.requestWaits() {
			return "YOUR TURN", vm.ToneWarn
		}
		return "READY", vm.ToneMuted
	}
	if in.chatBlocksPlanning() {
		if line, ownerAction := planningContextLine(in.plannerError); line != "" && !ownerAction {
			return "PLANNING", vm.ToneInfo
		}
		return "YOUR TURN", vm.ToneWarn
	}
	if in.fixingPlan() {
		if in.draftRejected.overdue(in.now) {
			return "YOUR TURN", vm.ToneWarn
		}
		return "FIXING PLAN", vm.ToneWarn
	}
	if in.stall.ownerTurn(in.now) {
		return "YOUR TURN", vm.ToneWarn
	}
	if !in.hasRun {
		switch {
		case in.v.ownerWaits() || in.milestone != nil && in.milestone.OwnerTurn:
			return "YOUR TURN", vm.ToneWarn
		case in.planning || in.milestone != nil || in.goalGiven:
			return "PLANNING", vm.ToneInfo
		}
		return "READY", vm.ToneMuted
	}
	b := in.v.board
	if in.v.quotaCardActive() {
		c := countTasks(b.Tasks)
		if n := c.total - c.merged - c.cancelled; n > 0 {
			return fmt.Sprintf("%d PAUSED", n), vm.ToneWarn
		}
		return "PAUSED", vm.ToneWarn
	}
	if in.manualTurn != nil {
		// A Manual run with nothing running waits for the owner's next
		// command: it is not running, whatever the run's stored state says.
		return "YOUR TURN", vm.ToneWarn
	}
	if in.v.ask != nil && !in.v.ask.answerPending() && !b.Run.UserPaused {
		// The Marshal's question outranks what comes next and how the run ended.
		return "YOUR TURN", vm.ToneWarn
	}
	if in.ownerGoalSent {
		return "PLANNING", vm.ToneInfo
	}
	if droppedLastTask(in.run, b.Events) {
		return "CLOSED · NOTHING DELIVERED", vm.ToneWarn
	}
	if cancelledTaskRun(in.run) {
		return "CANCELLED", vm.ToneWarn
	}
	if ownerClosedUndelivered(in.run) {
		return "CLOSED · NOT DELIVERED", vm.ToneWarn
	}
	phase, _, _ := in.v.runWord()
	if in.run.ArchitectureProgress == marshal.ArchitectureContinuing &&
		(phase == phaseRunning || phase == phaseReviewing || phase == phaseFinalCheck) {
		return "CONTINUING", vm.ToneInfo
	}
	switch phase {
	case phaseUserPaused:
		return "PAUSED", vm.ToneWarn
	case phaseStopped:
		return "PAUSED", vm.ToneBad
	case phaseWaiting:
		return "YOUR TURN", vm.ToneWarn
	case phaseReviewing:
		return "REVIEWING", vm.ToneVio
	case phaseDone:
		return "DONE", vm.ToneOK
	case phaseMerging:
		return "MERGING", vm.ToneInfo
	case phaseFinalCheck:
		return "FINAL CHECK", vm.ToneInfo
	case phaseDeliveryReady:
		return "READY TO DELIVER", vm.ToneWarn
	case phaseDelivering:
		return "DELIVERING", vm.ToneInfo
	case phasePlanning:
		return "PLANNING", vm.ToneInfo
	case phaseStarting:
		return "STARTING", vm.ToneMuted
	case phaseNotRunning:
		return "NOT RUNNING", vm.ToneWarn
	}
	return "RUNNING", vm.ToneOK
}

// requestWaits reports a request that needs the owner's answer, which outranks
// a finished run. "What next?" alone belongs to that run, and so do questions
// about records of the past, which hold nothing up.
func (in flowIn) requestWaits() bool {
	return slices.ContainsFunc(ownerAsks(in), func(a ownerAsk) bool {
		switch a.kind {
		case "", decisionNext, decisionOldWorkers, decisionImportedMemories:
			return false
		}
		return !strings.HasPrefix(a.line, optionalAsk)
	})
}

func (in flowIn) chatBlocksPlanning() bool {
	return (in.chatStartFailed || in.plannerError != "") && (!in.hasRun || runState(in.run, in.v.board) == marshal.Drafting && !in.v.board.Run.UserPaused)
}

// flowNowLine is the NOW row. FromYou is never empty.
func flowNowLine(in flowIn) vm.NowLine {
	n := vm.NowLine{Marshal: firstSet(marshalModelLabel(in.marshalProvider, firstSet(in.marshalModel, in.chatModel)), "Marshal")}
	if doing := flowDoing(in); doing != "" {
		n.Marshal += " · " + doing
	}
	n.Work = flowWork(in)
	n.StallWaiting = in.stall.taskWait(in.now)
	if in.scopesManualRuns() && !strings.Contains(n.Work, "merged this session") {
		// The session's total already counts this session's earlier runs.
		n.EarlierRuns = in.earlierRunsSummary()
	}
	n.ManualDelivered = manualDeliveryShown(in)
	// Skipped integrated tests are not a confirmed final check (1.0.6).
	n.ManualDeliveryChecked = manualDeliveryChecked(in) && !in.run.FinalCheckSkipped
	n.DeliveryBranch = cleanBoard(strings.TrimPrefix(in.run.TargetRef, "refs/heads/"))
	n.ArchitecturePending = in.archPending
	n.NotDeliveredBranch = notDeliveredBranch(in)
	if work, ok := notDeliveredWork(in); ok {
		n.NotDelivered = cleanBoard(work.Sentences())
	}
	if manualUnverifiedDelivery(in.run) {
		n.VerificationNext = firstSet(in.deliveryNotice, manualVerifyDelivered)
	}
	n.FromYou, n.FromYouOK = fromYou(in)
	n.ChatAsked = n.FromYou == vm.ChatAskedLine
	n.ChatPrompt = in.chatPrompt
	n.ChatStartup = in.chatStartup
	return n
}

// flowDoing is what the Marshal does now, in a few words.
func flowDoing(in flowIn) string {
	if in.chatPrompt != "" {
		return "waiting for you in the terminal chat"
	}
	if in.chatBlocksPlanning() {
		if in.plannerError != "" {
			if line, ownerAction := planningContextLine(in.plannerError); line != "" {
				if ownerAction {
					return "waiting for project context"
				}
				return "re-reading project context"
			}
			return plannerBlockedText
		}
		return "chat couldn't start"
	}
	if in.lastRun {
		return "waiting for a new goal"
	}
	if in.run.ArchitectureProgress != "" {
		return in.run.ArchitectureProgress
	}
	var doing string
	if in.fixingPlan() {
		r := in.draftRejected
		doing = "fixing the plan the runtime refused"
		if in.now.After(r.since) {
			doing += " · " + goalElapsed(in.now.Sub(r.since))
		}
		if in.chatWaiting > 0 {
			doing = joinDot(doing, countOf(in.chatWaiting, "request")+" to decide")
		}
		return doing
	}
	if !in.hasRun {
		switch m := in.milestone; {
		case m != nil:
			doing = m.Now
			if !m.Since.IsZero() && in.now.After(m.Since) {
				doing += " · " + goalElapsed(in.now.Sub(m.Since))
			}
		case in.planning:
			doing = "planning the tasks"
		case in.goalGiven:
			doing = "working on your goal"
		default:
			doing = "waiting for a goal"
		}
		return doing
	}
	b := in.v.board
	if in.manualTurn != nil {
		doing = "waiting for your next order"
		if in.chatWaiting > 0 {
			doing = joinDot(doing, countOf(in.chatWaiting, "request")+" to decide")
		}
		return doing
	}
	switch runState(in.run, b) {
	case marshal.Drafting:
		doing = "drafting the plan"
	case marshal.Approved, marshal.Dispatching:
		switch {
		case in.v.onlyReviewing():
			doing = "reviewing hand-ins"
		case b.Run.Running > 0 || in.v.liveLanes() > 0:
			doing = "watching the work"
		default:
			doing = "starting tasks"
		}
	case marshal.Reviewing:
		doing = "reviewing hand-ins"
	case marshal.Merging:
		doing = "merging"
	case marshal.Verifying:
		switch in.v.finalization {
		case vm.DeliveryReady:
			doing = "waiting for you to deliver"
		case vm.Delivering:
			doing = "delivering"
		default:
			doing = "final check"
			for _, g := range in.v.gates {
				if g.autoReview {
					doing = "waiting for architecture review"
					break
				}
			}
		}
	case marshal.AwaitingUser:
		doing = "waiting for you"
	case marshal.Closed:
		doing = "done"
	}
	if in.chatWaiting > 0 {
		doing = joinDot(doing, countOf(in.chatWaiting, "request")+" to decide")
	}
	return doing
}

// runState is the run's state, from the Board's head when the snapshot has
// none.
func runState(run marshal.Run, b boardmodel.Board) marshal.RunState {
	if run.State != "" {
		return run.State
	}
	return b.Run.State
}

func manualDeliveryShown(in flowIn) bool {
	return manualUnverifiedDelivery(in.run) || in.run.State == marshal.Closed && in.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
}

func (in flowIn) otherManualRuns() []finishedRun {
	id := ""
	if in.panel != nil {
		id = in.panel.RunID
	}
	return slices.DeleteFunc(slices.Clone(in.manualRuns), func(saved finishedRun) bool { return saved.panel.RunID == id })
}

func (in flowIn) scopesManualRuns() bool {
	return marshal.ManualSafeguardsOptional && (in.hasRun && in.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual ||
		!in.hasRun && in.manual)
}

func (in flowIn) otherRunsInTaskList() []finishedRun {
	if in.scopesManualRuns() {
		return nil
	}
	return in.otherManualRuns()
}

func (in flowIn) earlierRunsSummary() string {
	earlier := in.otherManualRuns()
	if len(earlier) == 0 {
		return ""
	}
	merged := 0
	for _, saved := range earlier {
		merged += finishedMerged(saved)
	}
	return countOf(len(earlier), "earlier run") + " · " + countOf(merged, "task") + " merged"
}

// finishedMerged counts the run's own merged tasks, not its Board rows, so a
// run that merged several tasks adds all of them.
func finishedMerged(saved finishedRun) int {
	n := 0
	for _, t := range saved.panel.run.Tasks {
		if t.State == marshal.Merged {
			n++
		}
	}
	return max(n, countTasks(saved.panel.Board.Tasks).merged)
}

// inSession reports whether the run was started since this process started:
// runs stored by an earlier session are not this session's.
func (in flowIn) inSession(runID string) bool {
	for _, saved := range in.manualRuns {
		if saved.panel.RunID == runID {
			return saved.thisSession
		}
	}
	return true
}

// sessionMergedWords is the session's total once earlier runs of this session
// exist, since each delivered order closes its run: "4 orders merged this
// session · last: order-4 · 4 delivered to main". "" when this run is the only
// one of the session. Only runs of this session count. Delivery is named for
// the orders delivered when some run was closed without delivery.
func sessionMergedWords(in flowIn, thisRun int, where string) string {
	var others []finishedRun
	for _, saved := range in.otherManualRuns() {
		if saved.thisSession {
			others = append(others, saved)
		}
	}
	if len(others) == 0 {
		return ""
	}
	if in.panel == nil || !in.inSession(in.panel.RunID) {
		thisRun = 0
	}
	total, delivered := thisRun, thisRun
	for _, saved := range others {
		n := finishedMerged(saved)
		total += n
		if r := saved.panel.run; r.State == marshal.Closed && !ownerClosedUndelivered(r) && r.TargetRef == in.run.TargetRef {
			delivered += n
		}
	}
	text := countOf(total, "order") + " merged this session"
	if thisRun > 0 {
		last := ""
		for i := len(in.v.board.Events) - 1; i >= 0 && last == ""; i-- {
			if e := in.v.board.Events[i]; e.Type == events.EventTypeMarshalTaskMerged && !marshal.IntegrationReusedHead(e) {
				last = e.TaskID
			}
		}
		if last == "" {
			for _, t := range in.run.Tasks {
				if t.State == marshal.Merged {
					last = t.PlanTaskID
				}
			}
		}
		if last != "" {
			text += " · last: " + cleanBoard(last)
		}
	}
	switch {
	case delivered == total:
		text += " · " + where
	case delivered > 0:
		text += fmt.Sprintf(" · %d %s", delivered, where)
	}
	return text
}

// flowWork reports building, review and queued work.
func flowWork(in flowIn) string {
	work := flowRunWork(in)
	other := in.otherRunsInTaskList()
	if len(other) == 0 {
		return work
	}
	var merged, total int
	for _, saved := range other {
		c := countTasks(saved.panel.Board.Tasks)
		merged, total = merged+c.merged, total+c.total
	}
	if in.hasRun && !in.lastRun {
		work = "Current run · " + work
	}
	return fmt.Sprintf("%s · %d of %d merged in other runs (%d)", work, merged, total, len(other))
}

// cancelledTaskRun covers runs closed with every task dropped.
func cancelledTaskRun(run marshal.Run) bool {
	return run.State == marshal.Closed && ownerClosedUndelivered(run) &&
		len(run.Tasks) > 0 && !slices.ContainsFunc(run.Tasks, func(t marshal.Task) bool {
		return !marshal.TaskDropped(run, t)
	})
}

// droppedLastTask reports a run closed because its last task was dropped, not
// because the owner closed or cancelled the run (/marshal close drops every
// unbuilt task and marks those drops: run_close). A run
// recorded before that mark reads as dropped.
func droppedLastTask(run marshal.Run, evs []events.Event) bool {
	return cancelledTaskRun(run) && slices.ContainsFunc(evs, boardmodel.OwnerDroppedTask) && !slices.ContainsFunc(evs, func(e events.Event) bool {
		closing, _ := e.Data["run_close"].(bool)
		return closing && boardmodel.OwnerDroppedTask(e)
	})
}

// droppedRunWords says what a run closed by dropping its tasks delivered:
// "order-3 dropped · nothing delivered".
func droppedRunWords(run marshal.Run) string {
	if len(run.Tasks) == 1 {
		return run.Tasks[0].PlanTaskID + " dropped · nothing delivered"
	}
	return fmt.Sprintf("%d tasks dropped · nothing delivered", len(run.Tasks))
}

// droppedRunStage is the one stage of a run closed by dropping its tasks.
func droppedRunStage(run marshal.Run) string {
	if len(run.Tasks) == 1 {
		return "run closed: its only task was dropped"
	}
	return "run closed: every task was dropped"
}

// notDeliveredWork is where the work of the run shown is when the owner
// closed it without delivering; ok is false for any other run.
func notDeliveredWork(in flowIn) (work marshal.UndeliveredWork, ok bool) {
	if !in.hasRun || in.panel == nil || !ownerClosedUndelivered(in.run) || cancelledTaskRun(in.run) {
		return work, false
	}
	return app.UndeliveredWork(in.panel.RunID, in.run), true
}

// notDeliveredBranch is the branch holding the merged work of the run
// shown when the owner closed it without delivering, "" when nothing was
// merged and for any other run.
func notDeliveredBranch(in flowIn) string {
	work, _ := notDeliveredWork(in)
	return cleanBoard(work.Integration)
}

func manualDeliveryChecked(in flowIn) bool {
	return manualDeliveryShown(in) && !manualUnverifiedDelivery(in.run) && in.run.ManualVerificationCommit != ""
}

func flowRunWork(in flowIn) string {
	completion := "merged"
	if slices.ContainsFunc(in.v.board.Events, marshal.IntegrationReusedHead) {
		completion = "complete"
	}
	if in.hasRun && ownerClosedUndelivered(in.run) {
		text := "closed · not delivered"
		if droppedLastTask(in.run, in.v.board.Events) {
			text = droppedRunWords(in.run)
		}
		if work, ok := notDeliveredWork(in); ok {
			text += " · " + cleanBoard(work.Place())
		}
		if in.lastRun {
			text = "Last run: " + text
		}
		return text
	}
	// Only a completed delivery event confirms where an Auto run landed.
	if in.run.State == marshal.Closed && !manualDeliveryShown(in) {
		for _, e := range in.v.board.Events {
			if e.Type == events.EventTypeMarshalRunClosed && e.Data["owner_delivery"] == true {
				if branch, _ := e.Data["target"].(string); branch != "" {
					c := countTasks(in.v.board.Tasks)
					text := fmt.Sprintf("%d of %d tasks %s · delivered to %s", c.merged, c.total, completion, cleanBoard(branch))
					if line := cleanBoard(vm.FinalCheckNotRun(in.run)); line != "" {
						text += " · " + line
					}
					return text
				}
			}
		}
	}
	if manualDeliveryShown(in) {
		c := countTasks(in.v.board.Tasks)
		where := "delivered"
		if branch := strings.TrimPrefix(in.run.TargetRef, "refs/heads/"); branch != "" {
			where += " to " + cleanBoard(branch)
		}
		text := fmt.Sprintf("%d of %d tasks %s · %s", c.merged, c.total, completion, where)
		final := " · final check passed"
		if in.run.FinalCheckSkipped {
			final = " · some integrated tests were not run"
			if line := cleanBoard(vm.FinalCheckNotRun(in.run)); line != "" {
				final = " · " + line
			}
		}
		if !manualDeliveryChecked(in) {
			// No final check spoke for the result: its own check does.
			final = ""
			if line := cleanBoard(vm.MergedCheckNotRun(in.run)); line != "" {
				final = " · " + line
			}
		}
		text += final
		if in.lastRun && in.scopesManualRuns() {
			if session := sessionMergedWords(in, c.merged, where); session != "" {
				// Each delivered order closes its run: the session's total, not
				// the last run's own "1 of 1".
				return session + final
			}
			text = "Last run: " + text
		}
		return text
	}
	if in.lastRun {
		c := countTasks(in.v.board.Tasks)
		result := fmt.Sprintf("Last run: done · %d of %d %s", c.merged, c.total, completion)
		if c.cancelled > 0 {
			result += " · " + endedTaskWords(in.v.board, c.cancelled)
		}
		for i := len(in.v.board.Events) - 1; i >= 0; i-- {
			e := in.v.board.Events[i]
			if e.Type == events.EventTypeMarshalRunClosed && !e.At.IsZero() {
				result += " · " + e.At.Local().Format("2006-01-02 15:04")
				break
			}
		}
		return result
	}
	if !in.hasRun {
		return "none yet"
	}
	c := countTasks(in.v.board.Tasks)
	var parts []string
	counts := boardWorkCounts(in.v.board)
	if counts.Workers > 0 || counts.Reviewing > 0 {
		parts = append(parts, counts.WorkCounts())
	}
	if n := len(in.v.cutOffTasks()); n > 0 {
		parts = append(parts, fmt.Sprintf("%d interrupted", n))
	}
	cut, stopped := 0, 0
	for _, t := range in.v.board.Tasks {
		if c, ok := in.v.cutOffs[t.ID]; ok && t.State == boardmodel.TaskQueued {
			cut++
			if c.Stopped {
				stopped++
			}
		}
	}
	if cut > stopped {
		parts = append(parts, fmt.Sprintf("%d %s", cut-stopped, vm.CutOffNote))
	}
	if stopped > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", stopped, vm.StoppedNote))
	}
	if c.queued > cut {
		parts = append(parts, fmt.Sprintf("%d queued", c.queued-cut))
	}
	if c.parked > 0 {
		parts = append(parts, fmt.Sprintf("%d stuck", c.parked))
	}
	if len(parts) > 0 {
		return strings.Join(parts, " · ")
	}
	if c.total > 0 && c.merged == c.total-c.cancelled {
		if c.merged > 0 && completion == "merged" && runState(in.run, in.v.board) != marshal.Closed {
			completion = "merged into the run, not yet on your branch"
		}
		if c.cancelled > 0 {
			return fmt.Sprintf("%d of %d %s · %s", c.merged, c.total, completion, endedTaskWords(in.v.board, c.cancelled))
		}
		return fmt.Sprintf("all %d %s", c.merged, completion)
	}
	return "none running"
}

// optionalAsk begins the line of a request that nothing waits on.
const optionalAsk = "optional: "

// ownerAsk is one thing that waits for the owner. inbox marks the ones the
// inbox counts.
type ownerAsk struct {
	line  string
	inbox bool
	kind  string
	ref   string // the Inbox selection route and the target key
	turn  bool   // the Manual command outside the inbox
	step  bool   // the next step of a project without a run
}

// The refs of the inbox lines a click reaches (boardv2_mouse.go).
const (
	v2RefInbox = "inbox:"
	v2RefGate  = "gate:"
	v2RefOwner = "owner:"
)

// ownerAsks is everything that waits for the owner now, in the order the
// owner should answer it: decisions in the inbox, the gates and cards, then
// the stops and the chat.
func ownerAsks(in flowIn) []ownerAsk {
	v := in.v
	var out []ownerAsk
	ref, kind := "", ""
	add := func(inbox bool, line string) {
		if line = homeAskLine(line); line != "" {
			out = append(out, ownerAsk{line: line, inbox: inbox, kind: kind, ref: ref})
		}
		ref, kind = "", ""
	}
	for _, it := range planApprovalFirst(v.board.Inbox, v.gates) {
		ref, kind = v2RefInbox+it.Request.Key(), decisionInbox
		line := inboxAskLine(it)
		if in.optionalMemory(it) {
			// Manual (default edition): the owner asked for no memory
			// decision, and nothing waits on it. It is offered, never
			// presented as a step the owner owes.
			line = optionalAsk + line
		}
		add(true, line)
	}
	for _, g := range v.gates {
		if !g.sent && !g.next {
			ref, kind = v2RefGate+g.key, g.kind
			if g.autoReview {
				add(true, g.title)
			} else {
				add(true, g.kind+" "+g.title)
			}
		}
	}
	// Keep every owner card reachable from its Inbox row.
	for _, openKind := range (ownerCardsOpen{guard: v.guard != nil, next: v.next != nil, ask: v.ask != nil, req: v.req != nil, change: v.change != nil}).kinds() {
		kind = openKind
		switch kind {
		case decisionGuard:
			ref = v2RefOwner + ownerCardKey(kind, "", v.guard.at)
			add(true, "changed files: keep or undo them")
		case decisionNext:
			ref = v2RefOwner + "next:" + v.next.RunID
			add(true, "the run is done: choose what is next")
		case decisionAsk:
			if !v.ask.answerPending() {
				ref = v2RefOwner + v.ask.decisionKey()
				add(true, "the Marshal asks: "+firstLine(v.ask.Question))
			}
		case decisionRequirements:
			ref = v2RefOwner + ownerCardKey(kind, "", v.req.At)
			add(true, "check the requirements")
		case decisionChange:
			ref = v2RefOwner + ownerCardKey(kind, v.change.runID+":", v.change.at)
			add(true, "confirm the plan change")
		}
		kind, ref = "", ""
	}
	add(true, in.signInExpired)
	turn := in.manualTurn
	pausedMerge := turn != nil && turn.step == "merge" && turn.afterPause
	if pausedMerge {
		add(true, turn.ask())
	}
	if m := in.milestone; !in.hasRun && m != nil && m.OwnerTurn && len(out) == 0 {
		if in.archPending && m.Step == stageArch {
			kind = decisionArchitecture
		}
		add(false, m.Now)
		if len(out) > 0 {
			out[0].step = true
		}
	}
	if r := in.draftRejected; in.fixingPlan() && r.overdue(in.now) {
		// The Marshal was told the reason and has not sent a fix in time:
		// the owner looks at the chat (Activity has the reason).
		add(false, "plan refused "+goalElapsed(in.now.Sub(r.since))+" ago, no fix yet: open the Marshal chat")
	}
	if t := in.manualTurn; t != nil && t.broken == "" && t.step != "merge" {
		if line := homeAskLine(t.ask()); line != "" {
			out = append(out, ownerAsk{line: line, turn: true})
		}
	}
	for _, line := range manualInboxAsks(in.run, turn) {
		if !pausedMerge || line != turn.ask() {
			add(true, line)
		}
	}
	if s := in.stall; s.ownerTurn(in.now) && len(out) == 0 {
		// Nothing else waits for the owner and the run has not moved:
		// say why instead of a silent "queued".
		add(false, stallAsk(s, in.now))
	}
	return out
}

func (in flowIn) optionalMemory(it boardmodel.InboxItem) bool {
	return in.manual && marshal.ManualSafeguardsOptional && it.Kind == boardmodel.InboxMemory
}

// inboxAskLine is one permission request in a few words.
func inboxAskLine(it boardmodel.InboxItem) string {
	r := it.Request
	object := firstSet(firstLine(r.Object), it.Canonical)
	var line string
	switch {
	case r.IsSettingRaise():
		line = firstLine(r.Reason)
	case it.OwnerDelivery():
		line = "Deliver to " + object
	case it.PlanReviewChoice() && r.PlanChange:
		line = "approve a change to the plan?"
	case it.PlanReviewChoice():
		line = "approve the plan with reduced review?"
	case it.Kind == boardmodel.InboxEgress:
		line = "allow network access to " + object
	case it.Kind == boardmodel.InboxTool:
		line = "allow the Marshal's tool " + object
	case it.Kind == boardmodel.InboxRead:
		line = "allow reading " + object
	case it.Kind == boardmodel.InboxCredential:
		line = "allow credential " + object
	case it.Kind == boardmodel.InboxMemory:
		line = "keep memory " + object
	case strings.TrimSpace(object) == "/marshal approve":
		line = "approve the plan?"
	default:
		line = "confirm " + object
	}
	if r.TaskID != "" {
		line = r.TaskID + ": " + line
	}
	return line
}

// architectureAcceptLine is the owner's pending Accept, naming the revision
// the review shows when it is known.
func architectureAcceptLine(revision int64) string {
	if revision > 0 {
		return fmt.Sprintf("Accept the architecture (rev %d)", revision)
	}
	return "Accept the architecture"
}

// fromYou is the NOW row's "from you": the first thing that waits for the
// owner (and how many more), or "nothing" with the next expected ask.
const manualVerifyDelivered = app.ManualDeliveryCheckWarning

type fromYouUrgency int

const (
	fromYouPause fromYouUrgency = iota
	fromYouArchitectureBlock
	fromYouQuestion
	fromYouRequirements
	fromYouDecision
	fromYouArchitecture
	fromYouOffer // it can wait: no turn and no worker is held back
	fromYouSavedAnswer
	fromYouQuiet // nothing is held back by it
	fromYouIdle
)

// decisionUrgency orders the owner decisions in both the Home line and the
// card selection. Pauses and chat questions also enter the Home selection.
func decisionUrgency(kind string, answerPending, architectureBlocks bool) fromYouUrgency {
	switch {
	case answerPending:
		return fromYouSavedAnswer
	case kind == decisionAsk:
		return fromYouQuestion
	case kind == decisionRequirements:
		return fromYouRequirements
	case kind == decisionArchitecture && architectureBlocks:
		return fromYouArchitectureBlock
	case kind == decisionArchitecture:
		return fromYouArchitecture
	case kind == decisionNext, kind == decisionOldWorkers, kind == decisionImportedMemories, kind == decisionCrash:
		return fromYouOffer
	case quietCard(kind):
		return fromYouQuiet
	default:
		return fromYouDecision
	}
}

// urgency is the one order of the waiting cards. The terminal's queue and the
// card the Web shows both follow it.
func (d v2Decision) urgency(architectureBlocks bool) fromYouUrgency {
	switch {
	case d.card.Resume:
		return fromYouPause
	case d.card.MemoryRequest && !d.card.AnswerPending:
		return fromYouOffer // a memory to keep holds up no turn
	}
	return decisionUrgency(d.kind, d.card.AnswerPending, architectureBlocks)
}

func (in flowIn) architectureBlocks() bool {
	line, _ := planningContextLine(in.plannerError)
	progress := in.run.ArchitectureProgress
	return line == architectureReviewNext && in.chatBlocksPlanning() ||
		in.hasRun && !in.lastRun && (strings.HasPrefix(progress, marshal.ArchitectureAcceptProgress) ||
			strings.HasPrefix(progress, "Review and Accept revision "))
}

type fromYouItem struct {
	source vm.AttentionKind
	rank   fromYouUrgency
	line   string
	ok     bool
	card   bool
	turn   bool
}

func fromYou(in flowIn) (string, bool) {
	item := selectFromYou(in, nil)
	return item.line, item.ok
}

// selectFromYou picks the first blocker. A frame supplies its actionable
// cards, so dismissed cards remain in the Inbox without taking over Home.
func selectFromYou(in flowIn, b *vm.Board) fromYouItem {
	best := fromYouItem{rank: fromYouIdle, line: "nothing", ok: true}
	pick := func(rank fromYouUrgency, line string, card ...bool) bool {
		if line != "" && rank < best.rank {
			best = fromYouItem{rank: rank, line: line, card: len(card) > 0 && card[0]}
			return true
		}
		return false
	}
	pause := in.pauseAsk()
	if b != nil && b.Paused != nil {
		pause = firstSet(pause, b.Paused.Cause, b.Paused.Title)
	}
	if b != nil && b.Decision != nil && b.Decision.Resume {
		pick(fromYouPause, b.Decision.Title, true)
	}
	// A delivery stop can itself require the pending review. Keep the
	// revision-bound action available alongside the stop in that case.
	needsReview := b != nil && b.Decision != nil && b.Decision.Kind == decisionArchitecture &&
		in.panel != nil && in.panel.Stopped && in.run.State == marshal.Verifying && (in.archPending || in.archReviewFailed != "")
	pick(fromYouPause, pause, needsReview)
	// A provider dialog cannot take the owner's Manual key. Home
	// shows the dialog alongside the command in that case.
	if in.manualTurn == nil && pick(fromYouQuestion, in.chatPrompt) {
		best.source = vm.AttentionChat
	}
	archBlocks := in.architectureBlocks()
	if b != nil && b.Decision != nil {
		d := b.Decision
		line := d.Title
		if d.Kind == decisionArchitecture && in.archPending {
			line = archFromYou(in)
			if contextLine, _ := planningContextLine(in.plannerError); archBlocks && contextLine == architectureReviewNext {
				line = contextLine
			}
		} else if d.Kind == decisionArchitecture && in.archReviewFailed != "" {
			// The card's revision cannot be opened yet: no Accept, the reason.
			line = in.archReviewFailed
		}
		pick(decisionUrgency(d.Kind, d.AnswerPending, archBlocks), line, true)
	}
	if in.chatAsked && pick(fromYouQuestion, vm.ChatAskedLine) {
		best.source = vm.AttentionChat
	}
	if in.plannerError == marshalChatEndedLine && !in.chatBlocksPlanning() {
		// A run goes on without the chat, but the owner is told it ended and
		// how to start it again, not left talking to a dead pane.
		pick(fromYouDecision, marshalChatEndedLine)
	}
	if in.chatBlocksPlanning() {
		if line, ownerAction := planningContextLine(in.plannerError); ownerAction {
			rank := fromYouDecision
			if line == architectureReviewNext {
				rank = fromYouArchitectureBlock
			}
			pick(rank, line)
		}
	}
	if in.archPending && !in.archAnswering {
		pick(decisionUrgency(decisionArchitecture, false, archBlocks), archFromYou(in))
	} else if !in.archPending && !in.archAnswering && in.archReviewFailed != "" {
		// Ranked as the Accept would be, so the architecture card (it says
		// the review is not open and takes a) stays in front.
		archCard := b != nil && b.Decision != nil && b.Decision.Kind == decisionArchitecture
		pick(decisionUrgency(decisionArchitecture, false, archBlocks), in.archReviewFailed, archCard)
	}
	for _, ask := range ownerAsks(in) {
		// The line that it is the owner's turn hides no card that waits.
		if best.card && best.rank == fromYouOffer && (ask.turn || ask.step && ask.kind == "") {
			continue
		}
		if (b == nil || ask.kind == "") && pick(decisionUrgency(ask.kind, false, archBlocks), ask.line) {
			best.source, best.turn = vm.AttentionOwner, ask.turn
			if ask.inbox {
				best.source = vm.AttentionInbox
			}
		}
	}
	if best.rank == fromYouIdle && in.run.FinalFixTask != "" && in.run.State != marshal.Closed {
		for _, task := range in.run.Tasks {
			if task.PlanTaskID == in.run.FinalFixTask && task.State != marshal.Merged {
				return fromYouItem{rank: fromYouIdle, line: fmt.Sprintf("fixing what the final check refused (round %d of %d)", in.run.FinalFixRound, marshal.FinalFixLimit), ok: true}
			}
		}
	}
	if best.rank != fromYouIdle {
		return best
	}
	if manualUnverifiedDelivery(in.run) {
		notice := firstSet(in.deliveryNotice, manualVerifyDelivered)
		return fromYouItem{rank: fromYouIdle, line: notice, ok: notice == app.ManualDeliveryNoFinalCheck}
	}
	if in.chatBlocksPlanning() {
		if line, _ := planningContextLine(in.plannerError); line != "" {
			return fromYouItem{rank: fromYouIdle, line: line, ok: true}
		}
		line := "retry the Marshal chat with m in the terminal"
		if in.plannerError == marshalChatEndedLine {
			line = marshalChatEndedLine
		} else if in.plannerError != "" {
			line = "Fix the provider or switch planners (m). The planner said: " + in.plannerError
		}
		return fromYouItem{rank: fromYouIdle, line: line}
	}
	if next := nextAsk(in); next != "" {
		best.line = "nothing · next ask: " + next
	} else if in.memoryAwaiting > 0 {
		best.line = memoryAwaitingLine(in.memoryAwaiting)
	}
	return best
}

// pauseAsk is what From you says of the run's pause, "" when there is none.
func (in flowIn) pauseAsk() string {
	pause := in.pauseLine()
	if in.run.FinalCheckRefused() {
		// Keep the action visible even for a long refusal. The paused card
		// carries the full reason and the individual findings.
		pause = "Final check refused"
		if in.run.CanFixFinalCheck() {
			pause += " · " + marshal.FinalFixOrder
			if in.run.FinalCheckOverride() != nil {
				pause += " or deliver the run"
			}
		} else if in.run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto {
			pause += " · Deliver anyway / Stop"
		} else if in.run.FinalCheckOverride() != nil {
			pause += " · rerun the check or deliver the run"
		} else {
			pause += " · rerun the check or stop"
		}
	}
	return pause
}

func (in flowIn) pauseLine() string {
	v := in.v
	if s, ok := v.stopNotice(); ok {
		if s.waiting {
			return "run paused: " + s.reason
		}
		return "run stopped: " + firstSet(s.reason, "choose how to recover")
	}
	if v.quotaCardActive() {
		return "limits reached: choose how to continue"
	}
	if v.board.Run.UserPaused && in.hasRun && runState(in.run, v.board) != marshal.Closed {
		return "You stopped the run. Choose Ctrl+K Continue or use the Web Continue button when ready."
	}
	return ""
}

// Auto's From you lines while an architecture revision waits for the
// owner's Accept: the plan approval comes first when it waits, and work that
// builds meanwhile is not held up by the Accept, only delivery is.
const (
	archAfterPlan         = "Approve the plan first; the architecture Accept comes after it"
	archWhileBuildingTail = " · building continues; delivery waits for your Accept"
	archWhileBuilding     = archAcceptFromYou + archWhileBuildingTail
	archAcceptFromYou     = "Accept the architecture"
)

// archFromYou is From you while the architecture waits for the Accept.
func archFromYou(in flowIn) string {
	if planApprovalWaiting(in) {
		return archAfterPlan
	}
	if in.hasRun && !in.lastRun && in.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		if c := countTasks(in.v.board.Tasks); c.working+c.review+c.queued > 0 {
			return architectureAcceptLine(in.archRev) + archWhileBuildingTail
		}
	}
	return architectureAcceptLine(in.archRev)
}

// planApprovalWaiting reports whether the plan approval really waits for
// the owner: a plan gate, a plan approval request in the inbox in Manual,
// or, in Auto (where the Marshal approves its own plans), only an approval
// with reduced review that the owner must choose.
func planApprovalWaiting(in flowIn) bool {
	for _, g := range in.v.gates {
		if g.kind == decisionPlan && !g.sent {
			return true
		}
	}
	manual := in.manual || in.hasRun && in.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
	for _, it := range in.v.board.Inbox {
		if it.PlanReviewChoice() || manual && isPlanApproval(it) {
			return true
		}
	}
	return false
}

// nextAsk is the next thing the owner will be asked, "" when none is
// expected: the architecture and the plan while planning, task acceptance
// when the owner accepts tasks, and the final review before merge unless
// the owner already authorized the close.
func nextAsk(in flowIn) string {
	if marshal.ManualSafeguardsOptional && in.manual {
		return ""
	}
	plan := "plan approval"
	if editionExtreme {
		// Auto approves its own plan here. The exceptions, reduced review
		// and a plan left unapproved, are asked when they happen.
		plan = ""
	}
	if !in.hasRun {
		switch m := in.milestone; {
		case m != nil && m.Step < stageArch:
			return "architecture review"
		case m != nil && m.Step == stageArch && !m.OwnerTurn && !m.Applying:
			return "architecture review"
		case m != nil, in.planning:
			return plan
		case in.goalGiven:
			return "architecture review"
		}
		return ""
	}
	if in.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		// A Manual run asks nothing by itself: each step is the owner's
		// own command, so there is no "next ask" to wait for.
		return ""
	}
	switch runState(in.run, in.v.board) {
	case marshal.Drafting, "":
		// No stored plan yet (a panel before the first import, for example
		// after a refused draft): the plan comes next.
		return plan
	case marshal.Closed:
		return ""
	}
	c := countTasks(in.v.board.Tasks)
	if in.run.Settings.AcceptanceMode == marshal.AcceptUser && c.merged+c.cancelled < c.total {
		return "task acceptance"
	}
	if app.OwnerDeliveryRequired(in.run) {
		switch in.v.finalization {
		case vm.DeliveryReady:
			return "delivery confirmation"
		case vm.Delivering:
			return ""
		default:
			return "delivery after the final check"
		}
	}
	if !in.run.ValidCloseAuthorization() {
		return "final review before merge"
	}
	return ""
}

// cliSetupPrompt reports a dialog of the planner CLI's own setup (folder trust,
// hooks) before any run exists: it is not an inbox entry. The NOW row's
// one-line hint still says where to answer it; the Inbox pane no longer lists
// it. A permission or question dialog, and any dialog during a run, still
// counts.
func (in flowIn) cliSetupPrompt() bool {
	return in.chatPrompt != "" && in.chatSetup && !in.hasRun
}

func (in flowIn) inboxCount() int {
	n := in.v.inboxCount() + len(manualInboxAsks(in.run, in.manualTurn))
	if in.signInExpired != "" {
		n++
	}
	return n
}

// flowInbox is the Inbox pane.
func flowInbox(in flowIn) vm.Inbox {
	ib := vm.Inbox{Count: in.inboxCount(), Next: nextAsk(in)}
	for _, gate := range in.v.gates {
		if gate.next {
			ib.Next = gate.title
			break
		}
	}
	for _, a := range ownerAsks(in) {
		if a.inbox {
			ib.Lines = append(ib.Lines, a.line)
			ib.Refs = append(ib.Refs, a.ref)
		}
	}
	state, _ := flowState(in)
	if state == "YOUR TURN" && ib.Count == 0 && !in.cliSetupPrompt() {
		line, clear := fromYou(in)
		if clear {
			line = "Check the run for the next action"
		}
		ib.Fallback = true
		ib.Count = 1
		ib.Lines = append(ib.Lines, line)
		ib.Refs = append(ib.Refs, "")
	}
	return ib
}

// flowPlan is the Plan pane: the stage pipeline, counts, ETA and rates.
func flowPlan(in flowIn) vm.Plan {
	var p vm.Plan
	if !in.hasRun && !in.goalGiven && !in.planning && in.milestone == nil {
		return p
	}
	b := in.v.board
	c := countTasks(b.Tasks)
	p.Stages = flowStages(in, c)
	if !in.hasRun {
		// Before a run the Plan pane names the goal being planned.
		if p.Title = in.goalText; p.Title == "" && in.goalGiven {
			p.Title = "your goal"
		}
		return p
	}
	co := countBoardTasks(b)
	p.Done, p.Active, p.Waiting, p.Total = c.merged, c.working+c.review-co.owner, c.queued+c.parked+co.owner, c.total
	other := in.otherRunsInTaskList()
	for _, saved := range other {
		counts := countBoardTasks(saved.panel.Board)
		p.Done += counts.merged
		p.Active += counts.working + counts.review - counts.owner
		p.Waiting += counts.queued + counts.parked + counts.owner
		p.Total += counts.total
	}
	if p.Total > 0 {
		p.Title = countOf(p.Total, "task")
	}
	if len(other) != 0 {
		p.Title += fmt.Sprintf(" across %d runs", len(other)+1)
	} else if p.Total > 0 {
		if words := sessionOrdersWords(in, p.Total); words != "" {
			p.Title = words
		}
	}
	if !b.Run.Started.IsZero() {
		p.Accepted = "accepted"
		if in.run.PlanVersion > 0 {
			p.Accepted += fmt.Sprintf(" rev %d", in.run.PlanVersion)
		}
		p.Accepted += " · " + b.Run.Started.Local().Format("15:04")
	}
	p.ETA = flowETA(b, c, in.now)
	p.Throughput, p.MergedPerHr = throughput(b.Events, b.Run.ID, in.now)
	for _, t := range b.Tasks {
		p.Reworked += t.Returns
	}
	if b.Run.Tokens.Known {
		p.Tokens, p.TokensKnown = b.Run.Tokens.Value, true
	}
	return p
}

// flowStages maps the run (or the planning milestone before one exists)
// onto goal → reqs → design → arch → tasks → build → review → merge.
func flowStages(in flowIn, c taskCounts) []vm.Stage {
	if in.hasRun && cancelledTaskRun(in.run) {
		if droppedLastTask(in.run, in.v.board.Events) {
			return []vm.Stage{{Name: droppedRunStage(in.run), State: "cancelled"}}
		}
		return []vm.Stage{{Name: "run cancelled", State: "cancelled"}}
	}
	cur, note := -1, ""
	allDone := false
	closed := in.hasRun && in.run.State == marshal.Closed && ownerClosedUndelivered(in.run)
	if !in.hasRun {
		switch m := in.milestone; {
		case m != nil && m.Step >= 0 && m.Step < len(app.PlanningMilestoneSteps):
			cur = m.Step
			if !m.Since.IsZero() && in.now.After(m.Since) {
				note = goalElapsed(in.now.Sub(m.Since))
			}
		case in.planning:
			cur = stageTasks
		case in.goalGiven:
			cur = 1
			if !in.goalSince.IsZero() && in.now.After(in.goalSince) {
				note = goalElapsed(in.now.Sub(in.goalSince))
			}
		}
	} else {
		state := runState(in.run, in.v.board)
		if state == marshal.AwaitingUser && in.run.Pause != nil && in.run.Pause.ResumeState != "" {
			state = in.run.Pause.ResumeState
		}
		reviewing := boardWorkCounts(in.v.board).Reviewing
		// In Manual, the stored review phase can describe a hand-in
		// that is waiting for an order.
		if in.v.board.ManualReviewing != nil {
			switch {
			case reviewing > 0:
				state = marshal.Reviewing
			case state == marshal.Reviewing:
				state = marshal.Dispatching
			}
		}
		switch state {
		case marshal.Drafting:
			cur = stageTasks
		case marshal.Reviewing:
			cur, note = stageRev, reviewNote(reviewing)
		case marshal.Merging:
			cur = stageMerge
		case marshal.Verifying:
			cur, note = stageMerge, "final check"
			switch in.v.finalization {
			case vm.DeliveryReady:
				note = "ready to deliver"
			case vm.Delivering:
				note = "delivering"
			}
		case marshal.Closed:
			allDone = true
		default:
			switch {
			case c.total > 0 && c.merged+c.cancelled == c.total:
				cur = stageMerge
			case reviewing > 0 && c.working+c.queued+c.parked == 0:
				cur, note = stageRev, reviewNote(reviewing)
			default:
				cur, note = stageBuild, fmt.Sprintf("%d/%d", c.merged, c.total)
			}
		}
	}
	if in.chatBlocksPlanning() && in.plannerError != "" {
		switch line, ownerAction := planningContextLine(in.plannerError); {
		case line == architectureReviewNext:
			cur, note = stageArch, "review required"
		case line == "":
			note = "blocked by provider"
		case ownerAction:
			note = "waiting for project context"
		default:
			note = "re-reading project context"
		}
	}
	out := make([]vm.Stage, len(stageNames))
	for i, name := range stageNames {
		s := vm.Stage{Name: name, State: "todo"}
		switch {
		case allDone || i < cur:
			s.State = "done"
		case i == cur:
			s.State, s.Note = "current", note
		}
		if closed {
			s.State, s.Note = closedStage(in, i)
		}
		if s.State == "done" {
			switch {
			case i == stageRev && in.hasRun && in.scopesManualRuns() && c.merged > 0:
				if manualStageSkipped(in, i) {
					s.State, s.Note = "skipped", "accepted without a separate review"
				}
			case in.manual && manualStageSkipped(in, i):
				s.State = "skipped"
				if i == stageRev {
					s.Note = "accepted without a separate review"
				}
			}
		}
		if i == stageArch && in.archRev > 0 && (in.archAccepted || s.State != "todo") {
			s.Note = strings.TrimSpace(fmt.Sprintf("rev %d %s", in.archRev, s.Note))
			s.ReviewReady = in.archReviewReady && s.State == "current"
		}
		if i == stageArch && in.run.ArchitectureProgress != "" {
			s.State, s.Note = "current", in.run.ArchitectureProgress
		}
		if i == stageBuild && s.State == "done" && c.total > 0 {
			s.Note = fmt.Sprintf("%d/%d", c.merged, c.total)
		}
		out[i] = s
	}
	return out
}

// closedStage is stage i of a run the owner closed without delivering. The
// plan was approved, or there would be no run; each later stage is done only
// when every task of the run went through it, and nothing was delivered.
func closedStage(in flowIn, i int) (state, note string) {
	var total, built, accepted, merged int
	for _, t := range in.v.board.Tasks {
		if t.State == boardmodel.TaskCancelled {
			continue
		}
		total++
		switch t.State {
		case boardmodel.TaskMerged:
			merged++
			fallthrough
		case boardmodel.TaskAccepted:
			accepted++
			fallthrough
		case boardmodel.TaskReview:
			built++
		}
	}
	reached := func(n int) (string, string) {
		if total > 0 && n == total {
			return "done", ""
		}
		return "todo", fmt.Sprintf("%d/%d", n, total)
	}
	switch i {
	case stageArch:
		switch {
		case in.archAccepted || in.manual && in.archRev == 0:
		case in.archRev > 0:
			return "todo", "not accepted"
		default:
			return "todo", ""
		}
	case stageBuild:
		return reached(built)
	case stageRev:
		return reached(accepted)
	case stageMerge:
		if merged == 0 {
			return "todo", ""
		}
		return "todo", fmt.Sprintf("%d/%d merged, not delivered", merged, total)
	}
	return "done", ""
}

func reviewNote(reviewing int) string {
	if reviewing == 0 {
		return ""
	}
	return fmt.Sprintf("%d in review", reviewing)
}

// flowETA is the average time a merged task took, times the tasks left,
// over the lanes that work them; 0 when no task has merged yet.
func flowETA(b boardmodel.Board, c taskCounts, now time.Time) time.Duration {
	var sum time.Duration
	n := 0
	for _, t := range b.Tasks {
		if t.State != boardmodel.TaskMerged {
			continue
		}
		if d, ok := t.Elapsed(now); ok && d > 0 {
			sum += d
			n++
		}
	}
	left := c.total - c.merged - c.cancelled
	if n == 0 || left <= 0 {
		return 0
	}
	lanes := 0
	for _, l := range b.Lanes {
		if liveLane(l) {
			lanes++
		}
	}
	if lanes == 0 {
		lanes = b.Run.LaneCap
	}
	lanes = max(1, min(lanes, left))
	return (sum / time.Duration(n)) * time.Duration(left) / time.Duration(lanes)
}

// throughput is the run's merges per 5 minutes over the last hour, oldest
// first, and their total.
func throughput(evs []events.Event, runID string, now time.Time) ([]int, int) {
	const buckets, width = 12, 5 * time.Minute
	out := make([]int, buckets)
	total := 0
	for _, e := range evs {
		if e.Type != events.EventTypeMarshalTaskMerged || marshal.IntegrationReusedHead(e) || (runID != "" && e.RunID != runID) {
			continue
		}
		age := now.Sub(e.At)
		if age < 0 || age >= buckets*width {
			continue
		}
		out[buckets-1-int(age/width)]++
		total++
	}
	return out, total
}

// flowLanes is the Lanes pane, one row per live worker invocation.
func flowLanes(in flowIn) vm.Lanes {
	var out vm.Lanes
	out.Limits, out.Max = limitsText(in.limits, in.globalCap, in.v.board.Lanes), workerPlaces(in)
	if !in.hasRun {
		return out
	}
	b := in.v.board
	approvals := pendingApprovals(in)
	for _, l := range b.Lanes {
		row := vm.Lane{Name: l.Worker, Provider: l.Provider, Selected: in.selectedLane != "" && l.Worker == in.selectedLane}
		if t, ok := taskRow(b, l.TaskID); ok {
			row.Task = strings.TrimSpace(t.ID + " " + firstLine(t.Title))
		} else {
			row.Task = l.TaskID
		}
		row.Model = firstSet(l.Model, taskModel(in.run, l.TaskID))
		if chosen, effort := taskWorkerChoiceOnBoard(in.run, b.Events, l.TaskID, l.Provider); !row.Reviewing && l.State != boardmodel.LaneReview && (chosen != "" || effort != "") {
			// The lane builds its task with the owner's model and effort.
			row.Model, row.Effort = firstSet(chosen, row.Model), effort
		}
		switch {
		case l.State == boardmodel.LaneReview:
			row.Step, row.Reviewing = "reviewing", true
			row.Task = "review " + row.Task
		case l.State == boardmodel.LaneLost:
			row.Step = "no worker"
		case l.State == boardmodel.LaneRework:
			row.Step = "rework"
		case l.State == boardmodel.LaneParked:
			row.Step = "stuck"
		case l.State == boardmodel.LaneIdle:
			row.Step = "idle"
		case l.Status != "" && l.Status != "working":
			row.Step = l.Status
		case !l.Liveness.ModelWaitSince.IsZero():
			row.Step = "waiting on model"
		case l.Liveness.Starting:
			row.Step = "starting"
		case l.Liveness.Process == app.ProcessUnverifiable:
			row.Step = "unverified"
		default:
			row.Step = "working"
		}
		laneLiveness(&row, l, in.now)
		row.LaneActivity = l.Liveness.LaneActivity
		if l.Wait != "" && row.Notice == "" {
			row.Note = l.Wait
		}
		laneSignal(&row, l, in.now)
		if row.Waiting = laneWaiting(row, l, in.now); row.Waiting == nil {
			if a, ok := approvals[l.TaskID]; ok && !row.Reviewing {
				row.Waiting = approvalWait(a)
			}
		}
		if !l.Started.IsZero() && in.now.After(l.Started) {
			row.Elapsed = in.now.Sub(l.Started)
		}
		if l.Heartbeat && !l.Beat.IsZero() {
			row.LastSignal = max(0, in.now.Sub(l.Beat))
			row.Stale = row.LastSignal > staleSignal
		}
		if in.panel != nil && in.panel.RunID == b.Run.ID && !in.lastRun && row.Waiting == nil {
			row.Rate = in.panel.workerRates.forLane(b, in.run, l)
		}
		out.Items = append(out.Items, row)
	}
	return out
}

// taskWorkerChoice is the model and effort a run's task runs with on
// provider: the owner's choice for the task or the provider default its
// build used. Both are "" when none is recorded or the task's worker is
// another provider.
func taskWorkerChoice(run marshal.Run, taskID, provider string) (model, effort string) {
	for _, t := range run.Tasks {
		if t.PlanTaskID == taskID && marshal.WorkerProviderID(t.Worker) == marshal.WorkerProviderID(provider) {
			return t.WorkerModelEffort()
		}
	}
	return "", ""
}

func taskWorkerChoiceOnBoard(run marshal.Run, decisions []events.Event, taskID, provider string) (model, effort string) {
	model, effort = taskWorkerChoice(run, taskID, provider)
	for i := len(decisions) - 1; i >= 0; i-- {
		event := decisions[i]
		if event.TaskID != taskID || (event.Type != events.EventTypeMarshalTaskDispatched && event.Type != events.EventTypeMarshalTaskReassigned) {
			continue
		}
		worker, _ := event.Data["worker"].(string)
		if marshal.WorkerProviderID(worker) == marshal.WorkerProviderID(provider) {
			launchedModel, _ := event.Data["model"].(string)
			launchedEffort, _ := event.Data["effort"].(string)
			return firstSet(launchedModel, model), firstSet(launchedEffort, effort)
		}
		break
	}
	return model, effort
}

// taskModel is the model a run's task was routed to, "" when not recorded.
func taskModel(run marshal.Run, taskID string) string {
	for _, t := range run.Tasks {
		if t.PlanTaskID == taskID && t.WorkerSelection != nil {
			return firstSet(t.WorkerSelection.SelectedModel, t.WorkerSelection.RequestedModel)
		}
	}
	return ""
}

// workerPlaces is how many workers the open tasks can have at once: the total,
// or less when the limits of the providers that build them come to less. The
// status line's "no place free" is true only for that number.
func workerPlaces(in flowIn) int {
	places := map[string]int{}
	for _, l := range in.v.board.Lanes {
		places[providerName(l.Provider)] = in.limits[providerName(l.Provider)]
	}
	for _, t := range in.v.board.Tasks {
		if t.State == boardmodel.TaskMerged || t.State == boardmodel.TaskCancelled {
			continue
		}
		if t.Worker == "" {
			return in.globalCap // its provider is not chosen yet
		}
		places[providerName(t.Worker)] = in.limits[providerName(t.Worker)]
	}
	sum := 0
	for _, n := range places {
		if n <= 0 {
			return in.globalCap // no limit of its own
		}
		sum += n
	}
	if sum == 0 || in.globalCap > 0 && in.globalCap < sum {
		return in.globalCap
	}
	return sum
}

// limitsText is "limit claude 4 · agy 4 · total 12": the providers with a
// lane on the Board (every provider with a limit when none has), then the
// total.
func limitsText(limits map[string]int, total int, lanes []boardmodel.Lane) string {
	shown := map[string]bool{}
	for _, l := range lanes {
		shown[providerName(l.Provider)] = true
	}
	var names []string
	for p, n := range limits {
		if n > 0 && (len(shown) == 0 || shown[p]) {
			names = append(names, p)
		}
	}
	slices.Sort(names)
	var parts []string
	for _, p := range names {
		parts = append(parts, fmt.Sprintf("%s %d", p, limits[p]))
	}
	if total > 0 {
		parts = append(parts, fmt.Sprintf("total %d", total))
	}
	if len(parts) == 0 {
		return ""
	}
	return "limit " + strings.Join(parts, " · ")
}

// flowTasks is the Tasks pane, in task ID order.
func flowTasks(in flowIn) []vm.Task {
	if !in.hasRun {
		return nil
	}
	b := in.v.board
	deps := map[string][]string{}
	for _, t := range in.run.Tasks {
		deps[t.PlanTaskID] = t.DependsOn
	}
	state := map[string]boardmodel.TaskState{}
	for _, t := range b.Tasks {
		state[t.ID] = t.State
	}
	reviewers := taskReviewers(b.Events)
	reviewed := manualReviewEvidence(b.Events)
	alreadyPresent := map[string]bool{}
	for _, e := range b.Events {
		if e.Type == events.EventTypeMarshalTaskMerged {
			alreadyPresent[e.TaskID] = marshal.IntegrationReusedHead(e)
		}
	}
	approvals := pendingApprovals(in)
	dropped := ownerDroppedTasks(b.Events)
	starts := map[string]int{}
	for _, e := range b.Events {
		if e.Type == events.EventTypeMarshalTaskDispatched {
			starts[e.TaskID]++
		}
	}
	rows := slices.Clone(b.Tasks)
	slices.SortStableFunc(rows, func(x, y boardmodel.TaskRow) int { return cmp.Compare(x.ID, y.ID) })
	out := make([]vm.Task, 0, len(rows))
	for _, t := range rows {
		row := vm.Task{Returns: t.Returns, Starts: starts[t.ID], ID: t.ID, Title: firstLine(t.Title), Files: filesCell(t.Scope), Writer: providerName(t.Worker)}
		if t.Worker == "" {
			row.Writer = ""
		}
		row.Model, row.Effort = taskWorkerChoiceOnBoard(in.run, b.Events, t.ID, t.Worker)
		row.Model = firstSet(row.Model, taskModel(in.run, t.ID))
		row.Reviewer = reviewers[t.ID]
		switch t.State {
		case boardmodel.TaskMerged:
			row.State = "merged"
			if alreadyPresent[t.ID] {
				row.Note = "Already integrated"
			}
		case boardmodel.TaskReview:
			row.State = "review"
			if b.ManualReviewing[t.ID] {
				row.Note = "being reviewed"
			}
			if b.Run.PauseCode == marshal.CodePlanCheckFix && b.Run.PauseTask == t.ID {
				row.State, row.Note = "waiting", "plan check fix"
			}
		case boardmodel.TaskAccepted:
			row.State, row.Note = "review", "merging"
		case boardmodel.TaskWorking:
			row.State = "building"
			if b.Run.Driving && slices.Contains(b.Run.Checking, t.ID) && !b.Live(t.ID) {
				// Its worker has finished: the Marshal checks the result.
				row.Note = "worker done, checking the result"
			} else if !b.Run.Driving && !b.Live(t.ID) && !b.Run.UserPaused {
				// The worker is gone and nothing drives the run (a restart):
				// it is not building, and starts again only when the owner
				// orders it or the run continues.
				row.State, row.Note = "waiting", vm.CutOffNote
			}
		case boardmodel.TaskRework:
			row.State, row.Note = "waiting", fmt.Sprintf("rework %d queued", max(1, t.Returns))
		case boardmodel.TaskParked:
			row.State, row.Note = "waiting", "stuck: needs you"
		case boardmodel.TaskCancelled:
			row.State = "cancelled"
			if dropped[t.ID] {
				row.State = "dropped"
			}
		default:
			row.State, row.Note = "waiting", waitsOn(deps[t.ID], state)
			if c, cut := in.v.cutOffs[t.ID]; cut && t.State == boardmodel.TaskQueued {
				row.Note = c.Note()
			}
		}
		if i := manualTaskIndex(in.run, t.ID); i >= 0 {
			row.Check = cleanBoard(vm.CheckOf(in.run.Tasks[i]).Line())
		}
		row.Waiting = taskWaiting(in, t, deps[t.ID], state, approvals)
		if t.State == boardmodel.TaskRework && row.Waiting != nil {
			switch {
			case row.Waiting.Source == vm.SourceHandInReview:
				row.Note = "rebuild pending"
			case row.Waiting.Code == vm.WaitOwner:
				row.Note = "waiting for you"
			}
		}
		if row.Waiting != nil && strings.HasPrefix(row.Waiting.Inspect, "/marshal merge ") {
			switch t.State {
			case boardmodel.TaskReview:
				row.State, row.Note = "waiting", "built"
			case boardmodel.TaskAccepted:
				row.State, row.Note = "waiting", "accepted"
			}
		}
		if (t.State == boardmodel.TaskReview || t.State == boardmodel.TaskAccepted) && slices.ContainsFunc(manualBrokenTasks(in.run), func(rt marshal.Task) bool { return rt.PlanTaskID == t.ID }) {
			// It does not compile: it is not in review, the call is the owner's.
			row.State, row.Note = "waiting", doesNotCompileWord
		} else if (t.State == boardmodel.TaskReview || t.State == boardmodel.TaskAccepted) && slices.ContainsFunc(manualCheckFailedTasks(in.run), func(rt marshal.Task) bool { return rt.PlanTaskID == t.ID }) {
			// Its check failed: not built, not offered for merge.
			row.State, row.Note = "waiting", checkFailedWord
			if slices.ContainsFunc(in.run.Tasks, func(rt marshal.Task) bool { return rt.PlanTaskID == t.ID && rt.CheckNotRunLine() != "" }) {
				row.Note = checkNotRunWord
			}
		}
		if row.State == "building" {
			row.Provider = laneWait(b, t.ID)
		}
		if !b.ManualReviewing[t.ID] {
			if i := manualTaskIndex(in.run, t.ID); i >= 0 {
				projectReviewWait(in, in.run.Tasks[i], &row)
			}
		}
		if (row.State == "review" || row.State == "merged") && row.Reviewer == "" && (!in.manual || reviewed[t.ID]) {
			row.Reviewer = "marshal"
		}
		out = append(out, row)
	}
	return out
}

func projectReviewWait(in flowIn, task marshal.Task, row *vm.Task) {
	wait := task.RequestedReviewWait(app.MarshalReviewAttempt(task))
	if wait == nil {
		return
	}
	review := &vm.ReviewWait{Description: cleanBoard(wait.Description()), Historical: wait.Superseded || task.State != marshal.HandedIn || task.ResultCommit == ""}
	row.ReviewWait = review
	if review.Historical {
		return
	}
	if in.panel != nil {
		review.RunID = in.panel.RunID
	}
	review.Description = reviewFailureLine(wait.Description())
	review.Again = app.ReviewCutOff(*wait)
	if !review.Again {
		for _, provider := range in.reviewProviders {
			if provider != wait.Provider {
				review.Providers = append(review.Providers, provider)
			}
		}
	}
	canMerge := marshal.ManualSafeguardsOptional && task.CheckFailedLine() == "" && task.CheckMergeRefusedLine() == "" && task.DoesNotCompile() == ""
	review.Merge = in.v.manualMerges[task.PlanTaskID].Attempt != 0 ||
		canMerge && in.run.State != marshal.Closed && in.run.Pause == nil && in.run.Operation == nil && in.run.CommandFence == ""
	row.State, row.Note = "waiting", "review waiting"
	row.Waiting = &vm.Waiting{Code: vm.WaitReviewProvider, Label: review.Description, Source: "run"}
}

// laneWait is the provider notice of the live lane on task id, "" for none.
func laneWait(b boardmodel.Board, id string) string {
	for _, l := range b.Lanes {
		if l.TaskID == id && l.Wait != "" {
			return l.Wait
		}
	}
	return ""
}

// waitsOn is a queued task's note: the tasks it still waits on, "queued"
// when it waits on none.
func waitsOn(deps []string, state map[string]boardmodel.TaskState) string {
	var open []string
	for _, d := range deps {
		if s, ok := state[d]; ok && s != boardmodel.TaskMerged && s != boardmodel.TaskCancelled {
			open = append(open, d)
		}
	}
	switch len(open) {
	case 0:
		return "queued"
	case 1:
		return "waits " + open[0]
	}
	return fmt.Sprintf("waits %s +%d", open[0], len(open)-1)
}

// filesCell is a task's files in one short cell: "review.go +2".
func filesCell(files []string) string {
	if len(files) == 0 {
		return ""
	}
	cell := filepath.Base(files[0])
	if len(files) > 1 {
		cell += fmt.Sprintf(" +%d", len(files)-1)
	}
	return cell
}

// taskReviewers reads the primary review provider from the latest decision.
// Older decisions recorded only the cross-review provider.
func taskReviewers(evs []events.Event) map[string]string {
	out := map[string]string{}
	for _, e := range evs {
		if e.TaskID == "" {
			continue
		}
		switch e.Type {
		case events.EventTypeMarshalTaskAccepted, events.EventTypeMarshalTaskReturned:
			p, _ := e.Data["review_provider"].(string)
			if p == "" {
				p, _ = e.Data["cross_review_provider"].(string)
			}
			if strings.TrimSpace(p) != "" {
				out[e.TaskID] = providerName(p)
			}
		}
	}
	return out
}

// flowActivity is the Activity pane: the run's state changes and the
// background notes, newest first, equal events within foldWindow folded.
func flowActivity(in flowIn) []vm.Event {
	evs := slices.Clone(in.credentialActivity)
	unchanged := map[events.Sequence]bool{}
	accepted := map[events.Sequence]string{}
	buildFailures := map[events.Sequence]string{}
	mergeRefusals := map[events.Sequence]string{}
	reviewReturns := map[events.Sequence]string{}
	laneAdmissionDetails := map[events.Sequence]string{}
	rejectedHandIns := map[events.Sequence]bool{}
	for _, e := range in.v.board.Events {
		if marshal.IntegrationReusedHead(e) {
			unchanged[e.Sequence] = true
		}
		if e.Type == events.EventTypeMarshalTaskAccepted {
			accepted[e.Sequence] = acceptedChecksDetail(e)
		}
		for _, note := range app.AcceptedReviewNotes(e) {
			evs = append(evs, vm.Event{At: e.At, Kind: "review_note", Text: e.TaskID + " · " + note})
		}
		if reason, _ := e.Data[app.ManualBuildFailureKey].(string); reason != "" {
			buildFailures[e.Sequence] = reason
		}
		if line := app.MergeRefusalNotice(e); line != "" {
			mergeRefusals[e.Sequence] = line
		}
		if line := app.ReviewReturnNotice(e); line != "" {
			reviewReturns[e.Sequence] = line
		}
		if detail, _ := e.Data[store.LaneAdmissionNoticeDetailKey].(string); e.Type == events.EventTypeMarshalEscalated && detail != "" {
			laneAdmissionDetails[e.Sequence] = detail
		}
		if e.Data[app.ManualRejectedHandInKey] == true {
			rejectedHandIns[e.Sequence] = true
		}
	}
	// A start or a move names the worker's model and effort when it has them.
	workers := map[events.Sequence]string{}
	for _, e := range in.v.board.Events {
		if e.Type != events.EventTypeMarshalTaskReassigned && e.Type != events.EventTypeMarshalTaskDispatched {
			continue
		}
		worker, _ := e.Data["worker"].(string)
		chosen, _ := e.Data["model"].(string)
		effort, _ := e.Data["effort"].(string)
		if worker != "" && (chosen != "" || effort != "") {
			workers[e.Sequence] = cleanBoard(marshal.WorkerWords(providerName(worker), chosen, effort))
		}
	}
	add := func(l boardmodel.ActivityLine, e vm.Event) {
		e.ID, e.Task = fmt.Sprintf("e%d", l.Seq), l.TaskID
		if i := manualTaskIndex(in.run, l.TaskID); l.TaskID != "" && i >= 0 {
			e.Branch = in.run.Tasks[i].Branch
		}
		evs = append(evs, e)
	}
	for _, l := range in.v.board.Activity {
		if detail := laneAdmissionDetails[l.Seq]; detail != "" {
			add(l, vm.Event{At: l.At, Kind: marshal.CodeLaneAdmission, Tone: vm.ToneWarn, Text: l.Detail, Detail: detail})
			continue
		}
		if line := mergeRefusals[l.Seq]; line != "" {
			add(l, vm.Event{At: l.At, Last: l.At, Count: 1, Kind: "refused", Tone: vm.ToneWarn, Text: line})
			continue
		}
		if line := reviewReturns[l.Seq]; line != "" && !strings.Contains(buildFailures[l.Seq], " was not allowed to ") {
			add(l, vm.Event{At: l.At, Kind: app.TaskNoticeReviewReturned, Tone: vm.ToneWarn, Text: line})
			continue
		}
		if rejectedHandIns[l.Seq] {
			continue
		}
		if reason := buildFailures[l.Seq]; reason != "" {
			add(l, vm.Event{At: l.At, Last: l.At, Count: 1, Kind: "error", Tone: vm.ToneBad, Text: l.TaskID + " build failed: " + buildFailureText(reason)})
			continue
		}
		if l.Type == events.EventTypeMarshalTaskMerged && unchanged[l.Seq] {
			l.Word = "was already integrated"
		}
		if l.Type == events.EventTypeMarshalTaskMerged && in.scopesManualRuns() {
			l.Detail = ""
		}
		if l.Type == events.EventTypeMarshalTaskAccepted {
			// The Board model writes "checks passed" on every acceptance;
			// the line says so only when the acceptance record proves it.
			l.Detail = accepted[l.Seq]
		}
		if words := workers[l.Seq]; words != "" {
			l.Word = words
			if provider, _, _ := strings.Cut(words, " "); providerName(l.Detail) == provider {
				// The worker is already in the words.
				l.Detail = ""
			}
		}
		if e, ok := activityEvent(l); ok {
			add(l, e)
		}
	}
	for _, n := range in.notes {
		kind, tone := noteKind(n)
		text, rest := noteActivityParts(n.Text)
		if task, outcome, ok := strings.Cut(text, " "); ok {
			if line := reviewFailureLine(outcome); line != "" {
				text = joinDot(task, line)
			}
		}
		evs = append(evs, vm.Event{At: n.First, Last: n.Last, Kind: kind, Text: text, Detail: ownerWords(rest), Tone: tone, Count: n.Count})
	}
	for i := range evs {
		// A worker's note carries markdown emphasis (**Changed**); a terminal
		// line shows none.
		evs[i].Text = ownerWords(stripMarkdownEmphasis(evs[i].Text))
	}
	return foldEvents(evs, foldWindow, 32)
}

// acceptedChecksDetail is what the Activity line of an acceptance says about
// the task's checks: "checks passed" only when the record says every check
// ran and exited zero (app.AcceptedChecksKey). A check that failed or did not
// run is named as such, and a record that says nothing about checks (one
// saved by an older build) claims nothing.
func acceptedChecksDetail(e events.Event) string {
	checks, stamped := e.Data[app.AcceptedChecksKey].(string)
	reason, _ := e.Data[app.AcceptedChecksReasonKey].(string)
	detail := ""
	switch {
	case checks == app.AcceptedChecksPassed:
		detail = "your check passed"
	case checks == app.AcceptedChecksFailed:
		detail = "check failed"
		if reason != "" {
			detail += ": " + reason
		}
	case stamped:
		detail = "check not run"
		if reason != "" {
			detail += ": " + reason
		}
	default:
		return ""
	}
	// The worker's own attempt is only a secondary note.
	if note, _ := e.Data[app.AcceptedWorkerNoteKey].(string); note != "" {
		detail += " (the worker reported that it could not run the check)"
	}
	return detail
}

// activityEvent is one run state change as an Activity row.
func activityEvent(l boardmodel.ActivityLine) (vm.Event, bool) {
	e := vm.Event{At: l.At, Last: l.At, Count: 1}
	subject := firstSet(l.TaskID, l.Subject)
	switch l.Type {
	case events.EventTypeMarshalTaskMerged:
		e.Kind, e.Tone, e.Text = "merge", vm.ToneOK, subject+" "+firstSet(l.Word, "merged")
	case events.EventTypeMarshalRunClosed:
		e.Kind, e.Tone, e.Text = "merge", vm.ToneOK, "run closed"
	case events.EventTypeMarshalTaskAccepted:
		e.Kind, e.Tone, e.Text = "review", vm.ToneVio, subject+" accepted"
	case events.EventTypeMarshalTaskHandedIn:
		e.Kind, e.Tone, e.Text = "review", vm.ToneVio, subject+" handed in for review"
	case events.EventTypeMarshalTaskReturned:
		e.Kind, e.Tone, e.Text = "review", vm.ToneWarn, subject+" "+firstSet(l.Word, "returned")
	case events.EventTypeMarshalTaskReassigned:
		e.Kind, e.Tone, e.Text = "review", vm.ToneWarn, subject+" moved to "+firstSet(l.Word, "another worker")
	case events.EventTypeMarshalTaskDispatched:
		e.Kind, e.Tone, e.Text = "plan", vm.ToneInfo, subject+" started"
		if l.Word != "" {
			e.Text += " on " + l.Word
		}
	case events.EventTypeMarshalEscalated:
		e.Kind, e.Tone, e.Text = "error", vm.ToneBad, subject+" stuck"
		if l.Word == boardmodel.OwnerClosedWord {
			e.Kind, e.Tone, e.Text = "note", vm.ToneMuted, l.Word
		}
		if l.Word == boardmodel.CheckMovedWord {
			// One note per move: the "Moved the final check to X: Y could
			// not do it (…)" note says it, in the same words as a moved
			// review; when no provider is left the pause says why.
			return vm.Event{}, false
		}
	case events.EventTypeMarshalTaskCancelled:
		e.Kind, e.Tone, e.Text = "note", vm.ToneMuted, subject+" "+firstSet(l.Word, "cancelled")
	case events.EventTypeMarshalPlanApproved:
		e.Kind, e.Tone, e.Text = "plan", vm.ToneInfo, "plan approved"
	case events.EventTypeMarshalPlanAmended, events.EventTypeMarshalPlanCheckFix, events.EventTypeMarshalPlanCheckRechecked:
		e.Kind, e.Tone, e.Text = "plan", vm.ToneInfo, firstSet(subject, "plan")+" "+firstSet(l.Word, "amended")
	default:
		return vm.Event{}, false
	}
	if d := firstLine(l.Detail); d != "" {
		e.Text += " · " + d
	}
	if VisibleLen(e.Text) > 400 || strings.Contains(strings.TrimSpace(l.Detail), "\n") {
		// An opened line shows the whole reason.
		e.Detail = ownerWords(activityRest(strings.Split(l.Detail, "\n")))
	}
	e.Text = Truncate(e.Text, 400)
	return e, true
}

// noteKind sorts a background note into an Activity kind.
func noteKind(n foldedNote) (string, vm.Tone) {
	if n.Err || strings.HasPrefix(n.Text, marshalStartActivityPrefix) {
		return "error", vm.ToneBad
	}
	low := strings.ToLower(n.Text)
	switch {
	case strings.HasPrefix(n.Text, "Build finished"):
		// The result of a build, whatever else it mentions.
		return "build", vm.ToneInfo
	case strings.Contains(low, "memory"):
		return "memory", vm.ToneMuted
	case strings.Contains(low, "architecture"):
		return "arch", vm.ToneInfo
	case strings.Contains(low, "heartbeat"), strings.Contains(low, "no worker"), strings.Contains(low, "limit"):
		return "signal", vm.ToneWarn
	case strings.Contains(low, "plan"):
		return "plan", vm.ToneInfo
	}
	return "note", vm.ToneNone
}

// foldEvents folds equal events (same kind and text) whose times lie within
// window of each other into one row with Count and Last, and returns at
// most limit rows, the most recent first.
func foldEvents(evs []vm.Event, window time.Duration, limit int) []vm.Event {
	for i := range evs {
		if evs[i].Count < 1 {
			evs[i].Count = 1
		}
		if evs[i].Last.IsZero() {
			evs[i].Last = evs[i].At
		}
	}
	slices.SortStableFunc(evs, func(x, y vm.Event) int { return x.At.Compare(y.At) })
	var out []vm.Event
	open := map[string]int{}
	for _, e := range evs {
		if e.Kind == credentialActivityKind {
			out = append(out, e)
			continue
		}
		key := e.Kind + "\x00" + e.Text + "\x00" + e.Detail
		if i, ok := open[key]; ok && e.At.Sub(out[i].Last) <= window {
			out[i].Count += e.Count
			if e.Last.After(out[i].Last) {
				out[i].Last = e.Last
			}
			continue
		}
		open[key] = len(out)
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(x, y vm.Event) int { return y.Last.Compare(x.Last) })
	return out[:min(len(out), limit)]
}

// countOf is "1 task", "3 tasks".
func countOf(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// joinDot joins the non-empty parts with " · ".
func joinDot(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " · ")
}

// hold is the launch the dispatcher holds for the run, nil for none.
func (in flowIn) hold() *app.DispatchAdmission {
	if in.panel == nil {
		return nil
	}
	return in.panel.hold
}

// inspectStatus is where a wait with no closer place to look is inspected.
const inspectStatus = "/marshal status"

// pendingApprovals is each task's oldest approval that awaits an answer.
func pendingApprovals(in flowIn) map[string]app.ApprovalNoticeView {
	out := map[string]app.ApprovalNoticeView{}
	if in.panel == nil {
		return out
	}
	for _, a := range in.panel.approvals {
		if _, seen := out[a.TaskID]; !seen && approvalStatus(a, in.now) == "requested" {
			out[a.TaskID] = a
		}
	}
	return out
}

// approvalWait is the wait of a task held by approval a.
func approvalWait(a app.ApprovalNoticeView) *vm.Waiting {
	who := "the owner"
	if a.Authority != "owner" {
		who = "the Marshal"
	}
	return &vm.Waiting{Code: vm.WaitAuthority, Label: "approval " + a.ApprovalID + " awaits " + who, BlockerID: a.ApprovalID,
		Source: "approval", Inspect: firstSet(a.Command, a.Destination, "Inbox")}
}

// holdWait is the wait of a launch the dispatcher holds.
func holdWait(h app.DispatchAdmission) *vm.Waiting {
	w := &vm.Waiting{Code: vm.WaitAdmission, Label: firstSet(h.Reason, "held by admission"), Source: "admission", Inspect: inspectStatus}
	switch h.Code {
	case app.AdmissionScopeOverlap, app.AdmissionScopeBroad:
		w.Code = vm.WaitOverlap
	case app.AdmissionDependencyUnmerged:
		w.Code = vm.WaitDependency
	case app.AdmissionCapacity:
		w.Code = vm.WaitCapacity
	case app.AdmissionQuotaUnknown, app.AdmissionRecoveryRamp:
		w.Code = vm.WaitProvider
	}
	if len(h.BlockingTaskIDs) > 0 {
		w.BlockerID = h.BlockingTaskIDs[0]
	}
	if h.RetryAt != nil {
		w.RetryAt = *h.RetryAt
	}
	return w
}

// runWaiting is why the run as a whole does not move, nil while it moves.
func runWaiting(in flowIn) *vm.Waiting {
	if w := runStopWaiting(in); w != nil {
		return w
	}
	if h := in.hold(); h != nil && in.hasRun && !in.lastRun {
		return holdWait(*h)
	}
	return nil
}

// runStopWaiting is the run's stop or the owner's pause, nil for none. A closed
// run waits for nothing, also when the owner had stopped it before.
func runStopWaiting(in flowIn) *vm.Waiting {
	if !in.hasRun || in.lastRun || runState(in.run, in.v.board) == marshal.Closed {
		return nil
	}
	if s, ok := in.v.stopNotice(); ok {
		w := &vm.Waiting{Code: vm.WaitPause, Label: s.reason, Source: "run", Inspect: firstSet(strings.Join(s.commands, ", then "), "continue")}
		switch {
		case s.code == marshal.CodeLaneAdmission:
			w.Code = vm.WaitAdmission
		case s.code == marshal.CodeApprovalWait:
			w.Code = vm.WaitAuthority
		default:
			switch pauseCause(in.run.Pause) {
			case pauseQuota, pauseAuth:
				w.Code = vm.WaitProvider
			case pauseLease:
				w.Code = vm.WaitLease
			}
		}
		if p := in.run.Pause; p != nil {
			w.BlockerID, w.RetryAt = p.TaskID, p.Until
		}
		return w
	}
	if in.v.board.Run.UserPaused {
		return &vm.Waiting{Code: vm.WaitPause, Label: "You stopped the run", Source: "run", Inspect: "continue"}
	}
	if s := in.stall; s.ownerTurn(in.now) {
		return &vm.Waiting{Code: vm.WaitUnknown, Label: stallAsk(s, in.now), Source: "run", Inspect: inspectStatus}
	}
	return nil
}

// taskWaiting uses the run's admission rules for queued tasks, including
// worker slots that are still reserved while exit proof is pending.
func taskWaiting(in flowIn, t boardmodel.TaskRow, deps []string, state map[string]boardmodel.TaskState, approvals map[string]app.ApprovalNoticeView) *vm.Waiting {
	if t.State == boardmodel.TaskRework {
		if i := manualTaskIndex(in.run, t.ID); i >= 0 && in.run.Tasks[i].WaitForTask != "" {
			supplier := in.run.Tasks[i].WaitForTask
			label := "Waits for " + supplier + " to merge before rebuilding"
			if state[supplier] == boardmodel.TaskMerged {
				label = "Rebuild on the merged change from " + supplier
			}
			return &vm.Waiting{Code: vm.WaitDependency, Label: label + " · no rework counted", BlockerID: supplier, Source: vm.SourceHandInReview, Inspect: "task " + supplier}
		}
	}
	if a, ok := approvals[t.ID]; ok && t.State != boardmodel.TaskMerged && t.State != boardmodel.TaskCancelled {
		return approvalWait(a)
	}
	if s := in.stall; s != nil && s.retry.StalledTask == t.ID {
		if reason := s.taskWait(in.now); reason != "" {
			return &vm.Waiting{Code: vm.WaitAdmission, Label: reason, Source: "board", Inspect: inspectStatus}
		}
	}
	if w := manualTaskWaiting(in, t, deps, state); w != nil {
		return w
	}
	switch t.State {
	case boardmodel.TaskMerged, boardmodel.TaskCancelled:
		return nil
	case boardmodel.TaskParked:
		return &vm.Waiting{Code: vm.WaitOwner, Label: "stuck: needs you", Source: "run", Inspect: "/marshal retry " + t.ID}
	case boardmodel.TaskAccepted:
		return &vm.Waiting{Code: vm.WaitVerification, Label: "accepted: merge checks run", Source: "run", Inspect: inspectStatus}
	case boardmodel.TaskReview:
		if in.v.board.ManualReviewing[t.ID] {
			return nil
		}
		for _, l := range in.v.board.Lanes {
			if l.TaskID == t.ID && l.State == boardmodel.LaneReview {
				return nil
			}
		}
		if in.run.Settings.AcceptanceMode == marshal.AcceptUser {
			return &vm.Waiting{Code: vm.WaitReviewRole, Label: "waits for your acceptance", Source: "run settings", Inspect: "Inbox"}
		}
		return &vm.Waiting{Code: vm.WaitReviewQueue, Label: "waits for a reviewer", Source: "board", Inspect: inspectStatus}
	case boardmodel.TaskWorking, boardmodel.TaskRework:
		for _, l := range in.v.board.Lanes {
			if l.TaskID != t.ID || l.State == boardmodel.LaneReview {
				continue
			}
			var row vm.Lane
			laneSignal(&row, l, in.now)
			if lw := laneWaiting(row, l, in.now); lw != nil {
				return lw
			}
		}
		return nil
	}
	if w := runStopWaiting(in); w != nil {
		return w
	}
	if change := in.v.change; change != nil && slices.Contains(change.held, t.ID) {
		return &vm.Waiting{Code: vm.WaitOwner, Label: "waits for your decision on the plan change", Source: "run", Inspect: "Inbox"}
	}
	if in.run.CommandFence != "" {
		return &vm.Waiting{Code: vm.WaitAdmission, Label: "waits for the run command to finish", Source: "run", Inspect: inspectStatus}
	}
	// A temporary lane cap applies to all new workers. Provider and other
	// runtime holds apply to the task named in the admission.
	if h := in.hold(); h != nil && (h.TaskID == t.ID || h.Code == app.AdmissionCapacity && h.Provider == "" && h.EffectiveCap > 0) {
		return holdWait(*h)
	}
	if in.run.State == marshal.Drafting {
		return &vm.Waiting{Code: vm.WaitOwner, Label: "waits for plan approval", Source: "run", Inspect: "Inbox"}
	}
	ready := false
	for i, task := range in.run.Tasks {
		if task.PlanTaskID != t.ID {
			continue
		}
		adm := app.EvaluateDispatchAdmission(in.run, task, i)
		if !adm.Allowed {
			w := holdWait(adm)
			if adm.Code == app.AdmissionSerialPlan && w.BlockerID != "" {
				switch state[w.BlockerID] {
				case boardmodel.TaskReview:
					w.Code, w.Label = vm.WaitReviewQueue, "waits for review and merge of "+w.BlockerID
				case boardmodel.TaskAccepted:
					w.Code, w.Label = vm.WaitVerification, "waits for merge of "+w.BlockerID
				default:
					w.Label += ": " + w.BlockerID
				}
			}
			return w
		}
		ready = true
		break
	}
	if open := openDeps(deps, state); len(open) > 0 {
		return &vm.Waiting{Code: vm.WaitDependency, Label: waitsOn(deps, state), BlockerID: open[0], Source: "plan", Inspect: "task " + open[0]}
	}
	if in.v.board.Run.Driving {
		for _, task := range in.run.Tasks {
			switch {
			case in.run.State == marshal.Reviewing && task.State == marshal.HandedIn:
				return &vm.Waiting{Code: vm.WaitReviewQueue, Label: "waits for review of " + task.PlanTaskID, BlockerID: task.PlanTaskID, Source: "run", Inspect: inspectStatus}
			case in.run.State == marshal.Merging && task.State == marshal.Accepted:
				return &vm.Waiting{Code: vm.WaitVerification, Label: "waits for merge of " + task.PlanTaskID, BlockerID: task.PlanTaskID, Source: "run", Inspect: inspectStatus}
			}
		}
		if ready {
			return &vm.Waiting{Code: vm.WaitAdmission, Label: "ready for dispatch", Source: "run", Inspect: inspectStatus}
		}
	}
	return &vm.Waiting{Code: vm.WaitUnknown, Label: "queued: Marshal has not said why it waits", Source: "board", Inspect: inspectStatus}
}

// openDeps is the dependencies of a task not yet merged or cancelled.
func openDeps(deps []string, state map[string]boardmodel.TaskState) []string {
	var open []string
	for _, d := range deps {
		if s, ok := state[d]; ok && s != boardmodel.TaskMerged && s != boardmodel.TaskCancelled {
			open = append(open, d)
		}
	}
	return open
}

// laneSignal gives a Lanes row its last worker signal: live, quiet past a
// minute, stale once the heartbeat stopped, unverifiable when Marshal
// cannot see the worker, exited only when its exit is confirmed. A
// worker window has no heartbeat to read.
func laneSignal(row *vm.Lane, l boardmodel.Lane, now time.Time) {
	if !l.Heartbeat {
		row.Signal = vm.Signal{State: vm.SignalNone, Label: "worker window: no heartbeat to read"}
		return
	}
	row.Signal.At = l.Beat
	quiet := time.Duration(0)
	if !l.Beat.IsZero() && now.After(l.Beat) {
		quiet = now.Sub(l.Beat)
	}
	switch {
	case l.Liveness.Process == app.ProcessExited:
		row.Signal.State, row.Signal.Label = vm.SignalExited, "the worker exited"
	case l.State == boardmodel.LaneLost:
		row.Signal.State, row.Signal.Label = vm.SignalStale, "no heartbeat for "+quietFor(quiet)+": cannot verify the worker, it may still run"
	case l.Liveness.Starting:
		row.Signal = vm.Signal{State: vm.SignalNone, Label: "starting, no signal yet"}
	case l.Liveness.Process == app.ProcessUnverifiable:
		row.Signal.State, row.Signal.Label = vm.SignalUnverifiable, "cannot verify: "+firstSet(l.Liveness.Note, "Marshal cannot see the worker process")
	case quiet > staleSignal:
		row.Signal.State, row.Signal.Label = vm.SignalQuiet, "quiet for "+quietFor(quiet)
	default:
		row.Signal.State, row.Signal.Label = vm.SignalLive, "the worker signals"
	}
}

// laneWaiting is why lane l does not move, from row's signal and model
// wait; nil while it works.
func laneWaiting(row vm.Lane, l boardmodel.Lane, now time.Time) *vm.Waiting {
	switch row.Signal.State {
	case vm.SignalStale, vm.SignalUnverifiable:
		return &vm.Waiting{Code: vm.WaitSignal, Label: row.Signal.Label, BlockerID: l.Worker, Source: "heartbeat", Inspect: inspectStatus}
	}
	if at := l.Liveness.RetryAt; at != nil {
		return &vm.Waiting{Code: vm.WaitProvider, Label: l.Liveness.Notice, BlockerID: l.Provider, RetryAt: *at, Source: "provider", Inspect: inspectStatus}
	}
	if since := l.Liveness.ModelWaitSince; !since.IsZero() && now.Sub(since) >= app.ModelWaitNoticeAfter {
		return &vm.Waiting{Code: vm.WaitProvider, Label: "waiting on its model for " + quietFor(now.Sub(since)), BlockerID: l.Provider, Source: "heartbeat", Inspect: inspectStatus}
	}
	if l.State == boardmodel.LaneParked {
		return &vm.Waiting{Code: vm.WaitOwner, Label: "stuck: needs you", Source: "run", Inspect: "/marshal retry " + l.TaskID}
	}
	return nil
}

// approvalStatus is a's status at now: requested, expired, or superseded
// by its replacement.
func approvalStatus(a app.ApprovalNoticeView, now time.Time) string {
	switch {
	case a.ReplacementID != "":
		return "superseded"
	case a.Expired, a.ExpiresAt != nil && !now.Before(*a.ExpiresAt):
		return "expired"
	case a.Status != "" && a.Status != execution.ApprovalRequested:
		return strings.ToLower(string(a.Status))
	}
	return "requested"
}

// approvalReasonMax bounds an approval's reason on the Board.
const approvalReasonMax = 160

// flowApprovals is every approval of the run that awaits an answer or has
// just expired, oldest first. Only a requested approval the owner answers
// carries actions, its bound commands; one the Marshal answers shows where
// it is answered and its status.
func flowApprovals(in flowIn) []vm.Approval {
	if in.panel == nil || !in.hasRun {
		return nil
	}
	var out []vm.Approval
	for _, a := range in.panel.approvals {
		row := vm.Approval{ID: a.ApprovalID, TaskID: a.TaskID, Awaiting: firstSet(a.Authority, "owner"), CreatedAt: a.CreatedAt,
			Status: approvalStatus(a, in.now), Destination: app.RedactApprovalText(a.Destination), Command: app.RedactApprovalText(a.Command)}
		if a.ExpiresAt != nil {
			row.ExpiresAt = *a.ExpiresAt
		}
		row.Reason = Truncate(app.RedactApprovalText(firstSet(a.DecisionReason, a.RevokedReason, joinDot(a.OperationType, a.TargetResource))), approvalReasonMax)
		switch row.Status {
		case "requested":
			row.Waiting = approvalWait(a)
			if row.Awaiting == "owner" {
				row.Actions = []vm.Key{{Key: row.Command, Label: "approve"}, {Key: "/reject execution:" + a.ApprovalID, Label: "reject"}}
			}
		case "superseded":
			row.Waiting = &vm.Waiting{Code: vm.WaitExpiry, Label: "superseded by " + a.ReplacementID + ": cannot be answered", BlockerID: a.ReplacementID, Source: "approval", Inspect: "Inbox"}
		default:
			row.Waiting = &vm.Waiting{Code: vm.WaitExpiry, Label: row.Status + ": cannot be answered", Source: "approval", Inspect: "Inbox"}
		}
		if !row.ExpiresAt.IsZero() && row.Status == "requested" {
			row.Waiting.RetryAt = row.ExpiresAt
		}
		out = append(out, row)
	}
	return out
}

// manualStageSkipped reports whether a Manual run passed stage i without
// the owner asking for it, using the saved planning material or run.
func manualStageSkipped(in flowIn, i int) bool {
	switch i {
	case stageArch:
		return in.archRev == 0
	case stageRev:
		reviewed := manualReviewEvidence(in.v.board.Events)
		for _, task := range in.run.Tasks {
			if task.State == marshal.Merged && !reviewed[task.PlanTaskID] {
				return true
			}
		}
		return len(in.run.Tasks) == 0
	case 1:
		return (in.hasRun || marshal.ManualSafeguardsOptional) &&
			(in.run.Pack == nil || strings.TrimSpace(in.run.Pack.Requirements) == "")
	case 2:
		return (in.hasRun || marshal.ManualSafeguardsOptional) && in.run.DesignReview == nil
	}
	return false
}

// manualReviewEvidence records reviews of the hand-in that reached acceptance.
// An owner can accept a hand-in without review in default-edition Manual mode.
func manualReviewEvidence(history []events.Event) map[string]bool {
	reviewed := map[string]bool{}
	for _, e := range history {
		switch e.Type {
		case events.EventTypeMarshalTaskHandedIn:
			delete(reviewed, e.TaskID)
		case events.EventTypeMarshalTaskAccepted:
			reviewed[e.TaskID] = e.Data["review_omitted"] != true
		}
	}
	return reviewed
}
