package tui

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// The decision card: what the owner must decide before the run can move,
// over a dimmed Board. It is read from
// the same canonical waits the inbox shows (board_gates.go, permissions.go):
// the architecture waiting for the owner's Accept, a drafted plan waiting
// for approval where the edition asks the owner, or a pending decision in
// the inbox. Its keys run the operations those entries already run
// (boardv2_cards_keys.go).

// Decision kinds.
const (
	decisionArchitecture = "architecture"
	decisionPlan         = "plan"
	decisionInbox        = "inbox"
	decisionDelivery     = "delivery"
	settingRaiseChoice   = "setting-raise.decide"
	fromYouChoice        = "from-you.decide"
	showDeliveryChoice   = "delivery.show"
	decisionTaskApproval = "task-approval"
	// decisionCrash is the one-time question about automatic crash reports.
	decisionCrash = "crash"
)

// crashCardPrefix starts the key of the crash report question's card; the
// rest is the failure id the question is about.
const crashCardPrefix = "crash:"

const reducedPlanTitle = "Approve the plan with reduced review?"

// planChangeTitle is the owner card for a major amendment of an approved plan.
const planChangeTitle = "Approve a change to the plan?"

// v2Decision is the decision card and what its keys act on.
type v2Decision struct {
	kind string
	key  string
	card vm.Decision
	gate ownerGate
	// link is the card's one-use Board link, "" when unavailable.
	link         string
	feedback     architecturereview.RequestControl
	reviewFailed bool
	settingRaise bool
	readOnce     bool
	request      permission.Request
	taskApproval *taskApprovalCard
	requirements *reqCard
	// deliveryDeferred marks a set-aside delivery or plan approval card that
	// waits behind every active card; its one action brings it back.
	deliveryDeferred bool
	// listed marks the old worker records card with its list open.
	listed bool
	// limit is the question a worker-limit card shows.
	limit *limitQuestion
}

// v2Getenv is the environment the display check reads; tests replace it.
var v2Getenv = os.Getenv

// v2GOOS is the platform the display check reads; tests replace it.
var v2GOOS = runtime.GOOS

func remoteBoardSession() bool {
	return v2Getenv("SSH_CONNECTION") != "" || v2Getenv("SSH_TTY") != "" || v2Getenv("SSH_CLIENT") != ""
}

// A browser or clipboard on an SSH host may belong to another desktop.
func headlessDisplay() bool {
	if remoteBoardSession() {
		return true
	}
	switch v2GOOS {
	case "darwin", "windows", "ios", "android":
		return false
	}
	return strings.TrimSpace(v2Getenv("DISPLAY")) == "" && strings.TrimSpace(v2Getenv("WAYLAND_DISPLAY")) == ""
}

// browserOpenFailed reports whether the last try to open the architecture
// in a browser failed: the footer still says so, or the newest Activity
// line about opening it says it could not.
func (w *Workspace) browserOpenFailed() bool {
	w.mu.RLock()
	answer := w.answer
	w.mu.RUnlock()
	if answer == architectureNoBrowser || answer == architectureKeptClosed {
		return true
	}
	for _, n := range w.noteList() {
		switch {
		case strings.HasPrefix(n.Text, "Architecture view: your browser could not be opened"),
			strings.HasPrefix(n.Text, "Architecture view is ready; MARSHAL_WEB_OPEN=0"):
			return true
		case strings.HasPrefix(n.Text, "Architecture view opened in your browser"):
			return false
		}
	}
	return false
}

func (w *Workspace) architectureNoDisplay() bool {
	return headlessDisplay() || browserKeptClosed() || v2Getenv("SSH_CONNECTION") != "" || w.browserOpenFailed()
}

// selfApprovalLine says when the Marshal tried to accept gate g for the
// owner and that it was refused; "" when it did not.
func (w *Workspace) selfApprovalLine(g ownerGate, now time.Time) string {
	if g.warning == "" {
		return ""
	}
	var at time.Time
	for _, n := range w.noteList() {
		if n.Text == selfAcceptRefusedNote {
			at = n.At
			break
		}
	}
	s := w.v2CardState()
	s.mu.Lock()
	if s.refusedSeen == nil {
		s.refusedSeen = map[string]time.Time{}
	}
	if at.IsZero() {
		// The Activity line rolled off: the first frame that saw the
		// refusal stands in for it.
		at = s.refusedSeen[g.key]
		if at.IsZero() {
			at = now
		}
	}
	s.refusedSeen[g.key] = at
	s.mu.Unlock()
	return "The Marshal tried to accept this for you at " + at.In(now.Location()).Format("15:04") + ". Refused: only you can accept."
}

