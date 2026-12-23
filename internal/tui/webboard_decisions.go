package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
	"github.com/Zen1th53/marshal/internal/webboard"
)

const acceptWithoutDiagramChoice = "architecture.accept-without-diagram"

// Typed decisions from the Web Board. Every decision card names its actions
// by typed id (decisionChoices) and carries a bound revision
// (decisionRevision). The page sends a choice with the revision it showed;
// webDecide checks the choice and the revision against the card the Board
// shows now and runs the same handler the terminal key or click reaches.
//
//	change.apply|keep|release   the change card's own click actions
//	requirements.confirm        confirm all lines (refused while blanks remain)
//	requirements.edit           the owner's edit of one line, as the owner's
//	                            chat words; it moves the card's revision
//	from-you.decide             the plan approval, the crash report question and
//	                            the other From-you cards; the plan approval is
//	                            bound to the exact plan revision shown
//	inbox.inspect              the exact request, read-only
//	inbox.decide, inbox.return  the inbox's own confirmation, on the request
//	                            the card names, with the typed id of a hard
//	                            gate and a return's reason
//	old-workers.remove|keep|list what to do with the records of ended workers
//	worker-limit.move|wait|stop what a Manual step without limit does
//	card.choose                 an ask, guard or "what next?" choice
//	architecture.open           prepare the review for the Architecture section

// decisionRevision is the bound revision of d: its key, and for the
// requirements card the count of edits sent from it.
func (w *Workspace) decisionRevision(d v2Decision) string {
	if d.deliveryDeferred {
		return d.key + ":deferred"
	}
	if d.listed {
		return d.key + ":list"
	}
	if d.kind == decisionRequirements {
		if c := d.requirements; c != nil {
			return d.key + ":" + strconv.Itoa(c.edits) + ":" + d.card.Binding
		}
	}
	if d.kind == decisionPlan && d.card.Plan != nil {
		return d.key + ":" + d.card.Plan.Digest + ":" + d.card.Binding
	}
	if d.kind == decisionArchitecture && d.feedback.ID != "" {
		return d.key + ":" + d.feedback.ID
	}
	return d.key
}

// decisionChoices is every action of d by typed id. A key with no Web
// meaning (copy a link, quit) is left out.
func decisionChoices(d v2Decision) []vm.Choice {
	if d.deliveryDeferred {
		return []vm.Choice{{ID: showDeliveryChoice, Key: d.card.Actions[0].Key, Label: d.card.Actions[0].Label}}
	}
	if d.fromYou() {
		id := fromYouChoice
		deny := "deny"
		if d.settingRaise {
			id, deny = settingRaiseChoice, "keep"
		} else if d.kind == decisionDelivery {
			deny = "defer"
		}
		choices := []vm.Choice{{ID: id, Value: "allow", Key: d.card.Actions[0].Key, Label: d.card.Actions[0].Label}}
		if len(d.card.Actions) > 1 {
			choices = append(choices, vm.Choice{ID: id, Value: deny, Key: d.card.Actions[1].Key, Label: d.card.Actions[1].Label})
		}
		if d.request.Kind == app.MarshalToolPermissionKind {
			choices = append(choices, vm.Choice{ID: "inbox.return", Key: "r", Label: "Deny with a reason"})
		}
		return choices
	}
	out := []vm.Choice{}
	for i, k := range d.card.Actions {
		ref := ""
		if i < len(d.card.Refs) {
			ref = d.card.Refs[i]
		}
		c := vm.Choice{Key: k.Key, Label: k.Label}
		switch d.kind {
		case decisionChange:
			c.ID = "change." + strings.TrimPrefix(ref, decisionChange+":")
		case decisionRequirements:
			switch ref {
			case "requirements:enter":
				c.ID = "requirements.confirm"
			case "requirements:edit":
				c.ID = "requirements.edit"
			}
		case decisionAsk, decisionGuard, decisionNext:
			if ref == "next:d" {
				c.ID, c.Label, c.Local = "next.details", "view work", true
			} else if ref != "" && ref != "next:q" {
				c.ID, c.Value = "card.choose", ref
			}
		case decisionOldWorkers:
			c.ID = oldWorkersChoice(k.Key)
		case decisionLimitLow, decisionFinished, decisionAdapter:
			c.ID, c.Value = stateChoice(ref)
		case decisionWorkerLimit:
			c.ID = workerLimitChoice(k.Key)
		case decisionArchitecture:
			if k.Key == "o" {
				c.ID = "architecture.open"
			}
		case decisionInbox:
			switch k.Key {
			case "a", "y":
				c.ID, c.Value = "inbox.decide", "allow"
			case "d", "n":
				c.ID, c.Value = "inbox.decide", "deny"
			case "⏎":
				c.ID, c.Label = "inbox.inspect", "inspect the request"
			}
		}
		if c.ID != "" {
			out = append(out, c)
		}
	}
	if d.kind == decisionArchitecture && d.reviewFailed && !d.gate.next && !d.gate.sent {
		out = append(out, vm.Choice{ID: acceptWithoutDiagramChoice, Label: "Accept without the diagram"})
	}
	if d.kind == decisionInbox && !d.settingRaise {
		out = append(out, vm.Choice{ID: "inbox.return", Key: "r", Label: "return with a reason"})
	}
	return out
}

