//go:build !governed

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// PendingProjectContract is a project-contract draft the Marshal submitted
// that waits for the owner's "accept architecture": the Board shows it as
// an owner gate. It is read only; accepting stays the owner's chat message,
// bound by RecordProjectContractInstruction.
type PendingProjectContract struct {
	Occurrence string
	// MemoryRefreshed: Marshal offered this draft itself, in place of the one
	// that waited, after the owner confirmed a memory record one of its rules
	// restates (RefreshPendingProjectContract).
	MemoryRefreshed bool
	Launch          string
	ID              string
	Revision        int64
	Digest          string
	// Purpose is the contract's purpose, its one-line summary.
	Purpose string
	// Submitted is when the draft was admitted.
	Submitted time.Time
	// Contract is the canonical draft itself, as the Marshal submitted it.
	Contract projectcontext.Contract
}

// ReadPendingProjectContract finds the draft an owner "accept architecture"
// would bind to now, by the same rule RecordProjectContractInstruction
// binds: the newest project-contract submission (of launch, when launch is
// set) that is not yet accepted, whose expected version is the active
// contract's version. A draft the owner already instructed for is not
// pending: the owner's part is done and the Marshal's allow is next. found
// is false when nothing waits; a store without the Extreme proposal tables
// has nothing waiting.
func (s *Store) ReadPendingProjectContract(ctx context.Context, project projectcontext.ProjectBinding, launch string) (PendingProjectContract, bool, error) {
	if s == nil || s.db == nil || project.StorageID == "" {
		return PendingProjectContract{}, false, nil
	}
	q := `SELECT p.occurrence_id,p.launch_id,p.digest,p.payload,p.state,a.at FROM extreme_mcp_proposals p
	JOIN extreme_mcp_proposal_audit a ON a.sequence=(SELECT min(sequence) FROM extreme_mcp_proposal_audit WHERE project_id=p.project_id AND occurrence_id=p.occurrence_id AND state='admitted')
	WHERE p.project_id=?`
	args := []any{project.StorageID}
	if launch != "" {
		q += ` AND p.launch_id=?`
		args = append(args, launch)
	}
	q += ` ORDER BY a.sequence DESC LIMIT 64`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		if noSuchTable(err) {
			return PendingProjectContract{}, false, nil
		}
		return PendingProjectContract{}, false, err
	}
	type draft struct{ id, launch, digest, payload, state, at string }
	var found *draft
	for rows.Next() {
		var d draft
		if err = rows.Scan(&d.id, &d.launch, &d.digest, &d.payload, &d.state, &d.at); err != nil {
			rows.Close()
			return PendingProjectContract{}, false, err
		}
		var probe struct {
			Action string `json:"action"`
		}
		if json.Unmarshal([]byte(d.payload), &probe) == nil && probe.Action == "project-contract" {
			found = &d
			break
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil || found == nil {
		return PendingProjectContract{}, false, err
	}
	switch found.state {
	case "admitted", "answer_accepted", "applying":
	default:
		// committed, applied, expired, uncertain: nothing for the owner.
		return PendingProjectContract{}, false, nil
	}
	var sub ProjectContractSubmission
	if json.Unmarshal([]byte(found.payload), &sub) != nil || found.digest != mcpPayloadDigest(found.payload) {
		return PendingProjectContract{}, false, nil
	}
	c, err := sub.Contract.Canonical()
	if err != nil || c.Project != project {
		return PendingProjectContract{}, false, nil
	}
	digest, err := c.CanonicalDigest()
	if err != nil {
		return PendingProjectContract{}, false, nil
	}
	var current int64
	var currentID, currentDigest string
	err = s.db.QueryRowContext(ctx, `SELECT cas_version,coalesce(contract_id,''),coalesce(digest,'') FROM extreme_project_contract_active WHERE project_id=?`, project.CanonicalID).Scan(&current, &currentID, &currentDigest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) && !noSuchTable(err) {
		return PendingProjectContract{}, false, err
	}
	if current != sub.ExpectedVersion {
		// Accepted since, or drafted against another version: an owner
		// instruction would not bind to it.
		return PendingProjectContract{}, false, nil
	}
	if current > 0 && (c.ID != currentID || c.SupersedesDigest != currentDigest || strings.TrimSpace(c.RevisionReason) == "") {
		// A revision that does not supersede the accepted contract can never
		// be accepted, so it does not wait for the owner.
		return PendingProjectContract{}, false, nil
	}
	var instructed int
	// The owner's browser Accept covers the exact contract, not the launch
	// that carried it (any other instruction stays with its launch): an identical resubmission after a chat restart is already
	// accepted by the owner and does not ask again (consumeProjectContractInstructionTx).
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM extreme_project_contract_instructions WHERE project_id=? AND (launch_id=? OR substr(instruction_ref,1,8)='browser:') AND contract_id=? AND revision=? AND contract_digest=? AND inventory_digest=? AND expected_version=?`, project.StorageID, found.launch, c.ID, c.Revision, digest, c.ReviewedInventoryDigest, sub.ExpectedVersion).Scan(&instructed)
	if err != nil && !noSuchTable(err) {
		return PendingProjectContract{}, false, err
	}
	if instructed > 0 {
		return PendingProjectContract{}, false, nil
	}
	at, _ := time.Parse(time.RFC3339Nano, found.at)
	return PendingProjectContract{Occurrence: found.id, MemoryRefreshed: strings.HasPrefix(found.id, memoryRefreshPrefix), Launch: found.launch, ID: c.ID, Revision: c.Revision, Digest: digest, Purpose: strings.TrimSpace(c.Purpose), Submitted: at, Contract: c}, true, nil
}

func noSuchTable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table")
}

// ProjectContractProposalOutcome finds the newest project-contract
// submission whose canonical contract has digest and reports its proposal
// state and the reason recorded with it ("expired" with the reason a
// withdrawal gave, for example). found is false when no submission has it.
func (s *Store) ProjectContractProposalOutcome(ctx context.Context, project projectcontext.ProjectBinding, digest string) (state, reason string, found bool, err error) {
	if s == nil || s.db == nil || project.StorageID == "" || digest == "" {
		return "", "", false, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT payload,state,reason FROM extreme_mcp_proposals WHERE project_id=? ORDER BY rowid DESC LIMIT 256`, project.StorageID)
	if err != nil {
		if noSuchTable(err) {
			return "", "", false, nil
		}
		return "", "", false, err
	}
	defer rows.Close()
	for rows.Next() {
		var payload, st, why string
		if err = rows.Scan(&payload, &st, &why); err != nil {
			return "", "", false, err
		}
		var sub ProjectContractSubmission
		if json.Unmarshal([]byte(payload), &sub) != nil || sub.Action != "project-contract" {
			continue
		}
		c, cerr := sub.Contract.Canonical()
		if cerr != nil {
			continue
		}
		if d, derr := c.CanonicalDigest(); derr == nil && d == digest {
			return st, why, true, nil
		}
	}
	return "", "", false, rows.Err()
}

