package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// The decision log says what Marshal would choose for a setting, never what the
// project knows, so its tables stay out of the memory store.
func init() {
	for _, table := range []string{"setting_decisions", "setting_decision_latest", "setting_decision_heads"} {
		derivedDecisionTables[table] = true
	}
}

func setValue(text string) SettingDecisionValue {
	return SettingDecisionValue{State: SettingValueSet, Text: text}
}

func syntheticDecision(proposed string) SettingDecision {
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	return SettingDecision{
		HostEpoch: "epoch-1", At: at, Mode: marshal.WorkModeAuto, Revision: 3,
		Scope: "project", Key: "claude-limit", Decider: settingscatalog.DeciderAutoOwner,
		Stored:    SettingDecisionValue{State: SettingValueUnset},
		Effective: setValue("2"), Proposed: setValue(proposed), Effect: settingscatalog.EffectStronger,
		Rule: "caps.claude", RuleVersion: "1",
		Inputs: []SettingDecisionInput{
			{Name: "ram-available-mib", Source: "hostwatch", Value: setValue("2048"), ObservedAt: at},
			{Name: "cpu-effective", Source: "resources", Value: setValue("8"), ObservedAt: at},
			{Name: "claude-room", Source: "usage"},
		},
		Rejected: []SettingDecisionRejected{{Value: setValue("4"), Reason: "above-owner-limit"}},
		Why:      "2 GiB of memory is free, enough for one worker",
		Outcome:  SettingDecisionObserved,
	}
}

func recordDecision(t *testing.T, s *Store, d SettingDecision, want bool) SettingDecision {
	t.Helper()
	got, recorded, err := s.RecordSettingDecision(t.Context(), "p", d)
	if err != nil {
		t.Fatal(err)
	}
	if recorded != want {
		t.Fatalf("recorded = %v, want %v", recorded, want)
	}
	return got
}

func readDecisions(t *testing.T, s *Store, after int64, limit int) SettingDecisionPage {
	t.Helper()
	page, err := s.SettingDecisions(t.Context(), "p", after, limit)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestSettingDecisionSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	if err := os.WriteFile(path, migratedTemplate(t), 0o600); err != nil {
		t.Fatal(err)
	}
	want := recordDecision(t, openStoreFile(t, path), syntheticDecision("1"), true)
	page := readDecisions(t, openStoreFile(t, path), 0, 0)
	if len(page.Records) != 1 || !reflect.DeepEqual(page.Records[0], want) {
		t.Fatalf("read %+v, want %+v", page.Records, want)
	}
	d := page.Records[0]
	if d.Seq != 1 || d.Supersedes != 0 || d.ID() != "epoch-1-1" || len(d.InputsDigest) != 64 {
		t.Fatalf("store fields: %+v", d)
	}
	if edition := map[bool]string{true: "default", false: "governed"}[marshal.ManualSafeguardsOptional]; d.Edition != edition {
		t.Fatalf("edition %q, want %q", d.Edition, edition)
	}
	if d.Inputs[0].Name != "claude-room" || d.Inputs[0].Value.State != SettingValueUnknown {
		t.Fatalf("a missing reading must stay unknown: %+v", d.Inputs)
	}
	if d.Stored.State != SettingValueUnset || d.Effective != setValue("2") || d.Proposed != setValue("1") {
		t.Fatalf("values: %+v", d)
	}
}