// v2DecisionNow rechecks the current decision before handling an action.
func (w *Workspace) v2DecisionNow(now time.Time) (v2Decision, bool) {
	p := w.workFlowPanel(w.GetUIState())
	inbox, _ := w.runBoardInbox(p, now)
	return w.v2DecisionFrom(now, p, inbox, w.ownerGates(p), w.preferredDecision(), false)
}

// v2HomeDecisionNow rechecks the decision without the terminal Inbox selection.
func (w *Workspace) v2HomeDecisionNow(now time.Time) (v2Decision, bool) {
	in := w.flowInputs()
	d, ok := w.v2DecisionFrom(now, in.panel, in.v.board.Inbox, in.v.gates, "", in.architectureBlocks())
	if !ok {
		return v2Decision{}, false
	}
	b := vm.Board{Decision: &d.card}
	if paused, ok := w.v2PauseFrom(now, in.panel, in.v); ok {
		b.Paused = &paused.card
	}
	return d, selectFromYou(in, &b).card
}

func coveredByPlanCard(item boardmodel.InboxItem) bool {
	r := item.Request
	return r.Kind == "marshal-command" && r.Object == "/marshal approve" && !r.OwnerConfirmation
}

// v2DecisionFrom selects a card using the frame's captured gates and inbox.
// Esc dismisses a decision while that revision waits.
func (w *Workspace) v2DecisionFrom(now time.Time, p *MarshalPanel, inbox []boardmodel.InboxItem, gates []ownerGate, preferred string, architectureBlocks bool) (v2Decision, bool) {
	found, preferred := w.v2Candidates(w.v2OwnerCards(), now, p, inbox, gates, preferred)
	return w.selectV2Decision(found, p, preferred, architectureBlocks)
}

func (w *Workspace) v2Candidates(found []v2Decision, now time.Time, p *MarshalPanel, inbox []boardmodel.InboxItem, gates []ownerGate, preferred string) ([]v2Decision, string) {
	if _, paused := w.v2PauseNow(now); !paused && !w.followsHost() {
		// First of its rank: it is about what the owner has just started.
		found = append(adapterDecisions(), found...)
	}
	if d, ok := providerHomeDecision(w.providerHomeState()); ok {
		found = append([]v2Decision{d}, found...)
	}
	// Not held back by a pause: a used-up account is often what paused the run.
	if d, ok := w.codexAccountDecision(now); ok {
		found = append(found, d)
	}
	resumeLimitWaits(w, p, now)
	found = append(found, workerLimitDecisions(p, now)...)
	chatAsked := w.boardChatAsked()
	for _, g := range gates {
		switch g.kind {
		case decisionArchitecture:
			if (g.next || g.sent) && g.key != preferred {
				continue
			}
			found = append(found, w.architectureDecision(g, now))
		case decisionPlan:
			found = append(found, w.planDecision(g, p))
		}
	}
	planCard := slices.ContainsFunc(found, func(d v2Decision) bool { return d.kind == decisionPlan })
	inboxApprovals := make(map[string]bool)
	for _, item := range planApprovalFirst(inbox, gates) {
		if planCard && coveredByPlanCard(item) {
			// The plan card is this approval: its answer decides the
			// Marshal's request when one waits, so no second row asks it.
			// An owner confirmation of reduced guarantees stays its own card.
			continue
		}
		d := inboxDecision(item)
		if id, ok := strings.CutPrefix(item.Request.Object, "/marshal approve-task "); p != nil && item.Request.RunID == p.RunID && item.Request.Kind == "marshal-command" && ok {
			// Prefer the existing request when both sources describe the
			// same approval, so its proposal source checks still run.
			inboxApprovals[id] = true
			for _, approval := range p.approvals {
				if approval.ApprovalID == id {
					d.card.Title = "Approve task · " + cleanBoard(approval.TaskID)
					for _, task := range p.run.Tasks {
						if task.PlanTaskID == approval.TaskID {
							d.card.Title = joinDot(d.card.Title, app.RedactApprovalText(task.Title))
							break
						}
					}
					break
				}
			}
		}
		if preferred == "inbox:"+item.Canonical {
			preferred = d.key
		}
		found = append(found, d)
	}
	if p != nil {
		for _, approval := range p.approvals {
			if inboxApprovals[approval.ApprovalID] || approval.Authority != "owner" || approval.Status != execution.ApprovalRequested ||
				approval.DecisionDigest == "" || (approval.ExpiresAt != nil && !now.Before(*approval.ExpiresAt)) {
				continue
			}
			for _, task := range p.run.Tasks {
				if task.PlanTaskID == approval.TaskID {
					found = append(found, taskApprovalDecision(p.RunID, approval, task.Title, app.TaskCommandDigest(task)))
					break
				}
			}
		}
	}
	if w.followsHost() {
		return w.withHostCards(found), preferred
	}
	if _, paused := w.v2PauseNow(now); !paused {
		found = append(found, w.stateCardsNow(now, p)...)
	}
	if id := w.crashAskNow(); id != "" && !chatAsked {
		// The one-time crash report question comes last, and never over a
		// chat question or a paused run.
		if _, paused := w.v2PauseNow(now); !paused {
			found = append(found, crashDecision(id))
		}
	}
	if !chatAsked && oldWorkersMayAsk(p) {
		if d, ok := w.oldWorkersNow(); ok {
			if _, paused := w.v2PauseNow(now); !paused {
				found = append(found, d)
			}
		}
		// The least urgent question of all comes last.
		if d, ok := w.importedMemoriesNow(); ok {
			if _, paused := w.v2PauseNow(now); !paused {
				found = append(found, d)
			}
		}
	}
	return found, preferred
}

