package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// Owner gates: what the Marshal waits for the owner to decide. The Board
// reads each wait from canonical state and shows it in the inbox, so the
// operator never has to watch the chat to find out the run needs them.
//
// A gate is read from the store, never from the chat's words: a submitted
// project contract whose architecture waits for the owner's Accept in the
// browser (store.ReadPendingProjectContract, Extreme), and a run whose
// drafted plan waits for approval (run state drafting with planned tasks).
// The architecture gate's only button opens the browser; it never types
// into the chat. The plan gate (governed edition only) is a From-you card
// (planDecision) that approves the exact plan revision it shows; a click on
// the classic Board's gate button still sends the owner's exact words to the
// docked chat through the Board's say path (board_say.go): y or a click arms
// the reply, Enter or a second click sends it, any other key cancels. Nothing
// here accepts or approves on its own.

// gateContract is a submitted project contract waiting for the owner.
type gateContract struct {
	ID        string
	Revision  int64
	Digest    string
	Purpose   string
	Submitted time.Time
	Launch    string
}

// ownerGate is one decision the Marshal waits for the owner to make.
type ownerGate struct {
	// key identifies the gate across paints: a new contract revision or
	// plan is a new gate.
	key            string
	contractDigest string
	autoReview     bool
	next           bool
	// kind is "architecture" or "plan".
	kind string
	// title is the entry's first line after its kind; summary follows it.
	title, summary string
	// reply is the owner's exact words the reply button says to the
	// Marshal.
	reply string
	// details is the key that opens what the gate is about: y (open in
	// browser) for the architecture, 7 for the plan.
	details rune
	// sent is set once the reply went to the chat: the gate then waits
	// for the Marshal and offers no button until it changes.
	sent bool
	// limits is the plan's one-line limit check, "" when not read yet;
	// limitsLow is set when a provider it uses is under 20% in a window.
	limits    string
	limitsLow bool
	// warning is one plain line under the buttons, "" for none: the
	// Marshal tried to decide this gate itself and Marshal refused it.
	warning string
}

// deferredArchitecture is an "open architecture" request from the Marshal that
// arrived before the requirements were confirmed (or before a goal contract
// existed). The Board keeps it instead of dropping it and offers it in the
// inbox once the requirements are confirmed.
type deferredArchitecture struct {
	occurrences []string
	reason      string
	offered     bool
}

// gateState is the Board's owner gates: the contract last read from the
// store, the gate whose reply waits for Enter and the replies sent.
type gateState struct {
	mu           sync.Mutex
	contract     *gateContract
	deferredArch *deferredArchitecture
	armed        string
	sent         map[string]time.Time
	// refusedArch is the contract (id and revision) the Marshal tried to
	// accept for the owner and policy refused, "" for none.
	refusedArch string
	// prepare is the review being prepared for the architecture card the
	// owner has open (architecture_terminal_accept.go).
	prepare archPrepare
}

// selfAcceptRefusedNote is what the owner reads when the Marshal tried to
// record an owner-only architecture acceptance and policy refused it.
const selfAcceptRefusedNote = "The Marshal tried to accept the architecture for you; Marshal refused it. Only you can accept it."

// noteRefusedArchitecture records that the Marshal's own acceptance of
// contract id at revision was refused: one Activity line, and the
// architecture gate in the inbox says so while that revision waits.
func (w *Workspace) noteRefusedArchitecture(id string, revision int64) {
	w.gates.mu.Lock()
	if c := w.gates.contract; revision <= 0 && c != nil && c.ID == id {
		// The refused decision names the contract, not its revision: it
		// is the revision now waiting for the owner.
		revision = c.Revision
	}
	w.gates.refusedArch = refusedArchKey(id, revision)
	w.gates.mu.Unlock()
	w.RecordActivity(selfAcceptRefusedNote)
	w.refreshGatesSoon()
}

