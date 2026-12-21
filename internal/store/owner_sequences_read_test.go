package store

import "testing"

// The Board reads queued orders on every repaint. None of those reads may
// create the table, because that DDL waits for the SQLite writer lock.
func TestOwnerSequencesReadDoesNotCreateStorage(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	if orders, err := s.OwnerSequences(ctx, "project"); err != nil || len(orders) != 0 {
		t.Fatalf("empty orders: %v, %v", orders, err)
	}
	if orders, err := s.WaitingBoardOrders(ctx, "project", "", ""); err != nil || len(orders) != 0 {
		t.Fatalf("empty Board orders: %v, %v", orders, err)
	}
	if n, err := s.PendingDeferredOwnerOrders(ctx, "project", "run"); err != nil || n != 0 {
		t.Fatalf("empty pending orders: %d, %v", n, err)
	}
	if runs, err := s.DeferredOwnerOrderRuns(ctx, "project"); err != nil || len(runs) != 0 {
		t.Fatalf("empty order runs: %v, %v", runs, err)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE name='extreme_deferred_owner_orders'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("read created storage: %d, %v", count, err)
	}
	seq, err := s.QueueDeferredOwnerOrder(ctx, "project", DeferredOwnerOrder{Kind: OwnerSequenceKind, RunID: "run"})
	if err != nil {
		t.Fatal(err)
	}
	if orders, err := s.OwnerSequences(ctx, "project"); err != nil || len(orders) != 1 || orders[0].Seq != seq {
		t.Fatalf("queued orders: %v, %v", orders, err)
	}
	if n, err := s.PendingDeferredOwnerOrders(ctx, "project", "run"); err != nil || n != 1 {
		t.Fatalf("pending orders: %d, %v", n, err)
	}
	if runs, err := s.DeferredOwnerOrderRuns(ctx, "project"); err != nil || len(runs) != 1 || runs[0] != "run" {
		t.Fatalf("order runs: %v, %v", runs, err)
	}
	if _, err := s.QueueDeferredOwnerOrder(ctx, "project", DeferredOwnerOrder{Kind: "board/retry", RunID: "run", TaskID: "task"}); err != nil {
		t.Fatal(err)
	}
	if orders, err := s.WaitingBoardOrders(ctx, "project", "run", "task"); err != nil || len(orders) != 1 || orders[0].Kind != "board/retry" {
		t.Fatalf("Board orders: %v, %v", orders, err)
	}
}