func (w *Workspace) selectV2Decision(found []v2Decision, p *MarshalPanel, preferred string, architectureBlocks bool) (v2Decision, bool) {
	s := w.v2CardState()
	s.mu.Lock()
	defer s.mu.Unlock()
	// A put-off decision that no longer waits is forgotten, so the same
	// key waiting again later shows again.
	open := map[string]bool{}
	for _, d := range found {
		open[d.key] = true
	}
	for k := range s.dismissed {
		if !open[k] {
			delete(s.dismissed, k)
		}
	}
	for i := range found {
		d := &found[i]
		if d.kind != decisionRequirements || p == nil || p.amendedPlan.PlanID != "" || !app.CanUseAmendedPlan(p.run) {
			continue
		}
		if stop, ok := w.stopVisual(p).stopNotice(); ok && stop.action == marshal.PauseUsePlan {
			d.card.Resume = true
			d.card.Summary = cleanBoard(p.run.Pause.DisplayReason())
			d.card.Binding = p.RunID + "/" + p.run.Pause.NoticeID + "/" + d.card.Summary
		}
	}
	// The decision the owner chose (o on its row) is the card while it waits.
	if preferred != "" {
		for _, d := range found {
			if d.key == preferred {
				return d, true
			}
		}
		return v2Decision{}, false
	}
	best, bestRank := v2Decision{}, fromYouIdle
	for _, d := range found {
		rank := d.urgency(architectureBlocks)
		if (!s.dismissed[d.key] || d.card.Resume) && rank < bestRank {
			best, bestRank = d, rank
		}
	}
	if bestRank < fromYouIdle {
		return best, true
	}
	// A deferred delivery or plan approval waits behind every active card.
	// Home can restore its actions without deciding anything.
	for _, d := range found {
		switch d.kind {
		case decisionDelivery:
			d.deliveryDeferred = true
			d.card.Actions = []vm.Key{{Key: "⏎/y", Label: "Show delivery actions"}}
			return d, true
		case decisionPlan:
			d.deliveryDeferred = true
			d.card.Actions = []vm.Key{{Key: "⏎/y", Label: "Show plan approval"}}
			return d, true
		}
	}
	return v2Decision{}, false
}

// dismissV2Card puts the decision key off ("later") while it waits.
func (w *Workspace) dismissV2Card(key string) {
	s := w.v2CardState()
	s.mu.Lock()
	if s.dismissed == nil {
		s.dismissed = map[string]bool{}
	}
	s.dismissed[key] = true
	s.mu.Unlock()
	w.requestRepaint()
}

const autoArchitectureReviewLine = "Follow the Board link to Architecture to review and accept the revision."

const architectureAcceptAuto = architecturereview.AcceptNextAuto

const architectureAcceptManual = architecturereview.AcceptNextManual

const architectureAcceptNextLabel = "After Accept"