// refusedArchKey names one contract revision; a zero revision names every
// revision of the contract (the refusal did not say which).
func refusedArchKey(id string, revision int64) string {
	if revision <= 0 {
		return id
	}
	return fmt.Sprintf("%s:%d", id, revision)
}

// holdArchitectureRequest keeps a bound Marshal "open architecture" request
// that arrived before the requirements were confirmed. If the requirements are
// already confirmed, it stays offered immediately; otherwise it waits silently
// until offerDeferredArchitecture runs.
func (w *Workspace) holdArchitectureRequest(occurrences []string, reason string) {
	w.req.mu.Lock()
	confirmed := w.req.confirmed != nil && w.req.card == nil
	w.req.mu.Unlock()

	w.gates.mu.Lock()
	newlyHeld := w.gates.deferredArch == nil
	if w.gates.deferredArch == nil {
		w.gates.deferredArch = &deferredArchitecture{
			reason:  strings.TrimSpace(reason),
			offered: confirmed,
		}
	} else {
		if strings.TrimSpace(reason) != "" && w.gates.deferredArch.reason == "" {
			w.gates.deferredArch.reason = strings.TrimSpace(reason)
		}
		if confirmed {
			w.gates.deferredArch.offered = true
		}
	}
	for _, id := range occurrences {
		if id == "" {
			continue
		}
		dup := false
		for _, existing := range w.gates.deferredArch.occurrences {
			if existing == id {
				dup = true
				break
			}
		}
		if !dup {
			w.gates.deferredArch.occurrences = append(w.gates.deferredArch.occurrences, id)
		}
	}
	offered := w.gates.deferredArch.offered
	w.gates.mu.Unlock()

	if newlyHeld && offered {
		w.RecordActivity("Marshal proposed an architecture review. Press w on the Board to open it.")
	}
	w.requestRepaint()
}

// offerDeferredArchitecture makes any held "open architecture" request visible
// in the Board inbox once the owner confirms the requirements (or a Goal is
// confirmed).
func (w *Workspace) offerDeferredArchitecture() {
	w.gates.mu.Lock()
	if w.gates.deferredArch == nil || w.gates.deferredArch.offered {
		w.gates.mu.Unlock()
		return
	}
	w.gates.deferredArch.offered = true
	w.gates.mu.Unlock()
	w.RecordActivity("Requirements confirmed. Press w on the Board to open the architecture in your browser.")
	w.requestRepaint()
}

func (w *Workspace) hasDeferredArchitecture() bool {
	w.gates.mu.Lock()
	defer w.gates.mu.Unlock()
	return w.gates.deferredArch != nil
}

// clearDeferredArchitecture clears any held/offered architecture request and
// returns its proposal occurrence IDs so the caller can resolve them.
func (w *Workspace) clearDeferredArchitecture() []string {
	w.gates.mu.Lock()
	d := w.gates.deferredArch
	w.gates.deferredArch = nil
	w.gates.mu.Unlock()
	if d == nil {
		return nil
	}
	w.requestRepaint()
	return d.occurrences
}

// gateResend is how long a sent reply holds its gate's button back: when
// the gate is still there after it, the reply may not have reached the
// Marshal, and it can be sent again.
const gateResend = 5 * time.Minute

// gateReplyPlan is the exact words the plan gate's reply button says to the
// Marshal; its owner-instruction binding records the approval.
const gateReplyPlan = "approve the plan"

// gateSource is a test's seam for the pending contract; nil reads the
// store (board_gates_extreme.go).
type gateSource func(ctx context.Context) (*gateContract, error)

