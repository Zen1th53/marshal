package tui

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/permission"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/anim"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// boardFollowEvery is how often the Board looks for new decisions and
// workers while a run is moving. It follows the session-liveness cadence: a
// faster poll kept an idle TUI busy enough to heat the host. A poll that
// finds nothing new repaints nothing.
var boardFollowEvery = 2 * time.Second

// boardNow is the Board's clock: worker liveness and elapsed times are
// judged against it (a test moves it).
var boardNow = time.Now

// decisionReader is the one store read the Board follows a run with.
type decisionReader interface {
	MarshalDecisionsAfter(context.Context, string, events.Sequence) ([]events.Event, error)
}

// boardFeed caches one run's decisions. Each read asks the store only for
// decisions after the last one it saw, so following a run never re-reads it.
type boardFeed struct {
	mu      sync.Mutex
	runID   string
	events  []events.Event
	seq     events.Sequence
	workers string // fingerprint of the workers last projected
	// seen is the last time a worker of the run was known to be alive;
	// zero until the run is first looked at.
	seen time.Time
}

// read appends the run's new decisions to the cache. It returns every
// decision of the run, the new ones, and the sequence the read started after.
func (f *boardFeed) read(ctx context.Context, src decisionReader, runID string) (all, fresh []events.Event, before events.Sequence, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.runID != runID {
		f.runID, f.events, f.seq, f.workers, f.seen = runID, nil, 0, "", time.Time{}
	}
	before = f.seq
	fresh, err = src.MarshalDecisionsAfter(ctx, runID, f.seq)
	if err != nil {
		return nil, nil, before, err
	}
	f.events = append(f.events, fresh...)
	if n := len(fresh); n > 0 {
		f.seq = fresh[n-1].Sequence
	}
	return slices.Clip(f.events), fresh, before, nil
}

// noteWorkers records the workers projected for runID at now and reports
// whether they differ from the last projection, and the last time a worker
// of the run was known alive. A heartbeat worker going quiet, and the run
// going without any live worker for another minute, count as a difference,
// so the Board says so without waiting for a decision.
//
// busy is set while the Marshal itself moves the run with no worker to
// show for it (reviewing, merging, checking): that time is not quiet.
func (f *boardFeed) noteWorkers(runID string, ws []boardmodel.Worker, busy bool, now time.Time) (bool, time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := f.seen
	if f.runID != runID {
		seen = time.Time{}
	}
	// A window or the Marshal's own work is alive now; a heartbeat worker
	// was last alive at its last beat, however long ago that was.
	if busy {
		seen = now
	}
	for _, x := range ws {
		switch {
		case !x.Heartbeat:
			if x.TaskID != "" {
				seen = now
			}
		case x.Beat.After(seen):
			seen = x.Beat
		}
	}
	if seen.IsZero() {
		// Nothing earlier is known: the quiet time starts at the first look.
		seen = now
	}
	fingerprint := workersFingerprint(ws, now) + workerQuiet(seen, now)
	if f.runID != runID {
		return true, seen
	}
	f.seen = seen
	changed := f.workers != fingerprint
	f.workers = fingerprint
	return changed, seen
}

// workerQuiet is how long the run has had no live worker, in whole minutes
// past WorkerBeatGrace, "" within it.
func workerQuiet(seen, now time.Time) string {
	if quiet := now.Sub(seen); quiet > boardmodel.WorkerBeatGrace {
		return fmt.Sprintf("quiet %dm;", int(quiet/time.Minute))
	}
	return ""
}

// workerBeats lists the governed worker attempts the runtime is running
// for runID, as their heartbeats report them.
func (w *Workspace) workerBeats(runID string) []app.WorkerBeat {
	if w.beatSource != nil {
		return w.beatSource(runID)
	}
	// Not w.mu: a publish may project the Board while holding it.
	return w.beatRuntime.Load().WorkerBeats(runID)
}

// workerLiveness is what the runtime can verify of each worker attempt of
// runID still in flight, by task.
func (w *Workspace) workerLiveness(runID string) map[string]boardmodel.WorkerLiveness {
	if w.beatSource != nil {
		return nil
	}
	out := map[string]boardmodel.WorkerLiveness{}
	for _, l := range w.beatRuntime.Load().WorkerLiveness(runID) {
		if l.Process == app.ProcessExited {
			continue
		}
		x := boardmodel.WorkerLiveness{Process: l.Process, Turn: l.Turn, LastAction: l.LastAction, Note: l.Note, LaneActivity: l.LaneActivity,
			Starting: l.Process == app.ProcessUnverifiable && !l.Stale}
		if l.ModelWaitSince != nil {
			x.ModelWaitSince = *l.ModelWaitSince
		}
		out[l.TaskID] = x
	}
	return out
}

