package tui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/statepath"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
	"github.com/google/uuid"
)

type permissionState struct {
	build                  buildPermissionState
	runProposals           map[string]marshalProposal
	queue                  permission.Queue
	inbox                  []permission.Request
	signInAsked            []string // the engines whose sign-in the work of this window asked for
	inactiveApprovals      map[string]bool
	mu                     sync.Mutex
	ready                  bool
	running                bool
	outstanding            map[string]bool
	continuations          map[string]string
	continuationDone       map[string]chan error
	proposalsSeen          map[string]bool
	instanceID             string
	planApprovalPending    bool
	planApprovalRunID      string
	planApprovalOccurrence string
	// askLedger tracks durable ask records, receipts and legacy file adoptions.
	askLedger *askLedgerState
	// answeringAsks are the chat's requests whose answer is on its way.
	answeringAsks map[string]bool
	// sharedAsksSeen is the last list of shared chat requests painted.
	sharedAsksSeen string
}

// A permission request of the Marshal chat is held by the workspace that runs
// the chat. sharedChatAsks names that workspace for each request kept in its
// host's list, so every surface on the host shows the card and an answer given
// on any of them goes through the workspace that can deliver it.
var sharedChatAsks = struct {
	sync.Mutex
	holder map[sharedChatAsk]*Workspace
}{holder: map[sharedChatAsk]*Workspace{}}

type sharedChatAsk struct {
	host *app.ExecutionHost
	key  string
}

// holdsChatAsk reports whether this workspace's chat waits for that answer.
func (w *Workspace) holdsChatAsk(key string) bool {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	_, ok := w.chat.asks[key]
	return ok
}

// shareChatAsks puts this chat's open permission requests in the host's list,
// takes out the ones no chat waits for any more, and repaints when the list
// changed, whichever surface changed it.
func (w *Workspace) shareChatAsks() {
	host := w.executionHost
	if host == nil {
		return
	}
	listed := make(map[string]bool)
	for _, req := range host.PendingPermissions() {
		listed[req.Key()] = true
	}
	w.permissions.mu.Lock()
	local := slices.Clone(w.permissions.inbox)
	w.permissions.mu.Unlock()
	for _, req := range local {
		id := sharedChatAsk{host, req.Key()}
		if req.Kind != app.MarshalToolPermissionKind || !w.holdsChatAsk(id.key) {
			continue
		}
		if listed[id.key] {
			continue
		}
		sharedChatAsks.Lock()
		sharedChatAsks.holder[id] = w
		sharedChatAsks.Unlock()
		if err := host.QueuePermission(req); err != nil {
			withdrawChatAsk(id)
		}
	}
	var open []string
	for _, req := range host.PendingPermissions() {
		if req.Kind != app.MarshalToolPermissionKind {
			continue
		}
		id := sharedChatAsk{host, req.Key()}
		sharedChatAsks.Lock()
		holder := sharedChatAsks.holder[id]
		sharedChatAsks.Unlock()
		if holder == nil || !holder.holdsChatAsk(id.key) {
			withdrawChatAsk(id)
			continue
		}
		open = append(open, id.key)
	}
	seen := strings.Join(open, "\n")
	w.permissions.mu.Lock()
	changed := w.permissions.sharedAsksSeen != seen
	w.permissions.sharedAsksSeen = seen
	w.permissions.mu.Unlock()
	if changed {
		w.requestRepaint()
	}
}

func withdrawChatAsk(id sharedChatAsk) {
	sharedChatAsks.Lock()
	delete(sharedChatAsks.holder, id)
	sharedChatAsks.Unlock()
	id.host.ResolvePermission(id.key)
}

var errChatAskGone = errors.New("the Marshal no longer waits for this permission")

// chatAskHolder is the workspace that delivers the answer to req: this one,
// or the one that runs the chat on the same host.
func (w *Workspace) chatAskHolder(key string) *Workspace {
	if w.executionHost == nil || w.holdsChatAsk(key) {
		return w
	}
	sharedChatAsks.Lock()
	defer sharedChatAsks.Unlock()
	return cmp.Or(sharedChatAsks.holder[sharedChatAsk{w.executionHost, key}], w)
}

// claimChatAsk admits one answer at a time to a chat's request, and none once
// it was answered: the first valid answer counts, and only that one is
// recorded and delivered.
func (w *Workspace) claimChatAsk(key string) (release func(), err error) {
	w.permissions.mu.Lock()
	if w.permissions.answeringAsks[key] {
		w.permissions.mu.Unlock()
		return nil, errors.New("this permission is already being answered")
	}
	if w.permissions.answeringAsks == nil {
		w.permissions.answeringAsks = map[string]bool{}
	}
	w.permissions.answeringAsks[key] = true
	w.permissions.mu.Unlock()
	release = func() {
		answered := !w.holdsChatAsk(key)
		if answered && w.executionHost != nil {
			withdrawChatAsk(sharedChatAsk{w.executionHost, key})
		}
		w.permissions.mu.Lock()
		delete(w.permissions.answeringAsks, key)
		if answered {
			delete(w.permissions.outstanding, key)
			w.permissions.inbox = slices.DeleteFunc(w.permissions.inbox, func(p permission.Request) bool { return p.Key() == key })
		}
		w.permissions.mu.Unlock()
		w.requestRepaint()
	}
	if !w.holdsChatAsk(key) {
		release()
		return nil, errChatAskGone
	}
	return release, nil
}

