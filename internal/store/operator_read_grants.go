package store

import (
	"context"
	"fmt"
	"sort"
)

type OperatorReadGrant struct {
	Folder          string `json:"folder"`
	Allowed         bool   `json:"allowed"`
	OwnerCredential bool   `json:"-"`
}

func (s *Store) SetOperatorReadGrant(ctx context.Context, projectIdentity, folder string, allowed bool) error {
	return s.setOperatorReadGrant(ctx, projectIdentity, folder, allowed, false)
}

// SetOwnerCredentialReadGrant records a protected path explicitly allowed by the owner.
func (s *Store) SetOwnerCredentialReadGrant(ctx context.Context, projectIdentity, folder string) error {
	return s.setOperatorReadGrant(ctx, projectIdentity, folder, true, true)
}

func (s *Store) setOperatorReadGrant(ctx context.Context, projectIdentity, folder string, allowed, ownerCredential bool) error {
	if projectIdentity == "" || folder == "" {
		return fmt.Errorf("invalid operator read grant")
	}
	decision := 0
	if allowed {
		decision = 1
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin operator read grant: %w", err)
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO operator_read_grants(project_identity,folder,allowed,updated_at)
		VALUES(?,?,?,?) ON CONFLICT(project_identity,folder) DO UPDATE SET allowed=excluded.allowed,updated_at=excluded.updated_at`,
		projectIdentity, folder, decision, utcNow())
	if err != nil {
		return fmt.Errorf("persist operator read grant: %w", err)
	}
	if ownerCredential {
		_, err = tx.ExecContext(ctx, `INSERT INTO owner_credential_read_grants(project_identity,folder) VALUES(?,?) ON CONFLICT DO NOTHING`,
			projectIdentity, folder)
	} else {
		_, err = tx.ExecContext(ctx, `DELETE FROM owner_credential_read_grants WHERE project_identity=? AND folder=?`, projectIdentity, folder)
	}
	if err != nil {
		return fmt.Errorf("persist owner credential read authority: %w", err)
	}
	return tx.Commit()
}

func (s *Store) ListOperatorReadGrants(ctx context.Context, projectIdentity string) ([]OperatorReadGrant, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.folder,g.allowed,c.folder IS NOT NULL
		FROM operator_read_grants g LEFT JOIN owner_credential_read_grants c
		ON c.project_identity=g.project_identity AND c.folder=g.folder
		WHERE g.project_identity=? ORDER BY g.folder`, projectIdentity)
	if err != nil {
		return nil, fmt.Errorf("list operator read grants: %w", err)
	}
	defer rows.Close()
	var grants []OperatorReadGrant
	for rows.Next() {
		var grant OperatorReadGrant
		var allowed int
		if err := rows.Scan(&grant.Folder, &allowed, &grant.OwnerCredential); err != nil {
			return nil, fmt.Errorf("scan operator read grant: %w", err)
		}
		grant.Allowed = allowed == 1
		grants = append(grants, grant)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read operator read grants: %w", err)
	}
	sort.Slice(grants, func(i, j int) bool { return grants[i].Folder < grants[j].Folder })
	return grants, nil
}

func (s *Store) RevokeOperatorReadGrant(ctx context.Context, projectIdentity, folder string) error {
	if projectIdentity == "" || folder == "" {
		return fmt.Errorf("invalid operator read grant")
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM operator_read_grants WHERE project_identity=? AND folder=?`, projectIdentity, folder); err != nil {
		return fmt.Errorf("revoke operator read grant: %w", err)
	}
	return nil
}