// resultsInCheck names the tasks of runID whose worker attempt the runtime
// saw end with no later attempt in flight: until the hand-in is recorded,
// the Marshal is checking that result.
func (w *Workspace) resultsInCheck(runID string) []string {
	if w.attachedWindow() {
		return w.attached.now().Checking
	}
	if w.beatSource != nil {
		return nil
	}
	ended, live := map[string]bool{}, map[string]bool{}
	for _, l := range w.beatRuntime.Load().WorkerLiveness(runID) {
		if l.Process == app.ProcessExited {
			ended[l.TaskID] = true
		} else {
			live[l.TaskID] = true
		}
	}
	var out []string
	for id := range ended {
		if !live[id] {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// boardWorkers lists the running workers of a run: those the workspace knows,
// with the heartbeats of the runtime (app.Runtime.WorkerBeats), and those only
// the runtime knows. They are named by provider and numbered in task order, as
// the lanes show them.
func (w *Workspace) boardWorkers(runID string) []boardmodel.Worker {
	if w.attachedWindow() {
		if v := w.attached.now(); v.RunID == runID {
			return v.Workers
		}
		return nil
	}
	type agent struct {
		id, provider, task, state string
		beat                      *app.WorkerBeat
	}
	var agents []agent
	for _, a := range w.runningWorkers() {
		if a.RunID == runID {
			agents = append(agents, agent{id: a.ID, provider: a.Provider, task: a.TaskID, state: a.State})
		}
	}
	liveness := w.workerLiveness(runID)
	for _, b := range w.workerBeats(runID) {
		if i := slices.IndexFunc(agents, func(a agent) bool { return a.task == b.TaskID }); i >= 0 {
			agents[i].beat = &b // the same worker, with its model and its signs of life
		} else {
			agents = append(agents, agent{provider: providerName(b.Worker), task: b.TaskID, beat: &b})
		}
	}
	slices.SortFunc(agents, func(x, y agent) int {
		return cmp.Or(strings.Compare(x.task, y.task), strings.Compare(x.provider, y.provider))
	})
	// Not providerRoot, which locks w.mu.
	root := w.beatRuntime.Load().ProjectRoot()
	if root == "" {
		root = w.workDir
	}
	seen := map[string]int{}
	out := make([]boardmodel.Worker, 0, len(agents))
	for _, a := range agents {
		seen[a.provider]++
		last := a.state
		if last == "working" {
			last = ""
		}
		x := boardmodel.Worker{ID: fmt.Sprintf("%s-%d", a.provider, seen[a.provider]), Provider: a.provider, TaskID: a.task, Last: last}
		if a.id != "" {
			x.Wait = providerWait(a.provider, relayLatestPath(root, a.id))
		} else if a.beat != nil && a.task != "" {
			// A worker that outlived an earlier Marshal has only its signs of life.
			x.Wait = providerWait(a.provider, app.WorkerOutputFile(root, runID, a.task, time.Time{}))
		}
		if a.beat != nil {
			x.Model = a.beat.Model
			x.Heartbeat, x.Started, x.Beat = true, a.beat.Started, a.beat.Beat
			x.Liveness = liveness[a.task]
		}
		out = append(out, x)
	}
	listed := map[string]bool{}
	for _, a := range agents {
		listed[a.task] = true
	}
	out = append(out, w.manualBuildWorkers(runID, listed)...)
	return out
}

// providerName is the provider a governed worker's name stands for, as
// the lanes name it; a worker of no known provider keeps its own name.
func providerName(worker string) string {
	if p := providerOf(worker); p != "" {
		return p
	}
	if worker = strings.TrimSpace(worker); worker != "" {
		return worker
	}
	return "worker"
}

// workersFingerprint names what the Board shows of the workers at now: a
// heartbeat worker's every beat, and whether it is lost.
func workersFingerprint(ws []boardmodel.Worker, now time.Time) string {
	var b strings.Builder
	for _, x := range ws {
		fmt.Fprintf(&b, "%s|%s|%s|%s|%s|%s|%s;", x.ID, x.TaskID, x.Model, x.Pane, x.Status, x.Last, x.Wait)
		if x.Heartbeat {
			fmt.Fprintf(&b, "beat %d %t;", x.Beat.UnixNano(), now.Sub(x.Beat) > boardmodel.WorkerBeatGrace)
			if l := x.Liveness; l.Process != "" {
				waitLong := !l.ModelWaitSince.IsZero() && now.Sub(l.ModelWaitSince) >= app.ModelWaitNoticeAfter
				fmt.Fprintf(&b, "%s %s %t %d %t;", l.Process, l.Turn, l.Starting, l.ModelWaitSince.UnixNano(), waitLong)
				// The zero time gives the words without a running clock.
				fmt.Fprintf(&b, "%q;", l.LaneActivity.Words(time.Time{}))
			}
		}
	}
	return b.String()
}

// projectBoard builds the panel's Board from its run snapshot, the permission
// requests waiting in the inbox, the live workers and the run's decisions.
func (w *Workspace) projectBoard(p *MarshalPanel, evs []events.Event) boardmodel.Board {
	run := p.run
	if run.State == "" {
		run.State = p.State
	}
	w.permissions.mu.Lock()
	requests := slices.Clone(w.permissions.inbox)
	w.permissions.mu.Unlock()
	workers := w.boardWorkers(p.RunID)
	now := boardNow()
	b := boardmodel.Project(boardmodel.Snapshot{RunID: p.RunID, Run: run, Requests: requests, Workers: workers, Now: now, Checking: w.resultsInCheck(p.RunID), Driving: boardDriving(p, run.State) && w.marshalDriving(p.RunID), UserPaused: w.marshalSession().pausedFor(p.RunID)}, evs)
	// The quiet time is judged on the projected Board: a hand-in the
	// snapshot has not caught up with is the Marshal's own work too.
	_, b.Run.WorkerSeen = w.boardFeed.noteWorkers(p.RunID, workers, marshalOwnWork(run) || boardOwnWork(b), now)
	return b
}

// boardOwnWork is marshalOwnWork as the projected Board has it: a task in
// review or accepted (a hand-in the events record before the run's next
// snapshot), or a finished worker's result the Marshal is checking.
func boardOwnWork(b boardmodel.Board) bool {
	for _, t := range b.Tasks {
		if t.State == boardmodel.TaskReview || t.State == boardmodel.TaskAccepted {
			return true
		}
	}
	return b.MarshalChecks()
}

// marshalOwnWork reports whether the run is in the Marshal's own hands, with
// no worker expected: anything but dispatching, or a task under review,
// accepted and being merged.
func marshalOwnWork(run marshal.Run) bool {
	switch run.State {
	case marshal.Approved, marshal.Dispatching:
	default:
		return true
	}
	for _, t := range run.Tasks {
		if t.State == marshal.HandedIn || t.State == marshal.Accepted {
			return true
		}
	}
	return false
}

// boardDriving reports whether the panel's run can be moving under this
// process: not stopped, not waiting for the person, not closed or drafting.
func boardDriving(p *MarshalPanel, state marshal.RunState) bool {
	if p.Stopped {
		return false
	}
	switch state {
	case marshal.AwaitingUser, marshal.Closed, marshal.Drafting, "":
		return false
	}
	return true
}

// marshalDriving reports whether the run's execution is in flight for runID
// now: this process holds the Marshal session's operation, or the execution
// host it handed the run to reports it running. Execute dispatches,
// collects, reviews and merges under it, so a task in review is being
// reviewed rather than stalled.
func (w *Workspace) marshalDriving(runID string) bool {
	m := w.marshalSession()
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return (m.busy || m.hostRunning.Load()) && m.runID == runID
}

// wakeBoard tells the follower the panel or the view changed.
func (w *Workspace) wakeBoard() {
	if w.boardWake == nil {
		return
	}
	select {
	case w.boardWake <- struct{}{}:
	default:
	}
}

// boardMoving reports whether the Board is on screen for a run that can
// still change without a publish: workers charge usage and record decisions
// only while the run is out of the operator's hands.
func (w *Workspace) boardMoving() bool {
	p := w.marshalPanel()
	if p == nil {
		return false
	}
	if app.CanUseAmendedPlan(p.run) {
		return true // An approved plan can appear while the run itself is idle.
	}
	if !w.boardVisible() {
		return false
	}
	switch p.State {
	case marshal.Approved, marshal.Dispatching, marshal.Reviewing, marshal.Merging, marshal.Verifying:
		return true
	}
	return false
}

// followBoard keeps the Board on a moving run current between publishes. It
// sleeps on boardWake while nothing moves, so an idle Board costs no wakeups.
func (w *Workspace) followBoard(ctx context.Context) {
	var changes boardChanges
	for {
		if !w.boardMoving() {
			select {
			case <-ctx.Done():
				return
			case <-w.boardWake:
			case <-w.laneNudge:
				w.refreshLanes(ctx)
			}
			continue
		}
		t := time.NewTimer(boardFollowEvery)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-w.boardWake:
			// A publish has just read the store; wait a full period again.
			t.Stop()
			continue
		case <-w.laneNudge:
			t.Stop()
			w.refreshLanes(ctx)
			continue
		case <-t.C:
		}
		if !w.workRunning() && !changes.changed(ctx, w.store) && !w.boardNeedsProgress() {
			continue
		}
		w.signalModelWaits(ctx)
		w.refreshBoard(ctx)
		w.noteRunControl(ctx)
		w.recoverBoardStall()
	}
}

// laneSettle is how long a lane status change waits for the ones that
// follow it, so a worker reporting in a burst repaints the Board once.
var laneSettle = 150 * time.Millisecond

// refreshLanes projects the Board again after a worker pane reported a new
// status, once the burst it belongs to has settled.
func (w *Workspace) refreshLanes(ctx context.Context) {
	t := time.NewTimer(laneSettle)
	select {
	case <-ctx.Done():
		t.Stop()
		return
	case <-t.C:
	}
	select {
	case <-w.laneNudge:
	default:
	}
	if w.boardVisible() {
		w.refreshBoard(ctx)
	}
}

// refreshBoard applies decisions recorded since the last read and projects
// again only when the workers changed. It publishes, and so repaints, only
// when something did change.
func (w *Workspace) refreshBoard(ctx context.Context) bool {
	m := w.marshalSession()
	m.mu.Lock()
	service, runID := m.service, m.runID
	m.mu.Unlock()
	p := w.marshalPanel()
	if p == nil || p.RunID != runID {
		return false
	}
	if service == nil && w.runtime != nil && app.CanUseAmendedPlan(p.run) {
		service = w.runtime.Marshal()
	}
	if service == nil || service.Store == nil {
		return false
	}
	next, waits := w.refreshBoardWaits(service, p)
	return w.refreshBoardFrom(ctx, service.Store, next) || waits
}

// noteRunWaits reads onto p what the Board says the run waits on beyond
// its own record: the approvals awaiting an answer and the launch the
// dispatcher holds.
func (w *Workspace) noteRunWaits(service *app.MarshalService, runID string, p *MarshalPanel) {
	p.approvals, p.hold = nil, nil
	w.noteApprovedAmendment(service, p)
	if rt := w.runtime; rt != nil && runID != "" {
		if views, _, err := rt.ApprovalProjection(context.Background(), runID, p.run, false); err == nil && len(views) > 0 {
			p.approvals = views
		}
	}
	if hold, ok := service.AdmissionHold(runID); ok {
		p.hold = &hold
	}
}

func (w *Workspace) noteApprovedAmendment(service *app.MarshalService, p *MarshalPanel) {
	p.amendedPlan = control.MarshalUsePlan{}
	if !app.CanUseAmendedPlan(p.run) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if plan, err := service.ApprovedAmendment(ctx, p.run); err == nil {
		p.amendedPlan = control.MarshalUsePlan{PlanID: plan.ID, PlanVersion: plan.Version}
	}
}

// refreshBoardWaits publishes p again when its approvals or admission hold
// changed since it was published, and returns the panel now published.
func (w *Workspace) refreshBoardWaits(service *app.MarshalService, p *MarshalPanel) (*MarshalPanel, bool) {
	next := *p
	w.noteRunWaits(service, p.RunID, &next)
	if next.amendedPlan == p.amendedPlan && reflect.DeepEqual(next.approvals, p.approvals) && reflect.DeepEqual(next.hold, p.hold) {
		return p, false
	}
	w.mu.Lock()
	current := w.state.Marshal == p
	if current {
		w.state.Marshal = &next
	}
	w.mu.Unlock()
	if !current {
		return p, false
	}
	w.requestRepaint()
	return &next, true
}

func (w *Workspace) refreshBoardFrom(ctx context.Context, src decisionReader, p *MarshalPanel) bool {
	all, fresh, before, err := w.boardFeed.read(ctx, src, p.RunID)
	if err != nil {
		// The next publish marks the Board stale; a poll keeps what it has.
		return false
	}
	checking := w.resultsInCheck(p.RunID)
	recheck := !slices.Equal(checking, p.Board.Run.Checking)
	moved, _ := w.boardFeed.noteWorkers(p.RunID, w.boardWorkers(p.RunID), marshalOwnWork(p.run) || boardOwnWork(p.Board), boardNow())
	paused := w.marshalSession().pausedFor(p.RunID)
	if len(fresh) == 0 && !moved && !recheck && p.Board.Seq == before && paused == p.Board.Run.UserPaused {
		return false
	}
	next := *p
	if moved || recheck || p.Board.Seq != before || paused != p.Board.Run.UserPaused {
		next.Board = w.projectBoard(p, all)
	} else {
		next.Board = p.Board.Tail(fresh)
	}
	w.mu.Lock()
	current := w.state.Marshal == p
	if current {
		w.state.Marshal = &next
		w.animate(&next)
	}
	w.mu.Unlock()
	if current {
		w.notePlanLimits(&next)
		w.requestRepaint()
	}
	return current
}

// boardUI is the Board's own navigation state. Focus empty means the inbox
// when it holds a decision and the tasks otherwise.
type boardUI struct {
	ways      []way // the buttons in the messages of this frame (action_words.go)
	focus     layout.PaneID
	stopArmed bool
	// homeYesAt is when y last ran the home screen's safe action (homeYes).
	homeYesAt time.Time
	// card is what a key on the Board answers now, on the screen since cardAt.
	card   boardCard
	cardAt time.Time
	// paletteKey is set while the Ctrl+K palette sends a key through the
	// Board's handlers (pressBoardKey): r, i, c, o, a, the digits, b and h
	// act then and nowhere else on Home, where they are stray keys.
	paletteKey bool
	// homePage is the page drawn in the home's place ("" the home itself:
	// board_run_view.go) and homePageState its selection and scroll.
	homePage      string
	homePageState pageState
	// decisionFocus is the card decision focus rests on ("" none) and
	// decisionRev the revision its keys are bound to; decisionStop is an
	// armed stop of the paused run (board_decisions_view.go).
	decisionFocus, decisionRev string
	homePauseRev               string
	shownContinue              boardContinueTarget
	decisionScroll             int
	// decisionKey is the key of the decision card the focus is bound to.
	decisionKey  string
	decisionStop bool
	stopPrompt   string // the question decisionStop waits on
	// stopArm is when the armed stop was asked, and inboxArm when a
	// permission decision was (board_typing.go).
	stopArm, inboxArm keyArm
	// guardArm is when u asked to undo the plan-only guard's files.
	guardArm keyArm
	task     string // selected task
	lane     string // selected lane's worker
	ack      string // command answer already seen; the footer stops showing it
	ackSeq   uint64 // output sequence when ack was taken: a repeated answer is new
	note     string // run note last painted
	// hostScroll is how far the Host view is scrolled down; hostMax is
	// the furthest it could go at the last paint.
	hostScroll, hostMax int
	// helpScroll is how far the help overlay is scrolled down; helpMax
	// the furthest it could go at the last paint.
	helpScroll, helpMax int
	// answerScroll and answerMax are the same for a command answer of
	// several lines (board_answer.go).
	answerScroll, answerMax int
	// worker is the worker whose output the answer box shows
	// (worker_transcript.go).
	worker                       *workerTranscript
	taskDropCard, taskDropTarget string
	// outSeq is the workspace's output sequence at the last paint, so a
	// run note and a command answer arriving together keep the answer.
	outSeq uint64
	outAt  time.Time // when that answer was first painted
	// heldSeq is the answer a newer run note waits behind (see boardFrameVitals).
	heldSeq uint64
}

func (u *boardUI) pane(inbox bool) layout.PaneID {
	if u.focus != "" {
		return u.focus
	}
	if inbox {
		return layout.Inbox
	}
	return layout.Tasks
}

// clamp keeps the selection on rows the Board still has.
func (u *boardUI) clamp(b boardmodel.Board) {
	has := func(id string) bool {
		return slices.ContainsFunc(b.Tasks, func(t boardmodel.TaskRow) bool { return t.ID == id })
	}
	if !has(u.task) {
		u.task = ""
		if len(b.Tasks) > 0 {
			u.task = b.Tasks[0].ID
		}
	}
	if !slices.ContainsFunc(b.Lanes, func(l boardmodel.Lane) bool { return l.Worker == u.lane }) {
		u.lane = ""
		if len(b.Lanes) > 0 {
			u.lane = b.Lanes[0].Worker
		}
	}
}

func step[T any](items []T, id func(T) string, current string, delta int) string {
	if len(items) == 0 {
		return ""
	}
	i := slices.IndexFunc(items, func(x T) bool { return id(x) == current })
	if i < 0 {
		return id(items[0])
	}
	return id(items[max(0, min(len(items)-1, i+delta))])
}

func boardEdition() string {
	if editionExtreme {
		return "Marshal"
	}
	return ""
}

// fillVitals gathers the vitals row's data off the paint path: the host
// snapshot, each provider's readiness word (ready / re-verify / limit) and
// its last usage quota, plus the board for the live-lane count. The Providers
// view's last snapshot feeds the readiness words; the frame path never queries
// the store or probes an executable.
func (w *Workspace) fillVitals(v *boardVisual, state UIState) {
	if h := w.hostWatch.Load(); h != nil {
		snap := h.snapshot()
		v.host = &snap
	}
	v.health = map[string]string{}
	if snap := w.prov.paint().Snap; snap.Loaded {
		for _, provider := range snap.Providers {
			// Key by the canonical name the vitals row looks up, so an alias
			// such as "antigravity" or "claude-code" keeps its state.
			v.health[providerOf(provider.Provider)] = providerState(provider, v.now)
		}
	}
	v.vitals.quotas, v.vitals.read = w.displayUsageQuotas(v.now)
	v.vitals.installed = w.installedProviders()
	v.vitals.models = w.v2MarshalModelIn(v.now)
}

// boardFrame paints the run on the Board with the composer, the inbox's
// confirmation and any popup, and returns the frame with its cursor.
func (w *Workspace) boardFrame(state UIState, th *Theme, popup []string, cols, rows int) ([]string, int, int) {
	return w.boardFrameVitals(state, th, popup, cols, rows, false)
}

// boardFrameVitals is boardFrame; outside says the vitals row is painted
// elsewhere (full width above the chat), so
// the Board lays out without it.
func (w *Workspace) boardFrameVitals(state UIState, th *Theme, popup []string, cols, rows int, outside bool) ([]string, int, int) {
	p := state.Marshal
	empty := p == nil
	if empty {
		// No run is open: the Board shows the first-use card.
		p = &MarshalPanel{}
	}
	b := w.boardWithLiveReviews(p)
	// The inbox is read live: requests arrive between projections and the
	// permission queue repaints for each one.
	items := w.boardInbox()
	w.inboxView.Update(items)
	b.Inbox = items
	ui := &w.boardUI
	ui.clamp(b)
	sv := w.stopVisual(p)
	sv.board = b
	_, stopped := sv.stopNotice()
	focus := ui.pane(len(items) > 0 || stopped)
	var frame anim.Frame
	if a := w.animator.Load(); a != nil {
		frame = a.Frame()
	}
	var hits []boardHit
	v := boardVisual{board: b, now: boardNow(), theme: th, frame: frame, focus: focus, edition: boardEdition(), note: p.Note, stopped: p.Stopped, stall: sv.stall, runtimeOwns: sv.runtimeOwns, stopArmed: ui.stopArmed, hits: &hits}
	if v.note == manualWaitsNote && (w.manualStage.Load() != nil || boardWorkCounts(b).Workers+boardWorkCounts(b).Reviewing > 0) {
		v.note = "" // another step still runs
	}
	// The shipped header shows "Marshal leads" when the Marshal leads
	// acceptance. A fresh project has no run yet, so it reads the default.
	accMode := p.run.Settings.AcceptanceMode
	if empty {
		accMode = marshal.DefaultSettings().AcceptanceMode
	}
	v.marshalLeads = editionExtreme && accMode == marshal.AcceptMarshal
	v.empty, v.docked, v.notes = empty, w.dock.docked.Load(), w.noteList()
	v.chatKeys = w.nativeChatShown() && w.nativeChatFocused()
	v.manualChatSaves = !empty && p.run.StandaloneManual()
	v.planning = w.planningNow(empty, state.Goal)
	if goal, ok := w.activeGoalNow(empty, state.Goal); ok {
		v.goalGiven = true
		v.goalText = goalSummaryText(goal)
		v.goalSince = goalStartedAt(goal)
	}
	if v.planning || v.goalGiven {
		v.milestone = w.milestone.Load()
	}
	if r, ok := w.executionReadiness(); ok && r.Blocker != "" && w.limitAsked(r) == limitNotAsked {
		v.readinessWaits = true
	}
	v.manualWaits = len(manualInboxAsks(p.run, w.manualTurnNow(p.RunID, p.run, v)))
	v.gates, v.gateArmed = w.ownerGates(state.Marshal), w.gateArmed()
	v.ask = w.currentAsk()
	v.req = w.currentReq()
	v.change = w.currentChange()
	v.next = w.currentNext()
	v.guard, v.guardPrefix, v.guardArmed, v.guardUndo = w.guardPaint()
	v.quotaArmed = w.quotaCard.isArmed()
	if empty {
		v.project = filepath.Base(w.providerRoot())
		v.armed = w.firstUseArmed()
	}
	// The vitals row's data: host, provider readiness and quota, gathered off
	// the paint path (board_vitals.go).
	w.fillVitals(&v, state)
	if v.host != nil {
		v.hostView = w.hostView.Load()
		v.hostRunCancelled = v.hostView && cancelledTaskRun(p.run)
		v.hostRunDropped = v.hostRunCancelled && droppedLastTask(p.run, p.Board.Events)
	}
	v.memory = w.memorySrc() != nil
	v.memView = v.memory && w.memView.Load()
	v.providers = w.providerSrc() != nil
	v.provView = v.providers && w.provView.Load()
	v.verify = w.verifySrc() != nil
	v.verView = v.verify && w.verView.Load()
	v.security = w.securitySrc() != nil
	v.secView = v.security && w.secView.Load()
	v.plan = w.planSrc() != nil
	v.planView = v.plan && w.planView.Load()
	v.viewNoRun = w.currentRunID() == ""
	v.mcpFailure = w.mcpFailure()
	v.mcpFailed = v.mcpFailure != ""
	v.arch = w.archSrc() != nil
	v.archView = v.arch && w.archView.Load()
	if w.inboxView.Confirming() || w.inboxView.Inspecting() {
		v.inboxPrompt = w.inboxView.Prompt()
	}
	// Run notes can supersede ordinary answers. Command failures retain
	// their own status until the owner acknowledges them.
	openWorker := w.syncWorkerTranscript()
	w.mu.RLock()
	answer, answerIsError := w.answer, w.answerIsError
	failure := w.commandFailure.text
	seq := w.outputSeq.Load()
	if seq == w.commandFailureAck {
		answer = ""
	}
	w.mu.RUnlock()
	overlayAnswer := boardAnswerOverlayText(answer, answerIsError)
	stepAnswer := w.stepAnswer(answer, answerIsError)
	if stepAnswer {
		overlayAnswer = ""
	}
	if overlayAnswer != "" && seq != ui.ackSeq && answerTaskDropped(overlayAnswer, b) {
		// The popup describes a task the owner has since dropped: it closes
		// on its own.
		ui.ack, ui.ackSeq, ui.answerScroll = answer, seq, 0
		overlayAnswer = ""
	}
	// A note never takes a question that waits for a key off the footer, and
	// an answer that came meanwhile is still new once the question is gone.
	question := w.waitingQuestion()
	// A window of the background Marshal gets the run a moment after its own
	// command's answer, which that must not take away unread: the note waits
	// until the answer has stood long enough, and is shown then.
	left := transientAnswerFor - time.Since(ui.outAt)
	held := w.attachedWindow() && seq == ui.outSeq && left > 0 && p.Note != ui.note
	if held && ui.heldSeq != seq {
		ui.heldSeq = seq
		time.AfterFunc(left+50*time.Millisecond, w.requestRepaint)
	}
	if question == "" && p.Note != ui.note && !held {
		ui.note = p.Note
		// A command that also republished the run (/view chat native
		// starting the chat) leaves both at once: the answer wins then.
		// The output of an open worker stays: such a note tells of its end.
		if seq == ui.outSeq && !answerIsError && !openWorker {
			ui.ack, ui.ackSeq = state.LastOutput, seq
		}
	}
	if question == "" && seq != ui.outSeq {
		ui.outSeq, ui.outAt = seq, time.Now()
	}
	cursorRow, cursorCol := rows, 1
	console := w.mountedConsole()
	if console != nil {
		console.drawn = false
		ui.ways = nil
	}
	text := w.composer.Text()
	saying := w.say.open.Load()
	quitKind, quitHeld := w.quitAsking()
	switch {
	case quitKind != quitAskNone:
		v.quit = quitAskStatus(quitKind, quitHeld)
	case text != "" || saying:
		prefix := ""
		if saying || !strings.HasPrefix(text, "/") {
			// What Enter does with it: says it to the Marshal.
			prefix = v.fg("accent", "to the Marshal ›") + " "
		}
		runes := []rune(cleanBoard(text))
		v.status, v.statusInput = prefix+string(runes), true
		cursorCol = min(cols, 2+VisibleLen(prefix)+VisibleLen(string(runes[:min(len(runes), w.composer.CursorPos())])))
	case w.interruptArmed:
		v.status = "Press Ctrl+C again to exit, or /quit. Durable session data is preserved."
	case question != "":
		v.status = cleanBoard(question)
	case openWorker && ui.worker.note != "":
		v.status = cleanBoard(strings.TrimSpace(ui.worker.note))
	case answer != "" && seq != ui.ackSeq && overlayAnswer == "":
		// The footer answers what the operator did; background messages
		// are Activity lines (board_notes.go) and never take it. An answer
		// of several lines opens the overlay instead, so the footer does
		// not repeat its last line.
		lines := strings.Split(strings.TrimSpace(answer), "\n")
		v.status = cleanBoard(lines[len(lines)-1])
		if stepAnswer {
			v.status = cleanBoard(strings.Join(lines, " "))
		}
		if answerIsError {
			v.status, v.statusTone = v.fg("failed", v.status), "failed"
		}
	}
	v.failure = failure
	// The hint bar follows the state this paint shows (board_hints.go).
	v.indexing = w.knowledgeIndexLine(v.unicode())
	if v.indexing == "" {
		v.indexing = w.workspaceNotice
	}
	v.chooseWorkMode = !w.boardWorkModeChosen()
	v.hints = w.boardHints(v)
	pickerOpen := w.pickerOpen()
	if pickerOpen {
		v.pick = w.pickerPaint()
		b := w.boardV2()
		v.first = firstRunView{rows: firstRunRowsOf(b.Workers), ask: firstRunAsking(b), signIn: homeSignIn(b),
			failed: w.plannerWait(func(string) string { return "Press r" })}
	}
	l := layout.Compute(cols, rows, w.boardLayoutMode())
	if outside {
		l = layout.Compute(cols, rows+1, w.boardLayoutMode()).WithoutVitals()
	}
	var lines []string
	if w.screen != nil {
		w.screen.clock = newHeaderClock(v.now, time.Second, func(now time.Time) string {
			header := v
			header.now = now
			if empty {
				line, _ := header.firstUseHeaderLine(cols)
				return line
			}
			line, _ := header.headerLine(cols)
			return line
		})
	}
	// The opening animation (P2-03) owns the body on the first paints of a
	// fresh Board, before the first-use card or the Blocked screen.
	// Only a v2 paint puts a v2 card on screen; every other paint takes it
	// off, so its keys stop acting (boardv2_paint.go).
	w.setV2CardShown("")
	var openingShow, openingChecking bool
	var openingFrame int
	if empty && !w.answerWaitsForOwner() {
		openingShow, openingFrame, openingChecking = w.openingPaint()
	}
	switch {
	case openingShow:
		lines = w.paintOpening(l, th, v, openingFrame, openingChecking)
	case w.launchBlocked():
		// A problem the Marshal can't fix safely replaces the Board body with
		// the Blocked screen until a retry clears it.
		lines = w.paintBlocked(l, th, v)
	case pickerOpen:
		// The launch Marshal picker owns the body until it is answered.
		lines = w.paintPicker(l, th, v)
	case v.archView:
		lines = w.paintArch(l, th, v)
	case v.planView:
		lines = w.paintPlan(l, th, v)
	case v.secView:
		lines = w.paintSecurity(l, th, v)
	case v.verView:
		lines = w.paintVerify(l, th, v)
	case v.provView:
		lines = w.paintProviders(l, th, v)
	case v.memView:
		lines = w.paintMemory(l, th, v)
	case v.hostView:
		lines = paintHost(l, th, v, ui)
	default:
		// The home screen: what is happening, the one thing needed from
		// the owner and where the Web Board is (board_home.go). Nothing
		// shows an inspector: a later one opens fresh.
		lines = w.paintHome(v, cols, l.Rows)
	}
	if console != nil && console.drawn && console.completing {
		popup = nil // it has rows of its own in the Console
	}
	var overlayHits []boardHit
	// A question stays above a list that is open, and so do its answers.
	questionHits := wordHits(lines, w.questionWords())
	consoleList := w.consoleListOpen()
	if console != nil && console.drawn {
		hits = append(hits, wordHits(lines, w.noteWords())...)
		if !consoleList && quitKind == quitAskNone {
			hits = append(hits, wordHits(lines, w.wayWords())...)
		}
		hits = append(hits, console.delivery.block.place(lines)...)
		if p := console.panels; p != nil && p.Open() && !consoleList && quitKind == quitAskNone && !w.consoleAsking() {
			hits = append(hits, p.block.place(lines)...)
		}
		if t := console.thread; t != nil && !consoleList && quitKind == quitAskNone && !t.quiet() {
			hits = append(hits, wordHits(lines, t.helpWords(w))...)
		}
	}
	if console != nil && console.drawn && !consoleList && quitKind == quitAskNone {
		hits = append(hits, console.plannerHits...)
	}
	if consoleList {
		overlayHits = w.palette.consoleStatus.listHits
	}
	if len(popup) == 0 && w.boardHelp.Load() && !consoleList {
		r := l.Overlay(0)
		var helpHits []boardHit
		v.telemetry = w.telemetryLine()
		popup, ui.helpMax, helpHits = v.helpOverlay(r.W, r.H, ui.helpScroll)
		ui.helpScroll = min(ui.helpScroll, ui.helpMax)
		// helpOverlay places its regions box-relative; the overlay draws the
		// box at r, so offset them onto the frame.
		for _, h := range helpHits {
			h.row, h.x0, h.x1 = h.row+r.Y, h.x0+r.X, h.x1+r.X
			overlayHits = append(overlayHits, h)
		}
	}
	// The palette (space / Ctrl+K) is rendered by the caller and arrives as
	// popup; its visible entries are clickable. Cells gives the same
	// box-relative regions Render drew, for both the two-column core grid and
	// the search list.
	if w.completionOpen && len(popup) > 0 && !w.palette.IsOpen() {
		r := l.Overlay(0)
		start := w.completionFirst
		for i := range min(maxPopupRows, len(w.completions)-start, r.H-1) {
			overlayHits = append(overlayHits, boardHit{kind: hitCompletionRow, row: r.Y + 1 + i, x0: r.X + 2, x1: r.X + min(r.W, VisibleLen(popup[0])), index: start + i, id: w.completions[start+i]})
		}
	}
	if w.palette.IsOpen() && !consoleList {
		r := l.Overlay(0)
		for _, c := range w.palette.Cells(cols, rows) {
			overlayHits = append(overlayHits, boardHit{row: r.Y + c.Row, x0: r.X + c.X0, x1: r.X + c.X1, kind: hitPaletteRow, id: strconv.Itoa(c.Index)})
		}
	}
	// The mid-run Marshal picker (m) is an overlay like help; its rows record
	// click regions kept past the popup hit sweep below.
	marshalPickerPopup := false
	if len(popup) == 0 && w.marshalPickerOpen() {
		r := l.Overlay(0)
		popup = v.marshalPickerOverlay(r, w.marshalPickerPaint())
		marshalPickerPopup = true
	}
	// Only the answer to the operator's own command opens the overlay: a
	// background message is never one (RecordActivity leaves answer and
	// outputSeq alone).
	if len(popup) == 0 && !consoleList && quitKind == quitAskNone && text == "" && !saying && !w.inboxView.Confirming() && seq != ui.ackSeq && overlayAnswer != "" {
		r := l.Overlay(0)
		if isWebLinkReply(overlayAnswer) {
			overlayAnswer = restoreBoardLink(overlayAnswer, w.answerDestination(overlayAnswer, seq))
		}
		if openWorker && ui.worker.follow {
			ui.answerScroll = math.MaxInt
		}
		if openWorker {
			ui.worker.painted = true
		}
		plain := console != nil && console.drawn && !openWorker && !isWebLinkReply(overlayAnswer) && !answersAboutCommands(w.GetUIState().LastCommand)
		if plain {
			ui.ways = nil
			overlayAnswer = w.sayPlain(overlayAnswer)
		}
		popup, ui.answerMax = v.answerOverlay(overlayAnswer, answerIsError, r.W, r.H, ui.answerScroll)
		ui.answerScroll = min(ui.answerScroll, ui.answerMax)
		popup = ungluedRows(popup)
		overlayHits = append(overlayHits, w.answerHits(popup, r.X, r.Y, cols, rows)...)
		if plain {
			for _, h := range wordHits(popup, w.wayWords()) {
				h.row, h.x0, h.x1 = h.row+r.Y, h.x0+r.X, h.x1+r.X
				overlayHits = append(overlayHits, h)
			}
		}
	}
	// The docked chat sends Esc to the Board while ANSWER is open.
	if v.docked {
	}
	if len(popup) > 0 {
		// A box clears the rows it covers: no label of the Board behind it is
		// left cut ("Deli") or with a stray tail, and what stands below a short
		// box stays whole.
		lines = overlayBoardClear(lines, l, th, 0, popup)
	}
	if len(popup) > 0 {
		// Something covers the body: only the header, the hint bar and the
		// inspector's own buttons stay clickable; a popup covers those too.
		// The Marshal picker overlay keeps its own rows clickable, and the
		// hint bar's row is never covered.
		footer, _ := l.Pane(layout.Footer)
		hits = slices.DeleteFunc(hits, func(h boardHit) bool {
			if marshalPickerPopup && h.kind == hitPicker || h.kind == hitAction && h.row == footer.Rect.Y {
				return false
			}
			return h.kind != hitChip && (h.kind != hitInspect || len(popup) > 0)
		})
	}
	// The palette rows and help's clickable key lines are the overlay's own
	// regions: they survive the body sweep above so a click reaches them.
	hits = append(hits, overlayHits...)
	if len(popup) == 0 {
		hits = append(hits, questionHits...)
	}
	if failure != "" && len(lines) > 0 && (console == nil || !console.drawn) {
		row := len(lines) - 1
		if row > 0 && (quitKind != quitAskNone || v.statusInput || w.interruptArmed ||
			w.stopAsk.Load() || w.typing.ask != nil || w.inboxView.Confirming()) {
			// Give a draft or a confirmation its own row.
			row--
			hits = slices.DeleteFunc(hits, func(h boardHit) bool { return h.row == row })
		}
		lines[row] = PadCell(v.fg("failed", " "+Truncate(cleanBoard(strings.Join(strings.Fields(failure), " ")), cols-1)), cols)
	}
	w.boardHits.set(hits)
	if console != nil && console.drawn {
		cursorRow, cursorCol = 0, 0 // the Console draws its own caret
	}
	return lines, cursorRow, cursorCol
}

// providerDots returns each provider's state for /status, keyed by canonical name. It uses
// the Providers view's last snapshot and never queries the store or probes a
// provider executable.
func (w *Workspace) providerDots(now time.Time) map[string]string {
	dots := map[string]string{"codex": "○", "claude": "○", "agy": "○", "opencode": "○"}
	if snap := w.prov.paint().Snap; snap.Loaded {
		for _, provider := range snap.Providers {
			dot := "●"
			switch providerState(provider, now) {
			case "limit":
				dot = "×"
			case "re-verify", "unverified":
				dot = "◐"
			}
			dots[providerWorker(provider.Provider)] = dot
		}
	}
	return dots
}

// handleBoardKey moves around the Board. It leaves every key it does not
// use to the inbox, the composer and the global keys after it: nothing here
// runs while the composer holds text or an inbox confirmation is open, and
// inside the inbox only t and l, which move focus away, are taken.
func (w *Workspace) handleBoardKey(event KeyEvent) bool {
	if !w.boardVisible() {
		return false
	}
	// The launch Marshal picker is modal while it is open: it must be
	// answered before the chat starts, and it owns the keys even over a
	// draft left in the composer or its completion menu. Function keys and
	// Ctrl chords go on to the global keys. Only a new project's work-mode
	// keys (a/A and m/M) and the usage counts keys (y and t) act past it.
	if w.pickerOpen() && (w.handleWorkModeKey(event) || w.handleFirstRunKey(event)) {
		return true
	}
	if w.pickerOpen() {
		if w.completionOpen {
			w.closeCompletion()
		}
		if w.handlePickerKey(event) {
			return true
		}
		switch event.Type {
		case KeyRune, KeyBackspace, KeyEnter, KeyEsc, KeyTab, KeyShiftTab, KeyUp, KeyDown, KeyLeft, KeyRight:
			return true
		}
		return false
	}
	if w.diffViewer.IsOpen() || w.palette.IsOpen() || w.completionOpen {
		return false
	}
	w.mu.RLock()
	w.boardUI.ack, w.boardUI.ackSeq = w.state.LastOutput, w.outputSeq.Load()
	w.mu.RUnlock()
	// Explicit decision focus takes the keys its card documents before the
	// home and the views; the editor still wins (composing).
	if w.boardUI.decisionFocus != "" && !w.composing() && !w.anyBodyView() {
		if w.handleDecisionFocusKey(event) || event.Type == KeyEnter {
			// Enter acts here or does nothing: it never opens the chat
			// from a focused card.
			return true
		}
	}
	if w.inboxView.Confirming() || w.composing() {
		return false
	}
	// A key during the opening animation (P2-03) ends it and is consumed, so
	// it never reaches the Board; q and Ctrl+C still quit (Ctrl+C is handled
	// before this path), and Tab still moves on. A mouse click ends it too (board_mouse.go).
	if w.openingAnimating() && !w.answerWaitsForOwner() {
		w.endOpening()
		return event.Type != KeyTab && !(event.Type == KeyRune && event.Rune == 'q')
	}
	if w.stopManualAttemptKey(event) {
		return true
	}
	if !w.anyBodyView() {
		return w.handleHomeKey(event)
	}
	// s opens the composer for a message to the Marshal from any view.
	if event.Type == KeyRune && event.Rune == 's' {
		w.openSay()
		return true
	}
	took := false
	switch {
	case w.archView.Load():
		took = w.handleArchKey(event)
	case w.planView.Load():
		took = w.handlePlanKey(event)
	case w.secView.Load():
		took = w.handleSecurityKey(event)
	case w.verView.Load():
		took = w.handleVerifyKey(event)
	case w.provView.Load():
		took = w.handleProviderKey(event)
	case w.memView.Load():
		took = w.handleMemoryKey(event)
	case w.hostView.Load():
		took = w.handleHostKey(event)
	}
	return took || w.handleBoardWideKey(event)
}

// handleBoardWideKey is a key the footer and help promise everywhere on the
// Board, taken in a view that does not use it itself: q quits (asking first
// while work runs), o puts focus on the waiting decision, w opens the Web
// Board. Before, these were typed into the line to the Marshal from a view.
func (w *Workspace) handleBoardWideKey(event KeyEvent) bool {
	if event.Type != KeyRune {
		return false
	}
	switch event.Rune {
	case 'q':
		// q waits out keySettle: in a typed word it does nothing.
		w.settleKey(event, func() { w.requestQuitKey(context.Background(), event) })
		return true
	case 'o':
		if _, _, ok := w.decisionFocusTarget(""); !ok {
			w.setOutput("Nothing waits for you in a card.", true)
			return true
		}
		w.closeBodyViews()
		if !w.openDecisionFocus("") {
			return false
		}
		w.focusedByKey(event)
		return true
	case 'w':
		w.settleKey(event, w.openWebBoardKey)
		return true
	}
	return false
}

// strayBoardKey takes a letter no Board key used, so it is never typed into
// the line to the Marshal: that line takes typing only once s (or a reply
// the Board puts there) has opened it, and a command line only from /.
// The footer says what the key did, which is nothing.
func (w *Workspace) strayBoardKey(event KeyEvent) bool {
	if event.Type != KeyRune || event.Rune == '/' || !w.boardVisible() || w.composing() || w.completionOpen ||
		w.palette.IsOpen() || w.pickerOpen() || w.inboxView.Confirming() || w.inboxView.Inspecting() {
		return false
	}
	if typingLetter(event.Rune) && w.typeFromKeys(event) {
		return true
	}
	key := string(event.Rune)
	if event.Rune == ' ' {
		key = "Space"
	}
	// The letters after it are the rest of a typed word, not keys.
	w.holdAfterStray(event)
	w.setOutput(key+" does nothing here. s writes to the Marshal; Ctrl+K opens actions.", false)
	return true
}

// openViewKey opens a view from a Board page or a palette action: 2 or h the
// Host view, 3 Memory, 4 Providers, 7 Plan, 8 or b
// Architecture, each when it can open.
func (w *Workspace) openViewKey(event KeyEvent) bool {
	if event.Type != KeyRune {
		return false
	}
	switch event.Rune {
	case '3':
		if w.memorySrc() != nil {
			w.openMemoryView()
			return true
		}
	case '4':
		if w.providerSrc() != nil {
			w.openProviderView()
			return true
		}
	case '7', 'b', '8':
		return w.switchBodyView(event)
	case 'h', '2':
		if w.hostWatch.Load() != nil {
			w.boardUI.hostScroll = 0
			w.hostView.Store(true)
			return true
		}
	}
	return false
}

func (w *Workspace) actOnStop(ctx context.Context, stop runStop) {
	if stop.action == marshal.PauseUsePlan && stop.amendment.PlanID == "" {
		if stop.code == marshal.CodePlanCheckFix {
			w.tellPlannerAboutCheck(ctx, stop.runID)
			return
		}
		w.openSay()
		return
	}
	commands := append([]string(nil), stop.commands...)
	if len(commands) == 0 {
		commands = []string{"continue"}
	}
	if stop.runID != "" {
		ctx = context.WithValue(ctx, pausedRunKey{}, stop.runID)
	}
	if stop.amendment.PlanID != "" {
		ctx = context.WithValue(ctx, amendedPlanKey{}, stop.amendment)
	}
	ctx = w.stampCommandSource(ctx)
	if ctx.Value(finalCheckContinueKey{}) == nil && ctx.Value(safetyContinueKey{}) == nil && w.queueStopWhileBusy(stop, commands) {
		return
	}
	run := func(ctx context.Context) {
		var cmd, resp string
		var err error
		for _, cmd = range commands {
			resp, err = boardStopHandle(w, ctx, cmd)
			if err != nil {
				break
			}
		}
		_ = w.RefreshState(ctx)
		w.recordCommandResultFrom(commandSourceOf(ctx), cmd, resp, err)
	}
	if w.uiEvents == nil {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		run(ctx)
		return
	}
	if !w.commandBusy.CompareAndSwap(false, true) {
		w.recordBoardCommandFailure("A command is still running; Ctrl+C cancels it.")
		return
	}
	commandCtx, cancel := w.commandContext(ctx, 2*time.Minute)
	w.workers.start(commandCtx, &w.commandWG, func(workerCtx context.Context) {
		defer cancel()
		var cmd, resp string
		var err error
		for _, cmd = range commands {
			resp, err = boardStopHandle(w, workerCtx, cmd)
			if err != nil {
				break
			}
		}
		_ = w.RefreshState(workerCtx)
		if !w.postUI(ctx, func() { w.recordCommandResultFrom(commandSourceOf(ctx), cmd, resp, err); w.releaseCommandLane() }) {
			w.releaseCommandLane()
		}
	})
}

func (w *Workspace) tellPlannerAboutCheck(ctx context.Context, runID string) {
	p := w.marshalPanel()
	if p == nil || p.RunID != runID || p.run.State != marshal.AwaitingUser || p.run.Pause == nil || p.run.Pause.Code != marshal.CodePlanCheckFix {
		w.setOutput("The plan check fix changed. Open the current pause card.", true)
		return
	}
	pause := p.run.Pause
	task, ok := runTask(p.run, pause.TaskID)
	if !ok {
		w.setOutput("The task that needs a check fix is missing.", true)
		return
	}
	prompt := "The owner chose Tell the planner. " + pause.DisplayReason() + " Replace only the flagged check commands."
	if editionExtreme {
		commands := make([]string, len(task.Checks))
		for i, check := range task.Checks {
			commands[i] = app.RedactApprovalText(check.Command)
		}
		flagged := make([]int, 0, len(pause.BrokenChecks))
		for i, check := range task.Checks {
			if slices.Contains(pause.BrokenChecks, check.Command) {
				flagged = append(flagged, i+1)
			}
		}
		_, noticeSuffix, _ := strings.Cut(pause.NoticeID, ":pause:")
		example, _ := json.Marshal(map[string]any{"submission_id": "check-fix-" + noticeSuffix, "proposal": map[string]any{
			"action": "amend-checks", "notice_id": pause.NoticeID, "task_id": task.PlanTaskID, "commands": commands,
		}})
		prompt += fmt.Sprintf(" Call marshal_proposal_submit in this turn with this exact argument shape: %s. Replace commands at positions %v (numbered from 1). Include every command in its current order. The runtime retains the criteria and offers the revision to the owner for approval. If correcting a refused submission, use a fresh submission_id.", example, flagged)
	} else {
		prompt += " Publish the revised task draft with the same task definitions, workers, check order and criteria. The runtime offers the revision to the owner for approval."
	}
	w.sayAs(ctx, marshalNotePrefix+prompt, true)
}

var boardStopHandle func(*Workspace, context.Context, string) (string, error)

func init() {
	boardStopHandle = func(w *Workspace, ctx context.Context, cmd string) (string, error) {
		return w.cmd.Handle(ctx, cmd)
	}
}

// enterLane is Enter on the selected lane: it opens the worker's output on the
// Board, or the inspector on the lane's task when no run is on the screen.
func (w *Workspace) enterLane(b boardmodel.Board) bool {
	ui := &w.boardUI
	i := slices.IndexFunc(b.Lanes, func(l boardmodel.Lane) bool { return l.Worker == ui.lane })
	if i < 0 {
		return false
	}
	lane := b.Lanes[i]
	if w.openLane(lane.Worker) {
		return true
	}
	if lane.TaskID != "" && slices.ContainsFunc(b.Tasks, func(t boardmodel.TaskRow) bool { return t.ID == lane.TaskID }) {
		ui.task = lane.TaskID
		return true
	}
	w.memoryAnswer(cleanBoard(lane.Worker)+" has no output to show and no task to inspect", false)
	return true
}

// setBoardView switches between the Board and the classic screen.
func (w *Workspace) setBoardView(classic bool) string {
	w.mu.Lock()
	w.boardClassic = classic
	w.animate(w.state.Marshal)
	run := w.state.Marshal != nil
	w.mu.Unlock()
	if classic {
		w.requeueBoardInbox()
	}
	w.wakeBoard()
	// The classic screen gives the chat its own window back; the Board
	// docks it again.
	w.kickDock()
	w.requestRepaint()
	switch {
	case classic:
		return "View: classic screen. /view board returns to the Board."
	case run || w.homeBoardOn():
		return "View: Board."
	default:
		return "View: Board. It shows once a Marshal run is open."
	}
}

// homeBoardOn reports whether the Board is the screen with no run.
func (w *Workspace) homeBoardOn() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.homeBoard
}

// anyBodyView reports whether a view (Host, Memory, Providers, Verify,
// Security, Plan, Architecture) is painted in the Board's body.
func (w *Workspace) anyBodyView() bool {
	return w.hostView.Load() || w.memView.Load() || w.provView.Load() || w.verView.Load() || w.secView.Load() || w.planView.Load() || w.archView.Load()
}

// requeueBoardInbox hands requests waiting in the Board's inbox back to the
// permission queue, which decides them by popup while the Board is hidden.
func (w *Workspace) requeueBoardInbox() {
	w.permissions.mu.Lock()
	pending := w.permissions.inbox
	w.permissions.inbox = nil
	for _, req := range pending {
		// A native chat permission is decided in the inbox only, never
		// by popup; it waits there for the Board to return.
		if req.Kind == app.MarshalToolPermissionKind {
			w.permissions.inbox = append(w.permissions.inbox, req)
			continue
		}
		w.permissions.queue.Add(req)
	}
	pending = slices.DeleteFunc(pending, func(r permission.Request) bool { return r.Kind == app.MarshalToolPermissionKind })
	start := len(pending) > 0 && w.permissions.ready && !w.permissions.running
	if start {
		w.permissions.running = true
	}
	w.permissions.mu.Unlock()
	if start && !w.startBackground(context.Background(), w.runPermissionQueue) {
		w.permissions.mu.Lock()
		w.permissions.running = false
		w.permissions.mu.Unlock()
	}
}

// handleHostKey is the Host view's keys: h, 2, 1 and Esc return to the
// Board and j and k scroll. The other view keys switch away from Host.
// Unhandled keys go on to the composer and the global keys.
func (w *Workspace) handleHostKey(event KeyEvent) bool {
	ui := &w.boardUI
	switch {
	case event.Type == KeyRune && event.Rune == '3' && w.memorySrc() != nil:
		w.openMemoryView()
		return true
	case event.Type == KeyRune && event.Rune == '4' && w.providerSrc() != nil:
		w.openProviderView()
		return true
	case event.Type == KeyRune && (event.Rune == '7' || event.Rune == 'b' || event.Rune == '8') && w.switchBodyView(event):
		return true
	case event.Type == KeyEsc, event.Type == KeyRune && (event.Rune == 'h' || event.Rune == '2' || event.Rune == '1'):
		w.hostView.Store(false)
		return true
	case event.Type == KeyUp || event.Type == KeyRune && event.Rune == 'k':
		if ui.hostScroll == 0 {
			// Every key answers: one that cannot move says why.
			w.setOutput(hostScrollEnd(ui.hostMax, "top"), false)
		}
		ui.hostScroll = max(0, ui.hostScroll-1)
		return true
	case event.Type == KeyDown || event.Type == KeyRune && event.Rune == 'j':
		if ui.hostScroll >= ui.hostMax {
			w.setOutput(hostScrollEnd(ui.hostMax, "end"), false)
		}
		ui.hostScroll = min(ui.hostMax, ui.hostScroll+1)
		return true
	}
	return false
}

// paintHost paints the Host view in the Board's body with the Board's
// header and footer around it.
// hostScrollEnd is what a scroll key that cannot move the Host view says.
func hostScrollEnd(maxScroll int, edge string) string {
	if maxScroll == 0 {
		return "The Host view fits the screen; there is nothing to scroll. Esc returns to the Board."
	}
	return "The Host view is at its " + edge + "."
}

func paintHost(l layout.Layout, th *Theme, v boardVisual, ui *boardUI) []string {
	hl := l
	hl.Rules = nil
	hl.Panes = nil
	for _, p := range l.Panes {
		if boardBar(p.ID) {
			hl.Panes = append(hl.Panes, p)
		}
	}
	hl.Panes = append(hl.Panes, layout.Pane{ID: hostPane, Rect: viewGutter(l.Body), Density: layout.Full})
	return paintBoard(hl, th, func(p layout.Pane) []string {
		if p.ID == hostPane {
			lines, maxScroll := v.hostRender(*v.host, p.Rect.W, p.Rect.H, ui.hostScroll)
			ui.hostMax = maxScroll
			ui.hostScroll = min(ui.hostScroll, maxScroll)
			return lines
		}
		return v.render(p)
	})
}

// inspectorDecision is a decision key pressed in the inspector on taskID:
// i shows the task's waiting decision in the inbox, a, A, d and r open its
// confirmation there, x cancels one in progress. A task with no decision
// waiting answers that it has none.
func (w *Workspace) inspectorDecision(taskID string, key rune) {
	ui := &w.boardUI
	items := w.boardInbox()
	w.inboxView.Update(items)
	want := slices.IndexFunc(items, func(it boardmodel.InboxItem) bool { return it.Request.TaskID == taskID })
	if want < 0 && key == 'i' && len(items) > 0 {
		// The inspector's i also points at the inbox as a whole.
		ui.focus = layout.Inbox
		return
	}
	if want < 0 {
		w.setOutput("No decision is waiting for "+cleanBoard(taskID)+"; the inbox has nothing to allow, deny or return for it.", true)
		return
	}
	cur := slices.IndexFunc(items, func(it boardmodel.InboxItem) bool { return it.Request.Key() == w.inboxView.Selected() })
	if cur >= 0 && cur != want {
		w.inboxView.Move(want - cur)
	}
	ui.focus = layout.Inbox
	if key != 'i' {
		w.inboxView.Begin(key)
	}
}

// openWorkerFromPalette resolves the named lane against the current run.
func (w *Workspace) openWorkerFromPalette(worker string) {
	if !w.openLane(worker) {
		w.setOutput(cleanBoard(worker)+" does not run any more. Its task shows how it ended.", true)
	}
}

// inspectorWorker is o in the inspector: the output of the task's worker, also
// of one that has ended.
func (w *Workspace) inspectorWorker(taskID string) {
	p := w.marshalPanel()
	if p == nil {
		w.setOutput("No run is open.", true)
		return
	}
	name := "worker"
	for _, lane := range p.Board.Lanes {
		if lane.TaskID == taskID {
			name = lane.Worker
		}
	}
	w.openWorker(p.RunID, taskID, name)
}

// TaskRow is one canonical task.
type TaskRow struct {
	ID       Value
	Title    Value
	Status   Value
	Revision Value
	Risk     Value
}