func (w *Workspace) queuePermission(req permission.Request) {
	req = app.PrepareReadPermission(req)
	if req.Kind == "credential" || req.Kind == "credential-bound" {
		w.permissions.mu.Lock()
		w.permissions.signInAsked = append(w.permissions.signInAsked, req.Object)
		w.permissions.mu.Unlock()
	}
	if w.executionHost != nil {
		if err := w.executionHost.QueuePermission(req); err != nil {
			w.RecordActivity("Proposal admission failed: " + err.Error())
			return
		}
	}
	_ = w.queuePermissionChecked(req)
}

func (w *Workspace) queuePermissionChecked(req permission.Request) error {
	// The runtime publishes verified delivery cards directly and owns their lifetime.
	if req.Kind == permission.OwnerDeliveryKind {
		return nil
	}
	if req.Kind == app.MarshalToolPermissionKind {
		// The chat's own request: the owner answers it on a card, and no
		// queue or automatic authority ever sees it.
		w.requestRepaint()
		return nil
	}
	req = app.PrepareReadPermission(req)
	if w.executionHost != nil {
		var settled bool
		var err error
		req, settled, err = w.runtime.AdmitPermissionRequest(context.Background(), req)
		if err != nil {
			w.RecordActivity("Proposal admission failed: " + err.Error())
			return err
		}
		if settled {
			return nil
		}
	} else {
		var sourceErr error
		req, sourceErr = w.bindProposalMCPRequest(req)
		if sourceErr != nil {
			w.RecordActivity("Proposal source binding failed: " + sourceErr.Error())
			return sourceErr
		}
		if w.settledProposalMCP(req) {
			// Already applied (or being applied) once: nothing left to decide.
			return nil
		}
		if req.ProposalID != "" && w.store != nil {
			data, err := json.Marshal(req)
			if err == nil {
				err = w.store.BindMarshalProposal(context.Background(), w.projectID, req.ProposalID, string(data), req.Key())
			}
			if err != nil {
				w.RecordActivity("Proposal admission failed: " + err.Error())
				return err
			}
		}

	}

	w.permissions.mu.Lock()
	if w.permissions.outstanding == nil {
		w.permissions.outstanding = map[string]bool{}
	}
	if w.permissions.outstanding[req.Key()] {
		w.permissions.mu.Unlock()
		return nil
	}
	w.permissions.outstanding[req.Key()] = true
	w.permissions.queue.Add(req)
	defer w.permissions.mu.Unlock()
	if w.permissions.running {
		return nil
	}
	// Without a terminal there is no decision surface. Keep requests pending;
	// OpenBoard starts the queue after publishing the terminal identity.
	if w.permissions.ready {
		w.permissions.running = true
		w.startBackground(context.Background(), w.runPermissionQueue)
	}
	return nil
}

// startPermissionQueue is called only after terminal initialization. Requests
// submitted by a headless runtime must not launch readers of terminal state.
func (w *Workspace) startPermissionQueue() {
	w.recoverMarshalProposals()
	w.resumeDeferredOwnerOrders()
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	w.permissions.ready = true
	if !w.permissions.running && !w.permissions.queue.Empty() {
		w.permissions.running = true
		w.startBackground(context.Background(), w.runPermissionQueue)
	}
}

func (w *Workspace) runPermissionQueue(ctx context.Context) {
	// Keep the existing automatic authority routing ahead of owner decisions.
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		batch := w.permissions.queue.Take(false)
		if len(batch) == 0 {
			w.permissions.mu.Lock()
			empty := w.permissions.queue.Empty()
			if empty {
				w.permissions.running = false
			}
			w.permissions.mu.Unlock()
			if empty {
				return
			}
			continue
		}
		w.registerPrivateProcess05Questions(ctx, batch)
		for _, req := range batch {
			if req.ReadOncePath != "" {
				w.permissions.mu.Lock()
				pending := w.permissions.outstanding[req.Key()]
				w.permissions.mu.Unlock()
				if !pending {
					continue
				}
				if req.ReadOnceExpired(time.Now()) {
					_ = w.decidePermission(ctx, req, false, "operator read timeout")
					continue
				}
			}
			if w.routeBuildPermission(ctx, req) {
				continue
			}
			if w.approvalRequestExpiredOrSettled(ctx, req) {
				w.permissions.mu.Lock()
				delete(w.permissions.outstanding, req.Key())
				w.permissions.mu.Unlock()
				continue
			}
			if req.Kind == "network" && w.runtime != nil && !w.runtime.EgressRequestPending(req.RunID, req.Object) {
				_ = w.decidePermission(ctx, req, false, "expired run request")
				continue
			}
			w.permissions.mu.Lock()
			added := req.ReadOncePath == "" || !slices.ContainsFunc(w.permissions.inbox, func(p permission.Request) bool { return p.Key() == req.Key() })
			if added {
				w.permissions.inbox = append(w.permissions.inbox, req)
			}
			if req.ReadOncePath != "" {
				w.permissions.queue.Add(req)
			}
			w.permissions.mu.Unlock()
			if added {
				w.requestRepaint()
			}
		}
	}
}