// planPreviewOf is run's drafted plan as the owner reads it, with the
// digest an approval must carry.
func planPreviewOf(run marshal.Run) *vm.PlanPreview {
	p := &vm.PlanPreview{ID: run.PlanID, Version: run.PlanVersion, Tasks: []vm.PlanTask{}}
	tasks := run.PlanReviewTasks()
	for _, t := range tasks {
		pt := vm.PlanTask{ID: t.PlanTaskID, Title: t.Title, DependsOn: slices.Clone(t.DependsOn), Files: slices.Clone(t.Files), Criteria: slices.Clone(t.Criteria)}
		for _, c := range t.Checks {
			pt.Checks = append(pt.Checks, c.Command)
		}
		p.Tasks = append(p.Tasks, pt)
	}
	// The digest binds what is shown and what the approved tasks carry
	// besides: their instructions, expected output and check criteria.
	type bound struct {
		Instructions, ExpectedOutput string
		Checks                       []marshal.Check
		Components                   []string
	}
	extra := make([]bound, 0, len(tasks))
	for _, t := range tasks {
		extra = append(extra, bound{t.Instructions, t.ExpectedOutput, t.Checks, t.Components})
	}
	raw, _ := json.Marshal(struct {
		Preview *vm.PlanPreview
		Tasks   []bound
		Scope   string
	}{p, extra, run.ApprovalScopeDigest})
	sum := sha256.Sum256(raw)
	p.Digest = hex.EncodeToString(sum[:16])
	return p
}

func staleCard(text string) webboard.Result {
	return webboard.Result{Status: "stale", Text: text}
}

// webAnswer is the Board's answer since before, if the handler gave one.
func (w *Workspace) webAnswer(before uint64) (string, *webboard.Result) {
	if w.outputSeq.Load() == before {
		return "", nil
	}
	w.mu.RLock()
	text, isErr := w.answer, w.answerIsError
	refusal := w.lastRefusal
	w.mu.RUnlock()
	text = redaction.RedactBoardLinks(text)
	if !isErr {
		return text, nil
	}
	out := refused(text)
	if refusal != nil {
		out = out.WithRefusal(refusal.Clone())
	}
	return text, &out
}

