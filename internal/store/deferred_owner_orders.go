package store

import (
	"context"
	"database/sql"
	"time"
)

// DeferredOwnerOrder is an owner command saved while a step ran on its run. It waits
// here, durably and in the order given, until that command reaches its safe
// point; the Marshal does not have to send it again.
type DeferredOwnerOrder struct {
	Seq   int64
	RunID string
	// Kind is the order's action. The board/ prefix identifies typed commands.
	Kind string
	// TaskID is the task the order names ("" for a new task).
	TaskID string
	// Payload contains the saved command and its arguments.
	Payload string
	// Command is the step the order waited for ("review", "merge", ...).
	Command string
	// State is "queued", "applying" (claimed by one drainer, nothing changed
	// yet, so a restart gives it back to the queue), "running" (its
	// application has started and cannot be repeated blindly), or the end:
	// "applied", "refused", "interrupted".
	State, Reason string
}

const deferredOwnerOrdersTable = `CREATE TABLE IF NOT EXISTS extreme_deferred_owner_orders(seq INTEGER PRIMARY KEY AUTOINCREMENT,project_id TEXT NOT NULL,run_id TEXT NOT NULL,kind TEXT NOT NULL,task_id TEXT NOT NULL,payload TEXT NOT NULL,command TEXT NOT NULL,state TEXT NOT NULL,reason TEXT NOT NULL DEFAULT '',at TEXT NOT NULL)`

// private additive storage, like the MCP proposal tables: created when first
// needed and ignored by runtimes that do not know it.
func (s *Store) initDeferredOwnerOrders(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, deferredOwnerOrdersTable)
	return err
}

// QueueDeferredOwnerOrder saves the order behind the ones already waiting on
// its run and returns its place.
func (s *Store) QueueDeferredOwnerOrder(ctx context.Context, project string, o DeferredOwnerOrder) (int64, error) {
	if err := s.initDeferredOwnerOrders(ctx); err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO extreme_deferred_owner_orders(project_id,run_id,kind,task_id,payload,command,state,at) VALUES(?,?,?,?,?,?,'queued',?)`,
		project, o.RunID, o.Kind, o.TaskID, o.Payload, o.Command, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ClaimDeferredOwnerOrder takes the oldest waiting order of the run, if no
// order of it is in an apply, and marks it applying so that no second drainer
// applies it twice.
func (s *Store) ClaimDeferredOwnerOrder(ctx context.Context, project, run string) (DeferredOwnerOrder, bool, error) {
	return s.claimDeferredOwnerOrder(ctx, project, run, "")
}

// ClaimDeferredBoardOrder takes the first waiting command for this task.
// A review or saved command on another task cannot block the claim.
func (s *Store) ClaimDeferredBoardOrder(ctx context.Context, project, run, task string) (DeferredOwnerOrder, bool, error) {
	return s.claimDeferredOwnerOrder(ctx, project, run, task)
}

func (s *Store) claimDeferredOwnerOrder(ctx context.Context, project, run, task string) (DeferredOwnerOrder, bool, error) {
	scope := " WHERE project_id=? AND run_id=? AND kind NOT LIKE 'board/%'"
	args := []any{project, run}
	if task != "" {
		scope = " WHERE project_id=? AND run_id=? AND kind LIKE 'board/%' AND task_id=?"
		args = append(args, task)
	}
	if err := s.initDeferredOwnerOrders(ctx); err != nil {
		return DeferredOwnerOrder{}, false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return DeferredOwnerOrder{}, false, err
	}
	defer tx.Rollback()
	var busy bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM extreme_deferred_owner_orders"+scope+" AND state IN ('applying','running'))", args...).Scan(&busy); err != nil || busy {
		return DeferredOwnerOrder{}, false, err
	}
	var o DeferredOwnerOrder
	err = tx.QueryRowContext(ctx, "SELECT seq,run_id,kind,task_id,payload,command FROM extreme_deferred_owner_orders"+scope+" AND state='queued' ORDER BY seq LIMIT 1", args...).
		Scan(&o.Seq, &o.RunID, &o.Kind, &o.TaskID, &o.Payload, &o.Command)
	if err == sql.ErrNoRows {
		return DeferredOwnerOrder{}, false, nil
	}
	if err != nil {
		return DeferredOwnerOrder{}, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE extreme_deferred_owner_orders SET state='applying' WHERE seq=?`, o.Seq); err != nil {
		return DeferredOwnerOrder{}, false, err
	}
	o.State = "applying"
	return o, true, tx.Commit()
}