// memoryRefreshPrefix starts the occurrence ID of a refreshed draft.
const memoryRefreshPrefix = "refresh:"

// confirmedRuleReason is the reason a reference carries when the owner
// confirmed its record while the revision that restates it waited for Accept.
const confirmedRuleReason = "Confirmed by the owner while this revision waited for Accept; the architecture rule that restates it is binding."

// confirmedRuleOccurrence names that confirmation as the reference's acceptance.
const confirmedRuleOccurrence = "owner-memory-confirmed-rule"

// RefreshPendingProjectContract makes the revision that waits for the owner's
// Accept (ReadPendingProjectContract) pick up a memory record the owner
// confirmed since it was drafted, when one of its rules restates that record:
// the rule was shown as suggested and is confirmed now. The revision is
// re-based onto the current confirmed memory, the record is required as a
// binding constraint, and the result is journalled as the newest draft of the
// same launch. A record bound that way that the owner retired or corrected
// since is picked up the same way: it no longer binds (bindConfirmedRules).
// The refreshed digest differs from the waiting one, so a review page built
// from the older draft is refused by the Accept digest check until it shows
// the refreshed revision. refreshed is false, and nothing is written, when no
// revision waits or no such change touched one of its rules: any other memory
// change is re-based when the Accept is applied, and a rule change that lands
// only then is offered there. audienceFor gives the project contract owner
// audience of the draft's owner.
func (s *Store) RefreshPendingProjectContract(ctx context.Context, project projectcontext.ProjectBinding, launch string, audienceFor func(context.Context, string) (ProjectContextAudience, error), now time.Time) (pending PendingProjectContract, refreshed bool, err error) {
	if s == nil || s.db == nil || audienceFor == nil || now.IsZero() {
		return PendingProjectContract{}, false, projectcontext.ErrInvalid
	}
	pending, found, err := s.ReadPendingProjectContract(ctx, project, launch)
	if err != nil || !found || len(pending.Contract.Invariants) == 0 {
		return pending, false, err
	}
	seen, err := readMCPProposal(ctx, s.db, project.StorageID, pending.Occurrence)
	if err != nil {
		return pending, false, err
	}
	// The audience reads the store; it is resolved before the write
	// transaction, which then re-reads the exact same draft.
	audience, err := audienceFor(ctx, seen.Owner)
	if err != nil {
		return pending, false, err
	}
	if audience.Worker || audience.Actor != seen.Owner {
		return pending, false, projectcontext.ErrInvalid
	}
	// Nothing was confirmed or retired since the draft: nothing to refresh,
	// and nothing is written. This is every read but the one after a change.
	if _, current, err := s.ProjectContractInventory(ctx, project, audience); err != nil || current == pending.Contract.ReviewedInventoryDigest {
		return pending, false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return pending, false, err
	}
	defer tx.Rollback()
	// The draft, the memory and the offer are one transaction: a draft or a
	// record that changes under it fails the write, and nothing is offered.
	draft, err := readMCPProposal(ctx, tx, project.StorageID, seen.ID)
	if err != nil {
		return pending, false, err
	}
	if draft.Digest != seen.Digest || draft.State != "admitted" && draft.State != "answer_accepted" {
		// Being applied or settled meanwhile: nothing to refresh.
		return pending, false, nil
	}
	var sub ProjectContractSubmission
	if json.Unmarshal([]byte(draft.Payload), &sub) != nil || sub.Action != "project-contract" {
		return pending, false, nil
	}
	c, err := sub.Contract.Canonical()
	if err != nil || c.Project != project {
		return pending, false, nil
	}
	if digest, derr := c.CanonicalDigest(); derr != nil || digest != pending.Digest {
		return pending, false, nil
	}
	rebased, changed, _, err := rebaseProjectContractTx(ctx, tx, c, audience)
	if err != nil || !changed {
		return pending, false, err
	}
	inventory, err := readProjectContractInventory(ctx, tx, project, audience)
	if err != nil {
		return pending, false, err
	}
	// The same settlement the Accept makes (ApplyOwnerAcceptedProjectContract):
	// a rule confirmed since the draft binds, and one whose record the owner
	// retired or corrected since no longer does.
	rebased, bound, withdrawn, altered := bindConfirmedRules(c, rebased, inventory)
	if !altered {
		return pending, false, nil
	}
	if rebased, err = rebased.Canonical(); err != nil {
		return pending, false, err
	}
	digest, err := rebased.CanonicalDigest()
	if err != nil {
		return pending, false, err
	}
	sub.Contract = rebased
	payload, err := json.Marshal(sub)
	if err != nil {
		return pending, false, err
	}
	if len(payload) > projectcontext.MaximumContractSubmissionBytes {
		// It cannot be offered; the Accept-time re-base still applies.
		return pending, false, nil
	}
	// One offer per waiting draft and result: an identical contract the
	// planner submits later is its own draft, never mistaken for this one.
	key := mcpPayloadDigest(draft.ID + "\x00" + digest)[:32]
	offered := MCPProposal{ID: memoryRefreshPrefix + key, Launch: draft.Launch, Owner: draft.Owner, Provider: draft.Provider, Submission: "memory-refresh-" + key, Payload: string(payload)}
	_, created, err := s.admitMCPProposalTx(ctx, tx, project.StorageID, offered)
	if err != nil {
		return pending, false, err
	}
	if !created {
		// This draft was refreshed to this result before, and the offer is
		// settled or replaced since: it does not wait again.
		return pending, false, nil
	}
	if err = s.AppendEvent(ctx, tx, model.Event{ID: "project-contract-memory-refresh-offered-" + key, Type: "PROJECT_CONTRACT_MEMORY_REFRESH_OFFERED", ProjectID: project.StorageID, Timestamp: now.UTC(), Data: map[string]any{"draft_occurrence": draft.ID, "offered_occurrence": offered.ID, "waiting_digest": pending.Digest, "offered_digest": digest, "revision": rebased.Revision, "confirmed_rules": bound, "withdrawn_rules": withdrawn}}); err != nil {
		return pending, false, err
	}
	if err = tx.Commit(); err != nil {
		return pending, false, err
	}
	next, found, err := s.ReadPendingProjectContract(ctx, project, launch)
	if err != nil {
		return pending, false, err
	}
	if !found || next.Digest != digest {
		return pending, false, model.ErrConflict
	}
	return next, true, nil
}

// InterruptedContract returns only the latest initial draft lost with its
// planner. A withdrawal, a newer submission or an uncertain apply wins.
func (s *Store) InterruptedContract(ctx context.Context, project projectcontext.ProjectBinding) (ProjectContractSubmission, bool, error) {
	var payload, digest, state, reason string
	err := s.db.QueryRowContext(ctx, `SELECT payload,digest,state,reason FROM extreme_mcp_proposals
 WHERE project_id=? AND json_valid(payload) AND json_extract(payload,'$.action')='project-contract'
 ORDER BY rowid DESC LIMIT 1`, project.StorageID).Scan(&payload, &digest, &state, &reason)
	var sub ProjectContractSubmission
	if errors.Is(err, sql.ErrNoRows) || noSuchTable(err) {
		return sub, false, nil
	}
	if err != nil || state != "expired" || reason != "launch revoked" || digest != mcpPayloadDigest(payload) {
		return sub, false, err
	}
	if json.Unmarshal([]byte(payload), &sub) != nil || sub.Contract.Project != project || sub.ExpectedVersion != 0 || sub.Contract.Revision != 1 || sub.IntegrationCommit != "" {
		return sub, false, nil
	}
	return sub, true, nil
}
