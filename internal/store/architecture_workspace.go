package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Zen1th53/marshal/internal/archconform"
	"strings"

	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// Reapply at a fresh ID because version 115 has two historical allocations.
func init() {
	registerCanonicalMigration(117, ddlMigration(`CREATE TABLE IF NOT EXISTS architecture_workspace_records (
 project_id TEXT PRIMARY KEY,
 revision INTEGER NOT NULL,
 payload TEXT NOT NULL
 )`))
}

func readWorkspace(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, project string) (aw.Records, error) {
	var r aw.Records
	var raw string
	err := q.QueryRowContext(ctx, "SELECT payload FROM architecture_workspace_records WHERE project_id=?", project).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	} else if err == nil {
		err = json.Unmarshal([]byte(raw), &r)
	}
	r.Init()
	return r, err
}
func (s *Store) ReadArchitectureWorkspace(ctx context.Context, project string) (aw.Records, error) {
	return readWorkspace(ctx, s.db, project)
}
func (s *Store) updateWorkspace(ctx context.Context, project string, apply func(*aw.Records) error) (aw.Records, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return aw.Records{}, err
	}
	defer tx.Rollback()
	r, err := readWorkspace(ctx, tx, project)
	if err != nil {
		return r, err
	}
	before, _ := json.Marshal(r)
	if err = apply(&r); err != nil {
		return r, err
	}
	r.RefreshFindings()
	after, _ := json.Marshal(r)
	if string(before) != string(after) {
		r.Revision++
		after, _ = json.Marshal(r)
		_, err = tx.ExecContext(ctx, "INSERT INTO architecture_workspace_records(project_id,revision,payload) VALUES(?,?,?) ON CONFLICT(project_id) DO UPDATE SET revision=excluded.revision,payload=excluded.payload", project, r.Revision, string(after))
		if err != nil {
			return r, err
		}
	}
	return r, tx.Commit()
}
func (s *Store) SeedArchitectureWorkspace(ctx context.Context, project string, c projectcontext.Contract) (aw.Records, error) {
	return s.updateWorkspace(ctx, project, func(r *aw.Records) error { r.Seed(c); return nil })
}
func (s *Store) UpsertArchitectureFinding(ctx context.Context, project string, f aw.Finding) (aw.Records, error) {
	return s.updateWorkspace(ctx, project, func(r *aw.Records) error {
		if err := r.ValidateFinding(f); err != nil {
			return err
		}
		old, ok := r.Findings[f.ID]
		if ok {
			f.Created = old.Created
			f.Stale = old.Stale
			f.StaleReason = old.StaleReason
			f.Updated = old.Updated
			a, _ := json.Marshal(old)
			b, _ := json.Marshal(f)
			if string(a) == string(b) {
				return nil
			}
		} else {
			f.Created = utcNow()
		}
		f.Updated = utcNow()
		r.Findings[f.ID] = f
		return nil
	})
}
func (s *Store) EditArchitectureArea(ctx context.Context, project, id string, revision int64, members []aw.Member) (aw.Records, error) {
	return s.updateWorkspace(ctx, project, func(r *aw.Records) error {
		if r.Revision != revision {
			return fmt.Errorf("workspace changed")
		}
		a, ok := r.Areas[id]
		if !ok {
			return fmt.Errorf("unknown area")
		}
		if err := r.ValidateAnchor(id); err != nil {
			return err
		}
		if err := r.ValidateMembers(members); err != nil {
			return err
		}
		oldMembers, _ := json.Marshal(a.Members)
		newMembers, _ := json.Marshal(members)
		if string(oldMembers) != string(newMembers) {
			e := r.Elements[id]
			e.ChangedRevision = r.Revision + 1
			e.ChangedAt = utcNow()
			raw, _ := json.Marshal([]any{e.Key, e.Tombstone, members})
			e.Fingerprint = aw.StableID("content", string(raw))
			r.Elements[id] = e
		}
		a.Members = members
		a.Edited = true
		r.Areas[id] = a
		return nil
	})
}
func (s *Store) RenameArchitectureElement(ctx context.Context, project, id, key string, revision int64) (aw.Records, error) {
	return s.updateWorkspace(ctx, project, func(r *aw.Records) error {
		if r.Revision != revision {
			return fmt.Errorf("workspace changed")
		}
		return r.Rename(id, key)
	})
}