// webDecide runs a typed choice on the input loop, against the card the
// Board shows now. Nothing runs when the revision, the choice or the plan
// digest no longer match.
func (w *Workspace) webDecide(f webboard.Frame, a webboard.Action) webboard.Result {
	d := f.Decision
	if d == nil {
		return refused("No decision card is on the Board now.")
	}
	if a.Revision != d.Revision {
		return staleCard("The card changed since this page showed it; look again.")
	}
	i := slices.IndexFunc(d.Choices, func(c webboard.Choice) bool { return c.ID == a.Choice && c.Value == a.Value })
	if i < 0 {
		return refused("That choice is not on the card now.")
	}
	c := d.Choices[i]
	if c.Local {
		return refused("That choice only changes what the page shows.")
	}
	cur, ok := w.v2WebDecisionNow(time.Now(), f.Inbox.Inspecting)
	if !ok || cur.kind != d.Kind || w.decisionRevision(cur) != d.Revision {
		return staleCard("The card changed since this page showed it; look again.")
	}
	if cur.kind != decisionAsk && !(cur.kind == decisionInbox && runningStepAsks(cur.request)) && w.commandBusy.Load() {
		return w.webBusyResult("A command is still running on the Board; try again when it finishes.")
	}
	before := w.outputSeq.Load()
	res := w.webDecideNow(cur, d, c, a)
	if res.Status == "done" && res.Confirm == nil {
		line := "From the web: " + c.Label
		if d.Title != "" {
			line += " (" + d.Title + ")"
		}
		w.RecordActivity(line + ".")
	}
	if res.Status == "done" && res.Text == "" {
		text, bad := w.webAnswer(before)
		if bad != nil {
			return *bad
		}
		res.Text = text
	}
	return res
}

