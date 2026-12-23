package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Stop ends the checks of every task and names each task once.
func TestStopNamesEveryTaskWhoseCheckRan(t *testing.T) {
	r := &Runtime{}
	causes := make(chan error, 4)
	for _, task := range []string{"order-2", "order-1", "", "order-2"} {
		if !r.backgroundChecks.startFor(t.Context(), task, func(ctx context.Context) {
			<-ctx.Done()
			causes <- context.Cause(ctx)
		}) {
			t.Fatal("a check did not start")
		}
	}
	if got := r.StopChecks(); !slices.Equal(got, []string{"order-1", "order-2"}) {
		t.Errorf("Stop names %q", got)
	}
	if err := r.backgroundChecks.wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if err := <-causes; !errors.Is(err, errCheckStoppedByOwner) {
			t.Errorf("a check ended with %v", err)
		}
	}
	if got := r.StopChecks(); got != nil {
		t.Errorf("a second Stop names %q", got)
	}
}

// stoppablePlanCheck is a service whose checks run until something ends them.
func stoppablePlanCheck(t *testing.T) (s *MarshalService, r *Runtime, base string, tasks []marshal.Task, started chan time.Time, told *[]string) {
	t.Helper()
	s, repo := marshalFixture(t, 1)
	r = &Runtime{}
	s.backgroundChecks = &r.backgroundChecks
	told = new([]string)
	s.RecordActivity = func(line string) { *told = append(*told, line) }
	started = make(chan time.Time, 1)
	s.GovernedCheck = func(ctx context.Context, _, _, _, _, command string) marshal.CommandRecord {
		deadline, _ := ctx.Deadline()
		started <- deadline
		<-ctx.Done()
		return marshal.CommandRecord{Command: command, ExitCode: -1, Output: "signal: killed"}
	}
	tasks = []marshal.Task{{PlanTaskID: "a", Worker: "worker", Mode: marshal.Governed, Files: []string{"a.txt"}, Checks: []marshal.Check{{Command: "test -f a.txt"}}}}
	return s, r, marshalGit(t, repo, "rev-parse", "HEAD"), tasks, started, told
}

// Stop while Marshal tries a plan's check on the unchanged project: the plan is
// not refused, so no model is asked to write the check again.
func TestStopDuringAPlansCheckIsNoFaultOfThePlan(t *testing.T) {
	s, r, base, tasks, started, told := stoppablePlanCheck(t)
	ended := make(chan error, 1)
	go func() { ended <- s.validatePlanChecks(t.Context(), "run", base, tasks, map[planCheckRun]string{}) }()
	<-started
	if got := r.StopChecks(); !slices.Equal(got, []string{"a"}) {
		t.Errorf("Stop names %q", got)
	}
	err := <-ended
	var refused *DraftRejection
	if !errors.Is(err, errCheckStoppedByOwner) || errors.As(err, &refused) {
		t.Fatalf("the plan's check ended with %v", err)
	}
	if len(*told) != 0 {
		t.Errorf("Activity says %q", *told)
	}
}

// The trial before an owner's edit is short, and one cut short refuses nothing.
func TestTrialOfAnEditedCheckIsShort(t *testing.T) {
	s, _, base, tasks, started, told := stoppablePlanCheck(t)
	trial := &ownerEditTrial{}
	began := time.Now()
	if err := s.validatePlanChecks(context.WithValue(t.Context(), ownerEditTrialKey{}, trial), "run", base, tasks, map[planCheckRun]string{}); err != nil {
		t.Fatalf("a trial that did not end in time refused the edit: %v", err)
	}
	if deadline := <-started; deadline.IsZero() || deadline.Sub(began) > ownerEditTrialLimit+time.Since(began) || trial.stopped || len(*told) != 0 {
		t.Errorf("the trial may run until %v, stopped %v, told %q", deadline.Sub(began), trial.stopped, *told)
	}
}
