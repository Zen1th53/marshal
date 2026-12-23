//go:build !governed

package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// A Marshal decision that gets no answer neither grants nor denies the
// request. It is re-delivered to the Marshal with exponential backoff a
// bounded number of times. After that a request for memory, reading, network
// access or a sign-in becomes one owner card (the runtime owns that rule, see
// app.SettleUnanswered); every other kind waits for the Marshal without a
// deadline. Protected reads require a separate owner decision.
const (
	extremeDecisionRedeliveries = 5
	extremeRedeliveryBackoff    = 15 * time.Second
	extremeRedeliveryBackoffMax = 5 * time.Minute
	extremeAwaitForever         = 100 * 365 * 24 * time.Hour
	// extremeMemoryReviewWindow is how long a memory review waits in the
	// Marshal's inbox before it becomes an owner card. Nothing prompts the
	// chat to read the inbox, so sending the review again would not help. It
	// is about as long as all deliveries of another request take together.
	extremeMemoryReviewWindow = 20 * time.Minute
	extremeUnansweredActivity = "The Marshal was busy; sending your message again."
)

type extremeRedelivery struct {
	attempts int
	next     time.Time
	// id and launch name the copy of the request already delivered to that
	// Marshal launch: a re-delivery to the same launch keeps the id and
	// sends a reminder instead of the whole request again.
	id, launch string
}

// decisionReminderPrefix starts the one-line reminder for a request the
// Marshal chat already has.
const decisionReminderPrefix = "Reminder: decision request "

// decisionReminderText is the reminder for request id: no request data,
// only the id the Marshal already received.
func decisionReminderText(id string) string {
	return decisionReminderPrefix + id + " (above in this chat) still waits for your answer: marshal_proposal_submit with action=decide, this id, allow and reason."
}

// redeliveryReuse is the id of the copy of req already delivered to the
// Marshal launch, when this re-delivery goes to that same launch.
func (w *Workspace) redeliveryReuse(req permission.Request, launch string) (string, bool) {
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	r := w.permissions.build.redeliver[req.Key()]
	if r == nil || r.id == "" || launch == "" || r.launch != launch {
		return "", false
	}
	if _, live := w.permissions.build.pending[r.id]; live {
		return "", false
	}
	return r.id, true
}

func extremeRedeliveryDelay(attempt int) time.Duration {
	d := extremeRedeliveryBackoff
	for i := 1; i < attempt && d < extremeRedeliveryBackoffMax; i++ {
		d *= 2
	}
	if d > extremeRedeliveryBackoffMax {
		d = extremeRedeliveryBackoffMax
	}
	return d
}

