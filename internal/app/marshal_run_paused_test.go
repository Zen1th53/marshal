package app

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A dispatch stopped by the person's pause puts its task back to waiting with
// no rework; any other error is not a pause.
func TestParkPausedTask(t *testing.T) {
	s, _ := marshalFixture(t, 2)
	if _, err := s.StartPlanning(t.Context(), "park", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(t.Context(), "park"); err != nil {
		t.Fatal(err)
	}
	run, rev, err := s.load(t.Context(), "park")
	if err != nil {
		t.Fatal(err)
	}
	run.State, run.Tasks[0].State = marshal.Dispatching, marshal.Dispatched
	if err := s.save(t.Context(), "park", run, rev); err != nil {
		t.Fatal(err)
	}
	id := run.Tasks[0].PlanTaskID
	if handled, err := s.parkPausedTask(t.Context(), "park", MarshalDispatch{TaskID: id}, errors.New("worker failed")); handled || err != nil {
		t.Fatalf("a failure was taken for a pause: %v %v", handled, err)
	}
	if handled, err := s.parkPausedTask(t.Context(), "park", MarshalDispatch{TaskID: id}, errors.Join(ErrProcess05Paused, errors.New("observed"))); !handled || err != nil {
		t.Fatalf("park: %v %v", handled, err)
	}
	after, _, err := s.load(t.Context(), "park")
	if err != nil {
		t.Fatal(err)
	}
	if task := after.Tasks[0]; task.State != marshal.Queued || len(task.ReturnsByAgent) != 0 {
		t.Fatalf("parked task: %+v", task)
	}
	// No pause hold of a session waits for the person's resume here, so the
	// run waits for them instead of dispatching the task again and again:
	// a stop that says what is paused, not a failure or an escalation.
	if after.State != marshal.AwaitingUser || after.Pause == nil || after.Pause.Code != marshal.CodeExecutionPaused || after.Pause.ResumeState == "" {
		t.Fatalf("a parked task without a hold did not wait for the person: %s %+v", after.State, after.Pause)
	}
	if got := after.Pause.Reason; got != "You stopped part of the run, so "+id+" could not start. Nothing ran." {
		t.Fatalf("stop reason = %q", got)
	}
	if got := after.Pause.Resolutions; len(got) != 1 || got[0] != "Choose Ctrl+K Continue or use the Web Continue button." {
		t.Fatalf("Continue instructions = %v", got)
	}
}
