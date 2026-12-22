package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/security"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// authorityWaitingForOwner records that an unanswered request now waits for
// the owner. It is evidence of a wait, never of a decision.
const authorityWaitingForOwner = "PERMISSION_WAITING_FOR_OWNER"

// UnansweredAuthority is what happens to a request nobody answered in time.
// There is deliberately no value that grants it: time alone gives nobody
// authority, in either edition.
type UnansweredAuthority int

const (
	// AuthorityAskAgain asks the Marshal the same request once more.
	AuthorityAskAgain UnansweredAuthority = iota
	// AuthorityWaitsForOwner stops asking the Marshal: the request stays
	// pending as one owner card.
	AuthorityWaitsForOwner
	// AuthorityNothingToDecide means that what the request was for is over
	// (the run ended, the sign-in window closed), so no answer could apply.
	AuthorityNothingToDecide
)

// OwnerSettlesUnanswered reports whether an unanswered request of this kind
// ends as an owner card. Every other kind keeps waiting for the Marshal.
func OwnerSettlesUnanswered(kind string) bool {
	switch kind {
	case "memory", "read", "network", "credential", "credential-bound":
		return true
	}
	return false
}

// SettleUnanswered decides the next step for a request that went unanswered
// for the given number of times, when it may be sent again at most redeliveries
// times.
func (r *Runtime) SettleUnanswered(req permission.Request, unanswered, redeliveries int) UnansweredAuthority {
	if !OwnerSettlesUnanswered(req.Kind) {
		return AuthorityAskAgain
	}
	if r != nil && !r.authorityStillWanted(req) {
		return AuthorityNothingToDecide
	}
	if unanswered > redeliveries {
		return AuthorityWaitsForOwner
	}
	return AuthorityAskAgain
}

func (r *Runtime) authorityStillWanted(req permission.Request) bool {
	switch req.Kind {
	case "network":
		return r.EgressRequestPending(req.RunID, req.Object)
	case "credential-bound":
		r.boundCredentials.mu.Lock()
		defer r.boundCredentials.mu.Unlock()
		lease := r.boundCredentials.byID[req.ApprovalBinding]
		return lease != nil && !lease.closed && !lease.decided && time.Now().Before(lease.expires)
	}
	return true
}

// HoldForOwner records that req waits for the owner, so that a restarted
// Marshal shows the card again instead of starting over. Holding a request
// that already waits records nothing more.
func (r *Runtime) HoldForOwner(ctx context.Context, req permission.Request, requestID, provider, cause string, unanswered int) error {
	if r == nil || r.store == nil {
		return model.ErrUnavailable
	}
	held, err := r.HeldForOwner(ctx, req)
	if err != nil || held {
		return err
	}
	id, err := model.NewID("EVENT-PERMISSION-OWNER-WAIT-")
	if err != nil {
		return err
	}
	reason := req.Reason
	if security.NewFirewall(security.FirewallConfig{}).ScanText(reason) != nil {
		reason = "Secrets were dropped."
	}
	return r.store.AppendEvent(ctx, nil, model.Event{ID: id, Type: authorityWaitingForOwner, ProjectID: r.ProjectID(), Timestamp: time.Now().UTC(), Data: map[string]any{
		"request_id": requestID, "request_key": authorityRequestKey(req), "kind": req.Kind, "object": req.Object, "scope": req.Scope,
		"requester": req.Who, "reason": reason, "run_id": req.RunID, "task_id": req.TaskID, "approval_binding": req.ApprovalBinding,
		"provider": provider, "cause": cause, "unanswered": unanswered,
	}})
}

// HeldForOwner reports whether req waits for the owner: it was recorded as
// waiting, no decision on it followed, and an answer could still apply.
func (r *Runtime) HeldForOwner(ctx context.Context, req permission.Request) (bool, error) {
	if r == nil || r.store == nil {
		return false, model.ErrUnavailable
	}
	if !OwnerSettlesUnanswered(req.Kind) || !r.authorityStillWanted(req) {
		return false, nil
	}
	events, err := r.store.ListEvents(ctx)
	if err != nil {
		return false, err
	}
	key, held := authorityRequestKey(req), false
	for _, event := range events {
		if event.ProjectID != r.ProjectID() {
			continue
		}
		switch event.Type {
		case authorityWaitingForOwner:
			held = held || event.Data["request_key"] == key
		case "PERMISSION_DECIDED":
			held = held && !decidesAuthority(event.Data, req)
		}
	}
	return held, nil
}

func authorityRequestKey(req permission.Request) string {
	sum := sha256.Sum256([]byte(req.Key()))
	return hex.EncodeToString(sum[:])
}

// decidesAuthority matches a recorded decision to its request. A decision on a
// standing sign-in is recorded for the provider as a whole, and one on a bound
// sign-in by its lease.
func decidesAuthority(decision map[string]any, req permission.Request) bool {
	if req.Kind == "credential-bound" {
		return req.ApprovalBinding != "" && decision["approval_binding"] == req.ApprovalBinding
	}
	if decision["kind"] != req.Kind || decision["object"] != req.Object {
		return false
	}
	return req.Kind == "credential" || decision["scope"] == req.Scope && decision["requester"] == req.Who &&
		decision["run_id"] == req.RunID && decision["task_id"] == req.TaskID
}
