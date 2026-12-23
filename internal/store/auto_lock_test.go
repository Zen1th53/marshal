package store

import (
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func seedAutoProjects(t *testing.T, st *Store, projects ...string) {
	t.Helper()
	for _, id := range projects {
		if _, err := st.db.ExecContext(t.Context(), `INSERT INTO projects(project_id,repository,default_branch,pack_version,created_at) VALUES(?,?,'main','1','2026-01-01T00:00:00Z')`, id, "/"+id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAutoIsLockedInTheStore(t *testing.T) {
	st, ctx := openTestStore(t), t.Context()
	const project = "auto-lock"
	seedAutoProjects(t, st, project)
	open := marshal.SetAutoOpenForTests(true)
	defer open()
	saved := marshal.DefaultSettings()
	saved.WorkMode, saved.ManualBuildMinutes = marshal.WorkModeAuto, 47
	if _, err := st.SetMarshalSettings(ctx, project, saved, 0); err != nil {
		t.Fatal(err)
	}
	marshal.SetAutoOpenForTests(false)

	got, err := st.GetMarshalSettings(ctx, project)
	if err != nil || got.Value.WorkMode != marshal.WorkModeManual || got.Value.ManualBuildMinutes != 47 {
		t.Fatalf("a saved Auto project reads %+v, %v", got, err)
	}
	if fresh, err := st.GetMarshalSettings(ctx, "never-saved"); err != nil || fresh.Value.WorkMode != marshal.WorkModeManual {
		t.Fatalf("a project without settings reads %+v, %v", fresh, err)
	}
	if _, err := st.SetMarshalSettings(ctx, project, saved, got.Revision); err != nil {
		t.Fatalf("settings read before the lock are refused: %v", err)
	}
	if got, err = st.GetMarshalSettings(ctx, project); err != nil || got.Value.WorkMode != marshal.WorkModeManual {
		t.Fatalf("after another setting: %+v, %v", got, err)
	}
	manual := got.Value
	revision, err := st.SetMarshalSettings(ctx, project, manual, got.Revision)
	if err != nil {
		t.Fatal(err)
	}
	manual.WorkMode = marshal.WorkModeAuto
	if _, err := st.SetMarshalSettings(ctx, project, manual, revision); !errors.Is(err, marshal.ErrAutoLocked) {
		t.Fatalf("Auto over Manual was answered with %v", err)
	}
}

func TestMoveAutoProjectToManualOnce(t *testing.T) {
	st, ctx := openTestStore(t), t.Context()
	seedAutoProjects(t, st, "auto", "unset", "no-row", "new")
	open := marshal.SetAutoOpenForTests(true)
	defer open()
	saved := marshal.DefaultSettings()
	saved.WorkMode, saved.ManualBuildMinutes = marshal.WorkModeAuto, 47
	if _, err := st.SetMarshalSettings(ctx, "auto", saved, 0); err != nil {
		t.Fatal(err)
	}
	// Older versions keep no row, or an empty mode, for a project in Auto.
	unset := marshal.DefaultSettings()
	unset.WorkMode = ""
	if _, err := st.SetMarshalSettings(ctx, "unset", unset, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetMarshalRun(ctx, "no-row", "run", marshal.Run{PlanID: "p", PlanVersion: 1, State: marshal.Closed, Settings: marshal.DefaultSettings()}, 0); err != nil {
		t.Fatal(err)
	}
	marshal.SetAutoOpenForTests(false)

	for project, want := range map[string]bool{"auto": true, "unset": true, "no-row": true, "new": false} {
		if moved, err := st.MoveAutoProjectToManual(ctx, project); err != nil || moved != want {
			t.Fatalf("%s: moved %v, %v", project, moved, err)
		}
		if moved, err := st.MoveAutoProjectToManual(ctx, project); err != nil || moved {
			t.Fatalf("%s: moved again %v, %v", project, moved, err)
		}
	}
	if asks, err := st.ProjectNeedsWorkModeChoice(ctx, "new"); err != nil || !asks {
		t.Fatalf("a new project no longer asks: %v, %v", asks, err)
	}
	marshal.SetAutoOpenForTests(true) // the row itself, without the lock
	got, err := st.GetMarshalSettings(ctx, "auto")
	if err != nil || got.Value.WorkMode != marshal.WorkModeManual || got.Value.ManualBuildMinutes != 47 {
		t.Fatalf("the saved row is %+v, %v", got, err)
	}

	if id, _, err := st.AutoLockNotice(ctx, "auto"); err != nil || id != "" {
		t.Fatalf("a notice nobody recorded: %q, %v", id, err)
	}
	if err := st.RecordAutoLockNotice(ctx, "auto", "now in Manual", time.Now()); err != nil {
		t.Fatal(err)
	}
	if id, text, err := st.AutoLockNotice(ctx, "auto"); err != nil || id == "" || text != "now in Manual" {
		t.Fatalf("notice %q %q, %v", id, text, err)
	}
}
