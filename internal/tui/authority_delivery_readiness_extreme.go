//go:build !governed

package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// encoding/json quotes ASCII controls, but DEL, C1 and Unicode format controls
// must also stay escaped data when the resulting JSON enters the conversation.
func terminalSafeDecisionJSON(data []byte) string {
	var out strings.Builder
	for _, r := range string(data) {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			if r > 0xffff {
				hi, lo := utf16.EncodeRune(r)
				fmt.Fprintf(&out, "\\u%04x\\u%04x", hi, lo)
			} else {
				fmt.Fprintf(&out, "\\u%04x", r)
			}
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}

// queuePendingDecision has the queue look at a waiting request again.
func (w *Workspace) queuePendingDecision(id string, p *buildPendingDecision) {
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	if w.permissions.build.pending[id] == p {
		w.permissions.queue.Add(p.request)
	}
}

// decisionBusyRetry is how long a request waits after a chat that Marshal took
// for idle said that a turn is still running.
const decisionBusyRetry = 2 * time.Second

// decisionTarget is where a decision request goes now: the chat Marshal draws,
// when it runs and an answer from it would count.
type decisionTarget struct {
	tr       chattransport.Transport
	provider string
	launch   string // the live launch an answer must come from, or "" for none
	busy     bool   // a turn is running
}

// decisionTarget reports whether the Marshal chat can take a decision request.
// A chat whose tools are still being connected cannot: its launch is not live
// yet, so its answer would be refused.
func (w *Workspace) decisionTarget() (decisionTarget, bool) {
	w.chat.mu.Lock()
	if !w.nativeChatLiveLocked() {
		w.chat.mu.Unlock()
		return decisionTarget{}, false
	}
	target := decisionTarget{tr: w.chat.tr, provider: w.chat.provider, busy: w.chat.turnRunning}
	dir := w.chat.dir
	w.chat.mu.Unlock()
	w.proposalMCP.mu.Lock()
	defer w.proposalMCP.mu.Unlock()
	target.launch = w.proposalLaunchIDLocked()
	if l := w.proposalMCP.leases[dir]; dir != nil && l != nil && l.id != target.launch {
		return decisionTarget{}, false
	}
	return target, true
}

// deliverDecision sends a decision request to the Marshal chat as one message.
// Each request is sent once. It waits while a turn runs, because the chat takes
// one message at a time, and it says so when it is not known whether the
// message arrived. Sending decides nothing: only an answer from the live launch
// under the request's own ID does.
func (w *Workspace) deliverDecision(ctx context.Context, id string, p *buildPendingDecision) {
	if !w.permissions.build.deliveryMu.TryLock() {
		return
	}
	defer w.permissions.build.deliveryMu.Unlock()
	target, ok := w.decisionTarget()
	if !ok || target.busy || ctx.Err() != nil {
		return
	}
	w.permissions.mu.Lock()
	if p.launchID == "" && !p.delivered {
		// Registered before the chat's launch was live.
		p.launchID = target.launch
	}
	waiting := w.permissions.build.pending[id] == p && !p.delivered && p.answer == nil && p.text != "" &&
		p.launchID == target.launch && !time.Now().Before(p.retryAt)
	w.permissions.mu.Unlock()
	if !waiting {
		return
	}
	items, payload, bounded := w.privateDecisionPacket(id, p)
	if !bounded {
		w.decisionNotDelivered(ctx, items, "decision packet too large")
		return
	}
	if !w.decisionPacketCurrent(items, p.launchID) {
		return
	}
	w.chat.mu.Lock()
	if w.chat.tr == target.tr {
		w.chat.view.SetThinking(true)
	}
	w.chat.mu.Unlock()
	w.requestRepaint()
	// A refused message was never sent, so the next attempt is a new one.
	receipt := w.sendMarshalChat(ctx, target.tr, chattransport.NewTurn(payload))
	switch {
	case receipt.State == app.ChatAccepted:
		w.decisionSent(items, false)
	case receipt.State == app.ChatUncertain:
		w.decisionSent(items, true)
	case errors.Is(receipt.Err, chattransport.ErrTurnBusy) || errors.Is(receipt.Err, errChatClosed):
		// Waiting for the chat is not the Marshal being slow.
		now := time.Now()
		w.permissions.mu.Lock()
		for _, item := range items {
			item.p.retryAt = now.Add(decisionBusyRetry)
			item.p.extendForDelivery(now)
		}
		w.permissions.mu.Unlock()
	default:
		w.decisionNotDelivered(ctx, items, "decision delivery failed")
	}
}

// decisionPacketCurrent reports whether every request of a packet is still the
// one that was registered, unanswered and in time, for this launch.
func (w *Workspace) decisionPacketCurrent(items []privateDecisionItem, launch string) bool {
	for _, item := range items {
		if privateProcess05QuestionIntent(item.request) && !w.privateProcess05Question(item.request) {
			return false
		}
	}
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	for _, item := range items {
		p := item.p
		if w.permissions.build.pending[item.id] != p || p.delivered || p.answer != nil || p.request != item.request ||
			!p.deadline.Equal(item.deadline) || p.launchID != launch || !time.Now().Before(item.deadline) {
			return false
		}
	}
	return true
}

// decisionSent records requests that reached the chat, or, when uncertain, may
// have. Either way they are not sent again to this chat: an answer under the
// request's ID still counts, and an uncertain request that stays unanswered
// goes to the owner.
func (w *Workspace) decisionSent(items []privateDecisionItem, uncertain bool) {
	now := time.Now()
	w.permissions.mu.Lock()
	for _, item := range items {
		item.p.markDelivered(now)
		item.p.uncertain = uncertain
	}
	w.permissions.mu.Unlock()
	if !uncertain {
		w.RecordActivity("Marshal is reviewing a request.")
	}
	for _, item := range items {
		w.chatRequestSent(item.id, item.request, now)
		if uncertain {
			w.RecordActivity("It is not known whether this request reached the Marshal: " + requestPlainWords(item.request) + ". It is not sent again. If no answer comes, it waits for your decision under From you.")
		} else {
			w.RecordActivity("Marshal decision requested: " + item.id + " " + item.request.Kind + " " + item.request.Object)
		}
	}
}

// decisionNotDelivered settles requests of which certainly nothing was sent.
func (w *Workspace) decisionNotDelivered(ctx context.Context, items []privateDecisionItem, reason string) {
	ctx = context.WithoutCancel(ctx)
	for _, item := range items {
		w.permissions.mu.Lock()
		current := w.permissions.build.pending[item.id] == item.p && item.p.answer == nil
		if current {
			delete(w.permissions.build.pending, item.id)
		}
		w.permissions.mu.Unlock()
		switch {
		case !current:
			// Answered meanwhile: the queue applies the answer.
		case reason == "decision packet too large":
			// Structural: the exact description cannot be delivered
			// without truncation, so re-delivery cannot succeed.
			w.recordAdapterLimitNotice(ctx, item.request.RunID, "decision_questions", model.Limit{
				Kind:        "decision_question",
				Subject:     "decision question " + item.id,
				ActualBytes: int64(len(item.p.text)),
				CapBytes:    privateDecisionPacketBytes,
				Limited:     true,
				Action:      "Shorten the approval description or decide it directly with /marshal approve-task.",
			})
			w.finishBuildDecision(ctx, item.request, item.id, false, reason, item.p.provider)
		default:
			w.settleUnansweredDecision(ctx, item.request, item.id, item.p, reason)
		}
	}
}

// holdUncertainForOwner ends the wait for a request that may never have
// reached the Marshal. Sending it again could ask twice, so the owner decides.
func (w *Workspace) holdUncertainForOwner(ctx context.Context, req permission.Request, id, provider string) {
	const cause = "delivery unknown"
	if app.OwnerSettlesUnanswered(req.Kind) {
		if w.settledProposalMCP(req) || w.runtime.SettleUnanswered(req, 1, 0) == app.AuthorityNothingToDecide {
			w.closeUnansweredRequest(ctx, req, id, provider, cause)
			return
		}
	} else if w.settledProcess05Approval(req) {
		// Settling it only records that nothing is left to ask.
		w.settleUnansweredDecision(ctx, req, id, nil, cause)
		return
	}
	if err := w.runtime.HoldForOwner(context.WithoutCancel(ctx), req, id, provider, cause, 1); err != nil {
		w.logTUIError("record a request waiting for the owner", err)
	}
	if w.showOwnerCard(req) {
		w.RecordActivity("The Marshal did not answer a request that may not have reached it: " + requestPlainWords(req) + ". It waits for your decision under From you.")
	}
}
