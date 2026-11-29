package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Zen1th53/marshal/internal/model"
)

// Reapply at a fresh ID because version 115 has two historical allocations.
func init() {
	registerCanonicalMigration(118, ddlMigration(`CREATE TABLE IF NOT EXISTS host_command_receipts (
 project_id TEXT NOT NULL, request_id TEXT NOT NULL, idempotency_key TEXT NOT NULL,
 digest TEXT NOT NULL, target_id TEXT NOT NULL, state INTEGER NOT NULL,
 PRIMARY KEY(project_id,request_id), UNIQUE(project_id,idempotency_key))`))
}

// HostCommandReceipt journals admission before an execution goroutine starts.
// An accepted receipt after process loss is ambiguous and never auto-replayed.
type HostCommandReceipt struct {
	ProjectID, RequestID, IdempotencyKey, Digest, TargetID string
	State                                                  int
}

func (s *Store) HostCommandReceipt(ctx context.Context, project, id, key string) (HostCommandReceipt, error) {
	var r HostCommandReceipt
	err := s.db.QueryRowContext(ctx, `SELECT project_id,request_id,idempotency_key,digest,target_id,state FROM host_command_receipts WHERE project_id=? AND (request_id=? OR idempotency_key=?)`, project, id, key).Scan(&r.ProjectID, &r.RequestID, &r.IdempotencyKey, &r.Digest, &r.TargetID, &r.State)
	if errors.Is(err, sql.ErrNoRows) {
		return r, model.ErrNotFound
	}
	return r, err
}
func (s *Store) AdmitHostCommand(ctx context.Context, r HostCommandReceipt) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO host_command_receipts(project_id,request_id,idempotency_key,digest,target_id,state) VALUES(?,?,?,?,?,?)`, r.ProjectID, r.RequestID, r.IdempotencyKey, r.Digest, r.TargetID, r.State)
	return err
}
func (s *Store) FinishHostCommand(ctx context.Context, project, id string, state int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE host_command_receipts SET state=? WHERE project_id=? AND request_id=?`, state, project, id)
	return err
}
