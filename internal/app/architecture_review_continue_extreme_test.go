//go:build !governed

package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

type architectureChangeReviewer struct {
	marshalFakeModel
	first, second func() error
	calls         int
}

func (m *architectureChangeReviewer) Review(context.Context, marshal.Task, marshal.HandIn, marshal.Control) (marshal.Review, error) {
	m.calls++
	if m.calls == 1 {
		return marshal.Review{}, m.first()
	}
	return marshal.Review{}, m.second()
}

func TestAutoPolishReviewContinuesAfterOwnerAccept(t *testing.T) {
	for _, name := range []string{"active", "applying", "already applying", "pending"} {
		accept := name != "pending"
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r, _, _ := canonicalNativeBridgeFixture(t, true)
			writeRepoFile(t, r.ProjectRoot(), "app.js", "export const app = 1;\n")
			gitTest(t, r.ProjectRoot(), "add", "app.js")
			gitTest(t, r.ProjectRoot(), "commit", "-m", "Initial source")
			if _, err := r.RegisterProjectStructureDraft(ctx); err != nil {
				t.Fatal(err)
			}
			s, _ := marshalUserCloseFixture(t, 1)
			if _, err := s.StartPlanning(ctx, "run", "write file", marshal.Budget{}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Approve(ctx, "run"); err != nil {
				t.Fatal(err)
			}
			dispatch, err := s.Dispatch(ctx, "run", "a", "write file")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.CollectHandIn(ctx, "run", dispatch); err != nil {
				t.Fatal(err)
			}
			s.runtime = r
			changed := projectcontext.Changed("fixture review context")
			freshFailure := errors.New("fresh review refused the hand-in")
			recordAccept := func() {
				t.Helper()
				if _, _, err := r.store.RecordProjectContractInstruction(ctx, r.ProjectContractBinding(),
					"SESSION-required", StructureLaunch, "browser:applying-review", store.BrowserAcceptanceInstruction, time.Now().UTC().Add(time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			if name == "already applying" {
				recordAccept()
			}
			reviewer := &architectureChangeReviewer{
				marshalFakeModel: s.Model.(marshalFakeModel),
				first: func() error {
					switch name {
					case "active":
						acceptAutoArchitecture(t, r, StructureLaunch, "browser:auto-review")
					case "applying":
						recordAccept()
					}
					return changed
				},
				second: func() error { return freshFailure },
			}
			s.Model = reviewer
			continuing := false
			_, err = s.Execute(ctx, "run", marshalBrief, func(run marshal.Run) {
				if run.ArchitectureProgress != marshal.ArchitectureContinuing {
					return
				}
				if !continuing && (name == "applying" || name == "already applying") {
					if applied, err := r.ApplyOwnerAcceptedProjectContract(ctx); err != nil || !applied {
						t.Fatalf("owner acceptance applied=%t: %v", applied, err)
					}
				}
				continuing = true
			})
			if accept {
				if !continuing || reviewer.calls != 2 || !errors.Is(err, freshFailure) {
					t.Fatalf("continued=%t, review calls=%d, error=%v", continuing, reviewer.calls, err)
				}
			} else if continuing || reviewer.calls != 1 || !errors.Is(err, changed) {
				t.Fatalf("unaccepted revision continued=%t, review calls=%d, error=%v", continuing, reviewer.calls, err)
			}
		})
	}
}

// The final check restarts once on the fresh context when the owner's own
// architecture Accept is the only change; without an Accept it still stops.
func TestAutoFinalCheckRestartsAfterOwnerAccept(t *testing.T) {
	for _, accept := range []bool{true, false} {
		name := "unaccepted"
		if accept {
			name = "accepted"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r, _, _ := canonicalNativeBridgeFixture(t, true)
			writeRepoFile(t, r.ProjectRoot(), "app.js", "export const app = 1;\n")
			gitTest(t, r.ProjectRoot(), "add", "app.js")
			gitTest(t, r.ProjectRoot(), "commit", "-m", "Initial source")
			if _, err := r.RegisterProjectStructureDraft(ctx); err != nil {
				t.Fatal(err)
			}
			s, _ := marshalUserCloseFixture(t, 1)
			if _, err := s.StartPlanning(ctx, "run", "write file", marshal.Budget{}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Approve(ctx, "run"); err != nil {
				t.Fatal(err)
			}
			s.runtime = r
			changed := projectcontext.Changed("final check context")
			calls, continuing := 0, false
			err := s.retryAfterOwnerAccept(ctx, "run", func(run marshal.Run) {
				if run.ArchitectureProgress == marshal.ArchitectureContinuing {
					continuing = true
				}
			}, func() error {
				calls++
				if calls == 1 {
					if accept {
						acceptAutoArchitecture(t, r, StructureLaunch, "browser:auto-final")
					}
					return changed
				}
				return nil
			})
			if accept && (err != nil || calls != 2 || !continuing) {
				t.Fatalf("accepted: calls=%d continuing=%t err=%v", calls, continuing, err)
			}
			if !accept && (!errors.Is(err, changed) || calls != 1 || continuing) {
				t.Fatalf("unaccepted: calls=%d continuing=%t err=%v", calls, continuing, err)
			}
		})
	}
}