// settleUnansweredDecision handles a delivered decision request the Marshal
// did not answer (deadline passed, delivery failed, or the Marshal relaunched).
// p has already been removed from the pending set.
func (w *Workspace) settleUnansweredDecision(ctx context.Context, req permission.Request, id string, p *buildPendingDecision, cause string) {
	provider := ""
	if p != nil {
		provider = p.provider
	}
	if req.Kind == "read" && (req.ReadOncePath != "" || app.CredentialReadPath(req.Object)) {
		w.finishBuildDecisionAs(ctx, req, id, false, "Credential read requires the owner", provider, marshalRuntimeDecider)
		return
	}
	if req.Kind == "memory" && strings.HasPrefix(req.Object, importedHistoryPrefix) {
		w.keepUnansweredImportCandidate(ctx, req, id, provider, cause)
		return
	}
	if app.OwnerSettlesUnanswered(req.Kind) {
		w.permissions.mu.Lock()
		unanswered := 1
		if r := w.permissions.build.redeliver[req.Key()]; r != nil {
			unanswered += r.attempts
		}
		w.permissions.mu.Unlock()
		next := w.runtime.SettleUnanswered(req, unanswered, extremeDecisionRedeliveries)
		// A proposal ends with the chat that made it: neither a later chat
		// nor the owner could still answer it.
		if next == app.AuthorityNothingToDecide || w.settledProposalMCP(req) {
			w.closeUnansweredRequest(ctx, req, id, provider, cause)
			return
		}
		if next == app.AuthorityWaitsForOwner {
			w.holdUnansweredForOwner(ctx, req, id, provider, cause, unanswered)
			return
		}
	}
	// An expired or settled approval ticket stops interactive retries immediately.
	if req.Kind == "marshal-command" && strings.HasPrefix(req.Object, "/marshal approve-task ") && w.settledProcess05Approval(req) {
		now := time.Now().UTC()
		w.permissions.mu.Lock()
		delete(w.permissions.outstanding, req.Key())
		delete(w.permissions.build.redeliver, req.Key())
		w.permissions.mu.Unlock()
		w.RecordActivity("Stopped retrying expired or settled approval request: " + req.Object)
		if w.store != nil {
			if eventID, err := model.NewID("EVENT-PERMISSION-EXPIRED-STOP-"); err == nil {
				_ = w.recordPermissionRequest(context.WithoutCancel(ctx), model.Event{ID: eventID, Type: "PERMISSION_RETRY_STOPPED_EXPIRED", ProjectID: w.projectID, Timestamp: now, Data: map[string]any{
					"request_id": id, "kind": req.Kind, "object": req.Object, "cause": cause,
					"provider": provider, "decided_by": marshalRuntimeDecider, "source": "marshal",
				}})
			}
		}
		return
	}
	now := time.Now()
	w.permissions.mu.Lock()
	if w.permissions.build.redeliver == nil {
		w.permissions.build.redeliver = map[string]*extremeRedelivery{}
	}
	r := w.permissions.build.redeliver[req.Key()]
	if r == nil {
		r = &extremeRedelivery{}
		w.permissions.build.redeliver[req.Key()] = r
	}
	r.attempts++
	r.id, r.launch = "", ""
	if p != nil && p.delivered {
		r.id, r.launch = id, p.launchID
	}
	attempt := r.attempts
	r.next = now.Add(extremeRedeliveryDelay(attempt))
	w.permissions.queue.Add(req)
	w.permissions.mu.Unlock()
	if attempt == 1 {
		w.RecordActivity(extremeUnansweredActivity)
	}
	if w.store != nil {
		eventID, err := model.NewID("EVENT-PERMISSION-REDELIVERY-")
		if err == nil {
			_ = w.recordPermissionRequest(context.WithoutCancel(ctx), model.Event{ID: eventID, Type: "PERMISSION_REDELIVERY_SCHEDULED", ProjectID: w.projectID, Timestamp: now.UTC(), Data: map[string]any{
				"request_id": id, "kind": req.Kind, "object": req.Object, "cause": cause, "attempt": attempt,
				"max_redeliveries": extremeDecisionRedeliveries, "next_utc": r.next.UTC().Format(time.RFC3339Nano),
				"await_without_deadline": attempt > extremeDecisionRedeliveries, "provider": provider,
				"decided_by": marshalRuntimeDecider, "source": "marshal",
			}})
		}
	}
}

// holdUnansweredForOwner turns a request the Marshal never answered into one
// owner card. The request itself is unchanged and stays outstanding, so the
// same request queued again adds no second card, and it leaves the Marshal's
// pending set, so a late answer from the chat decides nothing.
func (w *Workspace) holdUnansweredForOwner(ctx context.Context, req permission.Request, id, provider, cause string, unanswered int) {
	if err := w.runtime.HoldForOwner(context.WithoutCancel(ctx), req, id, provider, cause, unanswered); err != nil {
		// The card is shown all the same: a missing record never decides.
		w.logTUIError("record a request waiting for the owner", err)
	}
	if w.showOwnerCard(req) {
		w.RecordActivity("The Marshal did not answer a request " + unansweredRequestWords(req.Kind) + ". It waits for your decision under From you.")
	}
}

// showOwnerCard puts req under From you once and reports whether it was new.
func (w *Workspace) showOwnerCard(req permission.Request) bool {
	key := req.Key()
	w.permissions.mu.Lock()
	delete(w.permissions.build.redeliver, key)
	delete(w.permissions.build.awaiting, key)
	if w.permissions.outstanding == nil {
		w.permissions.outstanding = map[string]bool{}
	}
	w.permissions.outstanding[key] = true
	added := !slices.ContainsFunc(w.permissions.inbox, func(p permission.Request) bool { return p.Key() == key })
	if added {
		w.permissions.inbox = append(w.permissions.inbox, req)
	}
	if req.Kind == "memory" {
		if w.permissions.build.memoryCards == nil {
			w.permissions.build.memoryCards = map[string]permission.Request{}
		}
		w.permissions.build.memoryCards[memoryCardID(req)] = req
		w.permissions.queue.Add(req)
	}
	w.permissions.mu.Unlock()
	w.requestRepaint()
	return added
}

// ownerSettlesMemory reports whether req is a memory review that becomes an
// owner card when the Marshal does not answer it. Imported session history
// does not: it stays a candidate in the memory review.
func ownerSettlesMemory(req permission.Request) bool {
	return req.Kind == "memory" && !strings.HasPrefix(req.Object, importedHistoryPrefix)
}