// refreshGates reads the pending project contract once, off the paint
// path, and repaints when it changed.
func (w *Workspace) refreshGates(ctx context.Context) {
	read := w.gateContractSource
	if read == nil {
		read = w.readPendingContract
	}
	c, err := read(ctx)
	if err != nil || ctx.Err() != nil {
		return
	}
	w.gates.mu.Lock()
	was := w.gates.contract
	w.gates.contract = c
	w.gates.mu.Unlock()
	if c != nil && editionExtreme && !w.manualModeSeen.Load() && !w.planApprovalBeforeArchitecture(w.marshalPanel()) {
		w.ensureArchitectureReview(ownerGate{kind: decisionArchitecture, contractDigest: c.Digest}, false)
	}
	if (was == nil) != (c == nil) || was != nil && c != nil && *was != *c {
		if c != nil && editionExtreme && !w.manualModeSeen.Load() && !w.webBoardIsRemote() {
			_, _ = w.webBoardServer()
		}
		w.requestRepaint()
	}
}

// refreshGatesSoon reads the gates again in the background: a contract
// was just submitted or a reply just sent.
func (w *Workspace) refreshGatesSoon() {
	w.startBackground(w.workers.context(), func(ctx context.Context) { w.refreshGates(ctx) })
}

// architectureAcceptPending is independent of which decision is in front.
func (w *Workspace) architectureAcceptPending() bool {
	// The Accept is offered only for a revision that is stored and opens:
	// a pending project contract with its revision, the live Manual review,
	// or a saved review with a revision number. Nothing else names one.
	w.gates.mu.Lock()
	c := w.gates.contract
	w.gates.mu.Unlock()
	if c != nil && c.Revision > 0 {
		// Affirmative evidence only: the review built from exactly this
		// revision's contract is up. A stored revision is not enough (it
		// survives a restart, its review does not), nor is the absence of
		// a recorded failure (a first try may still be running). Until the
		// review is up From you names what is happening and the key that
		// opens it (pendingReviewWait).
		waiting, waits := w.pendingRevisionWaiting()
		return waits && w.pendingReviewReady(waiting)
	}
	// A Manual review the owner ordered with no contract behind it: only a
	// live, not-ended review session is evidence that it opens. A saved
	// review on disk alone (state.json survives a restart) is not.
	_, _, pending := w.manualArchitectureGate()
	return pending
}

// pendingRevisionWaiting is the stored contract revision that waits for the
// owner, whether or not its review is up: a pending contract with a revision,
// no architecture continuation running, not yet accepted by the owner. The
// Accept is offered for it only once its review is up; until then From you
// says why not (pendingReviewWait).
func (w *Workspace) pendingRevisionWaiting() (*gateContract, bool) {
	w.gates.mu.Lock()
	c := w.gates.contract
	w.gates.mu.Unlock()
	if c == nil || c.Revision <= 0 {
		return nil, false
	}
	if p := w.marshalPanel(); p != nil && p.run.ArchitectureProgress == marshal.ArchitectureContinuing {
		return nil, false
	}
	if status := w.archSnapshotNow().Status; status.OwnerAccepted && status.ProposedRevision() == c.Revision {
		return nil, false
	}
	return c, true
}

// architectureOwnerTurn reports whether an architecture waits for the owner,
// open or not: the owner's turn, not planning.
func (w *Workspace) architectureOwnerTurn() bool {
	if _, waits := w.pendingRevisionWaiting(); waits {
		return true
	}
	return w.architectureAcceptPending()
}

// pendingReviewReady reports whether the review of the pending contract c is
// up: a live review session built from exactly c's digest.
func (w *Workspace) pendingReviewReady(c *gateContract) bool {
	if c != nil && c.Digest != "" && w.attachedWindow() {
		return w.attached.review(c.Digest).Ready
	}
	return c != nil && c.Digest != "" && w.liveArchitectureReview(ownerGate{kind: decisionArchitecture, contractDigest: c.Digest}) != nil
}

// pendingReviewFailure is why the review of the pending contract c could not
// be prepared, in plain words, "" while it is up or no try of it has failed.
// A retry under way keeps the failure until it brings the review up
// (architecturePrepared clears it).
func (w *Workspace) pendingReviewFailure(c *gateContract) string {
	if c == nil || c.Digest == "" || w.pendingReviewReady(c) {
		return ""
	}
	if w.attachedWindow() {
		return w.attached.review(c.Digest).Failed
	}
	w.gates.mu.Lock()
	defer w.gates.mu.Unlock()
	if p := w.gates.prepare; p.digest == c.Digest {
		return p.failed
	}
	return ""
}