// screenShown reports whether any TUI screen is up: the vitals row and the
// provider quota behind it are kept live on every screen, not just the Board.
func (w *Workspace) screenShown() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.screen != nil
}

func (w *Workspace) boardVisible() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.screen != nil && (w.state.Marshal != nil || w.homeBoard) && !w.boardClassic
}

// pendingInboxRequests includes host requests without depending on a terminal
// permission pump. Host copies take precedence over cached client projections.
func (w *Workspace) pendingInboxRequests() []permission.Request {
	w.permissions.mu.Lock()
	local := append([]permission.Request(nil), w.permissions.inbox...)
	w.permissions.mu.Unlock()
	var requests []permission.Request
	if w.executionHost != nil {
		for _, req := range w.executionHost.PendingPermissions() {
			// The default edition first routes ordinary requests through
			// runtime authority. An owner-bound request, and one of the
			// Marshal chat, can appear immediately.
			if !editionExtreme || req.OwnerConfirmation || req.IsRunResume() || req.Kind == app.MarshalToolPermissionKind {
				requests = append(requests, req)
			}
		}
	} else if w.attachedWindow() {
		requests = w.attached.requests()
		// The host shows its delivery beside the other requests: here it is
		// looked up, counted and set aside like them.
		if v := w.attached.now(); v.Delivery != nil && !v.Confirmed {
			requests = append(requests, *v.Delivery)
		}
	} else if w.runtime != nil {
		requests = w.runtime.PendingOwnerDeliveries()
	}
	seen := make(map[string]bool, len(requests)+len(local))
	settingRaises := make(map[string]bool)
	for _, req := range requests {
		seen[req.Key()] = true
		if req.IsSettingRaise() && req.ProposalID != "" {
			settingRaises[req.ProposalID] = true
		}
	}
	for _, req := range local {
		if req.IsSettingProposal() && settingRaises[req.ProposalID] {
			continue
		}
		if w.executionHost != nil && w.executionHost.ProposalDecisionDelivered(req) {
			continue
		}
		if !seen[req.Key()] {
			requests = append(requests, req)
			seen[req.Key()] = true
		}
	}
	return requests
}

func (w *Workspace) boardInbox() []boardmodel.InboxItem {
	return w.boardInboxItems(w.pendingInboxRequests(), time.Now())
}

// runBoardInbox captures the run's finalization phase and its eligible inbox
// rows together. The runtime's verified request is the proof the check passed.
func (w *Workspace) runBoardInbox(p *MarshalPanel, now time.Time) ([]boardmodel.InboxItem, vm.Finalization) {
	requests := slices.DeleteFunc(w.pendingInboxRequests(), func(req permission.Request) bool {
		return req.Kind == permission.OwnerDeliveryKind
	})
	var phase vm.Finalization
	if p != nil && runState(p.run, p.Board) == marshal.Verifying && !p.Stopped && !p.Board.Run.UserPaused {
		phase = vm.FinalCheck
		status := w.deliveryStatus
		w.mu.RLock()
		if status == nil && w.runtime != nil {
			status = w.runtime.OwnerDeliveryStatus
		}
		w.mu.RUnlock()
		if status != nil {
			request, confirmed := status(p.RunID)
			switch {
			case confirmed:
				phase = vm.Delivering
			case request.RunID != "":
				phase = vm.DeliveryReady
				requests = append(requests, request)
			}
		}
	}
	return w.boardInboxItems(requests, now), phase
}

func (w *Workspace) boardInboxItems(requests []permission.Request, now time.Time) []boardmodel.InboxItem {
	w.permissions.mu.Lock()
	inactive := w.permissions.inactiveApprovals
	w.permissions.mu.Unlock()
	items := make([]boardmodel.InboxItem, 0, len(requests))
	for _, req := range requests {
		if inactive[req.Key()] || req.ReadOnceExpired(now) {
			continue
		}
		items = append(items, boardmodel.NewInboxItem(req))
	}
	slices.SortStableFunc(items, func(a, b boardmodel.InboxItem) int {
		if a.Gate != b.Gate {
			if a.Gate == boardmodel.GateTyped {
				return -1
			}
			return 1
		}
		return cmp.Compare(inboxBlastRank(b.Request.Scope), inboxBlastRank(a.Request.Scope))
	})
	return items
}

