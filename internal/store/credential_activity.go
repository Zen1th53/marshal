package store

import (
	"context"
	"time"
)

// CredentialActivity is the operator-facing part of a committed automatic grant.
type CredentialActivity struct {
	Provider string
	At       time.Time
}

func (s *Store) RecentCredentialActivity(ctx context.Context, projectID string) ([]CredentialActivity, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT json_extract(data_json, '$.object'), timestamp
		FROM audit_events
		WHERE project_id = ? AND event_type = 'PERMISSION_DECIDED'
		  AND json_extract(data_json, '$.automatic_credential_activity') = 1
		ORDER BY timestamp DESC, event_id DESC LIMIT 32`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var activity []CredentialActivity
	for rows.Next() {
		var note CredentialActivity
		var at string
		if err := rows.Scan(&note.Provider, &at); err != nil {
			return nil, err
		}
		note.At, err = time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return nil, err
		}
		activity = append(activity, note)
	}
	return activity, rows.Err()
}