// architectureDecision is the "Accept architecture" card for gate g.
func (w *Workspace) architectureDecision(g ownerGate, now time.Time) v2Decision {
	d := v2Decision{kind: decisionArchitecture, key: g.key, gate: g}
	c := vm.Decision{Kind: decisionArchitecture, Title: "Accept architecture"}
	w.gates.mu.Lock()
	contract := w.gates.contract
	w.gates.mu.Unlock()
	if contract != nil && contract.Revision > 0 {
		c.Title += fmt.Sprintf(" · rev %d", contract.Revision)
	}
	if contract != nil {
		if sk := w.cachedSketch(g.key); sk != nil {
			parts := []string{count(sk.Parts, "part", "parts"), count(sk.Links, "link", "links")}
			if cov := coversText(sk.Covers); cov != "" {
				parts = append(parts, "covers "+cov)
			}
			c.Summary = strings.Join(parts, " · ")
			if sk.First {
				c.ChangedNote = "The first map of this project"
			} else if sk.Changed > 0 {
				c.ChangedNote = count(sk.Changed, "part", "parts") + " changed by this goal (dashed)"
			}
			c.Nodes = append([]vm.Node(nil), sk.Nodes...)
		}
	}
	if c.Summary == "" {
		c.Summary = g.summary
	}
	c.NoDisplay = w.architectureNoDisplay()
	d.link = w.architectureCardLink(g)
	// The views expose availability only. Never render the credential.
	c.Link = d.link
	c.SelfApproval = w.selfApprovalLine(g, now)
	if g.autoReview {
		c.Title = g.title
		c.Lines = []vm.CardLine{{Text: autoArchitectureReviewLine, Tone: vm.ToneMuted}}
	}
	if editionExtreme {
		w.mu.RLock()
		branch := w.boardSettings.deliveryBranch
		w.mu.RUnlock()
		line := fmt.Sprintf(architectureAcceptAuto, firstSet(cleanBoard(branch), "your branch"))
		if p := w.marshalPanel(); p != nil && p.run.State != marshal.Closed && len(p.run.Tasks) > 0 &&
			!slices.ContainsFunc(p.run.Tasks, func(t marshal.Task) bool { return t.State != marshal.Merged && !marshal.TaskDropped(p.run, t) }) {
			line = fmt.Sprintf("The work is built. After your Accept, delivery to %s still waits for your Deliver.", firstSet(cleanBoard(branch), "your branch"))
		}
		if w.manualModeSeen.Load() {
			line = architectureAcceptManual
		}
		c.Lines = append(c.Lines, vm.CardLine{Label: architectureAcceptNextLabel, Text: line, Tone: vm.ToneMuted})
	}
	if contract != nil && contract.Digest == g.contractDigest && !g.autoReview {
		if title := w.pendingReviewWaitTitle(contract); title != "" {
			// The revision's review is not up: the card offers no Accept
			// for it until a try brings the review up.
			c.Title = title
		}
	}
	if reason := w.architectureReviewState(g).failed; reason != "" {
		d.reviewFailed = true
		c.Lines = append(c.Lines, vm.CardLine{Label: "Review unavailable", Text: reason})
	}
	session := w.liveArchitectureReview(g)
	d.feedback = session.RequestControl()
	if req := d.feedback; req.ID != "" {
		words := architecturereview.RequestUIStrings(req.Language)
		status := words["waiting"]
		switch req.Status {
		case "failed":
			status = words["request_failed"]
		case "needs_clarification":
			status = words["request_clarification"]
		case "not_answered":
			status = words["request_not_answered"]
		case "withdrawn":
			status = words["withdrawn"]
		}
		c.Lines = append(c.Lines, vm.CardLine{Text: status, Note: cleanBoard(firstLine(req.Text))})
	}
	// The one terminal action is the o link. Accepting, commenting, retrying
	// and withdrawing a request are on the Web Board's Architecture page; the
	// card stays bound to the revision it shows (decisionRevision).
	if g.autoReview {
		c.Actions = append(c.Actions, vm.Key{Key: "o", Label: "open Architecture in the Web Board"})
	} else {
		c.Actions = append(c.Actions, vm.Key{Key: "o", Label: "open in browser"})
	}
	d.card = c
	return d
}

// planNote is the line every plan card carries: the approval is for the plan
// as shown.
const planNote = "Approving binds this exact plan revision; if the plan changes first, nothing is approved."