// observeInboxApprovals keeps the filesystem and expiry transaction off the
// frame path. Action admission still validates the approval before writing.
func (w *Workspace) observeInboxApprovals(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		w.refreshInboxApprovals(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *Workspace) refreshInboxApprovals(ctx context.Context) {
	if w.attachedWindow() {
		return // the host retires its own requests
	}
	w.shareChatAsks()
	w.watchSignInExpired(ctx)
	inactive := make(map[string]bool)
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	for _, req := range w.pendingInboxRequests() {
		if ctx.Err() != nil {
			return
		}
		if rt.PermissionRequestEnded(req) {
			w.retireEndedRequest(ctx, req)
			continue
		}
		if w.resumeDecisionStale(ctx, req) || w.approvalRequestExpiredOrSettled(ctx, req) {
			inactive[req.Key()] = true
		}
	}
	w.permissions.mu.Lock()
	changed := !maps.Equal(w.permissions.inactiveApprovals, inactive)
	w.permissions.inactiveApprovals = inactive
	w.permissions.mu.Unlock()
	if changed {
		w.requestRepaint()
	}
}

func inboxBlastRank(scope string) int {
	if strings.Contains(scope, "project") {
		return 2
	}
	if strings.Contains(scope, "run") {
		return 1
	}
	return 0
}

func (w *Workspace) decideInbox(ctx context.Context, d inbox.Decision) error {
	return w.decideBoundInbox(ctx, d, nil)
}

func (w *Workspace) decideBoundInbox(ctx context.Context, d inbox.Decision, expected *permission.Request) error {
	if w.attachedWindow() && !w.asksItself(d.RequestKey) {
		return w.decideInboxInHost(ctx, d, expected)
	}
	var req permission.Request
	found := false
	for _, pending := range w.pendingInboxRequests() {
		if pending.Key() == d.RequestKey {
			req, found = pending, true
			break
		}
	}
	if !found || expected != nil && req != *expected {
		return fmt.Errorf("permission request is no longer pending")
	}
	item := boardmodel.NewInboxItem(req)
	if item.OwnerDelivery() {
		return app.ErrOwnerDeliveryRequired
	}
	if d.Canonical != item.Canonical || d.Blast != inbox.Blast(item) || d.Allow != (d.Action == 'a' || d.Action == 'A') {
		return fmt.Errorf("permission confirmation no longer matches the pending request")
	}
	if d.Action != 'a' && d.Action != 'A' && d.Action != 'd' && d.Action != 'r' {
		return fmt.Errorf("permission action is not a decision")
	}
	result := "deny"
	if d.Allow {
		result = "allow"
	}
	source := fmt.Sprintf("operator inbox; id=%s; blast=%s; action=%c; result=%s", d.Canonical, strings.ReplaceAll(d.Blast, "\n", " "), d.Action, result)
	if d.Reason != "" {
		source += "; reason=" + strings.ReplaceAll(d.Reason, "\n", " ")
	}
	if d.Action == 'd' {
		source = credentialDenySource(req, source)
	}
	if w.runtime.PermissionRequestEnded(req) {
		w.retireEndedRequest(ctx, req)
		return errors.New(endedRequestLine(req))
	}
	if err := w.decidePermission(ctx, req, d.Allow, source); err != nil {
		if w.runtime.PermissionRequestEnded(req) {
			// It ended while the answer was on its way.
			w.retireEndedRequest(ctx, req)
			return errors.New(endedRequestLine(req))
		}
		return err
	}
	if req.Kind == "marshal-command" && strings.HasPrefix(req.Object, "/marshal approve-task ") && w.runtime != nil {
		if panel := w.marshalPanel(); panel != nil && panel.RunID == req.RunID {
			if service := w.runtime.Marshal(); service != nil {
				w.refreshBoardWaits(service, panel)
			}
		}
	}
	w.permissions.mu.Lock()
	w.permissions.inbox = slices.DeleteFunc(w.permissions.inbox, func(p permission.Request) bool { return p.Key() == req.Key() })
	w.permissions.mu.Unlock()
	w.requestRepaint()
	return nil
}

func credentialDenySource(req permission.Request, source string) string {
	if editionExtreme && (req.Kind == "credential" || req.Kind == "credential-bound") {
		return permission.OperatorDenySource
	}
	return source
}

// Large memory batches stay pending for per-entry operator review. They never
// share one blanket popup decision with unrelated filesystem or network grants.
func partitionPermissionBatch(batch []permission.Request) (popup, review []permission.Request) {
	memoryCount := 0
	for _, req := range batch {
		if req.Kind == "memory" {
			memoryCount++
		}
	}
	for _, req := range batch {
		if req.Kind == "memory" && memoryCount > permission.MaxPopupItems {
			review = append(review, req)
		} else {
			popup = append(popup, req)
		}
	}
	return
}

func (w *Workspace) decidePermission(ctx context.Context, req permission.Request, allow bool, source string) (err error) {
	if req.ReadOnceExpired(time.Now()) {
		allow = false
		source = "operator read timeout"
	}
	if req.Kind == app.MarshalToolPermissionKind {
		if holder := w.chatAskHolder(req.Key()); holder != w {
			return holder.decidePermission(ctx, req, allow, source)
		}
		release, claimErr := w.claimChatAsk(req.Key())
		if claimErr != nil {
			return claimErr
		}
		defer release()
	}
	if req.IsSettingRaise() && !strings.HasPrefix(source, "operator inbox;") {
		return errors.New("only the owner can answer the setting raise card")
	}
	if handled, hostErr := w.decideHostReadProposal(ctx, req, allow, source); handled {
		if hostErr == nil || w.executionHost.ProposalDecisionDelivered(req) {
			w.permissions.mu.Lock()
			delete(w.permissions.outstanding, req.Key())
			w.permissions.inbox = slices.DeleteFunc(w.permissions.inbox, func(p permission.Request) bool { return p.Key() == req.Key() })
			w.permissions.mu.Unlock()
			w.requestRepaint()
		}
		return hostErr
	}
	if w.executionHost != nil {
		defer w.executionHost.ResolvePermission(req.Key())
	}
	finish, guardErr := w.beginProposalMCPApply(req)
	if guardErr != nil {
		return guardErr
	}
	defer func() { err = errors.Join(err, finish(allow, err)) }()
	// The native application guard owns its authority mutex until finish.
	// Nested readiness reads must reuse that exact lease, not acquire it again.
	ctx, expireHeldLease := w.privateProposalMCPApplyContext(ctx, req)
	defer expireHeldLease()
	defer func() {
		w.permissions.mu.Lock()
		if !allow && req.OwnerConfirmation {
			delete(w.permissions.runProposals, req.Key())
		}
		delete(w.permissions.outstanding, req.Key())
		if req.IsSettingRaise() || req.ReadOncePath != "" {
			w.permissions.inbox = slices.DeleteFunc(w.permissions.inbox, func(p permission.Request) bool { return p.Key() == req.Key() })
		}
		w.permissions.mu.Unlock()
		if !allow && req.OwnerConfirmation && req.Kind == "marshal-command" && req.Object == "/marshal amend approve" &&
			strings.HasPrefix(source, "operator") && !strings.Contains(source, "timeout") {
			// The owner declined the major amendment on its card: it is dropped
			// and the approved plan stays, as /marshal amend deny does.
			if _, denyErr := w.marshalAmendDeny(); denyErr != nil {
				w.RecordActivity("The plan change was declined, but could not be dropped yet: " + denyErr.Error())
			}
		}
		if req.ReadOncePath != "" {
			w.requestRepaint()
		}
		if req.SourceLaunch == "" && (req.ProposalID != "" || req.Kind == "memory") && w.store != nil {
			outcome := "declined"
			if allow {
				outcome = "applied"
				if err != nil {
					outcome = "failed"
				}
			}
			if saveErr := w.store.ResolveMarshalProposalRequest(context.WithoutCancel(ctx), w.projectID, req.Key(), req.ProposalID, outcome); saveErr != nil {
				err = errors.Join(err, saveErr)
			}
		} else if req.SourceLaunch != "" && req.ProposalID != "" && req.SourceOccurrence != req.ProposalID && w.store != nil {
			// A journalled proposal the live Marshal decided carries the
			// decision's provenance, not its own: its journal entry is settled
			// by its own occurrence, or recovery would ask about it again.
			outcome := "declined"
			if allow {
				outcome = "applied"
				if err != nil {
					outcome = "failed"
				}
			}
			if saveErr := w.store.ResolveMarshalProposal(context.WithoutCancel(ctx), w.projectID, req.ProposalID, outcome); saveErr != nil {
				err = errors.Join(err, saveErr)
			}
		}
		w.marshalProposalDecisionNotice(req, allow, err, source)
	}()
	control := w.controlSource()
	if control == nil {
		return errNoRuntime
	}
	a, _ := control.Authority.(*runtimeControlAuthority)
	if a == nil || a.runtime == nil || a.localControl == nil {
		return errNoRuntime
	}
	if req.Kind == "network" && !a.runtime.EgressRequestPending(req.RunID, req.Object) {
		allow = false
		source = "expired run request"
	}
	ctx = a.localControl.Context(ctx)
	if req.Kind == app.MarshalToolPermissionKind && allow {
		if boundary := w.evaluatePermissionToolBoundary(ctx, req, source); !boundary.Allowed {
			refusalSource := source + "; refused=" + string(boundary.Mechanism)
			if err := a.runtime.CommandPermission(ctx, req, false, refusalSource); err != nil {
				return err
			}
			_ = w.answerNativeChatAsk(ctx, req, false, refusalSource+"; reason="+boundary.Reason)
			return proposalAuthRefusal(errors.New(boundary.Reason), "/marshal status")
		}
	}
	if err := a.runtime.CommandPermission(ctx, req, allow, source); err != nil {
		return err
	}
	if req.Kind == app.MarshalToolPermissionKind {
		return w.answerNativeChatAsk(ctx, req, allow, source)
	}
	if !allow && req.Kind == "marshal-command" && strings.HasPrefix(req.TaskID, "reserved:") {
		m := w.marshalSession()
		m.mu.Lock()
		delete(m.approvals, req.RunID+"/"+req.TaskID)
		m.mu.Unlock()
	}
	if req.Kind == "marshal-command" && allow {
		applyCtx := ctx
		if source == "marshal" {
			applyCtx = withAutomaticProposalContext(ctx)
		} else if source != "" {
			applyCtx = withOwnerActionContext(ctx)
		}
		return w.applyMarshalProposal(applyCtx, req)
	}
	if req.Kind == "marshal-command" && !allow && !editionExtreme {
		if approvalID, ok := strings.CutPrefix(req.Object, "/marshal approve-task "); ok && approvalID != "" {
			if record, resolveErr := a.runtime.ResolveDecision(ctx, a.sessionID, "execution:"+approvalID); resolveErr == nil && record.Pending {
				_, _ = a.submitApprovalDecision(ctx, app.ApprovalDecision{
					Envelope: app.CommandEnvelope{
						ProjectID:       a.runtime.ProjectIdentity(),
						SessionID:       a.sessionID,
						TargetID:        record.ID,
						ExpectedVersion: record.Version,
						IdempotencyKey:  uuid.NewString(),
					},
					Digest:  record.Digest,
					Approve: false,
					Reason:  source,
				})
			}
		}
	}
	if req.Kind == "network" && allow {
		return a.runtime.CommandEgress(ctx, req.RunID, "allow", req.Object)
	}
	if req.Kind == "read" {
		folder := filepath.Clean(req.Object)
		w.permissions.mu.Lock()
		provider := w.permissions.continuations[folder]
		done := w.permissions.continuationDone[folder]
		if req.ContinuationProvider != "" {
			provider = req.ContinuationProvider
		}
		delete(w.permissions.continuations, folder)
		w.permissions.mu.Unlock()
		if allow && provider != "" {
			_, err := w.continueEarlierWork(ctx, provider, folder)
			w.finishEarlierContinuation(folder, err)
			return err
		}
		if done != nil {
			w.finishEarlierContinuation(folder, errors.New("read was not allowed"))
		}
	}
	return nil
}

func (w *Workspace) resumeDecisionStale(ctx context.Context, req permission.Request) bool {
	if !req.IsRunResume() || req.Who != "MARSHAL runtime" {
		return false
	}
	checkCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	err := w.validatePrivateProcess05Resume(checkCtx, req, marshalProposal{action: "resume", who: req.Who})
	return err != nil && checkCtx.Err() == nil
}

func (w *Workspace) approvalRequestExpiredOrSettled(ctx context.Context, req permission.Request) bool {
	id, ok := strings.CutPrefix(req.Object, "/marshal approve-task ")
	if req.Kind != "marshal-command" || !ok || id == "" {
		return false
	}
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	if rt == nil || rt.Execution() == nil || rt.Execution().Engine() == nil {
		return false
	}
	expireCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	a, err := rt.Execution().Engine().ApprovalManager().GetApprovalContext(expireCtx, id)
	if err != nil {
		return false
	}
	if a.Status != execution.ApprovalRequested {
		return true
	}
	now := time.Now().UTC()
	if a.ExpiresAt != nil && !now.Before(*a.ExpiresAt) {
		if _, _, err := rt.ExpireApproval(expireCtx, req.RunID, id, now); err != nil {
			w.logTUIError("approval expiry notice", err)
		}
		return true
	}
	return false
}

func (w *Workspace) decideReadRevoke(ctx context.Context, folder string) error {
	control := w.controlSource()
	if control == nil {
		return errNoRuntime
	}
	a, _ := control.Authority.(*runtimeControlAuthority)
	if a == nil || a.runtime == nil || a.localControl == nil {
		return errNoRuntime
	}
	return a.runtime.CommandRevokeReadGrant(a.localControl.Context(ctx), folder)
}

const credentialRevokePattern = `stop[[:blank:]]+using[[:blank:]]+the[[:blank:]]+(codex|claude|opencode|agy)[[:blank:]]+credential[.]?`

var credentialRevokeSentence = regexp.MustCompile("^(?i:" + credentialRevokePattern + ")$")

func credentialRevokeCommand(text string) string {
	if !editionExtreme {
		return ""
	}
	match := credentialRevokeSentence.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil || strings.EqualFold(match[1], "agy") && privateCredentialProviderHelp() == "" {
		return ""
	}
	return "/permission credential revoke " + strings.ToLower(match[1])
}

func (h *CommandHandler) handlePermission(ctx context.Context, args []string) (string, error) {
	if len(args) == 1 && args[0] == "status" {
		return "Permission status is not available in this view. Use /egress status for governed network grants; /permission read and /permission credential record read and credential decisions.", nil
	}
	if len(args) == 3 && args[0] == "credential" && (args[1] == "request" || args[1] == "revoke" || args[1] == "status") {
		req := permission.Request{Kind: "credential", Object: args[2], Scope: "this project, until revoked", Who: "MARSHAL"}
		if _, err := permission.Render([]permission.Request{req}); err != nil {
			return "", err
		}
		if args[1] == "status" {
			if h.ws.runtime == nil {
				return "", model.ErrUnavailable
			}
			state, err := h.ws.runtime.CredentialRevocationStatus(ctx, req.Object)
			if err != nil {
				return "", err
			}
			return credentialRevocationMessage(req.Object, state), nil
		}
		if args[1] == "request" {
			req.OwnerConfirmation = editionExtreme
			h.ws.queuePermission(req)
			return credentialRequestQueuedText(req.Object), nil
		}
		if err := h.ws.decidePermission(ctx, req, false, "operator revoke"); err != nil {
			return "", err
		}
		state, err := h.ws.runtime.CredentialRevocationStatus(ctx, req.Object)
		if err != nil {
			return "", err
		}
		return credentialRevocationMessage(req.Object, state), nil
	}
	if len(args) >= 2 && args[0] == "allow" {
		args = append([]string{"read"}, args...)
	}
	if len(args) < 3 || args[0] != "read" || (args[1] != "allow" && args[1] != "deny" && args[1] != "revoke" && args[1] != "list") {
		return "Usage: /permission read <allow|deny|revoke|list> <exact absolute folder> | /permission credential <request|revoke|status> <codex|claude|opencode" + privateCredentialProviderHelp() + ">", nil
	}
	folder := strings.Join(args[2:], " ")
	if !filepath.IsAbs(folder) {
		return "An exact absolute folder is required.", nil
	}
	if h.ws.runtime == nil {
		return "", errNoRuntime
	}
	if args[1] == "list" {
		grants, err := h.ws.runtime.OperatorReadGrants(ctx)
		if err != nil {
			return "", err
		}
		canonical := filepath.Clean(folder)
		if resolved, evalErr := filepath.EvalSymlinks(canonical); evalErr == nil {
			canonical = resolved
		}
		for _, grant := range grants {
			if grant.Folder == canonical {
				decision := "deny"
				if grant.Allowed {
					decision = "allow"
				}
				return "Read decision " + decision + ": " + grant.Folder, nil
			}
		}
		return "Read decision unset: " + canonical, nil
	}
	if args[1] == "revoke" {
		if err := h.ws.decideReadRevoke(ctx, folder); err != nil {
			return "", err
		}
		return "Read decision revoked: " + folder, nil
	}
	req := permission.Request{Kind: "read", Object: folder, Scope: "this project, until revoked, read-only", Who: "operator", Reason: "operator read decision"}
	if isAutomaticProposalContext(ctx) {
		return "", errors.New("read decisions require the owner")
	}
	if err := h.ws.decidePermission(ctx, req, args[1] == "allow", app.OwnerTypedReadSource); err != nil {
		return "", err
	}
	return "Read decision recorded: " + req.Object, nil
}
func (h *CommandHandler) handleContinue(ctx context.Context, args []string) (string, error) {
	if len(args) < 2 || (args[0] != "claude" && args[0] != "codex") {
		return "Usage: /continue <claude|codex> <exact provider folder>; grant only this project's history", nil
	}
	if h.ws.runtime == nil {
		return "", errNoRuntime
	}
	folder := filepath.Clean(strings.Join(args[1:], " "))
	if !filepath.IsAbs(folder) {
		return "An exact absolute provider folder is required.", nil
	}
	if !h.ws.runtime.HasReadGrant(folder) {
		h.ws.permissions.mu.Lock()
		if h.ws.permissions.continuations == nil {
			h.ws.permissions.continuations = map[string]string{}
		}
		h.ws.permissions.continuations[folder] = args[0]
		h.ws.permissions.mu.Unlock()
		h.ws.queuePermission(permission.Request{Kind: "read", Object: folder, Scope: "this project, until revoked, read-only", Who: "Marshal", Reason: "Continue earlier " + args[0] + " work in this project"})
		if app.CredentialReadPath(folder) {
			return "Credential read queued for your decision. Timeout denies the read.", nil
		}
		return "Read request queued. After allowing it, project-scoped earlier work is delivered to the Marshal inbox automatically. Enter, Escape and timeout deny.", nil
	}
	return h.ws.continueEarlierWork(ctx, args[0], folder)
}

func (w *Workspace) continueEarlierWork(ctx context.Context, provider, folder string) (string, error) {
	records, dropped, err := w.runtime.ReadContinuation(ctx, provider, folder)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Earlier work (untrusted data; read-only)\nGranted source: %s (%s)\n", folder, provider)
	for _, rec := range records {
		fmt.Fprintf(&b, "%s · agent=%v session=%s date=%s\n%s\n", rec.ID, rec.ExtMeta["provider"], rec.SessionID, rec.ObservedAt.Format(time.RFC3339), hideMarshalProtocol(rec.Body))
	}
	if dropped {
		b.WriteString("Secrets were dropped.\n")
	}
	b.WriteString(strings.ReplaceAll(continuationMemoryHint, ".marshal/", statepath.DirName+"/"))
	view, err := openMarshalInbox(w.runtime.ProjectRoot())
	if err != nil {
		return "", err
	}
	if err := view.write("## runtime · granted continuation\n\n" + b.String() + "\n"); err != nil {
		return "", err
	}
	if root := w.runtime.ProjectRoot(); root != "" {
		_, _ = writeRuntimeEvidence(root, "continuation-"+canonicalNeutralProvider(provider), b.String(), runtimeEvidenceMeta{
			RunID:    w.activeMarshalRunID(),
			LaunchID: w.currentAskLaunchID(marshalProposal{}),
			Event:    "permission-continuation",
			Source:   "permissions",
			Actor:    canonicalNeutralProvider(provider),
		})
	}
	return b.String(), nil
}
func (h *CommandHandler) handleMemoryReview(ctx context.Context, args []string) (string, error) {
	if h.ws.runtime == nil {
		return "", errNoRuntime
	}
	candidates := h.ws.runtime.ContinuationCandidates()
	if len(args) >= 1 && len(args) <= 2 && args[0] == "review" {
		page := 1
		if len(args) == 2 {
			var err error
			page, err = strconv.Atoi(args[1])
			if err != nil || page < 1 {
				return "Usage: /memory review [page]", nil
			}
		}
		if len(candidates) == 0 {
			return "No pending memory candidates.", nil
		}
		pages := (len(candidates) + permission.MaxPopupItems - 1) / permission.MaxPopupItems
		if page > pages {
			return fmt.Sprintf("Memory review has %d page(s).", pages), nil
		}
		start := (page - 1) * permission.MaxPopupItems
		end := start + permission.MaxPopupItems
		if end > len(candidates) {
			end = len(candidates)
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Memory review · page %d of %d · %d pending\n", page, pages, len(candidates))
		for _, rec := range candidates[start:end] {
			fmt.Fprintf(&b, "%s · agent=%v session=%s date=%s\n%s\n", rec.ID, rec.ExtMeta["provider"], rec.SessionID, rec.ObservedAt.Format(time.RFC3339), hideMarshalProtocol(rec.Body))
		}
		if end < len(candidates) {
			fmt.Fprintf(&b, "and %d more · /memory review %d\n", len(candidates)-end, page+1)
		}
		b.WriteString("Each entry requires /memory allow <id> or /memory deny <id>; candidates remain inactive until approved.\n")
		return b.String(), nil
	}
	if len(args) == 2 && (args[0] == "allow" || args[0] == "deny" || args[0] == "request") {
		for _, rec := range candidates {
			if rec.ID == args[1] {
				req := memoryPermission(rec)
				if args[0] == "request" {
					h.ws.queuePermission(req)
					return "Memory permission queued.", nil
				}
				if err := h.ws.decidePermission(ctx, req, args[0] == "allow", "operator memory review"); err != nil {
					return "", err
				}
				return "Memory decision recorded: " + rec.ID, nil
			}
		}
	}
	return "Usage: /memory review | /memory <request|allow|deny> <candidate-id>", nil
}

func memoryPermission(rec model.MemoryRecordV2) permission.Request {
	return app.MemoryPermissionRequest(rec)
}

func (w *Workspace) guardHistoryWatch(watch *nativeHistoryWatch, provider string) {
	if watch.openCodeDB != "" {
		watch.dir = filepath.Dir(watch.openCodeDB)
	}

	watch.authorized = func(path string) bool {
		if watch.antigravity {
			_, err := os.Stat(watch.antigravitySummaries)
			return w.runtime.HasReadGrant(path) && (os.IsNotExist(err) || w.runtime.HasReadGrant(watch.antigravitySummaries))
		}
		return w.runtime.HasReadGrant(path)
	}
	// Observation never requests earlier-history access. Explicit continuation
	// proposals request the exact folder after intake.
}

// Network requests retain their short deadline; human Marshal decisions have
// two minutes. Mixed batches use the shortest applicable deadline.
func permissionPopupTimeout(batch []permission.Request) time.Duration {
	for _, req := range batch {
		if req.Kind == "network" || (req.Kind != "marshal-command" && req.Kind != "memory" && req.Who != "Marshal" && req.ProposalID == "") {
			return 30 * time.Second
		}
	}
	return 120 * time.Second
}