// pendingReviewWait is From you for a stored revision whose review is not up,
// "" when there is none or its review is up: why no Accept is offered (the
// preparation failed, is running, or never ran in this session, as after a
// restart) and the key that opens it. It never offers an Accept.
func (w *Workspace) pendingReviewWait(c *gateContract, now time.Time) string {
	if c == nil || c.Revision <= 0 || w.pendingReviewReady(c) {
		return ""
	}
	w.gates.mu.Lock()
	p := w.gates.prepare
	w.gates.mu.Unlock()
	if p.digest == c.Digest && c.Digest != "" {
		if p.failed != "" {
			return pendingReviewFailedLine(c.Revision, p.failed)
		}
		if p.running && now.Sub(p.at) >= 25*time.Second {
			// The same limit the card uses (architectureReviewState): a try
			// that died never reads as still running.
			return pendingReviewFailedLine(c.Revision, "the review server has not started after 25 seconds")
		}
		if p.running {
			return fmt.Sprintf("The review of architecture revision %d is being prepared (%s); press a on the Board once it is ready.", c.Revision, structureDraftClock(now.Sub(p.at)))
		}
	}
	return fmt.Sprintf("Architecture revision %d is stored but its review is not open. Press a on the Board to prepare and open it.", c.Revision)
}

// pendingReviewWaitTitle is the architecture card's title while the review of
// c is not up, "" when it is: the card offers no Accept until then.
func (w *Workspace) pendingReviewWaitTitle(c *gateContract) string {
	if c == nil || c.Revision <= 0 || w.pendingReviewReady(c) {
		return ""
	}
	if w.pendingReviewFailure(c) != "" {
		return fmt.Sprintf("Architecture rev %d · review unavailable", c.Revision)
	}
	return fmt.Sprintf("Architecture rev %d · review not open yet", c.Revision)
}

// pendingReviewFailedLine is From you for a stored revision whose review
// could not be prepared: the revision, why, and the key that tries again.
// No Accept is offered for it.
func pendingReviewFailedLine(revision int64, failed string) string {
	failed = strings.TrimSpace(failed)
	if failed != "" && !strings.HasSuffix(failed, ".") {
		failed += "."
	}
	return strings.TrimSpace(fmt.Sprintf("The review of architecture revision %d could not be prepared: %s Press a on the Board to try again.", revision, failed))
}

// proposedArchRevision is the architecture revision the owner is asked to
// Accept, the same number everywhere: the pending project contract's
// revision (the inbox line and the review page name it), else the
// contract revision the review shows, else the review's own counter.
func (w *Workspace) proposedArchRevision(status app.ArchitectureStatus) int64 {
	w.gates.mu.Lock()
	c := w.gates.contract
	w.gates.mu.Unlock()
	if c != nil && c.Revision > 0 {
		return c.Revision
	}
	return status.ProposedRevision()
}

