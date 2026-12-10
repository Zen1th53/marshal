//go:build !governed

package store

import (
	"context"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// readUnconfirmedProjectRules lists the project's memory records an agent
// saved that the owner has not confirmed (and has not rejected or retired):
// suggestions that are not binding until the owner confirms them.
func readUnconfirmedProjectRules(ctx context.Context, q projectContractQuery, storage string) ([]projectcontext.UnconfirmedRule, error) {
	rows, err := q.QueryContext(ctx, `SELECT memory_id,title,body FROM memory_records_v2 WHERE project_id=? AND memory_id NOT LIKE 'MEM-IMPORT-%'
	AND (lifecycle IN ('observed','candidate') OR (lifecycle IN ('durable','verified') AND authority NOT IN ('operator','policy')))
	ORDER BY memory_id LIMIT 512`, storage)
	if err != nil {
		if noSuchTable(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []projectcontext.UnconfirmedRule
	for rows.Next() {
		var r projectcontext.UnconfirmedRule
		if err := rows.Scan(&r.ID, &r.Title, &r.Body); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// readWithdrawnProjectRules lists the project's memory records the owner
// confirmed and then retired or corrected (tombstoned, rejected or replaced
// by a corrected record): a rule that only restates one of them is no longer
// confirmed, and is a suggestion again.
func readWithdrawnProjectRules(ctx context.Context, q projectContractQuery, storage string) ([]projectcontext.UnconfirmedRule, error) {
	return readProjectRules(ctx, q, `SELECT memory_id,title,body FROM memory_records_v2 WHERE project_id=? AND memory_id NOT LIKE 'MEM-IMPORT-%'
	AND lifecycle IN ('tombstoned','rejected','superseded') AND authority IN ('operator','policy')
	ORDER BY memory_id LIMIT 512`, storage)
}

// readConfirmedProjectRules lists the project's memory records the owner
// confirmed that are in force: the records a contract inventory lists.
func readConfirmedProjectRules(ctx context.Context, q projectContractQuery, storage string) ([]projectcontext.UnconfirmedRule, error) {
	return readProjectRules(ctx, q, `SELECT memory_id,title,body FROM memory_records_v2 WHERE project_id=?
	AND lifecycle IN ('durable','verified') AND authority IN ('operator','policy') ORDER BY memory_id LIMIT 512`, storage)
}

func readProjectRules(ctx context.Context, q projectContractQuery, query, storage string) ([]projectcontext.UnconfirmedRule, error) {
	rows, err := q.QueryContext(ctx, query, storage)
	if err != nil {
		if noSuchTable(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []projectcontext.UnconfirmedRule
	for rows.Next() {
		var r projectcontext.UnconfirmedRule
		if err := rows.Scan(&r.ID, &r.Title, &r.Body); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// suggestedProjectInvariants are the invariants, by index, that are
// suggestions and not binding rules, with the ID of the record each restates:
// an invariant that restates a memory record the owner has not confirmed, or
// one the owner confirmed and then retired or corrected. A retired or
// corrected record makes no suggestion of an invariant that a record the
// owner confirmed and that is in force restates too (a correction that still
// says what the rule says): that rule stays confirmed. A record the owner has
// not confirmed makes its invariant a suggestion whatever else restates it,
// as before.
func suggestedProjectInvariants(ctx context.Context, q projectContractQuery, storage string, invariants []string) (map[int]string, error) {
	rules, err := readUnconfirmedProjectRules(ctx, q, storage)
	if err != nil {
		return nil, err
	}
	suggested := projectcontext.SuggestedInvariants(invariants, rules)
	withdrawn, err := readWithdrawnProjectRules(ctx, q, storage)
	if err != nil {
		return nil, err
	}
	restated := projectcontext.RestatedInvariants(invariants, withdrawn)
	if len(restated) == 0 {
		return suggested, nil
	}
	confirmed, err := readConfirmedProjectRules(ctx, q, storage)
	if err != nil {
		return nil, err
	}
	inForce := projectcontext.RestatedInvariants(invariants, confirmed)
	for i, id := range restated {
		if _, ok := suggested[i]; ok {
			continue
		}
		if _, ok := inForce[i]; !ok {
			suggested[i] = id
		}
	}
	return suggested, nil
}

// SuggestedProjectInvariants are the given invariants, by index, that are
// suggestions (suggestedProjectInvariants), with the restated record's ID.
func (s *Store) SuggestedProjectInvariants(ctx context.Context, storage string, invariants []string) (map[int]string, error) {
	if s == nil || s.db == nil || len(invariants) == 0 {
		return map[int]string{}, nil
	}
	return suggestedProjectInvariants(ctx, s.db, storage, invariants)
}

// ConfirmedProjectInvariants are the given invariants, by index, that are
// confirmed, with the record's ID: each restates a memory record the owner
// confirmed that is in force now. None of them is a suggested invariant
// (suggestedProjectInvariants). A rule that restates no such record binds as
// the architecture's own rule, but nobody confirmed it; a rule whose record
// the owner retired or corrected since is not confirmed any more.
func (s *Store) ConfirmedProjectInvariants(ctx context.Context, storage string, invariants []string) (map[int]string, error) {
	if s == nil || s.db == nil || len(invariants) == 0 {
		return map[int]string{}, nil
	}
	confirmed, err := readConfirmedProjectRules(ctx, s.db, storage)
	if err != nil {
		return nil, err
	}
	out := projectcontext.RestatedInvariants(invariants, confirmed)
	if len(out) == 0 {
		return out, nil
	}
	// A rule that also restates a record the owner has not confirmed is
	// suggested (suggestedProjectInvariants), so it is not listed here.
	rules, err := readUnconfirmedProjectRules(ctx, s.db, storage)
	if err != nil {
		return nil, err
	}
	for i := range projectcontext.SuggestedInvariants(invariants, rules) {
		delete(out, i)
	}
	return out, nil
}

// bindConfirmedRules settles, on rebased (contract c re-based onto the current
// confirmed memory, whose records are inventory), which memory records bind
// through a rule of c. A record the owner confirmed since c was drafted that a
// rule of c restates is required as a binding constraint: the rule was a
// suggestion and is confirmed now. What the planner classified itself keeps
// its class. A record Marshal bound that way earlier and that no longer
// restates a rule is carried as project context only. altered is true when a
// rule's binding changed against c, also when a record bound that way was
// retired (the re-base dropped it) or its content changed: the owner must
// review the result before it is applied. bound names the records newly
// bound, withdrawn those no longer bound.
func bindConfirmedRules(c, rebased projectcontext.Contract, inventory []model.MemoryRecordV2) (out projectcontext.Contract, bound, withdrawn []string, altered bool) {
	rules := confirmedRuleRecords(c.Invariants, inventory)
	drafted := map[string]projectcontext.MemoryRef{}
	for _, ref := range c.Required {
		drafted[ref.ID] = ref
	}
	out = rebased
	out.Required = append([]projectcontext.MemoryRef(nil), rebased.Required...)
	bound, withdrawn = []string{}, []string{}
	current := map[string]bool{}
	for i, ref := range out.Required {
		current[ref.ID] = true
		prior, was := drafted[ref.ID]
		// Marshal's own choices are settled again; the planner's are kept.
		if was && prior.AcceptanceOccurrence != rebaseMemoryOccurrence && prior.AcceptanceOccurrence != confirmedRuleOccurrence {
			continue
		}
		switch {
		case rules[ref.ID] && ref.Class == projectcontext.ContextOnly:
			ref.Class, ref.AcceptanceOccurrence, ref.Reason = projectcontext.Constraint, confirmedRuleOccurrence, confirmedRuleReason
			out.Required[i] = ref
			bound = append(bound, ref.ID)
		case !rules[ref.ID] && ref.AcceptanceOccurrence == confirmedRuleOccurrence:
			ref.Class, ref.AcceptanceOccurrence, ref.Reason = projectcontext.ContextOnly, rebaseMemoryOccurrence, rebaseMemoryReason
			out.Required[i] = ref
			withdrawn = append(withdrawn, ref.ID)
		case was && prior.AcceptanceOccurrence == confirmedRuleOccurrence && prior.ContentDigest != ref.ContentDigest:
			altered = true
		}
	}
	for _, prior := range c.Required {
		if prior.AcceptanceOccurrence == confirmedRuleOccurrence && !current[prior.ID] {
			withdrawn = append(withdrawn, prior.ID)
		}
	}
	return out, bound, withdrawn, altered || len(bound) > 0 || len(withdrawn) > 0
}

// confirmedRuleRecords are the IDs of the owner-confirmed records an
// invariant restates: each such rule is confirmed and binding.
func confirmedRuleRecords(invariants []string, confirmed []model.MemoryRecordV2) map[string]bool {
	rules := make([]projectcontext.UnconfirmedRule, 0, len(confirmed))
	for _, r := range confirmed {
		if projectcontext.EligibleAcceptedRecord(r) {
			rules = append(rules, projectcontext.UnconfirmedRule{ID: r.ID, Title: r.Title, Body: r.Body})
		}
	}
	out := map[string]bool{}
	for _, id := range projectcontext.RestatedInvariants(invariants, rules) {
		out[id] = true
	}
	return out
}
