package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestSettingsCASAuditsOnce(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	ctx := context.Background()
	s := marshal.DefaultSettings()
	s.ReworkLimit++
	rev, err := st.SetMarshalSettingsAs(ctx, "p", s, 0, "Marshal")
	if err != nil || rev != 1 {
		t.Fatal(rev, err)
	}
	if _, err = st.SetMarshalSettingsAs(ctx, "p", s, 0, "owner"); !errors.Is(err, model.ErrConflict) {
		t.Fatal(err)
	}
	changes, err := st.MarshalSettingsChanges(ctx, "p")
	if err != nil || len(changes) != 1 {
		t.Fatal(changes, err)
	}
	c := changes[0]
	if c.Key != "rework-limit" || c.Old != "2" || c.New != "3" || c.Actor != "Marshal" || c.ID == "" || c.At.IsZero() {
		t.Fatal(c)
	}
	_, err = st.db.Exec(`CREATE TRIGGER fail_settings_audit BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT,'audit unavailable'); END`)
	if err != nil {
		t.Fatal(err)
	}
	s.ReworkLimit++
	if _, err = st.SetMarshalSettingsAs(ctx, "p", s, 1, "owner"); err == nil {
		t.Fatal("audit failure accepted")
	}
	saved, err := st.GetMarshalSettings(ctx, "p")
	if err != nil || saved.Revision != 1 || saved.Value.ReworkLimit != 3 {
		t.Fatal(saved, err)
	}
	changes, err = st.MarshalSettingsChanges(ctx, "p")
	if err != nil || len(changes) != 1 {
		t.Fatal(changes, err)
	}
}

func TestWorkerTestCommandAuditMasksValues(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	ctx := t.Context()
	s := marshal.DefaultSettings()
	s.WorkerTestCommand = "/home/test-owner/vmtest --email=owner@example.test --token=fixture-value"
	rev, changes, err := st.CommitMarshalSettings(ctx, "p", s, 0, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if !marshal.ManualSafeguardsOptional {
		if len(changes) != 0 {
			t.Fatal("governed audited an unavailable setting")
		}
		return
	}
	if len(changes) != 1 || changes[0].Old != "[empty]" || changes[0].New != "[configured]" {
		t.Fatal("incorrect masked receipt")
	}
	saved, err := st.GetMarshalSettings(ctx, "p")
	if err != nil || saved.Value.WorkerTestCommand != s.WorkerTestCommand {
		t.Fatal("saved command differs", err)
	}
	s.WorkerTestCommand = ""
	_, changes, err = st.CommitMarshalSettings(ctx, "p", s, rev, "owner")
	if err != nil || len(changes) != 1 || changes[0].Old != "[configured]" || changes[0].New != "[empty]" {
		t.Fatal("incorrect masked clear receipt", err)
	}
	var raw string
	err = st.db.QueryRowContext(ctx, `SELECT group_concat(data_json) FROM audit_events WHERE project_id='p' AND event_type='marshal.settings.changed'`).Scan(&raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"/home/test-owner", "owner@example.test", "fixture-value"} {
		if strings.Contains(raw, fragment) {
			t.Fatal("audit event contains a raw command fragment")
		}
	}
}
