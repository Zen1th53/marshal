package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// hostRecovery keeps checkpoint and observation lifetime independent of clients.
type hostRecovery struct {
	runtime   *Runtime
	sessionID string
	mu        sync.Mutex
}

func (c *hostRecovery) hooks() SessionRecoveryHooks {
	return SessionRecoveryHooks{
		Freeze:  func(context.Context) (func(), error) { c.mu.Lock(); return c.mu.Unlock, nil },
		Observe: c.observe,
	}
}

// StartRecovery installs canonical observation once for this host session.
// Later clients retain the original checkpoint identity until host shutdown.
func (h *ExecutionHost) StartRecovery(sessionID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return model.ErrUnavailable
	}
	if h.recovery != nil {
		return nil
	}
	if sessionID == "" {
		return model.ErrInvalid
	}
	c := &hostRecovery{runtime: h.runtime, sessionID: sessionID}
	ctx, cancel := context.WithCancel(context.Background())
	h.recovery = c
	h.recoveryCancel = cancel
	h.runtime.SetWorkspaceRecoveryHooks(c.hooks())
	h.wg.Add(1)
	go func() { defer h.wg.Done(); c.run(ctx) }()
	return nil
}

// ExecutionHostActive reports startup-selected ownership to composition adapters.
func (r *Runtime) ExecutionHostActive() bool {
	r.ownerMu.Lock()
	defer r.ownerMu.Unlock()
	return r.executionHostActive
}

func (c *hostRecovery) observe(ctx context.Context, rec model.SessionRecovery) (model.SessionRecoveryBinding, MemoryReconcileRequest, bool, error) {
	if c.runtime == nil || c.runtime.store == nil {
		return model.SessionRecoveryBinding{}, MemoryReconcileRequest{}, false, model.ErrUnavailable
	}
	projectID := c.runtime.ProjectIdentity()
	root := c.runtime.ProjectRoot()
	binding := model.SessionRecoveryBinding{
		ProjectID:            projectID,
		ProjectRoot:          root,
		WorktreeDigest:       recoveryWorktreeDigest(ctx, root),
		ConstitutionVersion:  constitution.Current.String(),
		PolicyDigest:         "none",
		BudgetEvidenceDigest: "none",
	}
	if policy, err := c.runtime.store.GetActivePolicy(ctx); err == nil {
		binding.PolicyID = string(policy.Policy.ID)
		binding.PolicyVersion = int64(policy.Policy.Version)
		binding.PolicyDigest = string(policy.Binding.Digest)
	}

	sourceSession := rec.SourceSessionID
	if sourceSession == "" {
		sourceSession = c.sessionID
	}

	if goal, err := c.runtime.store.GetActiveGoalContract(ctx, sourceSession); err == nil {
		binding.GoalID = goal.ID
		binding.GoalRevision = goal.Revision
		binding.OriginalIntentDigest = goal.RequestDigest
		binding.GoalBudgetDigest = model.SessionRecoveryDigest(goal.BudgetLimits)
	} else if rec.Binding.GoalID != "" {
		if goal, err := c.runtime.store.GetGoalContract(ctx, rec.Binding.GoalID, rec.Binding.GoalRevision); err == nil {
			binding.GoalID = goal.ID
			binding.GoalRevision = goal.Revision
			binding.OriginalIntentDigest = goal.RequestDigest
			binding.GoalBudgetDigest = model.SessionRecoveryDigest(goal.BudgetLimits)
		}
	}

	if rec.Binding.PlanID != "" {
		if p, err := c.runtime.store.GetPlan(ctx, rec.Binding.PlanID, rec.Binding.PlanVersion); err == nil {
			binding.PlanID = p.ID
			binding.PlanVersion = p.Version
			binding.PlanDigest = rec.Binding.PlanDigest
		}
	} else if p, err := c.runtime.store.GetActivePlan(ctx, projectid.ID(projectID)); err == nil {
		binding.PlanID = p.ID
		binding.PlanVersion = p.Version
		binding.PlanDigest = model.SessionRecoveryDigest(p)
	}

	if rec.Binding.RunID != "" {
		if r, err := c.runtime.store.GetMarshalRun(ctx, projectID, rec.Binding.RunID); err == nil {
			binding.RunID = rec.Binding.RunID
			binding.RunVersion = r.Revision
			binding.RunDigest = rec.Binding.RunDigest
		}
	}

	if budget, err := c.runtime.store.GetBudgetTracker(ctx, sourceSession, binding.GoalID, binding.GoalRevision); err == nil && budget != nil {
		binding.BudgetEvidenceDigest = model.SessionRecoveryDigest(budget)
	} else if rec.Binding.BudgetEvidenceDigest != "" {
		binding.BudgetEvidenceDigest = rec.Binding.BudgetEvidenceDigest
	} else {
		binding.BudgetEvidenceDigest = "none"
	}

	stopped := VerifySourceProcessStopped(root, sourceSession, c.sessionID)
	return binding, MemoryReconcileRequest{ProjectID: projectID}, stopped, nil
}

