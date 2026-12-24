package tui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

// Most of the Board is read from the project's store, so an attached window has
// it by itself. The rest is in the memory of the Board that has the work: which
// run it shows, its messages, and the cards that wait for the owner. That Board
// writes it to one place in the store, and an attached window draws it. The
// window only shows it: every answer is checked again by the host.

const markerHostBoard = "board:host-view"

type hostView struct {
	// Host tells one start of the host from the next.
	Host     string
	RunID    string `json:",omitempty"`
	Provider string `json:",omitempty"`
	Note     string `json:",omitempty"`
	Stopped  bool   `json:",omitempty"`
	Running  bool   `json:",omitempty"`

	Requests  []permission.Request `json:",omitempty"`
	Delivery  *permission.Request  `json:",omitempty"`
	Confirmed bool                 `json:",omitempty"`

	// The work itself: who builds, and what the Marshal does without a worker.
	Workers    []boardmodel.Worker `json:",omitempty"`
	Checking   []string            `json:",omitempty"`
	Building   bool                `json:",omitempty"`
	Merging    bool                `json:",omitempty"`
	UserPaused bool                `json:",omitempty"`
	// Attempts are the Manual orders on a task that run now, by request: a
	// review does not build, merge or drive the run, so nothing above says it.
	Attempts   []string `json:",omitempty"`
	Stage      string   `json:",omitempty"`
	StageSince time.Time

	Cards []hostedCard `json:",omitempty"`
	// LimitWait is the engine whose reset the owner chose to wait for.
	LimitWait string `json:",omitempty"`
	ReqEdits  int    `json:",omitempty"`
	Review    hostedReview
	Contract  *gateContract `json:",omitempty"`
	Faults    hostedFaults
	Checks    map[string]app.ProviderCheck `json:",omitempty"`
	// Programs is when the owner last asked to look for the programs again.
	Programs time.Time

	// NextAfter is the closed run that the owner's next goal took over from.
	NextAfter string `json:",omitempty"`
	NextAt    time.Time

	// WebOffer names the open card of the Web page (web_open_card.go).
	WebOffer string `json:",omitempty"`

	Notes []hostedNote `json:",omitempty"`
}

// hostedCard is a card that the host raised (host_cards.go).
type hostedCard struct {
	Kind, Key string
	Card      vm.Decision
	Listed    bool `json:",omitempty"`
}

func (c hostedCard) revision() string {
	raw, _ := json.Marshal(c.Card)
	return waitingIdentity(c.Kind, c.Key, string(raw))
}

// hostedReview is the state of the architecture review that the host prepares.
type hostedReview struct {
	Digest string `json:",omitempty"`
	Ready  bool   `json:",omitempty"`
	Failed string `json:",omitempty"`
	// Ordered is the review of an architecture that the owner ordered in Manual.
	Ordered, OrderedKey string `json:",omitempty"`
}

// hostedNote is one message of the host's Board, or a result line that it
// showed in the conversation.
type hostedNote struct {
	At   time.Time
	Text string
	Err  bool `json:",omitempty"`
	Chat bool `json:",omitempty"`
	// About is what a result line is about.
	About *chatResultFacts `json:",omitempty"`
}

const (
	hostViewEvery = 400 * time.Millisecond
	hostViewNotes = 24
	hostBeatEvery = 15 * time.Second
)

// hostViewWriter is the host's side.
type hostViewWriter struct {
	soon  chan struct{}
	id    string
	last  string
	mu    sync.Mutex
	lines []hostedNote
}

func (w *Workspace) startHostView(ctx context.Context) {
	w.hostWriter = &hostViewWriter{soon: make(chan struct{}, 1), id: uuid.NewString()}
	w.startBackground(ctx, w.followHostArchitecture)
	w.startBackground(ctx, w.followCrashQuestion)
	w.startBackground(ctx, func(ctx context.Context) {
		tick := time.NewTicker(hostViewEvery)
		defer tick.Stop()
		for {
			w.writeHostView(ctx)
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			case <-w.hostWriter.soon:
			}
		}
	})
}

