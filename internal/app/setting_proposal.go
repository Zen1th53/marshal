package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

const SettingProposalActivity = "marshal-setting-proposal"

// PendingSettingRaise preserves the original comparison when a live submission
// is retried or rebound. An old answer must always refer to what was shown.
func (r *Runtime) PendingSettingRaise(ctx context.Context, req permission.Request) (permission.Request, error) {
	raw, err := r.store.PendingMarshalProposalRequest(ctx, r.ProjectID(), req.ProposalID)
	if err != nil || raw == "" {
		return permission.Request{}, err
	}
	var bound permission.Request
	if err := json.Unmarshal([]byte(raw), &bound); err != nil {
		return permission.Request{}, err
	}
	if !bound.IsSettingRaise() {
		return permission.Request{}, nil
	}
	if bound.Object != req.Object || bound.ProposalID != req.ProposalID {
		return permission.Request{}, model.ErrConflict
	}
	return bound, nil
}

// ApplyProposedSetting compares and commits against the same settings revision.
// A raise returns a request for the owner unless the answer covers the exact
// change. Inspect is used for proposals from sources without automatic authority.
func (r *Runtime) ApplyProposedSetting(ctx context.Context, req permission.Request, owner, inspect bool, begin func() error) (permission.Request, []store.SettingChange, error) {
	if !req.IsSettingProposal() {
		return permission.Request{}, nil, model.ErrInvalid
	}
	parts := strings.Split(req.Object, " ")
	if len(parts) != 4 || !proposalmcp.ValidSettingProposal(parts[2], parts[3]) {
		return permission.Request{}, nil, model.ErrInvalid
	}
	key, value := parts[2], parts[3]
	record, err := r.store.GetMarshalSettings(ctx, r.ProjectID())
	if err != nil {
		return permission.Request{}, nil, err
	}
	next, err := settingscatalog.Apply(record.Value, key, value)
	if err != nil {
		return permission.Request{}, nil, err
	}
	before, after := settingscatalog.Effective(record.Value, key), settingscatalog.Effective(next, key)
	if req.IsSettingRaise() && (!owner || req.ApprovalBinding != before) {
		return permission.Request{}, nil, fmt.Errorf("setting changed since the request was shown: %w", model.ErrConflict)
	}
	if settingLoosens(key, before, after) && !req.IsSettingRaise() {
		req.OwnerConfirmation = true
		req.ApprovalBinding = before
		req.Reason = fmt.Sprintf("The Marshal asks to raise %s from %s to %s", key, settingLimitLabel(key, before), settingLimitLabel(key, after))
		return req, nil, nil
	}
	if inspect {
		return permission.Request{}, nil, nil
	}
	if begin != nil {
		if err := begin(); err != nil {
			return permission.Request{}, nil, err
		}
	}
	if before == after {
		return permission.Request{}, nil, nil
	}
	_, changes, err := r.store.CommitMarshalSettings(ctx, r.ProjectID(), next, record.Revision, req.Who)
	return permission.Request{}, changes, err
}

func settingLoosens(key, before, after string) bool {
	if before == after {
		return false
	}
	switch key {
	case "acceptance-mode":
		rank := map[string]int{"marshal": 0, "marshal-then-user": 1, "user": 2}
		return rank[after] < rank[before]
	case "control":
		return after == "free"
	}
	old, _ := strconv.ParseInt(before, 10, 64)
	next, _ := strconv.ParseInt(after, 10, 64)
	if key == "rework-limit" {
		return next > old
	}
	return old != 0 && (next == 0 || next > old)
}

func settingLimitLabel(key, value string) string {
	if key != "rework-limit" && value == "0" {
		return "0 (unlimited)"
	}
	return value
}
