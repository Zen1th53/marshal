//go:build !governed

package store

import (
	"context"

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

// SuggestedProjectInvariants are the invariants of c, by index, that restate
// a memory record the owner has not confirmed, with the record's ID.
func (s *Store) SuggestedProjectInvariants(ctx context.Context, storage string, invariants []string) (map[int]string, error) {
	if s == nil || s.db == nil || len(invariants) == 0 {
		return map[int]string{}, nil
	}
	rules, err := readUnconfirmedProjectRules(ctx, s.db, storage)
	if err != nil {
		return nil, err
	}
	return projectcontext.SuggestedInvariants(invariants, rules), nil
}
