package marshal

import (
	"fmt"
	"time"
)

// Ceiling sets task and plan limits in the enclosing Budget field's unit:
// Tokens are token counts, WallTime is whole seconds, and Money is minor
// currency units (for example, cents). Zero means no limit.
type Ceiling struct {
	Task int64
	Plan int64
}

// Budget holds the approved wall-time ceilings. Tokens and Money are retained
// to decode and preserve historical settings, run snapshots and their digests.
type Budget struct {
	Tokens   Ceiling
	WallTime Ceiling
	Money    Ceiling
}

// Validate rejects ceilings the runtime cannot represent.
func (b Budget) Validate() error {
	if b.WallTime.Task < 0 || b.WallTime.Plan < 0 {
		return fmt.Errorf("negative budget ceiling")
	}
	return nil
}

// Amount distinguishes an unknown charge from a known zero charge.
type Amount struct {
	Value int64
	Known bool
}

// Charge records consumed tokens, elapsed wall time, and money.
type Charge struct {
	Tokens   Amount
	WallTime time.Duration
	Money    Amount
}

// BudgetResult reports exceeded wall-time ceilings.
type BudgetResult struct {
	TaskExceeded []string
	PlanExceeded []string
}

// CheckBudget reports wall-time usage beyond the approved task or plan ceiling.
func CheckBudget(b Budget, task, plan Charge) BudgetResult {
	var r BudgetResult
	if b.WallTime.Task > 0 && int64(task.WallTime/time.Second) > b.WallTime.Task {
		r.TaskExceeded = append(r.TaskExceeded, "wall_time")
	}
	if b.WallTime.Plan > 0 && int64(plan.WallTime/time.Second) > b.WallTime.Plan {
		r.PlanExceeded = append(r.PlanExceeded, "wall_time")
	}
	return r
}