func (w *Workspace) webDecideNow(cur v2Decision, d *webboard.Decision, c webboard.Choice, a webboard.Action) webboard.Result {
	done := webboard.Result{Status: "done"}
	before := w.outputSeq.Load()
	answered := func() webboard.Result {
		text, bad := w.webAnswer(before)
		if bad != nil {
			return *bad
		}
		if text != "" {
			done.Text = text
		}
		return done
	}
	switch c.ID {
	case "change.apply", "change.keep", "change.release":
		if w.changeApplying() {
			return refused("The change is being applied; wait for it to settle.")
		}
		w.clickChange(strings.TrimPrefix(c.ID, "change."))
		done.Text = c.Label + "."
		return answered()
	case "requirements.confirm":
		card := cur.requirements
		if card == nil {
			return staleCard("The requirements card is closed.")
		}
		if !card.complete() {
			return refused("Answer the blank lines first; the Marshal asks them one at a time.")
		}
		if !w.confirmShownRequirements(card) {
			return staleCard("Requirements changed. Review the updated card.")
		}
		done.Text = "You confirmed the requirements."
		return answered()
	case "requirements.edit":
		return w.webEditRequirement(cur, a)
	case fromYouChoice, settingRaiseChoice, showDeliveryChoice:
		if a.Text != "" || a.Reason != "" {
			return refused("This choice does not take text.")
		}
		text, err := w.decideFromYou(w.workers.context(), cur, c.Value == "allow", "operator Web Board delivery card")
		if errors.Is(err, errPlanCardChanged) {
			return staleCard("The plan changed. Review the current From you action.")
		}
		if err != nil {
			return refused(err.Error())
		}
		done.Text = text
		return done
	case limitLowContinue, limitLowWait, finishedSeen, adapterFetch, adapterNode, adapterClose:
		text, err := w.decideStateCard(cur.key, c.ID, c.Value)
		if errors.Is(err, errStateCardGone) {
			return staleCard("The card changed since this page showed it; look again.")
		}
		if err != nil {
			return refused(err.Error())
		}
		done.Text = text
		return answered()
	case oldWorkersRemove, oldWorkersKeep, oldWorkersList:
		text, err := w.decideOldWorkers(d.Revision, c.ID)
		if errors.Is(err, errOldWorkersChanged) {
			return staleCard("The old worker records changed. Look at the card again.")
		}
		if err != nil {
			return refused(err.Error())
		}
		done.Text = text
		if c.ID == oldWorkersRemove {
			done.Status = "started"
		}
		return done
	case workerLimitRetry, workerLimitMove, workerLimitWait, workerLimitStop:
		text, err := w.decideWorkerLimit(d.Revision, c.ID)
		if errors.Is(err, errWorkerLimitChanged) {
			return staleCard("The question about the limit changed. Look at the card again.")
		}
		if err != nil {
			return refused(err.Error())
		}
		done.Text = text
		return done
	case "inbox.inspect":
		if !w.boardInboxAvailable() || (!w.inboxView.Confirming() && w.composing()) {
			return staleCard("The inbox is hidden. Close the open view and try again.")
		}
		item, ok := w.inboxItemFor(d.Revision)
		if !ok {
			return staleCard("That request is no longer pending.")
		}
		r := item.Request
		parts := []string{"id " + item.Canonical, "what " + strings.TrimSpace(r.Kind+" "+r.Object)}
		if r.Scope != "" {
			parts = append(parts, "scope "+r.Scope)
		}
		if r.Reason != "" {
			parts = append(parts, "reason "+r.Reason)
		}
		done.Text = cleanBoard(strings.Join(parts, " · "))
		return done
	case "inbox.decide", "inbox.return":
		if c.ID == "inbox.return" && cur.fromYou() && cur.request.Kind == app.MarshalToolPermissionKind {
			// The Web host has no terminal inbox. Bind the reason to the
			// same request as Allow and Deny, independently of terminal focus.
			var editor inbox.View
			editor.Update([]boardmodel.InboxItem{boardmodel.NewInboxItem(cur.request)})
			editor.Begin('r')
			if !a.Confirmed {
				return webboard.Result{Status: "done", Confirm: &webboard.Confirm{Label: "Confirm " + c.Label, Prompt: editor.Prompt(), Text: true}}
			}
			editor.Input(w.redactedLabel(a.Text))
			decision, ok := editor.Confirm()
			if !ok {
				return refused("Write a reason before you deny this request.")
			}
			if err := w.decideBoundInbox(w.workers.context(), decision, &cur.request); err != nil {
				return refused(err.Error())
			}
			return webboard.Result{Status: "done", Text: "Request denied."}
		}
		return w.webInboxChoice(d, c, a)
	case "card.choose":
		if cur.kind == decisionAsk {
			card := w.currentAsk()
			n, err := strconv.Atoi(strings.TrimPrefix(c.Value, "ask:"))
			if card == nil || askDecision(*card).key != cur.key || err != nil || n < 0 || n >= len(card.Choices) {
				return staleCard("The question is no longer open.")
			}
			r := w.answerAskBound(w.workers.context(), askAnswerBinding{Project: card.Project, ID: card.ID, Launch: card.Launch, Revision: card.Revision, Actor: "owner:web", Key: card.Choices[n].Key})
			if r.Status == "queued" || (r.Err == nil && askCardFromRecord(r.Record, nil).answerPending()) {
				return webboard.Result{Status: "queued", Text: askAnswerWaiting}
			}
			if r.Err != nil {
				return webboard.Result{Status: r.Status, Text: r.Err.Error()}
			}
			done.Text = "Answer recorded."
			return done
		}
		if !slices.Contains(cur.card.Refs, c.Value) || !w.clickOwnerRef(c.Value) {
			return refused("The Board did not take that choice now. Nothing was done.")
		}
		return answered()
	case acceptWithoutDiagramChoice:
		if !cur.reviewFailed || cur.gate.next || cur.gate.sent || cur.gate.contractDigest == "" {
			return staleCard("The architecture review changed. Check the current revision.")
		}
		if err := w.acceptWithoutDiagram(cur.gate); err != nil {
			return refusedErr(err)
		}
		return webboard.Result{Status: "done", Text: "Architecture accepted without the diagram."}
	case "architecture.open":
		if cur.gate.contractDigest != "" {
			w.ensureArchitectureReview(cur.gate, true)
			return webboard.Result{Status: "started", Text: "Preparing the review in the Architecture section."}
		}
		if _, err := w.marshalArchitectureBound(withoutBrowser(w.workers.context()), "", "", cur.gate.contractDigest); err != nil {
			return refused("The architecture review could not be prepared: " + plainArchitectureError(err))
		}
		return webboard.Result{Status: "started", Text: "Preparing the review; it shows in the Architecture section."}
	}
	return refused("That choice works only in the terminal Board.")
}