// followHostArchitecture prepares the review of an architecture that waits for
// the owner. No screen asks for it in the host; it is apart from the view above
// because this read may wait for the planner.
func (w *Workspace) followHostArchitecture(ctx context.Context) {
	var changes boardChanges
	tick := time.NewTicker(archRefreshEvery.get())
	defer tick.Stop()
	for {
		w.gates.mu.Lock()
		waits := w.gates.contract != nil
		w.gates.mu.Unlock()
		if changes.changed(ctx, w.store) || waits || w.reviewRecoveryDue() {
			w.refreshArch(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-w.archWake:
			// Browser acceptance can change the review without a store event.
			w.refreshArch(ctx)
		case <-tick.C:
		}
	}
}

func (w *Workspace) publishHostBoardSoon() {
	if w.hostWriter == nil {
		return
	}
	select {
	case w.hostWriter.soon <- struct{}{}:
	default:
	}
}

// noteHostResult keeps a result line that the host showed in the conversation:
// the conversation's own record does not have it.
func (w *Workspace) noteHostResult(line chatResultLine) {
	if w.hostWriter == nil {
		return
	}
	w.hostWriter.mu.Lock()
	w.hostWriter.lines = append(w.hostWriter.lines, hostedNote{At: time.Now(), Text: line.text, Chat: true, About: line.facts()})
	if extra := len(w.hostWriter.lines) - hostViewNotes; extra > 0 {
		w.hostWriter.lines = w.hostWriter.lines[extra:]
	}
	w.hostWriter.mu.Unlock()
	w.publishHostBoardSoon()
}

func (w *Workspace) writeHostView(ctx context.Context) {
	v := w.hostViewNow()
	raw, err := json.Marshal(v)
	if err != nil || string(raw) == w.hostWriter.last {
		return
	}
	if w.store.RecordMarshalProposalMarker(ctx, w.projectID, markerHostBoard, string(raw), "") == nil {
		w.hostWriter.last = string(raw)
	}
}

func (w *Workspace) hostViewNow() hostView {
	v := hostView{Host: w.hostWriter.id}
	m := w.marshalSession()
	m.mu.Lock()
	v.RunID, v.Provider = m.runID, m.provider
	v.Running = m.busy
	m.mu.Unlock()
	v.Running = v.Running || m.hostRunning.Load()
	if p := w.marshalPanel(); p != nil && p.RunID == v.RunID {
		v.Note, v.Stopped = w.redactedLabel(p.Note), p.Stopped
	}
	if v.RunID != "" {
		v.Workers, v.Checking = w.boardWorkers(v.RunID), w.resultsInCheck(v.RunID)
		for i := range v.Workers {
			// A beat only says that the worker is alive; every one of them would
			// be a change to write.
			v.Workers[i].Beat = v.Workers[i].Beat.Truncate(hostBeatEvery)
			v.Workers[i].Pane = ""
			for _, text := range []*string{&v.Workers[i].Last, &v.Workers[i].Wait, &v.Workers[i].Liveness.LastAction, &v.Workers[i].Liveness.Note,
				&v.Workers[i].Liveness.Doing, &v.Workers[i].Liveness.TodoNow, &v.Workers[i].Liveness.Notice} {
				*text = w.redactedLabel(*text)
			}
		}
		v.Building, v.Merging, v.UserPaused = w.manualBuildRunning(v.RunID), w.manualMergeRunning(v.RunID), m.pausedFor(v.RunID)
		v.Attempts = w.runningAttempts(v.RunID)
	}
	if stage := w.manualStage.Load(); stage != nil {
		v.Stage, v.StageSince = stage.stage, stage.since
	}
	w.permissions.mu.Lock()
	inactive := w.permissions.inactiveApprovals
	w.permissions.mu.Unlock()
	for _, req := range w.pendingInboxRequests() {
		// Tool permissions have a list of their own, with the private parts
		// masked. A request that has ended waits for nobody.
		if req.Kind != app.MarshalToolPermissionKind && req.Kind != permission.OwnerDeliveryKind && !inactive[req.Key()] {
			v.Requests = append(v.Requests, req)
		}
	}
	if v.RunID != "" && w.runtime != nil {
		request, confirmed := w.runtime.OwnerDeliveryStatus(v.RunID)
		v.Confirmed = confirmed
		if request.RunID != "" {
			v.Delivery = &request
		}
	}
	v.Cards = w.sharedOwnerCards()
	v.LimitWait = w.limitWaitedFor(time.Now())
	v.WebOffer = w.webPageOffer()
	v.Faults = w.faultsToCarry()
	if mark := w.nextGoalMark(); mark != nil {
		v.NextAfter, v.NextAt = mark.afterRun, mark.at
	}
	v.Checks = w.checksToCarry()
	v.Programs = w.programsRechecked()
	if card := w.currentReq(); card != nil {
		v.ReqEdits = card.edits
	}
	w.gates.mu.Lock()
	contract := w.gates.contract
	w.gates.mu.Unlock()
	if contract != nil && contract.Digest != "" {
		st := w.architectureReviewState(ownerGate{kind: decisionArchitecture, contractDigest: contract.Digest})
		v.Review = hostedReview{Digest: contract.Digest, Ready: st.ready, Failed: st.failed}
		v.Contract = contract
	}
	if key, summary, ok := w.manualArchitectureGate(); ok {
		v.Review.OrderedKey, v.Review.Ordered = key, summary
	}
	for _, n := range w.noteList() {
		v.Notes = append(v.Notes, hostedNote{At: n.At, Text: w.redactedLabel(n.Text), Err: n.Err})
	}
	w.hostWriter.mu.Lock()
	for _, n := range w.hostWriter.lines {
		n.Text = w.redactedLabel(n.Text)
		v.Notes = append(v.Notes, n)
	}
	w.hostWriter.mu.Unlock()
	slices.SortStableFunc(v.Notes, func(a, b hostedNote) int { return a.At.Compare(b.At) })
	return v
}

// sharedOwnerCards are the cards that the attached windows get from the host. An
// undo that one window has begun is that window's own, so it is never in here.
func (w *Workspace) sharedOwnerCards() (cards []hostedCard) {
	for _, d := range append(w.ownOwnerCards("⏎", false), w.otherCardsToCarry()...) {
		if carriedCard(d.kind) {
			w.cleanAttentionCard(&d.card)
			cards = append(cards, hostedCard{Kind: d.kind, Key: d.key, Card: d.card, Listed: d.listed})
		}
	}
	return cards
}

// attachedState is what an attached window knows of its host's Board.
type attachedState struct {
	mu       sync.Mutex
	view     hostView
	tools    []permission.Request
	seen     map[string]bool // messages already shown
	seenHost string
	undo     string // the changed-files card whose undo this window asks about
	undoArm  keyArm
	undoAt   time.Time        // when it was asked
	stage    *manualStageMark // the host's step, as this window shows it
	lost     time.Time        // since when the host does not answer
}

// How long the host may be silent before its work no longer counts as running.
const hostGoneAfter = 5 * time.Second

func (s *attachedState) reached(ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ok {
		s.lost = time.Time{}
	} else if s.lost.IsZero() {
		s.lost = time.Now()
	}
}

func (s *attachedState) gone() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.lost.IsZero() && time.Since(s.lost) > hostGoneAfter
}

