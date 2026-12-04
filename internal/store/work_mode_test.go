package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

func workModeTestGoal() model.GoalContract {
	return model.GoalContract{ID: "goal", SessionID: "session", ProjectID: "repository-identity",
		DesiredOutcome: "Document the project", Risk: model.R1, AuthoritySource: "owner"}
}

func workModeTestRun(state marshal.RunState) marshal.Run {
	return marshal.Run{PlanID: "plan", PlanVersion: 1, State: state, Settings: marshal.DefaultSettings()}
}

func TestProjectNeedsWorkModeChoice(t *testing.T) {
	for _, history := range []string{"empty", "choice", "legacy settings", "goal", "run"} {
		t.Run(history, func(t *testing.T) {
			st := openTestStore(t)
			marshalTestProject(t, st)
			ctx := t.Context()
			switch history {
			case "choice", "legacy settings":
				settings := marshal.DefaultSettings()
				if history == "choice" {
					settings.WorkMode = marshal.WorkModeAuto
				}
				if _, _, err := st.CommitMarshalSettings(ctx, "p", settings, 0, "owner"); err != nil {
					t.Fatal(err)
				}
			case "goal":
				g := workModeTestGoal()
				if err := st.SaveGoalContract(ctx, g, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := st.CancelGoalContract(ctx, g.SessionID, g.ID, 1, "Goal ended"); err != nil {
					t.Fatal(err)
				}
			case "run":
				if _, err := st.SetMarshalRun(ctx, "p", "run", workModeTestRun(marshal.Closed), 0); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := st.ProjectNeedsWorkModeChoice(ctx, "p"); err != nil || got != (history == "empty") {
				t.Fatalf("needs choice = %v, %v", got, err)
			}
		})
	}
}

func TestWorkModeWritersLockUntilGoalOrRunEnds(t *testing.T) {
	for _, activity := range []string{"goal", "paused run", "planning"} {
		t.Run(activity, func(t *testing.T) {
			st := openTestStore(t)
			marshalTestProject(t, st)
			ctx := t.Context()
			intent := webTestIntent()
			intent.Key, intent.Value = "work-mode", "auto"
			if _, err := st.AdmitWebSetting(ctx, intent); err != nil {
				t.Fatal(err)
			}
			g := workModeTestGoal()
			run := workModeTestRun(marshal.AwaitingUser)
			run.Pause = &marshal.Pause{Reason: "Waiting for the owner"}
			var releasePlanning func()
			switch activity {
			case "goal":
				if err := st.SaveGoalContract(ctx, g, 0); err != nil {
					t.Fatal(err)
				}
			case "paused run":
				if _, err := st.SetMarshalRun(ctx, "p", "run", run, 0); err != nil {
					t.Fatal(err)
				}
			case "planning":
				var err error
				releasePlanning, err = st.BeginWorkModeActivity(ctx, "p")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(releasePlanning)
			}
			settings := marshal.DefaultSettings()
			settings.WorkMode = marshal.WorkModeAuto
			if _, _, err := st.CommitMarshalSettings(ctx, "p", settings, 0, "owner"); !errors.Is(err, marshal.ErrWorkModeLocked) {
				t.Fatalf("TUI writer error = %v", err)
			}
			if _, err := st.ApplyWebSetting(ctx, intent); !errors.Is(err, marshal.ErrWorkModeLocked) {
				t.Fatalf("queued browser writer error = %v", err)
			}
			if _, err := st.RefuseWebSetting(ctx, intent, "stale_or_locked"); err != nil {
				t.Fatal(err)
			}
			intent.RequestID = "10112233445566778899aabbccddeeff"
			if _, err := st.AdmitWebSetting(ctx, intent); !errors.Is(err, marshal.ErrWorkModeLocked) {
				t.Fatalf("new browser admission error = %v", err)
			}
			switch activity {
			case "goal":
				if _, err := st.CancelGoalContract(ctx, g.SessionID, g.ID, 1, "Goal ended"); err != nil {
					t.Fatal(err)
				}
			case "paused run":
				run.State, run.Pause = marshal.Closed, nil
				if _, err := st.SetMarshalRun(ctx, "p", "run", run, 1); err != nil {
					t.Fatal(err)
				}
			case "planning":
				releasePlanning()
			}
			intent.Value = "manual"
			if _, err := st.AdmitWebSetting(ctx, intent); !errors.Is(err, marshal.ErrManualWorkModeUnavailable) {
				t.Fatalf("manual browser admission error = %v", err)
			}
			intent.Value = "auto"
			if _, err := st.AdmitWebSetting(ctx, intent); err != nil {
				t.Fatal(err)
			}
			if _, err := st.ApplyWebSetting(ctx, intent); err != nil {
				t.Fatal(err)
			}
			settings.WorkMode = marshal.WorkModeManual
			if _, _, err := st.CommitMarshalSettings(ctx, "p", settings, 1, "owner"); !errors.Is(err, marshal.ErrManualWorkModeUnavailable) {
				t.Fatalf("manual settings error = %v", err)
			}
			record, err := st.GetMarshalSettings(ctx, "p")
			if err != nil || record.Value.WorkMode != marshal.WorkModeAuto || record.Revision != 1 {
				t.Fatalf("settings = %+v, %v", record, err)
			}
		})
	}
}

func TestPlanningReservationReleasesWhileAnotherHandleIsWriting(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	st := openStoreFile(t, path)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	marshalTestProject(t, st)
	other := openStoreFile(t, path)
	release, err := st.BeginWorkModeActivity(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if active, err := other.HasActiveGoalOrRun(ctx, "p"); err != nil || !active {
		t.Fatalf("planning not visible through second handle: %v, %v", active, err)
	}
	p := storedPlan()
	run := workModeTestRun(marshal.Drafting)
	run.PlanID = p.ID
	if err := st.SaveMarshalPlanState(ctx, "p", "run", p, 0, run, 0, nil); err != nil {
		t.Fatal(err)
	}
	writer, err := other.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	release()
	if err := writer.Rollback(); err != nil {
		t.Fatal(err)
	}
	if active, err := other.HasActiveGoalOrRun(ctx, "p"); err != nil || !active {
		t.Fatalf("committed draft did not keep the lock: %v, %v", active, err)
	}
	if err := st.SaveMarshalPlanState(ctx, "p", "run", p.Cancel(p.UpdatedAt), p.Version, run, 1, nil); err != nil {
		t.Fatal(err)
	}
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeAuto
	if _, _, err := other.CommitMarshalSettings(ctx, "p", settings, 0, "owner"); err != nil {
		t.Fatalf("ended draft left a reservation behind: %v", err)
	}
}

func TestWorkModeAndGoalAdmissionSerializeAcrossStoreHandles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	goalStore := openStoreFile(t, path)
	ctx := t.Context()
	if err := goalStore.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	marshalTestProject(t, goalStore)
	settingsStore := openStoreFile(t, path)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeAuto

	start := make(chan struct{})
	goalDone := make(chan error, 1)
	settingsDone := make(chan error, 1)
	go func() {
		<-start
		goalDone <- goalStore.SaveGoalContract(ctx, workModeTestGoal(), 0)
	}()
	go func() {
		<-start
		_, _, err := settingsStore.CommitMarshalSettings(ctx, "p", settings, 0, "owner")
		settingsDone <- err
	}()
	close(start)
	if err := <-goalDone; err != nil {
		t.Fatal(err)
	}
	settingErr := <-settingsDone
	record, err := settingsStore.GetMarshalSettings(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case settingErr == nil && record.Value.WorkMode == marshal.WorkModeAuto && record.Revision == 1:
	case errors.Is(settingErr, marshal.ErrWorkModeLocked) && record.Value.WorkMode == marshal.WorkModeUnset && record.Revision == 0:
	default:
		t.Fatalf("unordered admission: settings = %+v, write error = %v", record, settingErr)
	}
}

func TestWorkModeUnlocksWhenBoundGoalIsDelivered(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	ctx := t.Context()
	p := storedPlan()
	g := workModeTestGoal()
	g.ID, g.ProjectID = p.Goal.GoalID, string(p.ProjectID)
	if err := st.SaveGoalContract(ctx, g, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePlan(ctx, p, 0); err != nil {
		t.Fatal(err)
	}
	run := workModeTestRun(marshal.Approved)
	run.PlanID = p.ID
	if _, err := st.SetMarshalRun(ctx, "p", "run", run, 0); err != nil {
		t.Fatal(err)
	}
	if active, err := st.HasActiveGoalOrRun(ctx, "p"); err != nil || !active {
		t.Fatalf("active before delivery = %v, %v", active, err)
	}
	run.State = marshal.Closed
	if _, err := st.SetMarshalRun(ctx, "p", "run", run, 1); err != nil {
		t.Fatal(err)
	}
	if active, err := st.HasActiveGoalOrRun(ctx, "p"); err != nil || active {
		t.Fatalf("active after delivery = %v, %v", active, err)
	}
}

func TestWorkModeGoalActivityIsProjectScoped(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	ctx := t.Context()
	other := string(planTestProject)
	if err := st.InitProject(ctx, model.Project{ID: other, Repository: "example/other", DefaultBranch: "main", PackVersion: "v1"}); err != nil {
		t.Fatal(err)
	}
	g := workModeTestGoal()
	g.ProjectID = other
	if err := st.SaveGoalContract(ctx, g, 0); err != nil {
		t.Fatal(err)
	}
	if active, err := st.HasActiveGoalOrRun(ctx, "p"); err != nil || active {
		t.Fatalf("other project goal locks work mode: %v, %v", active, err)
	}
	if needsChoice, err := st.ProjectNeedsWorkModeChoice(ctx, "p"); err != nil || !needsChoice {
		t.Fatalf("other project goal affects first-start choice: %v, %v", needsChoice, err)
	}
}