// webEditRequirement sends the owner's new text for one line as the owner's
// words ("edit c: …"), the message the terminal's edit composer sends. The
// card's revision moves, so a second edit made against the same view is
// refused.
func (w *Workspace) webEditRequirement(cur v2Decision, a webboard.Action) webboard.Result {
	if len(a.Line) != 1 || a.Line[0] < 'a' || a.Line[0] > 'h' {
		return refused("Choose a line shown on the requirements card.")
	}
	text := strings.Join(strings.Fields(a.Text), " ")
	switch {
	case text == "":
		return refused("Write the line's new text.")
	case len(text) > 200:
		return refused("A requirement line is at most 200 bytes.")
	case strings.ContainsFunc(text, unicode.IsControl):
		return refused("A requirement line has no control characters.")
	}
	if w.sayPane() == "" && !w.nativeChatShown() {
		return refused("No Marshal chat is open, so nothing was sent. /marshal chat in the terminal starts one.")
	}
	rev := w.decisionRevision(cur)
	w.req.mu.Lock()
	if w.req.card == nil || cur.key+":"+strconv.Itoa(w.req.card.edits)+":"+cur.card.Binding != rev {
		w.req.mu.Unlock()
		return staleCard("The requirements card changed; look again.")
	}
	if int(a.Line[0]-'a') >= w.req.card.total() {
		w.req.mu.Unlock()
		return refused("Choose a line shown on the requirements card.")
	}
	w.req.card.edits++
	w.req.mu.Unlock()
	w.sayToMarshal(w.workers.context(), fmt.Sprintf("edit %c: %s", a.Line[0], text))
	w.requestRepaint()
	return webboard.Result{Status: "done", Text: fmt.Sprintf("Sent your edit of line %c to the Marshal; the card updates when it answers.", a.Line[0])}
}

// inboxItemFor is the pending request the inbox card with revision names.
func (w *Workspace) inboxItemFor(revision string) (boardmodel.InboxItem, bool) {
	canonical, ok := strings.CutPrefix(revision, decisionInbox+":")
	if !ok {
		return boardmodel.InboxItem{}, false
	}
	for _, it := range w.boardInbox() {
		if permissionCardKey(it.Request) == revision || it.Canonical == canonical {
			return it, true
		}
	}
	return boardmodel.InboxItem{}, false
}

