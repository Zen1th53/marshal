package store

import "context"

// CountMemoryAwaiting is how many agent-saved project records wait for the
// owner's confirmation: the Memory view's AWAITING YOUR CONFIRMATION list.
func (s *Store) CountMemoryAwaiting(ctx context.Context, projectID string) (int, error) {
	if s == nil || s.db == nil || projectID == "" {
		return 0, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memory_records_v2 m WHERE m.project_id = ? AND `+memoryAwaitingSQL, projectID).Scan(&n)
	return n, err
}
