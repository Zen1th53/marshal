package store

import (
	"context"
	"encoding/json"
	"fmt"

	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
)

func init() {
	registerCanonicalMigration(116, ddlMigration(`CREATE TABLE IF NOT EXISTS architecture_workspace_sets (
 project_id TEXT NOT NULL, kind TEXT NOT NULL, revision INTEGER NOT NULL,
 digest TEXT NOT NULL, payload TEXT NOT NULL,
 PRIMARY KEY(project_id,kind,revision)
 )`))
}

// AppendArchitectureSet uses the caller's exact parent as a compare-and-swap.
// There is deliberately no update or delete operation for stored revisions.
func (s *Store) AppendArchitectureSet(ctx context.Context, project string, set aw.ArchitectureSet) error {
	if err := set.Validate(); err != nil {
		return err
	}
	digest := set.Digest
	if err := set.Seal(); err != nil {
		return err
	}
	if digest != set.Digest {
		return fmt.Errorf("set digest mismatch")
	}
	raw, err := json.Marshal(set)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if set.Now != nil {
		var d string
		if err = tx.QueryRowContext(ctx, "SELECT digest FROM architecture_workspace_sets WHERE project_id=? AND kind=? AND revision=?", project, set.Now.Kind, set.Now.Revision).Scan(&d); err != nil {
			return err
		}
		if d != set.Now.Digest {
			return fmt.Errorf("NOW baseline changed")
		}
	}
	var count int
	if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM architecture_workspace_sets WHERE project_id=? AND kind=?", project, set.Kind).Scan(&count); err != nil {
		return err
	}
	if int64(count) != set.Revision-1 {
		return fmt.Errorf("set changed")
	}
	if set.Parent != nil {
		var d string
		if err = tx.QueryRowContext(ctx, "SELECT digest FROM architecture_workspace_sets WHERE project_id=? AND kind=? AND revision=?", project, set.Kind, set.Parent.Revision).Scan(&d); err != nil {
			return err
		}
		if d != set.Parent.Digest {
			return fmt.Errorf("parent changed")
		}

		var previousRaw string
		if err = tx.QueryRowContext(ctx, "SELECT payload FROM architecture_workspace_sets WHERE project_id=? AND kind=? AND revision=?", project, set.Kind, set.Parent.Revision).Scan(&previousRaw); err != nil {
			return err
		}
		var previous aw.ArchitectureSet
		if err = json.Unmarshal([]byte(previousRaw), &previous); err != nil {
			return err
		}
		for id, old := range previous.Records.Elements {
			current, ok := set.Records.Elements[id]
			if !ok || current.Kind != old.Kind {
				return fmt.Errorf("persistent element must survive or leave a tombstone")
			}
			for _, alias := range append([]string{old.Key}, old.Aliases...) {
				resolved, ok := set.Records.Resolve(alias)
				if !ok || resolved.ID != id {
					return fmt.Errorf("historical alias changed")
				}
			}
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO architecture_workspace_sets(project_id,kind,revision,digest,payload) VALUES(?,?,?,?,?)", project, set.Kind, set.Revision, set.Digest, string(raw))
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) ReadArchitectureSet(ctx context.Context, project, kind string, revision int64) (aw.ArchitectureSet, error) {
	var set aw.ArchitectureSet
	var raw string
	err := s.db.QueryRowContext(ctx, "SELECT payload FROM architecture_workspace_sets WHERE project_id=? AND kind=? AND revision=?", project, kind, revision).Scan(&raw)
	if err != nil {
		return set, err
	}
	if err = json.Unmarshal([]byte(raw), &set); err != nil {
		return set, err
	}
	expected := set.Digest
	if err = set.Seal(); err != nil {
		return set, err
	}
	if expected != set.Digest {
		return set, fmt.Errorf("corrupt set digest")
	}
	return set, nil
}
func (s *Store) ArchitectureSetHistory(ctx context.Context, project string) ([]aw.SetRef, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT kind,revision,digest FROM architecture_workspace_sets WHERE project_id=? ORDER BY kind,revision", project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []aw.SetRef{}
	for rows.Next() {
		var r aw.SetRef
		if err = rows.Scan(&r.Kind, &r.Revision, &r.Digest); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
