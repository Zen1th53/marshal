package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// Both editions let Marshal choose these keys.
const (
	intentKey      = "rework-limit"
	otherIntentKey = "manual-build-minutes"
)

func intentStore(t *testing.T) *Store {
	t.Helper()
	s := openTestStore(t)
	marshalTestProject(t, s)
	return s
}

func readIntents(t *testing.T, s *Store) SettingIntents {
	t.Helper()
	got, err := s.SettingIntents(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func wantIntent(t *testing.T, s *Store, key string, holder SettingHolder, reason SettingIntentReason) SettingIntent {
	t.Helper()
	got, ok := readIntents(t, s).Find(key)
	if !ok || got.Holder != holder || got.Reason != reason {
		t.Fatalf("%s = %+v (found %v), want %s because %s", key, got, ok, holder, reason)
	}
	if got.MarshalMayChoose() != (holder == SettingHeldByMarshal) {
		t.Fatalf("%s: MarshalMayChoose is wrong for %+v", key, got)
	}
	return got
}

// changeSetting saves a value the way every surface does and returns the revision.
func changeSetting(t *testing.T, s *Store, actor, key, value string) int64 {
	t.Helper()
	rec, err := s.GetMarshalSettings(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	next, err := settingscatalog.Apply(rec.Value, key, value)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := s.SetMarshalSettingsAs(t.Context(), "p", next, rec.Revision, actor)
	if err != nil {
		t.Fatal(err)
	}
	return rev
}

func storedSettings(t *testing.T, s *Store, raw string) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO marshal_settings(project_id,revision,data_json) VALUES('p',4,?)`, raw); err != nil {
		t.Fatal(err)
	}
}

func setIntent(t *testing.T, s *Store, answer SettingAnswer, key string) {
	t.Helper()
	if err := s.SetSettingIntent(t.Context(), "p", "owner", answer, []string{key}, readIntents(t, s).Revision); err != nil {
		t.Fatal(err)
	}
}

func webSetting(t *testing.T, s *Store, id, key, value string) WebIntent {
	t.Helper()
	i := webTestIntent()
	i.RequestID, i.Key, i.Value, i.Revision = id, key, value, readIntents(t, s).Revision
	if _, err := s.AdmitWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	return i
}

func auditRecords(t *testing.T, s *Store) int {
	t.Helper()
	return queryInt(t, s.db, "SELECT count(*) FROM audit_events")
}

func TestSettingIntentOfANewProjectIsUndecided(t *testing.T) {
	s := intentStore(t)
	got := readIntents(t, s)
	want := 0
	for _, d := range settingscatalog.Catalogue() {
		if d.Policy.Decider.Automatic() {
			want++
			wantIntent(t, s, d.Key, SettingUndecided, SettingIntentNone)
		} else if _, ok := got.Find(d.Key); ok {
			t.Errorf("%s is not Marshal's to choose but has an intent", d.Key)
		}
	}
	if want == 0 || len(got.Settings) != want {
		t.Fatalf("%d intents, want %d", len(got.Settings), want)
	}
}

// Projects of older releases keep every value, and reading them writes nothing.
func TestSettingIntentOfOlderProjects(t *testing.T) {
	for name, raw := range map[string]string{
		// 0.9.2 had no review provider, build limit or Manual mode.
		"0.9.2": `{"AcceptanceMode":"marshal","ReworkLimit":2,"Control":"free","worker_models":"codex=synthetic-model","worker_efforts":"claude=medium"}`,
		"1.0.x": `{"AcceptanceMode":"marshal-then-user","ReworkLimit":2,"Control":"free","ReviewPolicy":{},"review_provider":"any","manual_build_minutes":45,"worker_models":"codex=synthetic-model","worker_efforts":"claude=medium"}`,
	} {
		t.Run(name, func(t *testing.T) {
			s := intentStore(t)
			storedSettings(t, s, raw)
			before, err := s.GetMarshalSettings(t.Context(), "p")
			if err != nil {
				t.Fatal(err)
			}
			events, ledger := auditRecords(t, s), ledgerVersions(t, s)
			first := readIntents(t, s)
			if err := s.Migrate(t.Context()); err != nil {
				t.Fatal(err)
			}
			if again := readIntents(t, s); !reflect.DeepEqual(again, first) {
				t.Fatalf("a second read differs: %+v, then %+v", first, again)
			}

			wantIntent(t, s, "codex-worker-model", SettingHeldByOwner, SettingIntentSaved)
			// Named by the project, even though it is the built-in effort.
			wantIntent(t, s, "claude-worker-effort", SettingHeldByOwner, SettingIntentSaved)
			wantIntent(t, s, "claude-worker-model", SettingUndecided, SettingIntentNone)
			// Every project saves these two, or an old one lacks them.
			wantIntent(t, s, "rework-limit", SettingUndecided, SettingIntentNone)
			wantIntent(t, s, "review-provider", SettingUndecided, SettingIntentNone)
			wantIntent(t, s, "final-provider", SettingUndecided, SettingIntentNone)
			if name == "1.0.x" {
				wantIntent(t, s, "manual-build-minutes", SettingHeldByOwner, SettingIntentSaved)
			}

			after, err := s.GetMarshalSettings(t.Context(), "p")
			if err != nil || !reflect.DeepEqual(after, before) {
				t.Fatalf("settings changed: %+v, %v; want %+v", after, err, before)
			}
			if got := auditRecords(t, s); got != events {
				t.Fatalf("reading wrote %d records", got-events)
			}
			if got := ledgerVersions(t, s); !reflect.DeepEqual(got, ledger) {
				t.Fatalf("schema ledger changed: %v, want %v", got, ledger)
			}
		})
	}
}

func TestSettingIntentFollowsTheLatestChange(t *testing.T) {
	s := intentStore(t)
	changeSetting(t, s, "owner", intentKey, "5")
	wantIntent(t, s, intentKey, SettingHeldByOwner, SettingIntentSet)
	wantIntent(t, s, otherIntentKey, SettingUndecided, SettingIntentNone)

	// Choosing the default is a choice too.
	changeSetting(t, s, "owner", intentKey, "2")
	wantIntent(t, s, intentKey, SettingHeldByOwner, SettingIntentSet)

	// The Marshal of a chat may have acted on the owner's word: a value stays.
	changeSetting(t, s, "Marshal", intentKey, "1")
	wantIntent(t, s, intentKey, SettingHeldByOwner, SettingIntentSaved)
	changeSetting(t, s, "Marshal", intentKey, "2")
	wantIntent(t, s, intentKey, SettingUndecided, SettingIntentNone)

	// A value the system carried over chooses nothing, and takes nothing away.
	changeSetting(t, s, "owner", intentKey, "4")
	changeSetting(t, s, "system", intentKey, "2")
	wantIntent(t, s, intentKey, SettingHeldByOwner, SettingIntentSet)
	changeSetting(t, s, "system", otherIntentKey, "45")
	wantIntent(t, s, otherIntentKey, SettingHeldByOwner, SettingIntentSaved)
}

// Settings shows only the latest 100 changes; the owner's choice may be older.
func TestSettingIntentReadsTheWholeHistory(t *testing.T) {
	s := intentStore(t)
	changeSetting(t, s, "owner", otherIntentKey, "45")
	changeSetting(t, s, "owner", otherIntentKey, "default")
	for i := range 120 {
		changeSetting(t, s, "Marshal", intentKey, fmt.Sprint(1+i%2))
	}
	wantIntent(t, s, otherIntentKey, SettingHeldByOwner, SettingIntentSet)
}

func TestSettingIntentCountsWebChoices(t *testing.T) {
	s := intentStore(t)
	// Queued and refused edits are not choices.
	i := webSetting(t, s, "request-1", intentKey, "2")
	wantIntent(t, s, intentKey, SettingUndecided, SettingIntentNone)
	if _, err := s.RefuseWebSetting(t.Context(), i, "writer_refused"); err != nil {
		t.Fatal(err)
	}
	wantIntent(t, s, intentKey, SettingUndecided, SettingIntentNone)

	// Saving the value it already has is no change, but it is a choice, also
	// after the receipt was cleared away.
	if _, err := s.ApplyWebSetting(t.Context(), webSetting(t, s, "request-2", intentKey, "2")); err != nil {
		t.Fatal(err)
	}
	if changes, err := s.MarshalSettingsChanges(t.Context(), "p"); err != nil || len(changes) != 0 {
		t.Fatalf("an unchanged value was recorded as a change: %+v, %v", changes, err)
	}
	if _, err := s.db.Exec(`DELETE FROM web_settings_actions`); err != nil {
		t.Fatal(err)
	}
	wantIntent(t, s, intentKey, SettingHeldByOwner, SettingIntentKept)

	// An answer after it wins, also at the same revision, and a later edit wins again.
	setIntent(t, s, SettingAnswerMarshalDecides, intentKey)
	wantIntent(t, s, intentKey, SettingHeldByMarshal, SettingIntentHandedOver)
	if _, err := s.ApplyWebSetting(t.Context(), webSetting(t, s, "request-3", intentKey, "2")); err != nil {
		t.Fatal(err)
	}
	wantIntent(t, s, intentKey, SettingHeldByOwner, SettingIntentKept)

	// One choice in the Web Board saves a model and an effort together. The same
	// choice again does not raise the revision.
	j := webSetting(t, s, "request-4", "claude-worker-choice", "default default")
	if err := s.StartWebRequest(t.Context(), j, j.Key); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishWebRequest(t.Context(), j, WebReceipt{RequestID: j.RequestID, Status: "applied", Revision: j.Revision}); err != nil {
		t.Fatal(err)
	}
	wantIntent(t, s, "claude-worker-model", SettingHeldByOwner, SettingIntentSet)
	wantIntent(t, s, "claude-worker-effort", SettingHeldByOwner, SettingIntentSet)
	wantIntent(t, s, "codex-worker-model", SettingUndecided, SettingIntentNone)
}

func TestSettingOfferIsAnsweredOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	marshalTestProject(t, s)
	rev := changeSetting(t, s, "owner", "claude-worker-model", "synthetic-model")
	keys := []string{intentKey, otherIntentKey}

	if err := s.MarkSettingsOffered(t.Context(), "p", keys); err != nil {
		t.Fatal(err)
	}
	// No answer means that the value stays: being asked grants nothing.
	if got := wantIntent(t, s, intentKey, SettingUndecided, SettingIntentNone); !got.Offered {
		t.Fatal("the question was forgotten")
	}
	events := auditRecords(t, s)
	if err := s.MarkSettingsOffered(t.Context(), "p", keys); err != nil || auditRecords(t, s) != events {
		t.Fatalf("asking again was recorded again: %v", err)
	}

	before, err := s.GetMarshalSettings(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AnswerSettingOffer(t.Context(), "p", "owner", SettingAnswerMarshalDecides, keys[:1], rev); err != nil {
		t.Fatal(err)
	}
	if err := s.AnswerSettingOffer(t.Context(), "p", "owner", SettingAnswerKeep, keys[1:], rev); err != nil {
		t.Fatal(err)
	}
	events = auditRecords(t, s)
	// The same answer again, as after a lost reply, is fine; another one is not.
	if err := s.AnswerSettingOffer(t.Context(), "p", "owner", SettingAnswerMarshalDecides, keys[:1], rev); err != nil {
		t.Fatal(err)
	}
	if err := s.AnswerSettingOffer(t.Context(), "p", "owner", SettingAnswerKeep, keys, rev); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("a second, different answer: %v", err)
	}
	if err := s.AnswerSettingOffer(t.Context(), "p", "owner", SettingAnswerMarshalDecides, []string{"claude-worker-model"}, rev); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("the offer took over the owner's own value: %v", err)
	}
	if auditRecords(t, s) != events {
		t.Fatal("a repeated or refused answer was recorded")
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantIntent(t, s, intentKey, SettingHeldByMarshal, SettingIntentHandedOver)
	wantIntent(t, s, otherIntentKey, SettingHeldByOwner, SettingIntentKept)
	after, err := s.GetMarshalSettings(t.Context(), "p")
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("an answer changed the settings: %+v, %v; want %+v", after, err, before)
	}
	changes, err := s.MarshalSettingsChanges(t.Context(), "p")
	if err != nil || len(changes) != 1 {
		t.Fatalf("answers show up as setting changes: %+v, %v", changes, err)
	}
}

func TestSettingIntentLaterDecisions(t *testing.T) {
	s := intentStore(t)
	changeSetting(t, s, "owner", intentKey, "5")
	changeSetting(t, s, "owner", otherIntentKey, "45")

	// Handing over one setting leaves the others and all values alone.
	setIntent(t, s, SettingAnswerMarshalDecides, intentKey)
	wantIntent(t, s, intentKey, SettingHeldByMarshal, SettingIntentHandedOver)
	wantIntent(t, s, otherIntentKey, SettingHeldByOwner, SettingIntentSet)

	// The owner's next edit takes it back, also one made in an older Marshal,
	// which knows nothing of the answer.
	changeSetting(t, s, "owner", intentKey, "3")
	wantIntent(t, s, intentKey, SettingHeldByOwner, SettingIntentSet)

	// So does a value that changed without a record.
	setIntent(t, s, SettingAnswerMarshalDecides, intentKey)
	if _, err := s.db.Exec(`UPDATE marshal_settings SET data_json=json_set(data_json,'$.ReworkLimit',7)`); err != nil {
		t.Fatal(err)
	}
	if got, _ := readIntents(t, s).Find(intentKey); got.MarshalMayChoose() {
		t.Fatalf("an unrecorded change kept the permission: %+v", got)
	}

	// Keeping a value outlasts later changes by others.
	setIntent(t, s, SettingAnswerKeep, intentKey)
	changeSetting(t, s, "Marshal", intentKey, "2")
	wantIntent(t, s, intentKey, SettingHeldByOwner, SettingIntentKept)
	setIntent(t, s, SettingAnswerMarshalDecides, intentKey)
	wantIntent(t, s, intentKey, SettingHeldByMarshal, SettingIntentHandedOver)
}

// Saving the same value again is an explicit choice, but it leaves no change in
// the history. The Web Board writes the choice down, because its receipt does not
// last.
func TestSettingIntentEndsWithAnUnexplainedSave(t *testing.T) {
	s := intentStore(t)
	setIntent(t, s, SettingAnswerMarshalDecides, intentKey)
	changeSetting(t, s, "owner", otherIntentKey, "45")
	wantIntent(t, s, intentKey, SettingHeldByMarshal, SettingIntentHandedOver)

	changeSetting(t, s, "owner", intentKey, "2")
	wantIntent(t, s, intentKey, SettingUndecided, SettingIntentNone)

	setIntent(t, s, SettingAnswerMarshalDecides, intentKey)
	i := webSetting(t, s, "request-1", intentKey, "2")
	if _, err := s.ApplyWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	wantIntent(t, s, intentKey, SettingHeldByOwner, SettingIntentKept)
	if _, err := s.db.Exec(`UPDATE web_settings_actions SET created=created-8*24*3600`); err != nil {
		t.Fatal(err)
	}
	if r, err := s.WebReceipt(t.Context(), "p", "owner", i.RequestID, i.Digest); err != nil || r.Code != "expired" {
		t.Fatal(r, err)
	}
	wantIntent(t, s, intentKey, SettingHeldByOwner, SettingIntentKept)
	setIntent(t, s, SettingAnswerMarshalDecides, intentKey)
	wantIntent(t, s, intentKey, SettingHeldByMarshal, SettingIntentHandedOver)
}

func TestSettingIntentRefusals(t *testing.T) {
	s := intentStore(t)
	rev := changeSetting(t, s, "owner", otherIntentKey, "45")
	events := auditRecords(t, s)
	keys := []string{intentKey}
	for _, actor := range []string{"", "system", "Marshal", "auto", "Owner", "worker-1"} {
		for _, answer := range []SettingAnswer{SettingAnswerKeep, SettingAnswerMarshalDecides} {
			if err := s.AnswerSettingOffer(t.Context(), "p", actor, answer, keys, rev); !errors.Is(err, settingscatalog.ErrOwnerOnly) {
				t.Errorf("%q answered the offer: %v", actor, err)
			}
			if err := s.SetSettingIntent(t.Context(), "p", actor, answer, keys, rev); !errors.Is(err, settingscatalog.ErrOwnerOnly) {
				t.Errorf("%q decided for the owner: %v", actor, err)
			}
		}
	}
	for name, c := range map[string]struct {
		answer SettingAnswer
		keys   []string
		rev    int64
		want   error
	}{
		"old revision":       {SettingAnswerKeep, keys, rev - 1, model.ErrConflict},
		"unknown answer":     {"offered", keys, rev, model.ErrInvalid},
		"no settings":        {SettingAnswerKeep, nil, rev, model.ErrInvalid},
		"unknown setting":    {SettingAnswerKeep, []string{"synthetic"}, rev, model.ErrInvalid},
		"a safety limit":     {SettingAnswerMarshalDecides, []string{intentKey, "verification-timeout-seconds"}, rev, model.ErrInvalid},
		"a review check":     {SettingAnswerMarshalDecides, []string{"design-review"}, rev, model.ErrInvalid},
		"a provider switch":  {SettingAnswerMarshalDecides, []string{"codex-enabled"}, rev, model.ErrInvalid},
		"the test command":   {SettingAnswerMarshalDecides, []string{settingscatalog.WorkerTestCommandKey}, rev, model.ErrInvalid},
		"the user's display": {SettingAnswerMarshalDecides, []string{"display-theme"}, rev, model.ErrInvalid},
	} {
		if err := s.SetSettingIntent(t.Context(), "p", "owner", c.answer, c.keys, c.rev); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if got := auditRecords(t, s); got != events {
		t.Fatalf("refusals wrote %d records", got-events)
	}
	wantIntent(t, s, intentKey, SettingUndecided, SettingIntentNone)
}

// Whatever cannot be read is never taken as consent.
func TestSettingIntentUnreadableHistory(t *testing.T) {
	for name, event := range map[string][2]string{
		"newer answer":  {settingIntentEvent, `{"format":2,"answer":"keep"}`},
		"other answer":  {settingIntentEvent, `{"format":1,"answer":"synthetic"}`},
		"broken change": {"marshal.settings.changed", `{"key":7}`},
	} {
		t.Run(name, func(t *testing.T) {
			s := intentStore(t)
			setIntent(t, s, SettingAnswerMarshalDecides, intentKey)
			if _, err := s.db.Exec(`INSERT INTO audit_events(event_id,event_type,project_id,aggregate_revision,timestamp,data_json)
				VALUES('synthetic',?,'p',1,'2026-01-02T03:04:05Z',?)`, event[0], event[1]); err != nil {
				t.Fatal(err)
			}
			for _, i := range readIntents(t, s).Settings {
				if i.Holder != SettingHeldByOwner || i.Reason != SettingIntentUnreadable {
					t.Fatalf("%+v", i)
				}
			}
			if err := s.SetSettingIntent(t.Context(), "p", "owner", SettingAnswerMarshalDecides, []string{otherIntentKey}, 0); !errors.Is(err, model.ErrConflict) {
				t.Fatalf("answered on an unreadable history: %v", err)
			}
		})
	}
}

// The governed edition fixes worker limits, so nobody is asked about them.
func TestSettingIntentOfWorkerLimits(t *testing.T) {
	s := intentStore(t)
	storedSettings(t, s, `{"AcceptanceMode":"marshal-then-user","ReworkLimit":2,"ProviderLimits":{"claude":2},"GlobalCap":0}`)
	if marshal.ManualSafeguardsOptional {
		// 2 is also what applies without a value, but somebody wrote it down.
		wantIntent(t, s, "claude-limit", SettingHeldByOwner, SettingIntentSaved)
		wantIntent(t, s, "global-cap", SettingUndecided, SettingIntentNone)
		return
	}
	for _, key := range []string{"claude-limit", "global-cap", "failover-order"} {
		if got, ok := readIntents(t, s).Find(key); ok {
			t.Errorf("%s is fixed in this edition: %+v", key, got)
		}
	}
}

// The same value saved again in the terminal is the owner's choice of that one
// setting. Nobody else can make it.
func TestSettingSavedAgainIsTheOwners(t *testing.T) {
	s := intentStore(t)
	if err := s.KeepSameValue(t.Context(), "p", "marshal", intentKey); err != nil {
		t.Fatal(err)
	}
	wantIntent(t, s, intentKey, SettingUndecided, SettingIntentNone)
	for _, key := range []string{intentKey, "work-mode"} {
		if err := s.KeepSameValue(t.Context(), "p", "owner", key); err != nil {
			t.Fatal(err)
		}
	}
	wantIntent(t, s, intentKey, SettingHeldByOwner, SettingIntentKept)
	wantIntent(t, s, "claude-worker-model", SettingUndecided, SettingIntentNone)
}