// holdUnansweredMemory ends the Marshal's review of a memory with one owner
// card, unless the memory was decided elsewhere or the chat that proposed it
// is over.
func (w *Workspace) holdUnansweredMemory(ctx context.Context, req permission.Request, id, provider string) {
	const cause = "decision timeout"
	if w.memoryDecided(ctx, req) {
		w.dropMemoryRequest(req, req)
		return
	}
	if w.settledProposalMCP(req) {
		w.closeUnansweredRequest(ctx, req, id, provider, cause)
		return
	}
	w.holdUnansweredForOwner(ctx, req, id, provider, cause, 1)
}

// memoryDecided reports whether the memory req asks about is no longer a
// candidate: the owner also decides memory in the memory review.
func (w *Workspace) memoryDecided(ctx context.Context, req permission.Request) bool {
	if w.store == nil {
		return false
	}
	rec, err := w.store.GetMemoryV2(ctx, w.projectID, req.Object)
	return err == nil && rec.Lifecycle != model.MemoryCandidate
}

// memoryCardID names the owner card of a memory review. A proposal of the
// Marshal chat is named by its occurrence, because a chat restart changes the
// key of the queued copy.
func memoryCardID(req permission.Request) string {
	if req.SourceOccurrence != "" {
		return req.SourceOccurrence
	}
	return req.Key()
}

// dropMemoryRequest takes a settled memory review and its card off every
// list. queued is the queued copy of card.
func (w *Workspace) dropMemoryRequest(card, queued permission.Request) {
	key := card.Key()
	w.permissions.mu.Lock()
	delete(w.permissions.build.memoryCards, memoryCardID(card))
	delete(w.permissions.build.redeliver, key)
	delete(w.permissions.outstanding, key)
	delete(w.permissions.outstanding, queued.Key())
	w.permissions.inbox = slices.DeleteFunc(w.permissions.inbox, func(p permission.Request) bool { return p.Key() == key })
	w.permissions.mu.Unlock()
	if w.executionHost != nil {
		w.executionHost.ResolvePermission(key)
	}
	w.requestRepaint()
}

// memoryCardPolled handles the queued copy of a memory review that is an owner
// card, and reports whether req is one. The card stays until the owner
// answers. It goes away when the memory was decided elsewhere, and is closed
// when the Marshal chat that proposed the memory ended: no answer to such a
// proposal applies afterwards.
func (w *Workspace) memoryCardPolled(ctx context.Context, req permission.Request) bool {
	if req.Kind != "memory" {
		return false
	}
	w.permissions.mu.Lock()
	card, ok := w.permissions.build.memoryCards[memoryCardID(req)]
	w.permissions.mu.Unlock()
	if !ok {
		if !w.memoryHeldWithoutChat(ctx, req) {
			return false
		}
		w.showOwnerCard(req)
		return true
	}
	decided, ended := w.memoryDecided(ctx, req), false
	if req.SourceLaunch != "" && w.store != nil {
		p, err := w.store.MCPProposal(ctx, w.projectID, req.SourceOccurrence)
		ended = err == nil && (p.State == "expired" || p.State == "uncertain")
	}
	key := card.Key()
	w.permissions.mu.Lock()
	// The owner's answer clears the request; hiding the Board only takes the
	// card out of the inbox for a moment.
	waiting := w.permissions.outstanding[key] || w.permissions.outstanding[req.Key()]
	if waiting && !decided && !ended {
		if !slices.ContainsFunc(w.permissions.inbox, func(p permission.Request) bool { return p.Key() == key }) {
			w.permissions.inbox = append(w.permissions.inbox, card)
		}
		w.permissions.queue.Add(req)
		w.permissions.mu.Unlock()
		return true
	}
	w.permissions.mu.Unlock()
	w.dropMemoryRequest(card, req)
	if waiting && !decided {
		w.closeUnansweredRequest(ctx, card, "", "", "the chat that proposed it ended")
	}
	return true
}

// memoryHeldWithoutChat reports whether a memory review already waited for the
// owner before a restart while no Marshal chat runs now: the owner decides it,
// so its card needs no chat. A chat's own proposal is different, no answer to
// it applies until its chat is back. The record is read once, before the
// review begins to wait for a chat; with a chat redeliveryWaiting reads it.
func (w *Workspace) memoryHeldWithoutChat(ctx context.Context, req permission.Request) bool {
	if w.runtime == nil || req.SourceLaunch != "" || !ownerSettlesMemory(req) {
		return false
	}
	if _, live := w.nativeChatDecisionTarget(); live {
		return false
	}
	w.permissions.mu.Lock()
	looked := w.permissions.build.awaiting[req.Key()]
	w.permissions.mu.Unlock()
	if looked {
		return false
	}
	held, err := w.runtime.HeldForOwner(ctx, req)
	if err != nil {
		w.logTUIError("read requests waiting for the owner", err)
	}
	return held
}

