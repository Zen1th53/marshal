package app

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// A step Marshal starts by itself never takes on a run its owner stopped, or
// one that waits for an answer of the owner.
func TestHostRefusesToContinueARunThatWaitsForItsOwner(t *testing.T) {
	h, s := executionHostFixture(t)
	for name, wait := range map[string]func(*marshal.Run){
		"stop being carried out": func(r *marshal.Run) { r.CommandFence = "stop" },
		"stopped": func(r *marshal.Run) {
			r.State, r.Pause = marshal.AwaitingUser, &marshal.Pause{Code: marshal.CodeOperatorIntervention, Reason: "operator requested stop", ResumeState: marshal.Dispatching}
		},
		"safety card": func(r *marshal.Run) {
			r.State, r.Pause = marshal.AwaitingUser, &marshal.Pause{Kind: marshal.SafetyDecisionKind, Code: marshal.CodeSafetyProviderLimit, ResumeState: marshal.Dispatching}
		},
		"refused final check": func(r *marshal.Run) {
			r.State, r.Pause = marshal.AwaitingUser, &marshal.Pause{Code: marshal.CodeVerificationFailed, ResumeState: marshal.Verifying}
		},
	} {
		t.Run(name, func(t *testing.T) {
			run, rev, err := s.load(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			before := run
			wait(&run)
			if err := s.save(t.Context(), "run", run, rev); err != nil {
				t.Fatal(err)
			}
			for key, op := range map[string]control.MarshalResume{"resume": {ByItself: true}, "retry": {StalledTask: "a", StalledAttempt: 1}} {
				_, err = h.Submit(t.Context(), control.Command{RequestID: name + key, IdempotencyKey: name + key, TargetID: "run", Operation: op})
				if !errors.Is(err, ErrRunWaitsForOwner) {
					t.Fatalf("%s was admitted: %v", key, err)
				}
			}
			_, rev, err = s.load(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			if err := s.save(t.Context(), "run", before, rev); err != nil {
				t.Fatal(err)
			}
		})
	}
}