func (s *attachedState) now() hostView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view
}

// requests are what waits in the host's inbox.
func (s *attachedState) requests() []permission.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append(slices.Clone(s.view.Requests), s.tools...)
}

func (s *attachedState) delivery(runID string) (permission.Request, bool) {
	v := s.now()
	if v.RunID != runID {
		return permission.Request{}, false
	}
	if v.Delivery == nil {
		return permission.Request{}, v.Confirmed
	}
	return *v.Delivery, v.Confirmed
}

func (s *attachedState) decisions() (out []v2Decision) {
	for _, c := range s.now().Cards {
		d := v2Decision{kind: c.Kind, key: c.Key, card: c.Card, listed: c.Listed}
		if s.undoAsked(c.Key) {
			d.askUndo("undo the changes to these files, nothing else?")
		}
		out = append(out, d)
	}
	return out
}

// review is the state of the review that the host prepares for digest.
func (s *attachedState) review(digest string) hostedReview {
	if r := s.now().Review; digest == "" || r.Digest == digest {
		return r
	}
	return hostedReview{}
}

// followHostView draws the host's Board in this window.
func (w *Workspace) followHostView(client control.Client) {
	if w.store == nil || w.runtime == nil {
		return
	}
	w.mu.Lock()
	w.deliveryStatus = w.attached.delivery
	w.mu.Unlock()
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		var changes boardChanges
		tick := time.NewTicker(hostViewEvery)
		defer tick.Stop()
		gone := false
		for n := 0; ; n++ {
			was := gone
			gone = w.attached.gone()
			changed := changes.changed(ctx, w.store) || gone != was
			if changed {
				_ = w.refreshState(ctx, false)
				w.readHostView(ctx, client)
			}
			// What changed may be a new request, whose card must not wait.
			if changed || n%5 == 0 {
				w.readHostPermissions(ctx)
				w.followPlannerChoice()
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
}

func (w *Workspace) readHostView(ctx context.Context, client control.Client) {
	raw, ok, err := w.store.MarshalProposalMarker(ctx, w.projectID, markerHostBoard)
	var v hostView
	if err != nil || !ok || json.Unmarshal([]byte(raw), &v) != nil {
		return
	}
	s := &w.attached
	if s.gone() {
		// What it wrote last says nothing about now.
		v.Running, v.Building, v.Merging, v.Stage = false, false, false, ""
		v.Workers, v.Checking, v.Attempts = nil, nil, nil
	}
	s.mu.Lock()
	s.view = v
	s.mu.Unlock()
	w.readHostQuestion()
	w.readHostRequirements(v.ReqEdits)
	w.readHostStage(v)
	w.followHostRecheck(v.Programs)
	if v.NextAfter != "" {
		if mark := w.nextGoalMark(); mark == nil || mark.afterRun != v.NextAfter {
			w.nextGoal.Store(&nextGoalMark{at: v.NextAt, afterRun: v.NextAfter})
		}
	}
	w.readHostRun(ctx, client, v)
	w.refreshArch(ctx) // also reads what waits for the owner
	w.showHostNotes(v)
	w.requestRepaint()
}

// readHostRun shows the run that the host's Board shows.
func (w *Workspace) readHostRun(ctx context.Context, client control.Client, v hostView) {
	m := w.marshalSession()
	m.hostRunning.Store(v.Running)
	if v.RunID == "" {
		return
	}
	var panel *MarshalPanel
	if snapshot, err := client.Snapshot(ctx, control.MarshalExecution{ID: v.RunID}); err == nil && snapshot.MarshalExecution.RunID == v.RunID {
		panel = hostMarshalPanel(snapshot.MarshalExecution, v.Provider)
	} else {
		service := w.runtime.Marshal()
		if service == nil {
			return
		}
		record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, v.RunID)
		if err != nil {
			return
		}
		panel = newMarshalPanel(v.RunID, v.Provider, record.Value, v.Note)
		panel.Stopped = v.Stopped
	}
	m.mu.Lock()
	m.runID = v.RunID
	if v.Provider != "" {
		m.provider = v.Provider
	}
	m.mu.Unlock()
	w.showHostRun(ctx, panel)
}

// showHostRun draws panel. Unlike marshalPublish it tells nobody: the host has
// already told the Marshal and opened the cards that follow from the change.
func (w *Workspace) showHostRun(ctx context.Context, p *MarshalPanel) {
	p.workerRates = nil
	if service := w.runtime.Marshal(); service != nil && service.Store != nil {
		p.manualReviews = readManualReviewOutcomes(ctx, service.Store, p)
		p.manualMerges = readManualMergeOptions(ctx, service.Store, p)
		p.deliveryStop = w.readDeliveryStop(ctx, p)
		w.noteRunWaits(service, p.RunID, p)
		if events, _, _, err := w.boardFeed.read(ctx, service.Store, p.RunID); err == nil {
			p.Board = w.projectBoard(p, events)
			p.workerRates = readWorkerRates(ctx, service.Store.GetMarshalHandIn, p)
			if report, err := service.CompletionReport(ctx, p.RunID); err == nil {
				p.Report = &report
			}
		} else {
			p.Board.Stale = true
		}
	}
	prev := w.marshalPanel()
	w.setMarshalPanel(p)
	if p.run.ArchitectureProgress != "" && (prev == nil || prev.run.ArchitectureProgress != p.run.ArchitectureProgress) {
		w.refreshGatesSoon()
	}
}

// readHostStage shows the planning step that runs in the host. Its Stop is the
// host's too, so there is nothing to cancel here.
func (w *Workspace) readHostStage(v hostView) {
	m := w.marshalSession()
	m.holdMu.Lock()
	m.pausedRunID = ""
	if v.UserPaused {
		m.pausedRunID = v.RunID
	}
	m.holdMu.Unlock()
	s := &w.attached
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.stage
	if old != nil && old.stage == v.Stage && old.since.Equal(v.StageSince) {
		return
	}
	s.stage = nil
	if v.Stage != "" {
		done := make(chan struct{})
		close(done)
		s.stage = &manualStageMark{stage: v.Stage, since: v.StageSince, cancel: func() {}, done: done}
	}
	// A step that this window itself waits for keeps its own mark.
	w.manualStage.CompareAndSwap(old, s.stage)
}

// readHostQuestion shows the Marshal's open question from its record.
func (w *Workspace) readHostQuestion() {
	var card *askCard
	if raw, ok, err := w.store.MarshalProposalMarker(context.Background(), w.projectID, markerAskCurrentKey); err != nil {
		return
	} else if ok {
		var ptr askCurrentPointer
		if json.Unmarshal([]byte(raw), &ptr) == nil && ptr.ID != "" {
			if rec, found := w.loadAskRecordFromStore(ptr.ID); found && rec.Status == askStatusOpen {
				card = askCardFromRecord(*rec, nil)
			}
		}
	}
	w.ask.mu.Lock()
	w.ask.card = card
	w.ask.mu.Unlock()
}

// readHostRequirements shows the requirements card that the host has open.
func (w *Workspace) readHostRequirements(edits int) {
	var card *reqCard
	if saved, ok := readReqCard(w.reqCardPath()); ok {
		card = &reqCard{Lines: saved.Lines, At: saved.At, ProposedAt: saved.ProposedAt, edits: edits}
	}
	w.req.restored.Store(true)
	w.req.mu.Lock()
	w.req.card = card
	w.req.mu.Unlock()
}

func requirementsRevision(c *reqCard) string {
	return strconv.FormatInt(c.At.UnixNano(), 10) + ":" + strconv.Itoa(c.edits)
}

// showHostNotes adds the host's messages to this window once. What was said
// before the window opened is history: it is in Activity, not in the
// conversation again.
func (w *Workspace) showHostNotes(v hostView) {
	s := &w.attached
	s.mu.Lock()
	first := s.seen == nil
	if first || s.seenHost != v.Host {
		s.seenHost = v.Host
		if s.seen == nil {
			s.seen = map[string]bool{}
		}
	}
	var fresh []hostedNote
	keep := map[string]bool{}
	for _, n := range v.Notes {
		key := n.At.UTC().Format(time.RFC3339Nano) + n.Text
		keep[key] = true
		if !s.seen[key] {
			fresh = append(fresh, n)
		}
	}
	s.seen = keep
	s.mu.Unlock()
	for _, n := range fresh {
		if !n.Chat || first {
			w.addHostNote(n)
			continue
		}
		w.rememberChatResult(n.About)
		w.chat.mu.Lock()
		open := w.chat.tr != nil
		if open {
			w.chat.view.Append(chat.Entry{Role: chat.Note, At: n.At, Text: n.Text})
		}
		w.chat.mu.Unlock()
		if !open {
			w.addHostNote(n)
		}
	}
}

// addHostNote is one line of Activity, unless this window has just said it.
func (w *Workspace) addHostNote(n hostedNote) {
	for _, own := range w.noteList() {
		if own.Text == n.Text && own.At.Sub(n.At).Abs() < 5*time.Second {
			return
		}
	}
	// Its own time: what the host said earlier is not news for this window.
	w.addNoteAt(n.Text, n.Err, n.At)
}

// readHostPermissions reads the tool calls that wait for the owner in the host.
func (w *Workspace) readHostPermissions(ctx context.Context) {
	sessions, ok := w.executionClient.(control.SessionClient)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	reply, err := sessions.SessionOperation(ctx, control.SessionCommand{ProjectID: w.runtime.ProjectIdentity(), Operation: control.ListPermissions{}})
	if err != nil || reply.Permissions == nil {
		return
	}
	var tools []permission.Request
	for _, r := range reply.Permissions.Requests {
		what, _, _ := strings.Cut(string(r.Summary), "\n") // the changes below it need a card with lines
		object := strings.TrimSpace(r.Tool + " " + what)
		reason := "An agent asked to run " + r.Tool + "."
		if r.NeedsAnswers {
			reason = "The agent asks you something. Answer in the conversation; here you can only refuse."
		}
		who := "Marshal"
		if r.Provider != "" {
			who += " (" + string(r.Provider) + ")"
		}
		tools = append(tools, permission.Request{Kind: app.MarshalToolPermissionKind, Object: object, Scope: "this tool call",
			Who: who, Reason: reason, RunID: string(r.Run), ApprovalBinding: string(r.ID)})
	}
	s := &w.attached
	s.mu.Lock()
	changed := !slices.Equal(s.tools, tools)
	s.tools = tools
	s.mu.Unlock()
	if changed {
		w.requestRepaint()
	}
}

// How long a key press waits for the host's answer before this window goes on.
// The answer is then shown when it comes.
const hostPressWait = 1500 * time.Millisecond

const hostPressTakesLonger = "Marshal is carrying this out. The answer appears here."

// pressInHost gives the answer to a card to the host. A *latePress error says
// that the host has not answered yet.
func (w *Workspace) pressInHost(p hostCardPress) (string, error) {
	done := make(chan pressOutcome, 1)
	var settled atomic.Bool // by the answer, or by this window going on
	late := &latePress{}
	if !w.startBackground(w.workers.context(), func(ctx context.Context) {
		text, err := w.askHost(ctx, string(hostCardName), hostCommand{Source: commandSourceBoard, Card: &p})
		if settled.CompareAndSwap(false, true) {
			done <- pressOutcome{text, err}
			return
		}
		late.outcome.Store(&pressOutcome{text, err})
		w.requestRepaint()
		switch {
		case err != nil:
			w.memoryAnswer(plainCommandError("That", err), true)
		case text != "":
			w.memoryAnswer(text, false)
		}
	}) {
		return "", errors.New("Marshal is closing")
	}
	select {
	case a := <-done:
		return a.text, a.err
	case <-time.After(hostPressWait):
	}
	if settled.CompareAndSwap(false, true) {
		return "", late
	}
	a := <-done
	return a.text, a.err
}

// decideInHost answers a card of the "From you" kind.
func (w *Workspace) decideInHost(d v2Decision, allow bool) (string, error) {
	return w.pressInHost(hostCardPress{Kind: pressFromYou, Key: d.key, Revision: w.decisionRevision(d), Allow: allow})
}

// decideInboxInHost answers a request that waits in the host.
func (w *Workspace) decideInboxInHost(ctx context.Context, d inbox.Decision, expected *permission.Request) error {
	i := slices.IndexFunc(w.attached.requests(), func(req permission.Request) bool { return req.Key() == d.RequestKey })
	if i < 0 {
		return errors.New("permission request is no longer pending")
	}
	req := w.attached.requests()[i]
	if expected != nil && req != *expected {
		return errors.New("permission request is no longer pending")
	}
	if req.Kind != app.MarshalToolPermissionKind {
		_, err := w.pressInHost(hostCardPress{Kind: pressInbox, Inbox: &d, Expected: &req})
		return err
	}
	sessions, ok := w.executionClient.(control.SessionClient)
	if !ok {
		return errHostTakesNoCommands
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err := sessions.SessionOperation(ctx, control.SessionCommand{RequestID: uuid.NewString(), ProjectID: w.runtime.ProjectIdentity(),
		Operation: control.AnswerPermission{ID: control.Ref(req.ApprovalBinding), Allow: d.Allow, Reason: d.Reason}})
	if err == nil {
		s := &w.attached
		s.mu.Lock()
		s.tools = slices.DeleteFunc(slices.Clone(s.tools), func(r permission.Request) bool { return r.Key() == req.Key() })
		s.mu.Unlock()
		w.requestRepaint()
	}
	return err
}

// answerAskInHost answers the Marshal's question.
func (w *Workspace) answerAskInHost(req askAnswerBinding) askAnswerResult {
	text, err := w.pressInHost(hostCardPress{Kind: pressAsk, Ask: &req})
	switch {
	case stillInHost(err) != nil:
		return askAnswerResult{Status: "pending", Err: err}
	case err != nil:
		return askAnswerResult{Status: "refused", Err: err}
	case text != "":
		return askAnswerResult{Status: app.OwnerAnswerQueued}
	}
	w.ask.mu.Lock()
	if w.ask.card != nil && w.ask.card.ID == req.ID {
		w.ask.card = nil
	}
	w.ask.mu.Unlock()
	w.requestRepaint()
	return askAnswerResult{Status: "answered"}
}

// confirmRequirementsInHost confirms the requirements card this window shows.
func (w *Workspace) confirmRequirementsInHost(card *reqCard) error {
	if _, err := w.pressInHost(hostCardPress{Kind: pressRequirements, Revision: requirementsRevision(card)}); err != nil {
		return err
	}
	w.req.mu.Lock()
	w.req.card = nil
	w.req.mu.Unlock()
	w.requestRepaint()
	return nil
}

// pressPauseInHost runs op on the pause this window shows. handled is false for
// what only shows something here.
func (w *Workspace) pressPauseInHost(op string, z v2Pause) (text string, err error, handled bool) {
	if op == "pause/details" {
		return "", nil, false
	}
	if op == "pause/continue" && z.card.Kind != pauseRework && !z.wait && z.enter.action == marshal.PauseUsePlan && z.enter.amendment.PlanID == "" && z.enter.code != marshal.CodePlanCheckFix {
		return "", nil, false // opens the line to the Marshal
	}
	text, err = w.pressInHost(hostCardPress{Kind: pressPause, Choice: op, Revision: pauseRevision(z)})
	return text, err, true
}

// pressOwnerCardInHost runs ref on the shared card of kind that this window
// shows. The undo of changed files is asked about here first, so another
// window's Enter never confirms it.
func (w *Workspace) pressOwnerCardInHost(kind, ref string) {
	s := &w.attached
	i := slices.IndexFunc(s.now().Cards, func(c hostedCard) bool { return c.Kind == kind })
	if i < 0 {
		w.memoryAnswer(plainCommandError("That", errCardGone), true)
		return
	}
	c := s.now().Cards[i]
	armed := s.undoAsked(c.Key)
	s.mu.Lock()
	s.undo = ""
	if ref == "guard:u" && !armed {
		s.undo, s.undoArm, s.undoAt = c.Key, w.armKey(KeyEvent{}), time.Now()
	}
	s.mu.Unlock()
	w.requestRepaint()
	switch {
	case ref == "guard:u" && !armed:
		w.memoryAnswer("Undo the changes to the listed files? Answer on the card. Nothing is undone until you do.", false)
		return
	case ref == "guard:n":
		w.memoryAnswer("Undo cancelled; nothing changed.", false)
		return
	}
	text, err := w.pressInHost(hostCardPress{Kind: pressOwnerCard, Key: c.Key, Revision: c.revision(), Choice: ref})
	if err != nil {
		w.sayHostPressFailed(err)
	} else if text != "" {
		w.memoryAnswer(text, false)
	}
}

// handleHostedCardKey is the keys of a shared card.
func (w *Workspace) handleHostedCardKey(event KeyEvent, d v2Decision) bool {
	s := &w.attached
	armed := s.undoAsked(d.key)
	s.mu.Lock()
	arm := s.undoArm
	s.mu.Unlock()
	if armed {
		if w.deliberateConfirm(arm, event) || isRune(event, 'u') && !event.Burst {
			w.clickOwnerRef("guard:u")
		} else {
			w.clickOwnerRef("guard:n")
		}
		return true
	}
	key := string(event.Rune)
	if event.Type == KeyEnter {
		key = "⏎"
	} else if event.Type != KeyRune {
		return false
	}
	for i, a := range d.card.Actions {
		if i >= len(d.card.Refs) || d.card.Refs[i] == "" || !slices.Contains(strings.Split(a.Key, "/"), key) {
			continue
		}
		ref := d.card.Refs[i]
		if ref == "guard:u" {
			s.mu.Lock()
			s.undoArm = w.armKey(event)
			s.mu.Unlock()
			w.clickOwnerRef(ref)
			return true
		}
		if d.kind == decisionChange {
			// These change the run in the owner's name, so the key only asks.
			w.askKeyStep(event, a.Label, func() { w.clickOwnerRef(ref) })
			return true
		}
		w.settleKey(event, func() { w.clickOwnerRef(ref) })
		return true
	}
	return false
}