// AddArchitectureNote commits the revision check, note and replay key together.
func (s *Store) AddArchitectureNote(ctx context.Context, project, request, anchor, text string, revision int64) (aw.Records, error) {
	if request == "" || text == "" || len(text) > 8000 {
		return aw.Records{}, fmt.Errorf("invalid note")
	}
	return s.updateWorkspace(ctx, project, func(r *aw.Records) error {
		id := aw.StableID("note", request)
		if old, ok := r.Notes[id]; ok {
			if old.Anchor != anchor || old.Text != text {
				return fmt.Errorf("request reused")
			}
			return nil
		}
		if r.Revision != revision {
			return fmt.Errorf("workspace changed")
		}
		if err := r.ValidateAnchor(anchor); err != nil {
			return err
		}
		r.Notes[id] = aw.Note{ID: id, Anchor: anchor, Text: text, Created: utcNow()}
		return nil
	})
}

func (s *Store) ObserveArchitectureWorkspace(ctx context.Context, project string, c projectcontext.Contract, observations []aw.Finding) (aw.Records, error) {
	return s.observeArchitectureFindings(ctx, project, &c, observations)
}

// ObserveArchitectureFindings ingests a partial delivery without replacing the map.
func (s *Store) ObserveArchitectureFindings(ctx context.Context, project string, observations []aw.Finding) (aw.Records, error) {
	return s.observeArchitectureFindings(ctx, project, nil, observations)
}

func (s *Store) observeArchitectureFindings(ctx context.Context, project string, c *projectcontext.Contract, observations []aw.Finding) (aw.Records, error) {
	return s.updateWorkspace(ctx, project, func(r *aw.Records) error {
		contract := projectcontext.Contract{}
		if c != nil {
			contract = *c
			r.Seed(contract)
		} else if len(r.Elements) == 0 {
			r.Seed(contract)
		}
		ownership := archconform.NewMap(contract)
		for _, f := range observations {
			if _, known := r.Resolve(f.Part); !known && f.Edge == "" && f.Area == "" {
				file, _, _ := strings.Cut(f.Evidence, ":")
				if owner := ownership.Owner(file); owner != "" {
					f.Part = owner
				}
			}
			resolved, err := r.Observe(f)
			if err != nil {
				return err
			}
			resolved.EvidenceRevision = r.Revision + 1
			if old, ok := r.Findings[resolved.ID]; ok {
				resolved = aw.MergeObservation(old, resolved)
				if len(f.Provenance) == 0 {
					resolved.EvidenceRevision = old.EvidenceRevision
					resolved.EvidenceAt = old.EvidenceAt
				}
				resolved.Created = old.Created
				resolved.Updated = old.Updated
				resolved.Stale = old.Stale
				resolved.StaleReason = old.StaleReason
				a, _ := json.Marshal(old)
				b, _ := json.Marshal(resolved)
				if string(a) == string(b) {
					continue
				}
			} else {
				resolved.Created = utcNow()
			}

			resolved.Updated = utcNow()
			r.Findings[resolved.ID] = resolved
		}
		return nil
	})
}

// SetArchitectureFindingStatus checks the workspace revision in the same transaction.
func (s *Store) SetArchitectureFindingStatus(ctx context.Context, project, id, status, evidence string, revision int64) (aw.Records, error) {
	return s.updateWorkspace(ctx, project, func(r *aw.Records) error {
		if r.Revision != revision {
			return fmt.Errorf("workspace changed")
		}
		f, ok := r.Findings[id]
		if !ok {
			return fmt.Errorf("unknown finding")
		}
		f.Status = status
		if evidence != "" {
			f.Evidence = evidence
		}
		if (status == "fixed" || status == "verified") && strings.TrimSpace(evidence) == "" {
			return fmt.Errorf("closure requires evidence")
		}
		if err := r.ValidateFinding(f); err != nil {
			return err
		}
		f.Updated = utcNow()
		f.EvidenceRevision = r.Revision + 1
		f.EvidenceAt = f.Updated
		r.Findings[id] = f
		return nil
	})
}
