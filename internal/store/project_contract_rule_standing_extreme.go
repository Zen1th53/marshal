//go:build !governed

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// The standing an accepted contract's rules had when it was accepted: which
// invariants were suggestions (not enforced by the final check). One immutable
// row per accepted revision, created lazily by write paths only; readers run
// in read-only transactions and treat a missing table as "no row".
const ruleStandingSchema = `
CREATE TABLE IF NOT EXISTS extreme_project_contract_rule_standing (
 project_id TEXT NOT NULL, contract_id TEXT NOT NULL, revision INTEGER NOT NULL,
 suggested_json TEXT NOT NULL CHECK(json_valid(suggested_json)),
 origin TEXT NOT NULL CHECK(origin IN ('accept','activate','upgrade')),
 recorded_at TEXT NOT NULL,
 PRIMARY KEY(project_id,contract_id,revision)
);
CREATE TRIGGER IF NOT EXISTS extreme_project_contract_rule_standing_no_update BEFORE UPDATE ON extreme_project_contract_rule_standing BEGIN SELECT RAISE(ABORT,'immutable rule standing'); END;
CREATE TRIGGER IF NOT EXISTS extreme_project_contract_rule_standing_no_delete BEFORE DELETE ON extreme_project_contract_rule_standing BEGIN SELECT RAISE(ABORT,'immutable rule standing'); END;
`

// The standing a browser Accept showed at the click, keyed by the owner
// instruction that carries it; activation records it instead of the live set.
const acceptStandingSchema = `
CREATE TABLE IF NOT EXISTS extreme_project_contract_accept_standing (
 project_id TEXT NOT NULL, instruction_ref TEXT NOT NULL,
 suggested_json TEXT NOT NULL CHECK(json_valid(suggested_json)),
 PRIMARY KEY(project_id,instruction_ref)
);
CREATE TRIGGER IF NOT EXISTS extreme_project_contract_accept_standing_no_update BEFORE UPDATE ON extreme_project_contract_accept_standing BEGIN SELECT RAISE(ABORT,'immutable accept standing'); END;
CREATE TRIGGER IF NOT EXISTS extreme_project_contract_accept_standing_no_delete BEFORE DELETE ON extreme_project_contract_accept_standing BEGIN SELECT RAISE(ABORT,'immutable accept standing'); END;
`

func recordAcceptStandingTx(ctx context.Context, tx *sql.Tx, storage, ref string, suggested []int) error {
	if _, err := tx.ExecContext(ctx, acceptStandingSchema); err != nil {
		return err
	}
	raw, _ := json.Marshal(append([]int(nil), suggested...))
	_, err := tx.ExecContext(ctx, `INSERT INTO extreme_project_contract_accept_standing(project_id,instruction_ref,suggested_json) VALUES(?,?,?) ON CONFLICT DO NOTHING`, storage, ref, string(raw))
	return err
}

// readAcceptStanding returns the suggested indexes an Accept recorded; a
// missing table or row is "not found".
func readAcceptStanding(ctx context.Context, q projectContractQuery, storage, ref string) ([]int, bool, error) {
	if ref == "" {
		return nil, false, nil
	}
	var raw string
	err := q.QueryRowContext(ctx, `SELECT suggested_json FROM extreme_project_contract_accept_standing WHERE project_id=? AND instruction_ref=?`, storage, ref).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || noSuchTable(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var list []int
	if err = json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, false, err
	}
	return list, true, nil
}

// AcceptedProjectRuleStanding is the standing of an accepted contract's rules
// for a view: suggested is what the final check does not enforce (the same
// reader), confirmed is what an owner-confirmed record in force restates now.
// The confirmed mark is display only.
func (s *Store) AcceptedProjectRuleStanding(ctx context.Context, project projectcontext.ProjectBinding, c projectcontext.Contract) (suggested, confirmed map[int]string, err error) {
	if s == nil || s.db == nil || len(c.Invariants) == 0 {
		return map[int]string{}, map[int]string{}, nil
	}
	if c.Project.CanonicalID == "" {
		c.Project = project
	}
	if suggested, err = acceptedSuggestedInvariants(ctx, s.db, c); err != nil {
		return nil, nil, err
	}
	if confirmed, err = s.ConfirmedProjectInvariants(ctx, project.StorageID, c.Invariants); err != nil {
		return nil, nil, err
	}
	for i := range suggested {
		delete(confirmed, i)
	}
	return suggested, confirmed, nil
}

