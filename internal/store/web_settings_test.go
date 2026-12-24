package store

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func webTestIntent() WebIntent {
	return WebIntent{ProjectID: "p", Owner: "owner", Session: "session", RequestID: "00112233445566778899aabbccddeeff", Digest: "exact-change", Op: "settings/set", Key: "rework-limit", Value: "5", Revision: 0}
}
func TestWebSettingsEffectAndReceiptCommitTogether(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	i := webTestIntent()
	if _, err := st.AdmitWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	_, err := st.db.Exec(`CREATE TRIGGER reject_web_audit BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT,'audit unavailable'); END`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.ApplyWebSetting(t.Context(), i); err == nil {
		t.Fatal("audit failure committed effect")
	}
	rec, _ := st.GetMarshalSettings(t.Context(), "p")
	r, _ := st.WebReceipt(t.Context(), "p", "owner", i.RequestID, i.Digest)
	if rec.Revision != 0 || r.Status != "queued" {
		t.Fatal(rec, r)
	}
	if _, err = st.db.Exec(`DROP TRIGGER reject_web_audit`); err != nil {
		t.Fatal(err)
	}
	r, err = st.ApplyWebSetting(t.Context(), i)
	if err != nil || r.Status != "applied" || r.Revision != 1 {
		t.Fatal(r, err)
	}
	if r.Result != "Saved. It applies from the next run." {
		t.Fatalf("the answer does not say when the setting counts: %q", r.Result)
	}
	if _, err = st.ApplyWebSetting(t.Context(), i); err == nil {
		t.Fatal("receipt replay reapplied effect")
	}
	rec, _ = st.GetMarshalSettings(t.Context(), "p")
	if rec.Revision != 1 || rec.Value.ReworkLimit != 5 {
		t.Fatal(rec)
	}
}
func TestWebSettingsReceiptTombstonePreventsReplay(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	i := webTestIntent()
	if _, err := st.AdmitWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApplyWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	_, err := st.db.Exec(`UPDATE web_settings_actions SET created=?`, time.Now().Add(-8*24*time.Hour).Unix())
	if err != nil {
		t.Fatal(err)
	}
	r, err := st.WebReceipt(t.Context(), "p", "owner", i.RequestID, i.Digest)
	if err != nil || r.Code != "expired" {
		t.Fatal(r, err)
	}
	var raw string
	if err = st.db.QueryRow(`SELECT intent FROM web_settings_actions`).Scan(&raw); err != nil || raw != "{}" {
		t.Fatal(raw, err)
	}
	if _, err = st.AdmitWebSetting(t.Context(), i); err == nil {
		t.Fatal("tombstone authorized a retry")
	}
}

func TestWebConsoleReceiptAdmissionAndFence(t *testing.T) {
	for _, fence := range []bool{false, true} {
		st := openTestStore(t)
		marshalTestProject(t, st)
		ctx := t.Context()
		i := webTestIntent()
		i.Key = settingscatalog.ConsolePreferenceKey
		if _, err := st.AdmitWebSetting(ctx, i); err != nil {
			t.Fatal(err)
		}
		if err := st.StartWebRequest(ctx, i, i.Key); err != nil {
			t.Fatal(err)
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		r := WebReceipt{RequestID: i.RequestID, Status: "refused", Code: "stale_or_locked"}
		if err := st.FinishWebRequest(cancelled, i, r); err == nil {
			t.Fatal("expected cancelled receipt write")
		}
		want := r.Status
		if fence {
			if err := st.FenceWebSettings(ctx, i.ProjectID, "next-session"); err != nil {
				t.Fatal(err)
			}
			want = "interrupted"
		}
		next := i
		next.RequestID = "11112233445566778899aabbccddeeff"
		if fence {
			next.Session = "next-session"
		}
		if _, err := st.AdmitWebSetting(ctx, next); err != nil {
			t.Fatal(err)
		}
		if _, pending := st.consoleReceipts.Load(consoleReceiptKey{i.ProjectID, i.Owner, i.RequestID}); pending {
			t.Fatal("admission did not reconcile previous receipt")
		}
		got, err := st.WebReceipt(ctx, i.ProjectID, i.Owner, i.RequestID, i.Digest)
		if err != nil || got.Status != want {
			t.Fatal(got, err)
		}
	}
}

func TestWebConsoleQueuedRefusalFence(t *testing.T) {
	for _, mismatch := range []string{"session", "digest", "fenced", "claimed", "matching"} {
		t.Run(mismatch, func(t *testing.T) {
			st := openTestStore(t)
			marshalTestProject(t, st)
			ctx := t.Context()
			i := webTestIntent()
			i.Key = settingscatalog.ConsolePreferenceKey
			if _, err := st.AdmitWebSetting(ctx, i); err != nil {
				t.Fatal(err)
			}
			attempt := i
			switch mismatch {
			case "session":
				attempt.Session = "other"
			case "digest":
				attempt.Digest = "other"
			}
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			if _, err := st.RefuseWebSetting(cancelled, attempt, "authority_changed"); err == nil {
				t.Fatal("expected cancelled refusal")
			}
			want := "queued"
			switch mismatch {
			case "fenced":
				if err := st.FenceWebSettings(ctx, i.ProjectID, "other"); err != nil {
					t.Fatal(err)
				}
				want = "session_changed"
			case "claimed":
				if err := st.StartWebRequest(ctx, i, i.Key); err != nil {
					t.Fatal(err)
				}
				want = "request_started"
			case "matching":
				next := i
				next.RequestID = "11112233445566778899aabbccddeeff"
				if _, err := st.AdmitWebSetting(ctx, next); err != nil {
					t.Fatal(err)
				}
				want = "authority_changed"
			}
			got, err := st.WebReceipt(ctx, i.ProjectID, i.Owner, i.RequestID, i.Digest)
			if err != nil || got.Code != want {
				t.Fatal(got, err)
			}
		})
	}
}

func TestWebSettingSafeRefusalReplay(t *testing.T) {
	for _, tc := range []struct{ name, key, value, code, want string }{
		{"private value", "review-provider", "/private/example/token", "invalid_value", "The setting value is invalid. Check the value and try again."},
		{"outside program", "worker-allow-commands", "brew", "not_allowed", "worker-allow-commands cannot use brew. Marshal never installs programs; run that command yourself."},
		{"audit failure", "rework-limit", "5", "writer_refused", "The Board could not apply this change; refresh and preview again."},
		{"legacy", "rework-limit", "5", "stale_or_locked", "The change was not saved, and its record does not say why. Refresh and try again."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "outside program" && !marshal.ManualSafeguardsOptional {
				t.Skip("the governed edition does not have this setting")
			}
			ctx := t.Context()
			st := openTestStore(t)
			marshalTestProject(t, st)
			i := webTestIntent()
			i.Key, i.Value = tc.key, tc.value
			if _, err := st.AdmitWebSetting(ctx, i); err != nil {
				t.Fatal(err)
			}
			if tc.name == "audit failure" {
				if _, err := st.db.Exec(`CREATE TRIGGER reject_web_audit BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT,'private /example/path token=secret'); END`); err != nil {
					t.Fatal(err)
				}
			}
			var r WebReceipt
			var err error
			if tc.name == "legacy" {
				r, err = st.RefuseWebSetting(ctx, i, tc.code)
			} else {
				_, changes, cause := st.ApplyWebSettingChanges(ctx, i, false)
				if cause == nil || len(changes) != 0 {
					t.Fatalf("apply returned %v, %v", changes, cause)
				}
				r, err = st.RefuseWebSettingError(ctx, i, cause)
			}
			if err != nil || r.Status != "refused" || r.Code != tc.code || r.Result != tc.want || len(r.Effects) != 0 {
				t.Fatalf("refusal = %+v, %v", r, err)
			}
			if tc.name == "legacy" {
				// The record as an earlier version wrote it.
				if _, err := st.db.Exec(`UPDATE web_settings_actions SET receipt=json_set(receipt,'$.result',?)`, webSettingOldRefusal); err != nil {
					t.Fatal(err)
				}
			}
			replay, err := st.WebReceipt(ctx, i.ProjectID, i.Owner, i.RequestID, i.Digest)
			if err != nil || replay.Status != r.Status || replay.Code != r.Code || replay.Result != r.Result {
				t.Fatalf("replay = %+v, %v", replay, err)
			}
			if rec, err := st.GetMarshalSettings(ctx, i.ProjectID); err != nil || rec.Revision != 0 {
				t.Fatalf("settings after refusal = %+v, %v", rec, err)
			}
			if changes, err := st.MarshalSettingsChanges(ctx, i.ProjectID); err != nil || len(changes) != 0 {
				t.Fatalf("audit after refusal = %+v, %v", changes, err)
			}
		})
	}
}