// ownerGates is the gates waiting now for the run on the Board (p, nil
// when no run is open), including the pending Auto architecture after planning.
func (w *Workspace) ownerGates(p *MarshalPanel) []ownerGate {
	w.gates.mu.Lock()
	contract := w.gates.contract
	var deferred *deferredArchitecture
	if w.gates.deferredArch != nil && w.gates.deferredArch.offered {
		cp := *w.gates.deferredArch
		deferred = &cp
	}
	sent := w.gates.sent
	refused := w.gates.refusedArch
	w.gates.mu.Unlock()
	var out []ownerGate
	status := w.archSnapshotNow().Status
	answering := status.Answering
	if contract != nil && status.OwnerAccepted && status.ProposedRevision() == contract.Revision {
		contract = nil
	}
	// A deferred request only offers to open the review. Once the owner
	// has answered it, it must not replace the numbered card. A new
	// contract or a standalone Manual review has its own gate below.
	if status.Accepted || status.OwnerAccepted {
		deferred = nil
	}
	if p != nil && p.run.ArchitectureProgress == marshal.ArchitectureContinuing {
		contract, deferred = nil, nil
	}
	auto := editionExtreme && !w.manualModeSeen.Load()
	architectureNext := auto && w.planApprovalBeforeArchitecture(p)
	if c := contract; c != nil && !answering {
		g := ownerGate{
			key:            fmt.Sprintf("architecture:%s:%d:%s", c.ID, c.Revision, c.Digest),
			contractDigest: c.Digest,
			kind:           "architecture",
			title:          "waits for your Accept",
			summary:        firstLine(c.Purpose),
			reply:          "",
			details:        'y',
		}
		if auto {
			g.autoReview = true
			g.next = architectureNext
			g.title = fmt.Sprintf("Review and Accept revision %d", c.Revision)
		} else if w.pendingReviewFailure(c) != "" {
			// Its review could not be prepared: nothing to Accept yet.
			g.title = "review could not be prepared; press a to try again"
		} else if !w.pendingReviewReady(c) {
			// Its review is not up (being prepared, or not since a restart).
			g.title = "review not open yet; press a to open it"
		}
		if refused != "" && (refused == c.ID || refused == refusedArchKey(c.ID, c.Revision)) {
			g.warning = selfAcceptRefusedNote
		}
		out = append(out, g)
	} else if deferred != nil && !answering {
		g := ownerGate{
			next:    architectureNext,
			key:     "architecture:deferred",
			kind:    "architecture",
			title:   "ready to open in the browser",
			summary: firstLine(deferred.reason),
			reply:   "",
			details: 'y',
		}
		out = append(out, g)
	} else if key, summary, ok := w.manualArchitectureGate(); ok && !answering {
		// A Manual architecture the owner ordered stands alone: no project
		// contract is behind it, yet it waits for the same Accept. Its
		// gate has no contract digest, so the Accept takes the live review.
		out = append(out, ownerGate{key: key, kind: "architecture", title: "waits for your Accept", summary: summary, details: 'y'})
	}
	checkFix := p != nil && p.run.Pause != nil && p.run.Pause.Code == marshal.CodePlanCheckFix && p.run.PendingAmendment != nil
	if p != nil && !reworkDraft(p.run) && (amendmentAwaitsApproval(p) || (ownerPlanGate || checkFix) && planAwaitsApproval(p)) {
		b := p.Board
		title := "drafted plan waits for your approval"
		summary := fmt.Sprintf("%d task", b.Run.Total)
		if b.Run.Total != 1 {
			summary += "s"
		}
		if b.Run.Title != "" {
			summary = firstLine(b.Run.Title) + " · " + summary
		}
		g := ownerGate{key: "plan:" + b.Run.ID + ":" + b.PlanID, kind: "plan", title: title, summary: summary, reply: gateReplyPlan, details: '7'}
		if checkFix {
			g.key += fmt.Sprintf("/%d", p.run.PlanVersion)
			g.title = "plan check fix waits for your approval"
			g.summary = firstLine(p.run.Pause.DisplayReason())
		}
		g.limits, g.limitsLow, _ = w.planLimits(p)
		out = append(out, g)
	}
	for i := range out {
		if at, ok := sent[out[i].key]; ok && time.Since(at) < gateResend {
			out[i].sent = true
		}
	}
	return out
}

func amendmentAwaitsApproval(p *MarshalPanel) bool {
	return p != nil && p.run.State == marshal.Drafting && p.run.AmendmentPendingResume &&
		p.run.PendingAmendment != nil && p.run.Pause != nil && p.amendedPlan.PlanID == "" && !strings.HasPrefix(p.Note, "approving")
}