// planDecision is the plan approval card for the plan gate g (governed
// edition only). It is one of the From-you cards: Enter or y approves the
// exact plan revision it shows (decidePlanFromYou), n sets it aside. The
// typed alias is /marshal approve.
func (w *Workspace) planDecision(g ownerGate, p *MarshalPanel) v2Decision {
	c := vm.Decision{Kind: decisionPlan, UncountedGate: g.sent || g.next, Title: "Approve plan", Summary: g.summary, ChangedNote: joinDot(g.limits, planNote)}
	c.Actions = fromYouActions("Approve the plan", "Not now")
	if p != nil {
		c.Plan = planPreviewOf(p.run)
		if amendmentAwaitsApproval(p) {
			c.Resume = true
			c.Title = fmt.Sprintf("Approve amended plan (rev %d)", p.run.PlanVersion)
			if p.run.Pause.Code == marshal.CodePlanCheckFix {
				c.Title = fmt.Sprintf("Approve plan check fix (rev %d)", p.run.PlanVersion)
			}
			c.Summary = cleanBoard(p.run.Pause.DisplayReason())
			c.Binding = p.RunID + "/" + p.run.Pause.NoticeID + "/" + c.Summary
			c.ChangedNote = "The run continues with the reviewed amendment. Merged work stays on this run."
			c.Actions = []vm.Key{{Key: "⏎/y", Label: fmt.Sprintf("Approve revision %d and resume in one step", p.run.PlanVersion)}}
		} else if pause := p.run.Pause; pause != nil && pause.Code == marshal.CodePlanCheckFix {
			c.Title = "Approve plan check fix"
			c.Summary = firstLine(pause.DisplayReason())
		}
	}
	return v2Decision{kind: decisionPlan, key: g.key, gate: g, card: c}
}

// crashDecision is the one-time crash report question as a From-you card.
// Nothing is sent until the owner answers; either answer is kept for good.
func crashDecision(id string) v2Decision {
	c := vm.Decision{
		Kind:        decisionCrash,
		Title:       "Send crash reports?",
		Summary:     "Crash " + cleanBoard(id) + " was recorded on this machine.",
		ChangedNote: "Nothing is sent until you answer. Your answer is kept; change it in /marshal settings.",
	}
	c.Actions = fromYouActions("Always send", "Never send")
	return v2Decision{kind: decisionCrash, key: crashCardPrefix + id, card: c}
}

// preferredDecision is the decision the owner chose on its Inbox row ("" when
// none).
func (w *Workspace) preferredDecision() string {
	s := w.v2CardState()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.preferred
}

// v2PlanArmed is the plan decision whose Enter waits for a second Enter.
func (w *Workspace) v2PlanArmed() string {
	s := w.v2CardState()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.planArmed
}

type taskApprovalCard struct {
	id, run, task, attempt, digest string
}

func taskApprovalDecision(run string, approval app.ApprovalNoticeView, title, attempt string) v2Decision {
	binding := &taskApprovalCard{approval.ApprovalID, run, approval.TaskID, attempt, approval.DecisionDigest}
	c := vm.Decision{
		Kind: decisionTaskApproval, Title: "Approve task · " + approval.TaskID + " " + cleanBoard(title),
		Summary: cleanBoard(strings.TrimSpace(approval.OperationType + " " + approval.TargetResource)),
	}
	if c.Summary == "" {
		c.Summary = "This task is waiting for your approval."
	}
	c.Actions = fromYouActions("Approve", "Decline")
	return v2Decision{
		kind: c.Kind, key: fmt.Sprintf("task-approval:%x", sha256.Sum256([]byte(fmt.Sprintf("%q", *binding)))),
		card: c, taskApproval: binding,
	}
}

func fromYouActions(yes, no string) []vm.Key {
	return []vm.Key{{Key: "⏎/y", Label: yes}, {Key: "n", Label: no}}
}

func isFromYouChoice(id string) bool {
	return id == fromYouChoice || id == settingRaiseChoice || id == showDeliveryChoice
}

func fromYouCard(d *vm.Decision) bool {
	return d != nil && len(d.Choices) > 0 && isFromYouChoice(d.Choices[0].ID)
}