// StartDeferredOwnerOrder records that the application of a claimed order has
// begun to change the run (it holds the run's writer). From here a restart
// cannot tell how far it got, so it is not applied again blindly.
func (s *Store) StartDeferredOwnerOrder(ctx context.Context, project string, seq int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE extreme_deferred_owner_orders SET state='running' WHERE project_id=? AND seq=? AND state='applying'`, project, seq)
	if err != nil {
		return err
	}
	changed, err := res.RowsAffected()
	if err == nil && changed != 1 {
		return sql.ErrNoRows
	}
	return err
}

// PendingDeferredOwnerOrders counts the orders of the run that wait or are
// being applied.
func (s *Store) PendingDeferredOwnerOrders(ctx context.Context, project, run string) (int, error) {
	if err := s.initDeferredOwnerOrders(ctx); err != nil {
		return 0, err
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM extreme_deferred_owner_orders WHERE project_id=? AND run_id=? AND kind NOT LIKE 'board/%' AND state IN ('queued','applying','running')`, project, run).Scan(&n)
	return n, err
}

// FinishDeferredOwnerOrder records how the order ended.
func (s *Store) FinishDeferredOwnerOrder(ctx context.Context, project string, seq int64, state, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE extreme_deferred_owner_orders SET state=?,reason=? WHERE project_id=? AND seq=? AND state IN ('queued','applying','running')`, state, reason, project, seq)
	return err
}

// RequeueDeferredOwnerOrder gives an order back to the queue when MARSHAL
// stopped while it was claimed but had not changed anything yet.
func (s *Store) RequeueDeferredOwnerOrder(ctx context.Context, project string, seq int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE extreme_deferred_owner_orders SET state='queued' WHERE project_id=? AND seq=? AND state='applying'`, project, seq)
	return err
}

// DeferredOwnerOrderRuns lists the runs that have orders waiting.
func (s *Store) DeferredOwnerOrderRuns(ctx context.Context, project string) ([]string, error) {
	if err := s.initDeferredOwnerOrders(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT run_id FROM extreme_deferred_owner_orders WHERE project_id=? AND kind NOT LIKE 'board/%' AND state='queued' ORDER BY run_id`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []string
	for rows.Next() {
		var run string
		if err := rows.Scan(&run); err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

// RecoverDeferredOwnerOrders runs once at start, when no apply of this
// project is alive. An order that was only claimed (MARSHAL stopped before it
// changed anything) goes back to the queue, in its place, to be applied by
// itself; it is returned as requeued. An order whose application had started
// is ended as interrupted, because what it did before the stop is not known,
// and is returned so the owner is told.
func (s *Store) RecoverDeferredOwnerOrders(ctx context.Context, project string) (requeued, interrupted []DeferredOwnerOrder, err error) {
	if err := s.initDeferredOwnerOrders(ctx); err != nil {
		return nil, nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT seq,run_id,kind,task_id,payload,command,state FROM extreme_deferred_owner_orders WHERE project_id=? AND state IN ('applying','running') ORDER BY seq`, project)
	if err != nil {
		return nil, nil, err
	}
	var open []DeferredOwnerOrder
	for rows.Next() {
		var o DeferredOwnerOrder
		if err := rows.Scan(&o.Seq, &o.RunID, &o.Kind, &o.TaskID, &o.Payload, &o.Command, &o.State); err != nil {
			rows.Close()
			return nil, nil, err
		}
		open = append(open, o)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	for _, o := range open {
		if o.State == "applying" {
			if err := s.RequeueDeferredOwnerOrder(ctx, project, o.Seq); err != nil {
				return requeued, interrupted, err
			}
			o.State = "queued"
			requeued = append(requeued, o)
			continue
		}
		if err := s.FinishDeferredOwnerOrder(ctx, project, o.Seq, "interrupted", "the application was interrupted before it ended"); err != nil {
			return requeued, interrupted, err
		}
		interrupted = append(interrupted, o)
	}
	return requeued, interrupted, nil
}

// WaitingBoardOrders returns queued Board commands across the project's runs.
// The same query supplies the Boards and checks for an earlier command on a
// given task during admission.
func (s *Store) WaitingBoardOrders(ctx context.Context, project, run, task string) ([]DeferredOwnerOrder, error) {
	if err := s.initDeferredOwnerOrders(ctx); err != nil {
		return nil, err
	}
	query := `SELECT run_id,kind,task_id,command FROM extreme_deferred_owner_orders
		WHERE project_id=? AND kind LIKE 'board/%' AND state IN ('queued','applying')`
	args := []any{project}
	if run != "" {
		query += " AND run_id=?"
		args = append(args, run)
	}
	if task != "" {
		query += " AND task_id=?"
		args = append(args, task)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY seq", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var orders []DeferredOwnerOrder
	for rows.Next() {
		var o DeferredOwnerOrder
		if err := rows.Scan(&o.RunID, &o.Kind, &o.TaskID, &o.Command); err != nil {
			return nil, err
		}
		orders = append(orders, o)
	}
	return orders, rows.Err()
}
