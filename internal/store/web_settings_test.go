package store

import (
	"context"
	"testing"
	"time"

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