func (d v2Decision) fromYou() bool {
	return len(d.card.Actions) > 0 && d.card.Actions[0].Key == "⏎/y" &&
		(d.kind == decisionInbox || d.kind == decisionDelivery || d.kind == decisionTaskApproval || d.kind == decisionPlan || d.kind == decisionCrash || d.kind == decisionProviderHomes || d.kind == decisionCodexAccount || d.kind == decisionImportedMemories)
}

// Hash the complete displayed request. A canonical inbox label can be shared
// by different revisions of the same task gate.
func permissionCardKey(r permission.Request) string {
	raw, _ := json.Marshal(r)
	return fmt.Sprintf("inbox:request:%x", sha256.Sum256(raw))
}

func inboxDecision(it boardmodel.InboxItem) v2Decision {
	r := it.Request
	d := v2Decision{kind: decisionInbox, key: permissionCardKey(r), request: r}
	c := vm.Decision{Kind: decisionInbox, MemoryRequest: it.Kind == boardmodel.InboxMemory}
	switch {
	case r.ReadOncePath != "":
		d.readOnce = true
		c.Title = "Allow credential read?"
		c.Summary = cleanBoard(r.Object)
		if r.ReadOncePath != r.Object {
			c.Summary += " → " + cleanBoard(r.ReadOncePath)
		}
		c.ChangedNote = "Timeout denies this read."
		c.Actions = fromYouActions("Allow once", "Deny")
	case r.IsSettingRaise():
		c.Title, c.Summary = cleanBoard(r.Reason), cleanBoard(r.Scope)
		c.Actions = fromYouActions("Allow", "Keep")
		d.settingRaise = true
	case it.OwnerDelivery():
		d.kind, c.Kind = decisionDelivery, decisionDelivery
		c.Title = "Deliver to " + cleanBoard(r.Object)
		c.Summary = cleanBoard(r.Scope)
		c.ChangedNote = cleanBoard(r.Reason) + "  •  Current branch tip " + cleanBoard(r.Detail)
		c.Actions = fromYouActions("Deliver", "Not now")
	case r.IsRunResume():
		c.Title, c.Summary = "Continue the run?", cleanBoard(joinDot(r.Scope, r.Reason))
		c.Actions = fromYouActions("Continue the run", "Not now")
	case it.PlanReviewChoice():
		c.Title = reducedPlanTitle
		if r.PlanChange {
			c.Title = planChangeTitle
		}
		c.Summary = cleanBoard(strings.TrimSpace(r.Scope + " " + r.Reason))
		c.Actions = fromYouActions("Approve", "Decline")
	default:
		c.Title = "Allow " + strings.TrimSpace(cleanBoard(r.Kind+" "+r.Object)) + "?"
		if r.Kind == app.MarshalToolPermissionKind {
			c.Title = "Allow " + strings.TrimSpace(cleanBoard(r.Object)) + "?" // the kind is Marshal's own word
		}
		if id, ok := strings.CutPrefix(r.Object, "/marshal approve-task "); r.Kind == "marshal-command" && ok && id != "" {
			c.Title = "Approve task"
			c.Actions = fromYouActions("Approve", "Decline")
		} else {
			c.Actions = fromYouActions("Allow", "Deny")
		}
		if r.Kind == "credential" || r.Kind == "credential-bound" {
			c.Title = "Allow use of your " + cleanBoard(r.Object) + " sign-in?"
			if r.Kind == "credential" {
				r.Scope = "This project, until revoked."
			}
		}
		c.Summary = cleanBoard(joinDot(r.Scope, r.Reason))
		if c.Summary == "" {
			c.Summary = "Permission requested by " + cleanBoard(r.Who) + "."
		}
		if r.Kind == "network" {
			c.ChangedNote = "Network access for this worker run only."
		}
		if r.Kind != "marshal-command" && r.TaskID != "" {
			c.ChangedNote = joinDot(c.ChangedNote, "Task "+cleanBoard(r.TaskID))
		}
		// Keep the existing typed confirmation for unidentified gates and
		// project contract decisions, which have their own review surface.
		if it.Gate == boardmodel.GateTyped && r.Kind != "marshal-command" {
			c.Actions = []vm.Key{{Key: "a", Label: "allow"}, {Key: "d", Label: "deny"}, {Key: "⏎", Label: "details"}}
		}
	}
	c.Title = app.RedactApprovalText(c.Title)
	c.Summary = app.RedactApprovalText(c.Summary)
	c.ChangedNote = app.RedactApprovalText(c.ChangedNote)
	d.card = c
	return d
}