// planAwaitsApproval reports whether the run's drafted plan waits for the
// owner: drafting with planned tasks, not already being approved and not
// a major amendment, which /marshal amend approve decides.
func planAwaitsApproval(p *MarshalPanel) bool {
	b := p.Board
	if p.run.Pause != nil && p.run.Pause.Code == marshal.CodePlanCheckFix && p.amendedPlan.PlanID != "" {
		return false
	}
	if p.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual || b.Run.State != marshal.Drafting || b.Run.Total == 0 {
		return false
	}
	note := strings.ToLower(p.Note)
	return !strings.HasPrefix(note, "approving") && !strings.Contains(note, "amendment") && !strings.HasPrefix(note, "planning failed") && !strings.HasPrefix(note, "drafting")
}

// waiting is the gates the owner has not answered yet.
func waitingGates(gates []ownerGate) int {
	n := 0
	for _, g := range gates {
		if !g.sent && !g.next {
			n++
		}
	}
	return n
}

// gateArmed is the gate whose reply waits for Enter, "" for none.
func (w *Workspace) gateArmed() string {
	w.gates.mu.Lock()
	defer w.gates.mu.Unlock()
	return w.gates.armed
}

// armGate arms a gate's reply: the inbox shows what Enter will send.
func (w *Workspace) armGate(g ownerGate) {
	if g.sent {
		w.memoryAnswer("Already sent “"+g.reply+"” to the Marshal; the Board shows the "+g.kind+" once it acts.", false)
		return
	}
	w.gates.mu.Lock()
	w.gates.armed = g.key
	w.gates.mu.Unlock()
}

// disarmGate cancels an armed reply.
func (w *Workspace) disarmGate() {
	w.gates.mu.Lock()
	w.gates.armed = ""
	w.gates.mu.Unlock()
}

// sendGate sends the armed gate's reply to the Marshal chat. It is the
// only place a gate acts, and only after the arm and the confirm.
func (w *Workspace) sendGate(ctx context.Context, g ownerGate) {
	w.disarmGate()
	if w.sayPane() == "" && !w.nativeChatShown() {
		w.setOutput("No Marshal chat is open, so “"+g.reply+"” was not sent; /marshal chat starts one.", true)
		return
	}
	w.gates.mu.Lock()
	if w.gates.sent == nil {
		w.gates.sent = map[string]time.Time{}
	}
	w.gates.sent[g.key] = time.Now()
	w.gates.mu.Unlock()
	w.sayToMarshal(ctx, g.reply)
	w.memoryAnswer("Sent “"+g.reply+"” to the Marshal as your reply; Activity shows when it reaches the chat.", false)
	w.refreshGatesSoon()
}

// clickGate is a click on a gate's button: the reply button arms the
// reply and a second click on it sends, as Enter does; the details button
// opens what the gate is about.
func (w *Workspace) clickGate(key string, action rune) {
	w.mu.RLock()
	p := w.state.Marshal
	w.mu.RUnlock()
	for _, g := range w.ownerGates(p) {
		if g.key != key {
			continue
		}
		switch action {
		case 'y':
			if g.kind == "architecture" {
				w.openArchitectureGate(g)
			} else if w.gateArmed() == key {
				w.sendGate(w.workers.context(), g)
			} else {
				w.armGate(g)
			}
		case 'n':
			w.disarmGate()
		default:
			w.disarmGate()
			if !w.switchBodyView(KeyEvent{Type: KeyRune, Rune: g.details}) {
				w.setOutput("That view has nothing to read in this session.", true)
			}
		}
		return
	}
}