func TestSettingDecisionUnchangedWritesNothing(t *testing.T) {
	s := openTestStore(t)
	first := recordDecision(t, s, syntheticDecision("1"), true)
	stamp, err := s.ChangeStamp(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	again := syntheticDecision("1")
	again.At = again.At.Add(time.Hour)
	again.Revision++
	again.Why = "1.9 GiB of memory is free, enough for one worker"
	again.Inputs[0].Value = setValue("1945")
	again.Inputs[0].ObservedAt = again.At
	again.Inputs[0], again.Inputs[1] = again.Inputs[1], again.Inputs[0]
	if got := recordDecision(t, s, again, false); !reflect.DeepEqual(got, first) {
		t.Fatalf("returned %+v, want the earlier record", got)
	}
	// A write here would wake every idle view at each observation.
	if after, err := s.ChangeStamp(t.Context()); err != nil || after != stamp {
		t.Fatalf("change stamp %v, %v; want %v", after, err, stamp)
	}
}

func TestSettingDecisionDifferenceIsRecorded(t *testing.T) {
	for name, change := range map[string]func(*SettingDecision){
		"host run":       func(d *SettingDecision) { d.HostEpoch = "epoch-2" },
		"run":            func(d *SettingDecision) { d.RunID = "RUN-1" },
		"attempt":        func(d *SettingDecision) { d.AttemptID = "ATT-1" },
		"mode":           func(d *SettingDecision) { d.Mode = marshal.WorkModeManual },
		"decider":        func(d *SettingDecision) { d.Decider = settingscatalog.DeciderOwner },
		"pin":            func(d *SettingDecision) { d.Pin = "project-setting" },
		"stored":         func(d *SettingDecision) { d.Stored = setValue("2") },
		"effective":      func(d *SettingDecision) { d.Effective = setValue("3") },
		"proposed":       func(d *SettingDecision) { d.Proposed = setValue("2") },
		"no choice":      func(d *SettingDecision) { d.Proposed = SettingDecisionValue{} },
		"effect":         func(d *SettingDecision) { d.Effect = settingscatalog.EffectUnknown },
		"rule":           func(d *SettingDecision) { d.Rule = "caps.other" },
		"rule version":   func(d *SettingDecision) { d.RuleVersion = "2" },
		"reading lost":   func(d *SettingDecision) { d.Inputs[0].Value = SettingDecisionValue{} },
		"reading stale":  func(d *SettingDecision) { d.Inputs[0].Stale = true },
		"reading source": func(d *SettingDecision) { d.Inputs[0].Source = "other" },
		"rejected":       func(d *SettingDecision) { d.Rejected = nil },
	} {
		t.Run(name, func(t *testing.T) {
			s := openTestStore(t)
			recordDecision(t, s, syntheticDecision("1"), true)
			d := syntheticDecision("1")
			change(&d)
			if got := recordDecision(t, s, d, true); got.Seq != 2 || got.Supersedes != 1 {
				t.Fatalf("seq %d supersedes %d", got.Seq, got.Supersedes)
			}
		})
	}
}

func TestSettingDecisionComparesWithTheLatestOfItsSetting(t *testing.T) {
	s := openTestStore(t)
	recordDecision(t, s, syntheticDecision("1"), true)
	other := syntheticDecision("1")
	other.Key = "codex-limit"
	if got := recordDecision(t, s, other, true); got.Supersedes != 0 {
		t.Fatalf("another setting supersedes %d", got.Supersedes)
	}
	user := syntheticDecision("1")
	user.Scope = "user"
	recordDecision(t, s, user, true)
	recordDecision(t, s, syntheticDecision("2"), true)
	if back := recordDecision(t, s, syntheticDecision("1"), true); back.Seq != 5 || back.Supersedes != 4 {
		t.Fatalf("going back is a decision of its own: %+v", back)
	}
	latest, err := s.LatestSettingDecisions(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range latest {
		got = append(got, fmt.Sprint(d.Scope, " ", d.Key, " ", d.Seq))
	}
	if want := []string{"project claude-limit 5", "project codex-limit 2", "user claude-limit 3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("latest = %q, want %q", got, want)
	}
	if page, err := s.SettingDecisions(t.Context(), "another", 0, 0); err != nil || len(page.Records) != 0 || page.Head != 0 {
		t.Fatalf("another project sees %+v, %v", page, err)
	}
}

func TestSettingDecisionInputsDigest(t *testing.T) {
	digest := func(change func(*SettingDecision)) string {
		d := syntheticDecision("1")
		change(&d)
		return recordDecision(t, openTestStore(t), d, true).InputsDigest
	}
	base := digest(func(*SettingDecision) {})
	if got := digest(func(d *SettingDecision) {
		d.At = d.At.Add(time.Hour)
		d.Inputs[0].ObservedAt = d.At
		d.Inputs[0], d.Inputs[2] = d.Inputs[2], d.Inputs[0]
	}); got != base {
		t.Fatal("order or time changed the digest of the same readings")
	}
	if digest(func(d *SettingDecision) { d.Inputs[0].Value = setValue("2047") }) == base {
		t.Fatal("another reading has the same digest")
	}
}

func TestSettingDecisionStoresNoPrivateText(t *testing.T) {
	s := openTestStore(t)
	const token, email = "ghp_0123456789abcdefghijABCDEFGHIJ456789", "synthetic.person@example.test"
	d := syntheticDecision("1")
	d.Why = "kept because " + email + " signed in with " + token
	d.Effective = setValue(token)
	d.Inputs[0].Value = setValue(email)
	d.Rejected[0].Value = setValue("--token=synthetic-flag-value")
	got := recordDecision(t, s, d, true)
	if !strings.HasPrefix(got.Why, "kept because ") {
		t.Fatalf("the harmless part of the reason is lost: %q", got.Why)
	}
	for _, table := range []string{"setting_decisions", "setting_decision_latest"} {
		var raw string
		if err := s.db.QueryRow("SELECT data_json FROM " + table).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{token, email, "synthetic-flag-value"} {
			if strings.Contains(raw, private) {
				t.Fatalf("%s holds a private value", table)
			}
		}
	}
}

func TestSettingDecisionRefusesWhatDoesNotBelong(t *testing.T) {
	const canary = "Canary-Value"
	s := openTestStore(t)
	for name, change := range map[string]func(*SettingDecision){
		"test command":     func(d *SettingDecision) { d.Key = settingscatalog.WorkerTestCommandKey },
		"allowed commands": func(d *SettingDecision) { d.Key = settingscatalog.WorkerCommandsKey },
		"read folders":     func(d *SettingDecision) { d.Key = settingscatalog.WorkerDirsKey },
		"key":              func(d *SettingDecision) { d.Key = canary },
		"scope":            func(d *SettingDecision) { d.Scope = canary },
		"mode":             func(d *SettingDecision) { d.Mode = "" },
		"outcome":          func(d *SettingDecision) { d.Outcome = "applied" },
		"decider":          func(d *SettingDecision) { d.Decider = canary },
		"effect":           func(d *SettingDecision) { d.Effect = canary },
		"epoch":            func(d *SettingDecision) { d.HostEpoch = "" },
		"run":              func(d *SettingDecision) { d.RunID = canary + " x" },
		"attempt":          func(d *SettingDecision) { d.AttemptID = "/" + canary },
		"pin":              func(d *SettingDecision) { d.Pin = canary },
		"time":             func(d *SettingDecision) { d.At = time.Time{} },
		"revision":         func(d *SettingDecision) { d.Revision = -1 },
		"rule":             func(d *SettingDecision) { d.Rule = "" },
		"rule version":     func(d *SettingDecision) { d.RuleVersion = "" },
		"no reason":        func(d *SettingDecision) { d.Why = "" },
		"two lines":        func(d *SettingDecision) { d.Why = canary + "\noutput" },
		"long reason":      func(d *SettingDecision) { d.Why = strings.Repeat(canary, 100) },
		"invalid text":     func(d *SettingDecision) { d.Why = canary + "\xff" },
		"home path":        func(d *SettingDecision) { d.Why = "read ~/" + canary },
		"absolute path":    func(d *SettingDecision) { d.Why = "read /srv/" + canary },
		"path as value":    func(d *SettingDecision) { d.Proposed = setValue("/srv/" + canary) },
		"windows path":     func(d *SettingDecision) { d.Proposed = setValue(`C:\work\` + canary) },
		"empty value":      func(d *SettingDecision) { d.Proposed = setValue("") },
		"unknown text":     func(d *SettingDecision) { d.Proposed = SettingDecisionValue{Text: canary} },
		"value state":      func(d *SettingDecision) { d.Proposed.State = canary },
		"rejected value":   func(d *SettingDecision) { d.Rejected[0].Value.Text = "/srv/" + canary },
		"rejected reason":  func(d *SettingDecision) { d.Rejected[0].Reason = canary },
		"input name":       func(d *SettingDecision) { d.Inputs[0].Name = canary },
		"input source":     func(d *SettingDecision) { d.Inputs[0].Source = canary },
		"input value":      func(d *SettingDecision) { d.Inputs[0].Value = setValue("~/" + canary) },
		"input twice":      func(d *SettingDecision) { d.Inputs[0].Name = d.Inputs[1].Name },
		"many inputs":      func(d *SettingDecision) { d.Inputs = make([]SettingDecisionInput, maxDecisionInputs+1) },
		"many rejected":    func(d *SettingDecision) { d.Rejected = make([]SettingDecisionRejected, maxDecisionRejected+1) },
		"too large": func(d *SettingDecision) {
			d.Inputs = nil
			for i := range maxDecisionInputs {
				d.Inputs = append(d.Inputs, SettingDecisionInput{Name: fmt.Sprint("input-", i), Source: "test", Value: setValue(strings.Repeat("word ", 90))})
			}
		},
	} {
		d := syntheticDecision("1")
		change(&d)
		_, recorded, err := s.RecordSettingDecision(t.Context(), "p", d)
		if recorded || !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: recorded %v, %v", name, recorded, err)
		} else if strings.Contains(err.Error(), canary) {
			t.Errorf("%s: the refusal repeats the value: %v", name, err)
		}
	}
	if page := readDecisions(t, s, 0, 0); page.Head != 0 {
		t.Fatalf("refused decisions used numbers up to %d", page.Head)
	}
	for _, text := range []string{"vendor/some-model:free", "Some Model 3 (High)", "codex,claude,agy", "5/6 checks", "use /marshal to change it"} {
		d := syntheticDecision("1")
		d.Proposed = setValue(text)
		if got := recordDecision(t, s, d, true); got.Proposed.Text != text {
			t.Errorf("%q was stored as %q", text, got.Proposed.Text)
		}
	}
}

func TestSettingDecisionAcceptsRealNames(t *testing.T) {
	s := openTestStore(t)
	d := syntheticDecision("1")
	var err error
	if d.RunID, err = model.NewID("RUN-"); err != nil {
		t.Fatal(err)
	}
	if d.AttemptID, err = model.NewID("ATTEMPT-"); err != nil {
		t.Fatal(err)
	}
	for _, row := range settingscatalog.Catalogue() {
		switch row.Key {
		case settingscatalog.WorkerTestCommandKey, settingscatalog.WorkerCommandsKey, settingscatalog.WorkerDirsKey:
			continue
		}
		d.Key = row.Key
		if _, recorded, err := s.RecordSettingDecision(t.Context(), "p", d); err != nil || !recorded {
			t.Errorf("%s: recorded %v, %v", row.Key, recorded, err)
		}
	}
	d.Scope = "user"
	for _, key := range []string{"thermal-trigger", "web-auto-open", settingscatalog.CodexHomeKey, settingscatalog.CrashReportsKey} {
		d.Key = key
		recordDecision(t, s, d, true)
	}
}

// fillDecisions puts copies of the first record at 2..through.
func fillDecisions(t *testing.T, s *Store, through int64) {
	t.Helper()
	if _, err := s.db.Exec(`WITH RECURSIVE n(seq) AS (SELECT 2 UNION ALL SELECT seq+1 FROM n WHERE seq<?)
		INSERT INTO setting_decisions SELECT 'p', n.seq, json_set(d.data_json, '$.seq', n.seq)
		FROM n, setting_decisions d WHERE d.project_id='p' AND d.seq=1`, through); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE setting_decision_heads SET latest_seq=? WHERE project_id='p'`, through); err != nil {
		t.Fatal(err)
	}
}

func TestSettingDecisionGrowthIsBounded(t *testing.T) {
	s := openTestStore(t)
	quiet := syntheticDecision("1")
	quiet.Key = "global-cap"
	recordDecision(t, s, quiet, true)
	fillDecisions(t, s, MaxSettingDecisions)
	for i := range 10 {
		recordDecision(t, s, syntheticDecision(fmt.Sprint(i)), true)
	}
	if n := queryInt(t, s.db, "SELECT count(*) FROM setting_decisions"); n != MaxSettingDecisions {
		t.Fatalf("%d records kept, want %d", n, MaxSettingDecisions)
	}
	page := readDecisions(t, s, 0, 5)
	if page.Reset != SettingDecisionResetCut || page.CutThrough != 10 || page.Head != MaxSettingDecisions+10 || page.Missing != 0 || page.Records[0].Seq != 11 {
		t.Fatalf("page after a cut: %+v", page)
	}
	// The quiet setting still has its latest decision, and does not repeat it.
	latest, err := s.LatestSettingDecisions(t.Context(), "p")
	if err != nil || len(latest) != 2 || latest[1].Key != "global-cap" || latest[1].Seq != 1 {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	recordDecision(t, s, quiet, false)

	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 3 UNION ALL SELECT i+1 FROM n WHERE i<?)
		INSERT INTO setting_decision_latest SELECT 'p', 'project', 'synthetic-'||i, 1, '', '{}' FROM n`, maxDecisionSettings); err != nil {
		t.Fatal(err)
	}
	extra := syntheticDecision("1")
	extra.Key = "one-too-many"
	if _, _, err := s.RecordSettingDecision(t.Context(), "p", extra); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("settings are not bounded: %v", err)
	}
}

func TestSettingDecisionReplay(t *testing.T) {
	s := openTestStore(t)
	for i := range 7 {
		recordDecision(t, s, syntheticDecision(fmt.Sprint(i)), true)
	}
	var seqs []int64
	for after, pages := int64(0), 0; ; pages++ {
		page := readDecisions(t, s, after, 3)
		if page.Reset != SettingDecisionResetNone || page.Missing != 0 || pages > 3 {
			t.Fatalf("page %d: %+v", pages, page)
		}
		for _, d := range page.Records {
			seqs = append(seqs, d.Seq)
		}
		if after = page.Next; after == page.Head {
			break
		}
	}
	if want := []int64{1, 2, 3, 4, 5, 6, 7}; !reflect.DeepEqual(seqs, want) {
		t.Fatalf("replayed %v, want %v", seqs, want)
	}
	if page := readDecisions(t, s, 7, 3); len(page.Records) != 0 || page.Next != 7 || page.Reset != SettingDecisionResetNone {
		t.Fatalf("read at the end: %+v", page)
	}
	if page := readDecisions(t, s, 8, 3); page.Reset != SettingDecisionResetAhead || len(page.Records) != 3 || page.Records[0].Seq != 1 {
		t.Fatalf("read past the end: %+v", page)
	}
	if _, err := s.db.Exec("DELETE FROM setting_decisions WHERE seq IN (3, 7)"); err != nil {
		t.Fatal(err)
	}
	if page := readDecisions(t, s, 0, 0); page.Missing != 2 || page.Next != 7 || len(page.Records) != 5 {
		t.Fatalf("missing records are not reported: %+v", page)
	}
	if page := readDecisions(t, s, 0, 3); page.Missing != 1 || page.Next != 4 {
		t.Fatalf("missing record inside a page: %+v", page)
	}
	for _, bad := range [][2]int{{-1, 0}, {0, -1}, {0, MaxSettingDecisionPage + 1}} {
		if _, err := s.SettingDecisions(t.Context(), "p", int64(bad[0]), bad[1]); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("range %v: %v", bad, err)
		}
	}
}

func TestSettingDecisionConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	if err := os.WriteFile(path, migratedTemplate(t), 0o600); err != nil {
		t.Fatal(err)
	}
	const writers, each = 4, 25
	var wg sync.WaitGroup
	for w := range writers {
		s := openStoreFile(t, path)
		wg.Go(func() {
			for i := range each {
				d := syntheticDecision(fmt.Sprint(i))
				d.Key = fmt.Sprint("synthetic-", w)
				if _, recorded, err := s.RecordSettingDecision(t.Context(), "p", d); err != nil || !recorded {
					t.Errorf("writer %d: recorded %v, %v", w, recorded, err)
				}
				// All writers make this decision; it counts once.
				if _, _, err := s.RecordSettingDecision(t.Context(), "p", syntheticDecision("1")); err != nil {
					t.Errorf("writer %d: %v", w, err)
				}
			}
		})
	}
	wg.Wait()
	page := readDecisions(t, openStoreFile(t, path), 0, 0)
	if page.Head != writers*each+1 || page.Missing != 0 || int64(len(page.Records)) != page.Head {
		t.Fatalf("head %d, missing %d, %d records", page.Head, page.Missing, len(page.Records))
	}
	last := map[string]int64{}
	for i, d := range page.Records {
		if d.Seq != int64(i+1) || d.Supersedes != last[d.Key] {
			t.Fatalf("record %d: seq %d, supersedes %d, want %d", i, d.Seq, d.Supersedes, last[d.Key])
		}
		last[d.Key] = d.Seq
	}
}

func TestSettingDecisionFailedWriteLeavesNothing(t *testing.T) {
	for _, on := range []string{"INSERT ON setting_decisions", "UPDATE ON setting_decision_latest", "UPDATE ON setting_decision_heads", "DELETE ON setting_decisions"} {
		t.Run(on, func(t *testing.T) {
			s := openTestStore(t)
			recordDecision(t, s, syntheticDecision("1"), true)
			if strings.HasPrefix(on, "DELETE") {
				fillDecisions(t, s, MaxSettingDecisions)
			}
			head := readDecisions(t, s, 0, 0).Head
			if _, err := s.db.Exec("CREATE TRIGGER fail_write BEFORE " + on + " BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END"); err != nil {
				t.Fatal(err)
			}
			if _, recorded, err := s.RecordSettingDecision(t.Context(), "p", syntheticDecision("2")); err == nil || recorded {
				t.Fatalf("recorded %v, %v", recorded, err)
			}
			if _, err := s.db.Exec("DROP TRIGGER fail_write"); err != nil {
				t.Fatal(err)
			}
			if page := readDecisions(t, s, head-1, 0); page.Head != head || page.Missing != 0 || len(page.Records) != 1 {
				t.Fatalf("after a failed write: %+v", page)
			}
			if got := recordDecision(t, s, syntheticDecision("2"), true); got.Seq != head+1 {
				t.Fatalf("the failed write used a number: %d", got.Seq)
			}
		})
	}
}

func TestSettingDecisionDiskFull(t *testing.T) {
	s := openTestStore(t)
	// SQLite reports the same result as for a full disk.
	if _, err := s.db.Exec(fmt.Sprint("PRAGMA max_page_count = ", queryInt(t, s.db, "PRAGMA page_count")+4)); err != nil {
		t.Fatal(err)
	}
	var recorded int64
	var err error
	for err == nil && recorded < 1000 {
		if _, _, err = s.RecordSettingDecision(t.Context(), "p", syntheticDecision(fmt.Sprint(recorded))); err == nil {
			recorded++
		}
	}
	if err == nil || !strings.Contains(err.Error(), "full") {
		t.Fatalf("after %d records: %v", recorded, err)
	}
	if page := readDecisions(t, s, 0, 0); page.Head != recorded || page.Missing != 0 {
		t.Fatalf("%d recorded, page %+v", recorded, page)
	}
	if _, err := s.db.Exec("PRAGMA max_page_count = 1000000"); err != nil {
		t.Fatal(err)
	}
	if got := recordDecision(t, s, syntheticDecision("next"), true); got.Seq != recorded+1 {
		t.Fatalf("the failed write used a number: %d", got.Seq)
	}
}

func TestSettingDecisionChangesNoSetting(t *testing.T) {
	s := openTestStore(t)
	marshalTestProject(t, s)
	settings := marshal.DefaultSettings()
	settings.ReworkLimit++
	if _, err := s.SetMarshalSettingsAs(t.Context(), "p", settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	before, err := s.GetMarshalSettings(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	events := queryInt(t, s.db, "SELECT count(*) FROM audit_events")
	for i := range 20 {
		recordDecision(t, s, syntheticDecision(fmt.Sprint(i)), true)
	}
	after, err := s.GetMarshalSettings(t.Context(), "p")
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("settings changed: %+v, %v; want %+v", after, err, before)
	}
	if got := queryInt(t, s.db, "SELECT count(*) FROM audit_events"); got != events {
		t.Fatalf("%d audit events, want %d", got, events)
	}
}

func TestSettingDecisionUpgradeOfAnOldProject(t *testing.T) {
	s := openTestStore(t)
	marshalTestProject(t, s)
	settings := marshal.DefaultSettings()
	settings.ReworkLimit++
	if _, err := s.SetMarshalSettingsAs(t.Context(), "p", settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	// The state as a version without the log left it.
	if _, err := s.db.Exec("DROP TABLE setting_decisions; DROP TABLE setting_decision_latest; DROP TABLE setting_decision_heads"); err != nil {
		t.Fatal(err)
	}
	before, err := s.GetMarshalSettings(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	ledger := ledgerVersions(t, s)
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	recordDecision(t, s, syntheticDecision("1"), true)
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if page := readDecisions(t, s, 0, 0); len(page.Records) != 1 {
		t.Fatalf("a second start lost the log: %+v", page)
	}
	after, err := s.GetMarshalSettings(t.Context(), "p")
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("settings changed: %+v, %v; want %+v", after, err, before)
	}
	// An older Marshal refuses a project with a higher schema version, so the
	// log must not add one.
	if got := ledgerVersions(t, s); !reflect.DeepEqual(got, ledger) {
		t.Fatalf("schema ledger changed: %v, want %v", got, ledger)
	}
}

func TestSettingDecisionStorageFailureKeepsOldState(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.db.Exec("DROP TABLE setting_decisions; DROP TABLE setting_decision_latest; DROP TABLE setting_decision_heads; CREATE TABLE setting_decision_heads(foreign_column TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(t.Context()); err == nil {
		t.Fatal("a table of another structure was adopted")
	}
	if n := queryInt(t, s.db, "SELECT count(*) FROM sqlite_master WHERE name IN ('setting_decisions', 'setting_decision_latest')"); n != 0 {
		t.Fatalf("a failed upgrade left %d tables", n)
	}
}

func TestSettingDecisionOfANewerMarshal(t *testing.T) {
	s := openTestStore(t)
	d := recordDecision(t, s, syntheticDecision("1"), true)
	raw, err := json.Marshal(map[string]any{"format": settingDecisionFormat + 1, "seq": "changed type"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE setting_decisions SET data_json=?", string(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettingDecisions(t.Context(), "p", 0, 0); !errors.Is(err, ErrSettingDecisionFormat) {
		t.Fatalf("a newer record: %v", err)
	}
	// Reading further and writing still work.
	if page := readDecisions(t, s, d.Seq, 0); len(page.Records) != 0 {
		t.Fatalf("page: %+v", page)
	}
	recordDecision(t, s, syntheticDecision("2"), true)
	var kept string
	if err := s.db.QueryRow("SELECT data_json FROM setting_decisions WHERE seq=1").Scan(&kept); err != nil || kept != string(raw) {
		t.Fatalf("a newer record was rewritten: %q, %v", kept, err)
	}
}

func TestSettingDecisionCanceled(t *testing.T) {
	s := openTestStore(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, recorded, err := s.RecordSettingDecision(ctx, "p", syntheticDecision("1")); recorded || !errors.Is(err, context.Canceled) {
		t.Fatalf("recorded %v, %v", recorded, err)
	}
	var seq int64
	if err := s.db.QueryRow("SELECT latest_seq FROM setting_decision_heads").Scan(&seq); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("a canceled write left number %d, %v", seq, err)
	}
}

// A project that an earlier version made has no log until this one opens it.
func TestLatestSettingDecisionsWithoutALog(t *testing.T) {
	s := openTestStore(t)
	marshalTestProject(t, s)
	if _, err := s.db.Exec(`DROP TABLE setting_decision_latest`); err != nil {
		t.Fatal(err)
	}
	if latest, err := s.LatestSettingDecisions(t.Context(), "p"); err != nil || len(latest) != 0 {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
}