// webInboxChoice is allow, deny or return on the request the card names,
// through the inbox's own confirmation: the first press begins it, the
// confirmation types what it asks for (a hard gate's id, a return's
// reason) and decides.
func (w *Workspace) webInboxChoice(d *webboard.Decision, c webboard.Choice, a webboard.Action) webboard.Result {
	if !w.boardInboxAvailable() || (!w.inboxView.Confirming() && w.composing()) {
		return staleCard("The inbox is hidden. Close the open view and try again.")
	}
	item, ok := w.inboxItemFor(d.Revision)
	if !ok {
		return staleCard("That request is no longer pending.")
	}
	action := 'r'
	switch c.Value {
	case "allow":
		action = 'a'
	case "deny":
		action = 'd'
	}
	v := &w.inboxView
	v.Update(w.boardInbox())
	if !v.Select(item.Request.Key()) {
		return staleCard("That request is no longer pending.")
	}
	confirm := func() webboard.Result {
		prompt := v.Prompt()
		optional := action == 'a' && item.ReassignTaskID() != ""
		return webboard.Result{Status: "done", Text: prompt, Confirm: &webboard.Confirm{
			Label: "Confirm " + c.Label, Prompt: prompt, Text: v.WantsText(), TextOptional: optional,
		}}
	}
	if !a.Confirmed {
		v.Cancel()
		v.Begin(action)
		w.requestRepaint()
		return confirm()
	}
	if v.Action() != action {
		return refused("Press " + c.Label + " again; its confirmation is no longer open.")
	}
	if v.WantsText() {
		text := a.Text
		if text == "" {
			text = a.Reason
		}
		v.ClearInput()
		v.Input(text)
	}
	dec, ok := v.Confirm()
	if !ok {
		if problem := v.Problem(); problem != "" {
			return refused(problem)
		}
		if v.Confirming() && strings.HasPrefix(v.Prompt(), "Reason then Enter: ") && strings.TrimSpace(a.Text+a.Reason) != "" && item.Gate == boardmodel.GateTyped {
			// The hard gate's id matched; the return's reason is next.
			return confirm()
		}
		v.ClearInput()
		return refused("That does not match what the Board asks for; nothing was decided.")
	}
	if err := w.decideInbox(w.workers.context(), dec); err != nil {
		return refused("Permission decision failed: " + err.Error())
	}
	w.requestRepaint()
	return webboard.Result{Status: "done", Text: c.Label + ": decided."}
}

// decisionIdentity never treats permission.Request.TaskID as a plan task:
// for run proposals it holds the plan and record revisions. Only the typed
// proposal and its frozen task digest identify the reviewed snapshot.
func (w *Workspace) decisionIdentity(d v2Decision, p *MarshalPanel, now time.Time) *vm.DecisionIdentity {
	if p == nil || p.RunID == "" || d.card.AnswerPending || d.deliveryDeferred || d.kind != d.card.Kind {
		return nil
	}
	var id, digest string
	switch d.kind {
	case decisionTaskApproval:
		a := d.taskApproval
		if a == nil || a.run != p.RunID || a.id == "" || a.digest == "" {
			return nil
		}
		matched := false
		for _, notice := range p.approvals {
			if notice.ApprovalID != a.id {
				continue
			}
			if matched || notice.Attempt <= 0 || notice.MarshalRunID != p.RunID || notice.TaskID != a.task ||
				notice.DecisionDigest != a.digest ||
				notice.Authority != "owner" || notice.Status != execution.ApprovalRequested || notice.Revoked || approvalStatus(notice, now) != "requested" ||
				taskApprovalDecision(p.RunID, notice, "", a.attempt).key != d.key {
				return nil
			}
			matched = true
		}
		if !matched {
			return nil
		}
		id, digest = a.task, a.attempt
	case decisionInbox:
		r := d.request
		if r.Kind != "marshal-command" || r.RunID != p.RunID || r.ApprovalBinding == "" || permissionCardKey(r) != d.key {
			return nil
		}
		w.permissions.mu.Lock()
		proposal, ok := w.permissions.runProposals[r.Key()]
		w.permissions.mu.Unlock()
		if !ok || proposal.occurrence != r.ProposalID || proposal.command() != r.Object {
			return nil
		}
		switch proposal.action {
		case "accept", "return", "retry", "reassign":
			id, digest = proposalTarget(proposal), r.ApprovalBinding
		default:
			return nil
		}
	default:
		return nil
	}
	task := decisionTask(p.run, id)
	if task == nil || digest != app.TaskCommandDigest(*task) {
		return nil
	}
	if a := d.taskApproval; a != nil && task.Process05WaitApprovalID != "" && task.Process05WaitApprovalID != a.id {
		return nil
	}
	return taskIdentity(p.RunID, *task, w.decisionRevision(d), digest)
}