// manualArchitectureGate is the gate of the standalone Manual review that is
// open and not yet accepted: its key is bound to that review session, so a
// new review is a new gate, and the gate goes once it is accepted or closes.
func (w *Workspace) manualArchitectureGate() (key, summary string, ok bool) {
	if w.attachedWindow() {
		r := w.attached.now().Review
		return r.OrderedKey, r.Ordered, r.OrderedKey != ""
	}
	// The session is read, never made: making it restores owner holds.
	w.mu.RLock()
	m := w.marshal
	w.mu.RUnlock()
	if m == nil {
		return "", "", false
	}
	m.mu.Lock()
	s, live, goal := m.manualArchitecture, m.architecture, m.manualArchitectureGoal
	m.mu.Unlock()
	if s == nil || s != live || s.ReadOnly || s.SourceContractDigest != "" {
		return "", "", false
	}
	select {
	case <-s.Done:
		return "", "", false
	default:
	}
	summary = firstLine(goal.OriginalRequest)
	if summary == "" {
		summary = "the architecture you ordered"
	}
	return fmt.Sprintf("architecture:manual:%s:%d:%p", goal.ID, goal.Revision, s), summary, true
}

// Auto assesses the plan before asking for delivery architecture. While the
// plan is forming or an approval is queued, the architecture is the next ask.
func (w *Workspace) planApprovalBeforeArchitecture(p *MarshalPanel) bool {
	for _, item := range w.boardInbox() {
		if isPlanApproval(item) {
			return true
		}
	}
	if p != nil && p.Note == assessingPlanApproval {
		return true
	}
	// The permission pump may not have put a freshly queued request in
	// the inbox yet. Keep waiting through that handoff and its decision.
	w.permissions.mu.Lock()
	for key, proposal := range w.permissions.runProposals {
		if w.permissions.outstanding[key] && (proposal.action == "approve" || proposal.action == "amend-approve") {
			w.permissions.mu.Unlock()
			return true
		}
	}
	w.permissions.mu.Unlock()
	// A confirmed goal can outlive the turn drafting its plan. Once the
	// pending contract is bound to a launch, only an actual plan decision
	// or assessment above can take precedence over its review.
	w.gates.mu.Lock()
	bound := w.gates.contract != nil && w.gates.contract.Launch != ""
	w.gates.mu.Unlock()
	if bound || p != nil && p.State != marshal.Closed && (p.State != marshal.Drafting || p.run.PlanID != "") {
		return false
	}
	w.mu.RLock()
	goal := w.state.Goal
	w.mu.RUnlock()
	_, active := w.activeGoalNow(true, goal)
	return active && goal.Confirmation.Settled()
}

func isPlanApproval(item boardmodel.InboxItem) bool {
	r := item.Request
	return r.Kind == "marshal-command" && (r.Object == "/marshal approve" || r.Object == "/marshal amend approve")
}

// planApprovalFirst keeps the relative order of the other inbox items.
func planApprovalFirst(items []boardmodel.InboxItem, gates []ownerGate) []boardmodel.InboxItem {
	for _, gate := range gates {
		if !gate.next {
			continue
		}
		for i, item := range items {
			if isPlanApproval(item) {
				if i == 0 {
					return items
				}
				out := append([]boardmodel.InboxItem{item}, items[:i]...)
				return append(out, items[i+1:]...)
			}
		}
		break
	}
	return items
}

// errRunClosedUndelivered resolves an architecture request whose run the
// owner closed without delivering.
var errRunClosedUndelivered = errors.New("the run was closed without delivering")

// retireArchitectureAsks drops, at an undelivered close, every Accept the
// closed run held in memory: the held or offered "open the architecture"
// request (resolved as rejected in the store) and the gates built from it,
// so o, the Inbox, From you and the Web hold nothing of it.
func (w *Workspace) retireArchitectureAsks() {
	for _, id := range w.clearDeferredArchitecture() {
		w.resolveArchitectureProposal(id, errRunClosedUndelivered)
	}
	// The contract last read is the withdrawn one; the next read (the
	// refresh the close starts) finds none or the next goal's.
	w.gates.mu.Lock()
	w.gates.contract = nil
	w.gates.mu.Unlock()
	w.requestRepaint()
}