// recordRuleStandingTx stores the suggested set of a revision; the first
// record wins.
func recordRuleStandingTx(ctx context.Context, tx *sql.Tx, c projectcontext.Contract, suggested []int, origin string) error {
	if _, err := tx.ExecContext(ctx, ruleStandingSchema); err != nil {
		return err
	}
	sorted := append([]int{}, suggested...)
	sort.Ints(sorted)
	raw, _ := json.Marshal(sorted)
	_, err := tx.ExecContext(ctx, `INSERT INTO extreme_project_contract_rule_standing(project_id,contract_id,revision,suggested_json,origin,recorded_at) VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
		c.Project.CanonicalID, c.ID, c.Revision, string(raw), origin, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func readRuleStanding(ctx context.Context, q projectContractQuery, c projectcontext.Contract) (map[int]bool, bool, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT suggested_json FROM extreme_project_contract_rule_standing WHERE project_id=? AND contract_id=? AND revision=?`,
		c.Project.CanonicalID, c.ID, c.Revision).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || noSuchTable(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var list []int
	if err = json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, false, err
	}
	out := map[int]bool{}
	for _, i := range list {
		out[i] = true
	}
	return out, true, nil
}

// acceptedSuggestedInvariants is the one reader of an accepted contract's
// suggested rules: the frozen set when a row exists, whatever memory says now.
// Without a row (only a read-only view before a freeze) it is the live set.
func acceptedSuggestedInvariants(ctx context.Context, q projectContractQuery, c projectcontext.Contract) (map[int]string, error) {
	frozen, found, err := readRuleStanding(ctx, q, c)
	if err != nil {
		return nil, err
	}
	if !found {
		return suggestedProjectInvariants(ctx, q, c.Project.StorageID, c.Invariants)
	}
	out := map[int]string{}
	for i := range frozen {
		out[i] = ""
	}
	return out, nil
}

func suggestedIndexes(m map[int]string) []int {
	out := make([]int, 0, len(m))
	for i := range m {
		out = append(out, i)
	}
	sort.Ints(out)
	return out
}

// FreezeAcceptedRuleStanding records, for every accepted active contract with
// no standing row, the standing its rules have in memory now (origin
// 'upgrade'). Startup has no current project, so it skips unreadable contracts.
func (s *Store) FreezeAcceptedRuleStanding(ctx context.Context) error {
	return s.freezeAcceptedRuleStanding(ctx, "")
}

var unreadableContractWarnings sync.Map

func (s *Store) freezeAcceptedRuleStanding(ctx context.Context, currentProjectID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.project_id,r.contract_id,r.revision,r.contract_json FROM extreme_project_contract_active a JOIN extreme_project_contract_revisions r ON r.project_id=a.project_id AND r.contract_id=a.contract_id AND r.revision=a.revision WHERE a.bootstrap_state='accepted'`)
	if noSuchTable(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var contracts []projectcontext.Contract
	for rows.Next() {
		var revision struct {
			projectID, contractID string
			number                int64
		}
		var raw string
		if err := rows.Scan(&revision.projectID, &revision.contractID, &revision.number, &raw); err != nil {
			rows.Close()
			return err
		}
		var c projectcontext.Contract
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			if currentProjectID != "" && revision.projectID == currentProjectID {
				rows.Close()
				return err
			}
			if _, reported := unreadableContractWarnings.LoadOrStore(revision, struct{}{}); !reported {
				log.Printf("warning: skipping unreadable contract %q revision %d for project %q during rule-standing freeze", revision.contractID, revision.number, revision.projectID)
			}
			continue
		}
		contracts = append(contracts, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var missing []projectcontext.Contract
	for _, c := range contracts {
		if _, found, err := readRuleStanding(ctx, s.db, c); err != nil {
			return err
		} else if !found {
			missing = append(missing, c)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range missing {
		live, err := suggestedProjectInvariants(ctx, tx, c.Project.StorageID, c.Invariants)
		if err != nil {
			return err
		}
		if err = recordRuleStandingTx(ctx, tx, c, suggestedIndexes(live), "upgrade"); err != nil {
			return err
		}
	}
	return tx.Commit()
}