func unansweredRequestWords(kind string) string {
	switch kind {
	case "memory":
		return "to keep a memory"
	case "read":
		return "to read outside the project"
	case "network":
		return "for network access"
	}
	return "to use a provider sign-in"
}

// closeUnansweredRequest ends a request that no answer could apply any more.
// Nothing is granted.
func (w *Workspace) closeUnansweredRequest(ctx context.Context, req permission.Request, id, provider, cause string) {
	if req.Kind == "network" {
		w.finishBuildDecisionAs(ctx, req, id, false, extremeNetworkClosedReason, provider, marshalRuntimeDecider)
		return
	}
	w.permissions.mu.Lock()
	delete(w.permissions.outstanding, req.Key())
	delete(w.permissions.build.redeliver, req.Key())
	w.permissions.mu.Unlock()
	if w.executionHost != nil {
		w.executionHost.ResolvePermission(req.Key())
	}
	w.RecordActivity("A request " + unansweredRequestWords(req.Kind) + " ended without an answer. Nothing was allowed.")
	if w.store == nil {
		return
	}
	eventID, err := model.NewID("EVENT-PERMISSION-UNANSWERED-")
	if err != nil {
		return
	}
	_ = w.recordPermissionRequest(context.WithoutCancel(ctx), model.Event{ID: eventID, Type: "PERMISSION_UNANSWERED_CLOSED", ProjectID: w.projectID, Timestamp: time.Now().UTC(), Data: map[string]any{
		"request_id": id, "kind": req.Kind, "object": req.Object, "cause": cause, "provider": provider, "source": "marshal",
	}})
}

// importedHistoryPrefix marks a candidate captured from a provider's own
// session history (see importer.SessionEpisodeID).
const importedHistoryPrefix = "MEM-IMPORT-"

// keepUnansweredImportCandidate settles an unanswered review of imported
// session history without a decision: the record stays a candidate (history
// the Marshal or operator can still retain with /memory review) and is never
// promoted to durable memory merely because nobody answered in time.
func (w *Workspace) keepUnansweredImportCandidate(ctx context.Context, req permission.Request, id, provider, cause string) {
	w.permissions.mu.Lock()
	delete(w.permissions.outstanding, req.Key())
	delete(w.permissions.build.redeliver, req.Key())
	w.permissions.mu.Unlock()
	// Activity says what happened in plain words; the record ID and the
	// cause stay in the event below.
	from := "an earlier chat"
	if provider != "" {
		from = "an earlier " + providerDisplayName(provider) + " chat"
	}
	w.RecordActivity("The Marshal did not review a memory imported from " + from + ", so it is not kept as project memory yet. Review it with /memory review.")
	if w.store == nil {
		return
	}
	eventID, err := model.NewID("EVENT-PERMISSION-UNANSWERED-")
	if err != nil {
		return
	}
	_ = w.recordPermissionRequest(context.WithoutCancel(ctx), model.Event{ID: eventID, Type: "PERMISSION_UNANSWERED_KEPT_CANDIDATE", ProjectID: w.projectID, Timestamp: time.Now().UTC(), Data: map[string]any{
		"request_id": id, "kind": req.Kind, "object": req.Object, "cause": cause, "provider": provider,
		"lifecycle": "candidate", "source": "marshal",
	}})
}

// redeliveryWaiting keeps a request queued until its backoff elapses. A
// request that already waited for the owner before a restart goes straight
// back to its card instead of to the Marshal.
func (w *Workspace) redeliveryWaiting(req permission.Request) bool {
	w.permissions.mu.Lock()
	r := w.permissions.build.redeliver[req.Key()]
	w.permissions.mu.Unlock()
	// An unanswered import review never becomes a card, so it needs no lookup.
	imported := req.Kind == "memory" && strings.HasPrefix(req.Object, importedHistoryPrefix)
	if r == nil && w.runtime != nil && !imported && app.OwnerSettlesUnanswered(req.Kind) {
		if held, err := w.runtime.HeldForOwner(context.Background(), req); err != nil {
			w.logTUIError("read requests waiting for the owner", err)
		} else if held {
			w.showOwnerCard(req)
			return true
		}
	}
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	r = w.permissions.build.redeliver[req.Key()]
	if r == nil || !time.Now().Before(r.next) {
		return false
	}
	w.permissions.queue.Add(req)
	return true
}

// redeliveryExhausted reports whether the bounded re-deliveries are used up
// and the last one waits for the Marshal without a deadline. A request that
// ends as an owner card keeps its ordinary deadline to the last one.
func (w *Workspace) redeliveryExhausted(req permission.Request) bool {
	if app.OwnerSettlesUnanswered(req.Kind) {
		return false
	}
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	r := w.permissions.build.redeliver[req.Key()]
	return r != nil && r.attempts >= extremeDecisionRedeliveries
}