// RecoveryWatch belongs to a single periodic checkpoint loop. Never use
// this hint to admit a recovery or action. Those read a fresh binding.
type RecoveryWatch struct {
	stamp      [2]int64
	repository [5]int64
	checked    time.Time
}

func (w *RecoveryWatch) Due(ctx context.Context, r *Runtime, session string, retry time.Time) bool {
	stamp, err := r.Store().ChangeStamp(ctx)
	repo := hostgit.ObservationStamp(r.ProjectRoot())
	now := time.Now()
	if err == nil && w.stamp == stamp && w.repository == repo && now.Sub(w.checked) < time.Minute && (retry.IsZero() || now.Before(retry) || !w.checked.Before(retry)) {
		return false
	}
	w.stamp, w.repository, w.checked = stamp, repo, now
	_, err = r.Store().GetActiveGoalContract(ctx, session)
	return !errors.Is(err, model.ErrGoalNotFound)
}

func (c *hostRecovery) run(ctx context.Context) {
	runtime := c.runtime
	root := runtime.ProjectRoot()
	sessionID := c.sessionID
	RecordSessionLiveness(root, sessionID)

	func() {
		defer func() {
			ClearSessionLiveness(root, sessionID)
		}()

		// Open local control only when the recovery binding may have changed.
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		var (
			changes        RecoveryWatch
			lastRecovery   model.SessionRecovery
			lastGeneration int64
			lastDigest     string
			lastBinding    model.SessionRecoveryBinding
			headLoaded     bool
			failedBinding  model.SessionRecoveryBinding
			retryAt        time.Time
		)

		for {
			select {
			case <-ctx.Done():
				if lastRecovery.ID != "" && lastRecovery.State == "recoverable" {
					closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					local, err := runtime.OpenLocalControl(closeCtx)
					if err == nil {
						opCtx := local.Context(closeCtx)
						service := runtime.WorkspaceRecovery(c.hooks())
						e := CommandEnvelope{
							ProjectID:       runtime.ProjectIdentity(),
							SessionID:       sessionID,
							TargetID:        lastRecovery.ID,
							ExpectedVersion: lastRecovery.Generation,
							IdempotencyKey:  fmt.Sprintf("close-%s-gen%d", sessionID, lastRecovery.Generation+1),
						}
						_, _ = service.Close(opCtx, e, lastRecovery.Digest)
					}
					cancel()
				}
				return
			case <-ticker.C:
				if !changes.Due(ctx, runtime, sessionID, retryAt) {
					continue
				}
				checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				local, err := runtime.OpenLocalControl(checkCtx)
				if err != nil {
					cancel()
					continue
				}
				opCtx := local.Context(checkCtx)
				binding, _, _, err := c.observe(opCtx, model.SessionRecovery{SourceSessionID: sessionID})
				if err != nil || binding.GoalID == "" {
					cancel()
					continue
				}
				if binding == lastBinding && lastRecovery.ID != "" {
					cancel()
					continue
				}

				// A refused checkpoint is not retried for the same binding until
				// the backoff passes; a changed binding is tried at once.
				if binding == failedBinding && time.Now().Before(retryAt) {
					cancel()
					continue
				}

				service := runtime.WorkspaceRecovery(c.hooks())
				targetID := fmt.Sprintf("recovery-%s", sessionID)
				// A restarted workspace keeps its session ID. Continue from the
				// stored head, or the first checkpoint replays an idempotency key
				// that already binds an earlier process's checkpoint.
				if !headLoaded {
					head, err := service.Get(opCtx, targetID, 0)
					if err == nil && head.SourceSessionID == sessionID {
						lastGeneration, lastDigest = head.Generation, head.Digest
						headLoaded = true
					} else if errors.Is(err, model.ErrNotFound) {
						headLoaded = true
					}
				}
				e := CommandEnvelope{
					ProjectID:       runtime.ProjectIdentity(),
					SessionID:       sessionID,
					TargetID:        targetID,
					ExpectedVersion: lastGeneration,
					IdempotencyKey:  fmt.Sprintf("checkpoint-%s-gen%d", sessionID, lastGeneration+1),
				}
				rec, err := service.Checkpoint(opCtx, e, binding, nil, lastDigest)
				if err == nil {
					lastRecovery = rec
					lastGeneration = rec.Generation
					lastDigest = rec.Digest
					lastBinding = binding
					failedBinding = model.SessionRecoveryBinding{}
				} else {
					failedBinding, retryAt = binding, time.Now().Add(30*time.Second)
					headLoaded = false
				}
				cancel()
			}
		}
	}()
}
func recoveryWorktreeDigest(ctx context.Context, root string) string {
	if cmd, err := hostgit.Command(ctx, root, "rev-parse", "HEAD"); err == nil {
		var out strings.Builder
		cmd.WaitDelay = 100 * time.Millisecond
		cmd.Stdout = &out
		if err := cmd.Run(); err == nil {
			if trimmed := strings.TrimSpace(out.String()); trimmed != "" {
				return trimmed
			}
		}
	}
	return model.SessionRecoveryDigest(root)
}
