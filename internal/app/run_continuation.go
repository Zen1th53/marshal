package app

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// ErrRunWaitsForOwner refuses a step Marshal starts by itself on a run that
// only its owner may continue.
var ErrRunWaitsForOwner = errors.New("this run waits for its owner; Marshal does not continue it by itself")

// runContinuation is the authority of a step Marshal starts by itself: a
// resume once a limit has lifted, after a restart, or the retry of a stalled
// task. It lets one run go on with its own pipeline, as it would have without
// the interruption: build, review, merge into its integration branch, final
// check, and the delivery its owner then confirms.
//
// It is not the owner. Every command and card of the owner asks for the local
// owner (auth.LocalFromContext with localControlKey) and so refuses it. Only
// the pipeline's own reads accept it, through runPrincipal.
type runContinuation struct {
	runtime *Runtime
	runID   string
	// reader names the local account whose project records the run reads. The
	// records are bound to that name; it opens nothing else.
	reader string
}

type runContinuationKey struct{}

// ContinueByItself admits a step Marshal starts by itself on runID and returns
// the context it runs under. That context starts empty: no value of the
// caller, least of all an owner's authority, goes on with the run.
func (s *MarshalService) ContinueByItself(ctx context.Context, runID string) (context.Context, error) {
	run, _, err := s.load(ctx, runID)
	if err != nil {
		return nil, err
	}
	if !continuesByItself(run) {
		return nil, ErrRunWaitsForOwner
	}
	own := context.Background()
	if s.runtime == nil {
		return own, nil
	}
	stopped, err := s.runtime.process05Stopped(ctx, run)
	if err != nil {
		return nil, err
	}
	if stopped {
		return nil, ErrRunWaitsForOwner
	}
	reader, err := auth.LocalOwner(s.runtime.layout.RuntimeDir, s.runtime.ProjectIdentity())
	if err != nil {
		return nil, localOwnerRefusal(err)
	}
	return context.WithValue(own, runContinuationKey{}, runContinuation{runtime: s.runtime, runID: runID, reader: reader.ID()}), nil
}

// continuesByItself reports whether nothing in run waits for its owner. A
// pause is the owner's unless it is listed here, so a new kind of pause is
// never passed by accident.
func continuesByItself(run marshal.Run) bool {
	if run.CommandFence != "" {
		return false // a Stop or a pause is being carried out, or was cut off
	}
	p := run.Pause
	if p == nil {
		return run.State != marshal.AwaitingUser
	}
	if p.SafetyDecision() {
		return false
	}
	switch p.Code {
	case marshal.CodeProviderLimit, marshal.CodeProviderQuota:
		return true // the owner chose to wait for the reset
	case marshal.CodeApprovalWait, marshal.CodeMergeFailed:
		return true // the Marshal answered the question the run waited for
	}
	return p.Kind == "quota"
}

// process05Stopped reports whether the owner's Stop still holds the run's
// canonical execution. A lane left paused under a running root is continued by
// the run's own dispatch and does not count.
func (r *Runtime) process05Stopped(ctx context.Context, run marshal.Run) (bool, error) {
	parts, err := r.process05Runs(ctx, run)
	if err != nil || len(parts) == 0 {
		return false, err
	}
	return parts[0].State == execution.RunPaused && parts[0].StoppedByOperator, nil
}

// runPrincipal names whose project records a step of a run may read: the local
// owner's, or those of the run that continues by itself. runID is the run the
// step belongs to, "" where the step has only its plan.
func (r *Runtime) runPrincipal(ctx context.Context, runID string) (string, bool) {
	if r == nil {
		return "", false
	}
	if owner, ok := auth.LocalFromContext(ctx); ok && ctx.Value(localControlKey{}) == r && owner.ProjectID() == r.ProjectIdentity() {
		return owner.ID(), true
	}
	if own, ok := ctx.Value(runContinuationKey{}).(runContinuation); ok && own.runtime == r && own.reader != "" && (runID == "" || own.runID == runID) {
		return own.reader, true
	}
	return "", false
}

// waitedStep is the one Manual step that starts by itself: the owner chose to
// wait for a provider's reset. Every other step and task refuses it.
type waitedStep struct {
	runtime            *Runtime
	runID, stage, task string
}

type waitedStepKey struct{}

// waitedStepActor is who the journal names for such a step.
const waitedStepActor = "marshal-runtime"

// waitedStepContext is the authority of a step whose wait is over. Like the one
// of a run that continues by itself it starts empty and is not the owner.
func (r *Runtime) waitedStepContext(runID, taskID string, ask marshal.LimitAsk) (context.Context, error) {
	reader, err := auth.LocalOwner(r.layout.RuntimeDir, r.ProjectIdentity())
	if err != nil {
		return nil, localOwnerRefusal(err)
	}
	ctx := context.WithValue(context.Background(), runContinuationKey{}, runContinuation{runtime: r, runID: runID, reader: reader.ID()})
	return context.WithValue(ctx, waitedStepKey{}, waitedStep{r, runID, ask.WaitedStage(), taskID}), nil
}

func (r *Runtime) isWaitedStep(ctx context.Context, runID, stage, taskID string) bool {
	step, ok := ctx.Value(waitedStepKey{}).(waitedStep)
	return ok && step == waitedStep{r, runID, stage, taskID} && r.IsLifecycleOwner()
}

// IsWaitedStep reports the authority EndLimitWait gives.
func IsWaitedStep(ctx context.Context) bool { return ctx.Value(waitedStepKey{}) != nil }
