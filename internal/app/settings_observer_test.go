package app

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/autolayer/decide"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/usage"
)

// laterSettings are observed beside the limits, the failover order and the
// workers' models and efforts.
var laterSettings = []string{
	"review-provider", "final-provider", "rework-limit", "worker-stall-minutes", "manual-build-minutes",
	"marshal-model", "marshal-effort", "infra-failover-streak", "infra-cooldown-seconds",
	"thermal-trigger", "thermal-release", "thermal-window", "display-theme", "display-animation",
	"memory-channel", "role-turn-timeout",
}

// observedSettings is how many settings one look decides.
var observedSettings = 2 + 3*len(providerspec.WorkerIDs()) + len(laterSettings)

// observedHost is a synthetic host: its machine, limits and clock are played,
// and every provider CLI on its PATH leaves a mark when it is run.
type observedHost struct {
	*settingsObserver
	t      *testing.T
	trace  *hostTrace
	jobs   []QuotaJob
	ranCLI string
}

func observeHost(t *testing.T, st *store.Store, projectID string) *observedHost {
	t.Helper()
	providerHealth.Reset()
	t.Cleanup(providerHealth.Reset)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	h := &observedHost{t: t, ranCLI: filepath.Join(t.TempDir(), "ran"), trace: &hostTrace{at: time.Now().Truncate(time.Second), now: calmReading()}}
	bin := t.TempDir()
	for _, id := range providerspec.WorkerIDs() {
		script := "#!/bin/sh\necho " + id + " >> '" + h.ranCLI + "'\n"
		if err := os.WriteFile(filepath.Join(bin, providerspec.Must(id).Binary), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		h.jobs = append(h.jobs, QuotaJob{Provider: id})
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	noCards := false
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: h.jobs, Host: h.trace, CodexSwitchCards: &noCards,
		Now: func() time.Time { return h.trace.at }})
	service.runtime = &Runtime{store: st, layout: project.Layout{Root: t.TempDir()}}
	h.settingsObserver = newSettingsObserver(service, st, projectID)
	h.cpus = func() int { return 8 }
	service.observer.Store(h.settingsObserver)
	return h
}

// play passes seconds of machine readings.
func (h *observedHost) play(r hostReading, seconds int) {
	h.trace.now = r
	for range seconds {
		h.polling.pollHost(h.t.Context())
	}
}

func (h *observedHost) lookNow() { h.look(h.t.Context(), h.machine(), h.trace.at) }

// looks passes n observer intervals and looks after each.
func (h *observedHost) looks(r hostReading, n int) {
	for range n {
		h.play(r, int(settingsObserveEvery/time.Second))
		h.lookNow()
	}
}

func (h *observedHost) limit(provider string, q usage.Quota) {
	h.t.Helper()
	for i, job := range h.jobs {
		if job.Provider == provider {
			h.polling.publishQuota(i, job, q, h.trace.at)
			return
		}
	}
	h.t.Fatalf("no job for %s", provider)
}

func (h *observedHost) left(percent float64) usage.Quota {
	return usage.Quota{Known: true, AsOf: h.trace.at, Windows: []usage.Window{{Label: "wk", LeftPercent: percent, ResetsAt: h.trace.at.Add(24 * time.Hour)}}}
}

// list puts a model list where a worker launch would have left it.
func (h *observedHost) list(provider string, catalog providers.Catalog) {
	h.t.Helper()
	binary, err := project.FindBinary(providerspec.Must(provider).Binary)
	if err != nil {
		h.t.Fatal(err)
	}
	key := provider + "\x00" + binary
	if provider == "claude" {
		key = "claude-help\x00" + binary
	}
	providerModelsCache.Lock()
	providerModelsCache.rows[key] = providerModelsRow{at: h.trace.at, catalog: catalog}
	providerModelsCache.Unlock()
	h.t.Cleanup(func() {
		providerModelsCache.Lock()
		delete(providerModelsCache.rows, key)
		providerModelsCache.Unlock()
	})
}

// checked is what the background provider checks would have found.
func (h *observedHost) checked(status ProviderAuthStatus) {
	checks := &providerChecks{active: map[string]providerCheckKey{}, checks: map[providerCheckKey]*providerCheck{}}
	for _, id := range providerspec.WorkerIDs() {
		key := providerCheckKey{provider: id}
		checks.active[id] = key
		checks.checks[key] = &providerCheck{snapshot: ProviderCheck{CheckedAt: h.trace.at, Installed: true,
			Auth: ProviderAuthObservation{Provider: id, Status: status, ObservedAt: h.trace.at}}}
	}
	h.polling.runtime.providerChecks = checks
}

func (h *observedHost) latest(key string) store.SettingDecision {
	h.t.Helper()
	all, err := h.store.LatestSettingDecisions(h.t.Context(), h.project)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, d := range all {
		if d.Key == key {
			return d
		}
	}
	h.t.Fatalf("nothing recorded for %s", key)
	return store.SettingDecision{}
}

func (h *observedHost) records() int {
	h.t.Helper()
	page, err := h.store.SettingDecisions(h.t.Context(), h.project, 0, 0)
	if err != nil {
		h.t.Fatal(err)
	}
	return len(page.Records)
}

func decisionInput(d store.SettingDecision, name string) store.SettingDecisionInput {
	for _, in := range d.Inputs {
		if in.Name == name {
			return in
		}
	}
	return store.SettingDecisionInput{}
}

func (h *observedHost) noCLIRan() {
	h.t.Helper()
	if raw, err := os.ReadFile(h.ranCLI); !os.IsNotExist(err) {
		h.t.Fatalf("the observer ran provider CLIs: %s %v", raw, err)
	}
}

// A synthetic history: every change is written once, however often it is seen,
// and small movements are not written at all.
func TestSettingsObserverRecordsChangesNotLooks(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	h := observeHost(t, s.Store, s.ProjectID)
	h.checked(AuthStatusSignedIn)
	h.list("codex", providers.Catalog{Default: "gpt-6.2-sol", Models: []providers.Model{{ID: "gpt-6.2-sol", Efforts: []string{"medium"}}}})
	h.limit("codex", h.left(80))
	h.limit("claude", h.left(60))

	want := map[string]int{}
	step := func(name string, changed ...string) {
		t.Helper()
		for _, key := range changed {
			want[key]++
		}
		got, total := h.polling.SettingsObservation(), 0
		for _, n := range want {
			total += n
		}
		if !maps.Equal(got.Records, want) || h.records() != total || got.Lost != 0 || got.FailedLooks != 0 {
			t.Fatalf("%s: %+v, log %d; want %v", name, got, h.records(), want)
		}
	}
	// The governed edition fixes the limits and the order, so nothing about
	// them can change there.
	inDefault := func(keys ...string) []string {
		if !isExtremeBuild {
			return nil
		}
		return keys
	}

	h.looks(calmReading(), 1)
	step("the machine was not measured for long enough")
	h.looks(calmReading(), 3)
	first := append([]string{"global-cap", "failover-order"}, laterSettings...)
	for _, id := range providerspec.WorkerIDs() {
		first = append(first, id+"-limit", id+"-worker-model", id+"-worker-effort")
	}
	step("first look", first...)
	if len(first) != observedSettings {
		t.Fatalf("%d settings, want %d", len(first), observedSettings)
	}
	if isExtremeBuild {
		if d := h.latest("global-cap"); d.Proposed.Text != "4" || d.Effective.Text != "12" || d.Effect != settingscatalog.EffectStronger {
			t.Fatalf("global limit %+v", d)
		}
	}

	small := calmReading()
	small.availGiB = 38
	h.limit("codex", h.left(78))
	h.limit("claude", h.left(61))
	h.looks(small, 10)
	step("small movements")

	dip := calmReading()
	dip.availGiB = 5
	h.play(dip, 5)
	h.looks(calmReading(), 6)
	step("a short dip")

	providerHealth.Mark("codex", "usage limit reached", h.trace.at.Add(time.Hour))
	h.looks(calmReading(), 5)
	step("codex at its limit", inDefault("codex-limit", "failover-order")...)
	providerHealth.Clear("codex")
	h.looks(calmReading(), 5)
	step("codex back", inDefault("codex-limit", "failover-order")...)

	h.limit("claude", usage.Quota{Err: "synthetic failure"})
	h.looks(calmReading(), 5)
	step("an old limit reading", inDefault("failover-order")...)
	h.limit("claude", h.left(60))
	h.looks(calmReading(), 5)
	step("a new limit reading", inDefault("failover-order")...)

	h.looks(dip, 10)
	step("lasting low memory", inDefault("global-cap")...)
	if isExtremeBuild {
		if d := h.latest("global-cap"); d.Proposed.Text != "2" {
			t.Fatalf("global limit %+v", d)
		}
	}
	h.trace.at = h.trace.at.Add(8 * time.Hour) // The computer slept.
	h.limit("codex", h.left(78))
	h.limit("claude", h.left(60))
	h.looks(dip, 5)
	step("after sleep")

	// Readings that stay away are written down in the end, once.
	h.trace.at = h.trace.at.Add(time.Hour)
	h.limit("codex", h.left(78))
	h.limit("claude", h.left(60))
	for range 12 {
		h.trace.at = h.trace.at.Add(settingsObserveEvery)
		h.lookNow()
	}
	step("no machine readings", inDefault("global-cap")...)
	h.looks(dip, 6)
	step("machine readings again", inDefault("global-cap")...)

	// Another run of the host writes each setting once more.
	h.epoch, h.previous = "synthetic-next-run", nil
	h.looks(dip, 3)
	step("next host run", first...)
	h.noCLIRan()
}

// observedOutcome is everything of a run that the observer must not touch.
type observedOutcome struct {
	Launches  []string
	Admission DispatchAdmission
	Settings  marshal.Settings
	Revision  int64
	Pauses    map[string]string
	Tasks     []string
}

// observedRunIsManual turns the approved run and its project to Manual. The
// store refuses that change while a run is open, so the test writes it itself.
func observedRunIsManual(t *testing.T, s *MarshalService, path string) {
	t.Helper()
	run, rev, err := s.load(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	run.Settings.WorkMode = marshal.WorkModeManual
	run.Compatibility = newMarshalCompatibility(marshal.WorkModeManual)
	if err := s.save(t.Context(), "run", run, rev); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE marshal_settings SET data_json = json_set(data_json, '$.work_mode', 'manual') WHERE project_id = ?`, s.ProjectID); err != nil {
		t.Fatal(err)
	}
	if now, err := s.Store.GetMarshalSettings(t.Context(), s.ProjectID); err != nil || now.Value.EffectiveWorkMode() != marshal.WorkModeManual {
		t.Fatalf("project settings: %+v, %v", now.Value.WorkMode, err)
	}
}

// The same work with and without the observer gives the same launches and the
// same settings, in Auto and in Manual.
func TestSettingsObserverChangesNothing(t *testing.T) {
	run := func(t *testing.T, mode marshal.WorkMode, observe bool) observedOutcome {
		path := filepath.Join(t.TempDir(), "state.db")
		s, _ := marshalFixture(t, 2, path)
		record, err := s.Store.GetMarshalSettings(t.Context(), s.ProjectID)
		if err != nil {
			t.Fatal(err)
		}
		saved := record.Value
		saved.WorkMode = marshal.WorkModeAuto
		saved, err = settingscatalog.Apply(saved, "codex-worker-model", "gpt-6.2-mini")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Store.SetMarshalSettingsAs(t.Context(), s.ProjectID, saved, record.Revision, "owner"); err != nil {
			t.Fatal(err)
		}
		h := observeHost(t, s.Store, s.ProjectID)
		h.checked(AuthStatusSignedIn)
		unchanged := savedPreferences(t, h)
		catalog := providers.Catalog{Default: "gpt-6.2-sol", Models: []providers.Model{{ID: "gpt-6.2-sol"}, {ID: "gpt-6.2-mini"}}}
		h.list("codex", catalog)
		s.WorkerModels = func(context.Context, string) (providers.Catalog, error) { return catalog, nil }
		s.LaneCap = h.polling.HostLaneCap
		providerHealth.Mark("codex", "usage limit reached", h.trace.at.Add(time.Hour))
		hot := calmReading()
		hot.temp, hot.availGiB = 97, 3

		var out observedOutcome
		inner := s.Drivers["worker"].(driver.Governed)
		s.Drivers["worker"] = driver.Governed{Provider: inner.Provider, Run: func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
			choice := s.defaultWorkerChoice(ctx, saved, "codex")
			out.Launches = append(out.Launches, fmt.Sprint(req.Task.PlanTaskID, req.Task.Worker, req.Model, choice))
			return inner.Run(ctx, req)
		}}
		watch := func() {
			h.play(hot, 90)
			if observe {
				h.lookNow()
			}
		}
		watch()
		startIntegrityRun(t, s, marshal.Budget{})
		if mode == marshal.WorkModeManual {
			observedRunIsManual(t, s, path)
			saved.WorkMode = mode
		}
		for _, id := range []string{"a", "b"} {
			watch()
			d, err := s.Dispatch(t.Context(), "run", id, "write files")
			if err != nil {
				t.Fatal(err)
			}
			watch()
			if _, err := s.CollectHandIn(t.Context(), "run", d); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Review(t.Context(), "run", id, knownCharge()); err != nil {
				t.Fatal(err)
			}
			if err := s.Merge(t.Context(), "run", id); err != nil {
				t.Fatal(err)
			}
		}
		watch()
		var running []MarshalDispatch
		for i := range 6 {
			running = append(running, MarshalDispatch{TaskID: fmt.Sprint("running-", i)})
		}
		out.Admission, _, _ = s.recoveryAdmission(t.Context(), marshal.Run{Settings: saved}, marshal.Task{PlanTaskID: "next", Worker: "worker"}, running, time.Now())
		after, err := s.Store.GetMarshalSettings(t.Context(), s.ProjectID)
		if err != nil {
			t.Fatal(err)
		}
		out.Settings, out.Revision = after.Value, after.Revision
		out.Pauses = map[string]string{}
		for key, e := range providerHealth.entries {
			// The rest of the key names the account's folder, new in each test.
			key, _, _ = strings.Cut(key, "@")
			out.Pauses[key] = e.reason
		}
		final, _, err := s.load(t.Context(), "run")
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range final.Tasks {
			out.Tasks = append(out.Tasks, fmt.Sprint(task.PlanTaskID, task.State, task.Worker, task.WorkerChoice))
		}
		h.noCLIRan()
		unchanged()
		if observe {
			d := h.latest("codex-worker-model")
			if d.Mode != mode || d.Outcome != store.SettingDecisionObserved || h.records() < observedSettings {
				t.Fatalf("not observed: %+v", d)
			}
		} else if h.records() != 0 {
			t.Fatal("records without an observer")
		}
		return out
	}
	for _, mode := range []marshal.WorkMode{marshal.WorkModeAuto, marshal.WorkModeManual} {
		t.Run(string(mode), func(t *testing.T) {
			var without, with observedOutcome
			t.Run("without", func(t *testing.T) { without = run(t, mode, false) })
			t.Run("with", func(t *testing.T) { with = run(t, mode, true) })
			if len(without.Launches) != 2 || !reflect.DeepEqual(with, without) {
				t.Fatalf("with the observer\n%+v\nwithout\n%+v", with, without)
			}
		})
	}
}

func TestSettingsObserverCountsLostWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, _ := marshalFixture(t, 1, path)
	h := observeHost(t, s.Store, s.ProjectID)
	rename := func(from, to string) {
		t.Helper()
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec("ALTER TABLE " + from + " RENAME TO " + to); err != nil {
			t.Fatal(err)
		}
	}
	h.play(calmReading(), 90)
	rename("setting_decision_heads", "synthetic_away")
	h.lookNow()
	if got := h.polling.SettingsObservation(); got.Lost != observedSettings || len(got.Records) != 0 || got.Looks != 1 {
		t.Fatalf("while nothing can be saved: %+v", got)
	}
	rename("synthetic_away", "setting_decision_heads")
	h.looks(calmReading(), 3)
	if got := h.polling.SettingsObservation(); got.Lost != observedSettings || h.records() != observedSettings {
		t.Fatalf("afterwards: %+v, log %d", got, h.records())
	}
	if in := decisionInput(h.latest("global-cap"), lostWritesInput); in.Value.Text != fmt.Sprint(observedSettings) {
		t.Fatalf("the next record does not say what was lost: %+v", in)
	}

	// The end of the host is not a loss.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h.look(ctx, h.machine(), h.trace.at)
	if got := h.polling.SettingsObservation(); got.Lost != observedSettings || got.FailedLooks != 0 {
		t.Fatalf("the end of the host was counted: %+v", got)
	}

	rename("marshal_settings", "synthetic_away")
	h.lookNow()
	rename("synthetic_away", "marshal_settings")
	if got := h.polling.SettingsObservation(); got.FailedLooks != 1 || got.Lost != observedSettings {
		t.Fatalf("unreadable settings: %+v", got)
	}
}

func TestSettingsObserverStoresNoAccount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, repo := marshalFixture(t, 1, path)
	h := observeHost(t, s.Store, s.ProjectID)
	const home = "/synthetic-home/.codex-private"
	for i := range h.jobs {
		h.jobs[i].Label, h.jobs[i].Home = "~/.synthetic-label", home
	}
	h.polling.quotaJobs = h.jobs
	h.polling.codexActive = home
	h.checked(AuthStatusSignedIn)
	for _, id := range providerspec.WorkerIDs() {
		q := h.left(50)
		q.Label, q.Email, q.Plan, q.From = "~/.synthetic-label", "syn…@synthetic.example", "Synthetic plan", "codex app-server"
		h.limit(id, q)
	}
	providerHealth.Mark("claude", "usage limit for synthetic-person@synthetic.example", h.trace.at.Add(time.Hour))
	h.looks(calmReading(), 4)
	if isExtremeBuild {
		if in := decisionInput(h.latest("failover-order"), "codex.left-percent"); in.Value.Text != "50" {
			t.Fatalf("the limits were not used: %+v", in)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT data_json FROM setting_decisions UNION ALL SELECT data_json FROM setting_decision_latest")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for ; rows.Next(); n++ {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{"synthetic-label", "synthetic-home", "codex-private", "synthetic.example", "synthetic-person", "Synthetic plan", usage.CodexHomeID(home), repo} {
			if strings.Contains(raw, private) {
				t.Fatalf("a record holds %q: %s", private, raw)
			}
		}
	}
	if err := rows.Err(); err != nil || n != 2*observedSettings {
		t.Fatalf("%d rows, %v", n, err)
	}
}

func TestSettingsObserverFacts(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	h := observeHost(t, s.Store, s.ProjectID)
	facts := func(id string, change ...string) providerFacts {
		t.Helper()
		settings := marshal.DefaultSettings()
		for i := 0; i < len(change); i += 2 {
			var err error
			if settings, err = settingscatalog.Apply(settings, change[i], change[i+1]); err != nil {
				t.Fatal(err)
			}
		}
		return h.provider(t.Context(), settings, h.polling.Quotas(), id, h.trace.at)
	}

	// What nobody has read yet is unknown, not missing.
	f := facts("codex")
	if f.provider.Installed.Known || f.provider.SignedIn.Known || f.provider.Left.Known || f.provider.Room.Known || f.catalog.Models.Known {
		t.Fatalf("facts out of nothing: %+v", f)
	}
	h.checked(AuthStatusNotSignedIn)
	if f = facts("codex"); !f.provider.Installed.Value || !f.provider.SignedIn.Known || f.provider.SignedIn.Value {
		t.Fatalf("a finished check was not used: %+v", f.provider)
	}

	// A pause after failures is a pause, but not a usage limit.
	providerHealth.Mark("codex", "infrastructure failure (synthetic)", h.trace.at.Add(time.Hour))
	if f = facts("codex"); !f.provider.Paused.Value || f.limitPause.Value {
		t.Fatalf("after failures: %+v", f)
	}
	providerHealth.Mark("codex", "usage limit reached", h.trace.at.Add(time.Minute))
	if f = facts("codex"); !f.limitPause.Value {
		t.Fatal("the pause after failures hides the usage limit")
	}
	providerHealth.Mark("claude", "Worker stalled: no output or worktree change for 10m0s", h.trace.at.Add(time.Hour))
	if f = facts("claude"); !f.provider.Paused.Value || f.limitPause.Value {
		t.Fatalf("after a worker that hung: %+v", f)
	}

	// One percent is no room for codex, and a model at its limit has none.
	h.limit("codex", h.left(1))
	if f = facts("codex"); f.provider.Room.Value || !f.provider.Room.Known || f.provider.Left.Value != 1 || !f.provider.ResetsAt.Known {
		t.Fatalf("one percent: %+v", f.provider)
	}
	h.limit("claude", h.left(50))
	providerHealth.Mark(modelHealthKey("claude", "opus"), "usage limit reached", h.trace.at.Add(time.Hour))
	h.list("claude", providers.Catalog{Models: []providers.Model{{ID: "sonnet"}, {ID: "opus"}, {ID: "haiku"}, {ID: "synthetic"}}})
	models := facts("claude", "claude-worker-model", "claude-sonnet-5-5").catalog.Models.Value
	if !models[0].InUse || !models[0].Room.Value || models[1].InUse || models[1].Room.Value || !models[1].Room.Known {
		t.Fatalf("claude models %+v", models)
	}
	if models[0].Strength != 1 || models[2].Strength != 2 || models[3].Strength != 0 {
		t.Fatalf("strengths %+v", models)
	}

	// A model the provider no longer lists is not mistaken for its default.
	h.list("codex", providers.Catalog{Default: "gpt-6.2-sol", Models: []providers.Model{{ID: "gpt-6.2-sol", Efforts: []string{"medium"}}}})
	models = facts("codex", "codex-worker-model", "gpt-5-gone").catalog.Models.Value
	if len(models) != 1 || models[0].InUse || !models[0].Default {
		t.Fatalf("codex models %+v", models)
	}
	h.trace.at = h.trace.at.Add(time.Hour)
	if f = facts("codex"); f.catalog.Models.Stale {
		t.Fatal("a list goes stale with every cache period")
	}

	// agy has a model for each effort, and a limit for each group of models.
	h.list("agy", providers.Catalog{Models: []providers.Model{{ID: "gemini-4-neon-high"}, {ID: "claude-opus-5-high"}}})
	groups := h.left(40)
	groups.Windows[0].Label = "Gemini wk"
	groups.Windows = append(groups.Windows, usage.Window{Label: "Claude and GPT wk", LeftPercent: 70, ResetsAt: h.trace.at.Add(time.Hour)})
	h.limit("agy", groups)
	providerHealth.Mark(agyGroupHealthKey("Claude and GPT"), "usage limit reached", h.trace.at.Add(time.Hour))
	f = facts("agy")
	models = f.catalog.Models.Value
	if !models[0].InUse || models[0].NameEffort != "high" || !models[0].Room.Value || models[1].Room.Value || f.limitPause.Value || f.provider.Left.Value != 40 {
		t.Fatalf("agy with one group left: %+v", f)
	}
	providerHealth.Mark(agyGroupHealthKey("Gemini"), "usage limit reached", h.trace.at.Add(time.Hour))
	if f = facts("agy"); !f.limitPause.Value || f.provider.Room.Value {
		t.Fatalf("agy with no group left: %+v", f)
	}
	h.noCLIRan()
}

// The record names whose the value is, and the owner's value stays in it.
func TestSettingsObserverNamesTheOwnersValue(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	h := observeHost(t, s.Store, s.ProjectID)
	h.checked(AuthStatusSignedIn)
	h.list("codex", providers.Catalog{Default: "gpt-6.2-sol", Models: []providers.Model{{ID: "gpt-6.2-sol"}, {ID: "gpt-6.2-mini"}}})
	h.looks(calmReading(), 4)
	if d := h.latest("codex-worker-model"); d.Pin != "" || d.Proposed.Text != "gpt-6.2-sol" {
		t.Fatalf("a default: %+v", d)
	}
	record, err := s.Store.GetMarshalSettings(t.Context(), s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := settingscatalog.Apply(record.Value, "codex-worker-model", "gpt-6.2-mini")
	if err != nil {
		t.Fatal(err)
	}
	revision, _, err := s.Store.CommitMarshalSettings(t.Context(), s.ProjectID, saved, record.Revision, "owner")
	if err != nil {
		t.Fatal(err)
	}
	h.looks(calmReading(), 2)
	d := h.latest("codex-worker-model")
	if d.Pin != string(store.SettingIntentSet) || d.Revision != revision || d.Effective.Text != "gpt-6.2-mini" || d.Proposed.Text != "gpt-6.2-sol" || !strings.Contains(d.Why, "owner's own value stays") {
		t.Fatalf("the owner's value: %+v", d)
	}
}

func TestHostCritical(t *testing.T) {
	calm := hostwatch.Sample{MemTotalBytes: 32 << 30, MemTotalBytesKnown: true, MemAvailableBytes: 16 << 30, MemAvailableBytesKnown: true}
	for name, c := range map[string]struct {
		change          func(*hostwatch.Sample)
		critical, known bool
	}{
		"calm":           {func(*hostwatch.Sample) {}, false, true},
		"no reading":     {func(s *hostwatch.Sample) { s.MemAvailableBytesKnown = false }, false, false},
		"low memory":     {func(s *hostwatch.Sample) { s.MemAvailableBytes = 2 << 30 }, false, true},
		"no memory left": {func(s *hostwatch.Sample) { s.MemAvailableBytes = 1 << 30 }, true, true},
		"swap full": {func(s *hostwatch.Sample) {
			s.SwapTotalBytes, s.SwapTotalBytesKnown, s.SwapFreeBytes, s.SwapFreeBytesKnown = 10<<30, true, 1<<30, true
		}, true, true},
		"no swap":  {func(s *hostwatch.Sample) { s.SwapTotalBytesKnown, s.SwapFreeBytesKnown = true, true }, false, true},
		"very hot": {func(s *hostwatch.Sample) { s.CPUPackageTempC, s.CPUPackageTempCKnown = 95, true }, true, true},
	} {
		s := calm
		c.change(&s)
		if critical, known := hostCritical(s); critical != c.critical || known != c.known {
			t.Errorf("%s: critical %v, known %v", name, critical, known)
		}
	}
}

// One observer per project: the process that owns it. It ends with the runtime.
func TestSettingsObserverRunsWithTheOwnerOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	root := diffTestRepo(t)
	if _, err := Bootstrap(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	owner, err := Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	client, err := OpenWithOptions(t.Context(), root, Options{ClientOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	first := owner.StartPollingService(t.Context())
	if !first.SettingsObservation().Watching || owner.StartPollingService(t.Context()) != first {
		t.Fatal("the owner does not watch with one observer")
	}
	if client.StartPollingService(t.Context()).SettingsObservation().Watching {
		t.Fatal("a client watches too")
	}
	closed := make(chan error, 1)
	go func() { closed <- owner.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the observer holds up the end of the runtime")
	}
}

// savedPreferences saves an own value in the user's preferences and in the
// project's file, and returns the check that both files are still the same.
func savedPreferences(t *testing.T, h *observedHost) func() {
	t.Helper()
	prefs, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settingscatalog.ApplyPreference(prefs, "thermal-trigger", "95", "owner", 0); err != nil {
		t.Fatal(err)
	}
	channel, _ := controlProjectFileSetting(h.polling.runtime.ProjectRoot(), "memory-channel")
	if err := os.MkdirAll(filepath.Dir(channel), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := settingscatalog.WriteScopedPreference(channel, "memory-channel", "prompt", "owner"); err != nil {
		t.Fatal(err)
	}
	files := func() (out []string) {
		for _, path := range []string{prefs, channel} {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(raw))
		}
		return out
	}
	before := files()
	return func() {
		t.Helper()
		if after := files(); !reflect.DeepEqual(after, before) {
			t.Fatalf("a preference changed: %q, before %q", after, before)
		}
	}
}

// Every setting that the catalogue lets Marshal choose is written down, and no
// other one except those the governed edition fixes.
func TestSettingsObserverCoversEverySettingMarshalMayChoose(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	h := observeHost(t, s.Store, s.ProjectID)
	h.looks(calmReading(), 4)
	all, err := h.store.LatestSettingDecisions(t.Context(), h.project)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]store.SettingDecision{}
	for _, d := range all {
		seen[d.Key] = d
	}
	if len(seen) != observedSettings {
		t.Errorf("%d settings recorded, want %d", len(seen), observedSettings)
	}
	for _, r := range settingscatalog.Registry() {
		d, recorded := seen[r.Key]
		delete(seen, r.Key)
		if r.Policy.Decider.Automatic() && !recorded {
			t.Errorf("%s is Marshal's to choose and not observed", r.Key)
		}
		if !recorded {
			continue
		}
		if !r.Policy.Decider.Automatic() && (r.Policy.Decider != settingscatalog.DeciderFixed || !strings.Contains(d.Why, "edition fixes")) {
			t.Errorf("%s is not Marshal's to choose: %+v", r.Key, d)
		}
		if want := map[bool]string{true: "user", false: "project"}[r.Place == settingscatalog.PlaceUser]; d.Scope != want {
			t.Errorf("%s has scope %q", r.Key, d.Scope)
		}
	}
	if len(seen) != 0 {
		t.Errorf("recorded without being a setting: %v", seen)
	}
	h.noCLIRan()
}

func TestSettingsObserverNamesTheOwnersPreferences(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	h := observeHost(t, s.Store, s.ProjectID)
	savedPreferences(t, h)
	t.Setenv("NO_COLOR", "1")
	t.Setenv(marshalRoleTurnTimeoutEnv, "30m")
	h.looks(calmReading(), 4)
	for key, want := range map[string][3]string{ // pin, stored, effective
		"thermal-trigger":   {"owner-set", "95", "95"},
		"thermal-window":    {"", "", "30"},
		"memory-channel":    {"owner-set", "prompt", "prompt"},
		"display-theme":     {launchPin, "", "no-color"},
		"role-turn-timeout": {launchPin, "", "30m0s"},
	} {
		d := h.latest(key)
		if got := [3]string{d.Pin, d.Stored.Text, d.Effective.Text}; got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
	if d := h.latest("memory-channel"); d.Proposed.Text != "auto" || !strings.Contains(d.Why, "owner's own value stays") {
		t.Errorf("memory channel %+v", d)
	}

	// A file that cannot be read is not mistaken for the defaults.
	prefs, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prefs, []byte("{synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	channel, _ := controlProjectFileSetting(h.polling.runtime.ProjectRoot(), "memory-channel")
	if err := os.WriteFile(channel, []byte("/synthetic/private file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.looks(calmReading(), 1)
	if d := h.latest("memory-channel"); d.Effective.State != store.SettingValueUnknown || h.polling.SettingsObservation().Lost != 0 {
		t.Errorf("text that is no channel: %+v, %+v", d, h.polling.SettingsObservation())
	}
	if d := h.latest("thermal-window"); d.Effective.State != store.SettingValueUnknown || d.Proposed.State != store.SettingValueUnknown {
		t.Errorf("out of a damaged file: %+v", d)
	}
}

// sensingHost is a host that also reads its sensors.
type sensingHost struct {
	*hostTrace
	critical map[string]float64 // by chip and label
}

func (h sensingHost) Sensors() hostwatch.SensorReadings {
	out := hostwatch.SensorReadings{At: h.at, TemperaturesKnown: true}
	for name, c := range h.critical {
		chip, label, _ := strings.Cut(name, "/")
		out.Temperatures = append(out.Temperatures, hostwatch.TemperatureSensor{Chip: chip, Label: label,
			CriticalC: hostwatch.SensorValue{Value: c, Known: c > 0}})
	}
	return out
}

func TestSettingsObserverUsesSensorsAndMeasurements(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	h := observeHost(t, s.Store, s.ProjectID)
	h.looks(calmReading(), 4)
	if d := h.latest("thermal-trigger"); d.Proposed.State != store.SettingValueUnknown || d.Effective.Text != "90" {
		t.Fatalf("without sensors: %+v", d)
	}

	// Only the sensor that the thermal rule measures counts.
	h.polling.host = sensingHost{h.trace, map[string]float64{
		"coretemp/Package id 0": 95, "coretemp/Package id 1": 100, "coretemp/Core 0": 70, "nvme/Composite": 80, "synthetic/Package id 0": 60}}
	for i := range 25 {
		m := store.Measurement{Kind: store.MeasuredWorker, Subject: "codex", At: h.trace.at,
			Worker: &store.WorkerMeasurement{Mode: "native", Finished: true, Printed: true, LongestSilence: time.Duration(i) * 10 * time.Second}}
		if i > 22 { // neither one that was stopped nor one that never printed
			m.Worker.Finished, m.Worker.Printed, m.Worker.LongestSilence = i == 23, i == 24, 14*time.Minute
		}
		if err := h.store.RecordMeasurement(t.Context(), h.project, m); err != nil {
			t.Fatal(err)
		}
	}
	h.looks(calmReading(), int(silencesEvery/settingsObserveEvery)+1)
	if d := h.latest("thermal-trigger"); d.Proposed.Text != "85" || d.Scope != "user" || d.Effect != settingscatalog.EffectStronger {
		t.Fatalf("with sensors: %+v", d)
	}
	if d := h.latest("thermal-release"); d.Proposed.Text != "80" {
		t.Fatalf("release: %+v", d)
	}
	d := h.latest("worker-stall-minutes")
	if n, longest := decisionInput(d, "workers-measured").Value.Text, decisionInput(d, "longest-silence-minutes").Value.Text; n != "23" || longest != "4" {
		t.Fatalf("measured workers %q, longest %q", n, longest)
	}
	if isExtremeBuild && d.Proposed.Text != "10" {
		t.Fatalf("stall: %+v", d)
	}
	// After a restart nothing about a user setting is forgotten.
	h.previous = nil
	before := h.records()
	h.looks(calmReading(), 2)
	if h.records() != before || h.previous["thermal-trigger"].Scope != "user" {
		t.Fatalf("%d records, before %d: %+v", h.records(), before, h.previous["thermal-trigger"])
	}
}

func TestSettingsObserverMarshalChoice(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	h := observeHost(t, s.Store, s.ProjectID)
	h.checked(AuthStatusSignedIn)
	h.list("claude", providers.Catalog{Models: []providers.Model{{ID: "sonnet", Efforts: []string{"high"}}, {ID: "opus", Efforts: []string{"high"}}}})
	settings := marshal.DefaultSettings()
	// Several engines are installed: the owner has chosen one.
	if err := os.MkdirAll(filepath.Join(h.polling.runtime.ProjectRoot(), ".marshal"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.polling.runtime.ProjectRoot(), ".marshal", "marshal-provider"), []byte("claude"), 0600); err != nil {
		t.Fatal(err)
	}
	decided := func() (chosen, effort store.SettingDecision) {
		t.Helper()
		record := store.MarshalRecord[marshal.Settings]{Value: settings}
		h.previous = map[string]store.SettingDecision{}
		for _, d := range h.decisions(t.Context(), record, nil, true, h.trace.at) {
			switch d.Key {
			case "marshal-model":
				chosen = d
			case "marshal-effort":
				effort = d
			}
		}
		return chosen, effort
	}
	m, e := decided()
	if m.Proposed.Text != "opus" || m.Effective.Text != "provider default" || decisionInput(m, "marshal-provider").Value.Text != "claude" || e.Proposed.Text != "provider default" {
		t.Fatalf("nothing chosen: %+v %+v", m, e)
	}
	settings.MarshalModel, settings.MarshalEffort, settings.MarshalModelProvider = "sonnet", "high", "claude"
	if m, e = decided(); m.Proposed.Text != "sonnet" || e.Proposed.Text != "high" {
		t.Fatalf("chosen: %+v %+v", m, e)
	}
	// A choice for another provider is not in use here.
	settings.MarshalModelProvider = "codex"
	h.intents = store.SettingIntents{Settings: []store.SettingIntent{
		{Key: "marshal-model", Holder: store.SettingHeldByOwner, Reason: store.SettingIntentSet},
		{Key: "marshal-effort", Holder: store.SettingHeldByOwner, Reason: store.SettingIntentSet}}}
	if m, e = decided(); m.Pin != "" || e.Pin != "" || strings.Contains(m.Why+e.Why, "own value stays") || !strings.Contains(m.Why, "Marshal's own default") {
		t.Fatalf("whose value: %+v %+v", m, e)
	}
	if m, e = decided(); m.Effective.Text != "provider default" || m.Stored.Text != "sonnet" || e.Effective.Text != "provider default" {
		t.Fatalf("chosen for codex: %+v %+v", m, e)
	}

	// The Codex Marshal asks for an effort by itself, or for the one selected.
	root := h.polling.runtime.ProjectRoot()
	if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".marshal", "marshal-provider"), []byte("codex"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.list("codex", providers.Catalog{Default: "gpt-6.2", Models: []providers.Model{{ID: "gpt-6.2", Efforts: []string{"medium"}}, {ID: "gpt-6.2-sol", Efforts: []string{"medium", "high"}}}})
	settings, h.intents = marshal.DefaultSettings(), store.SettingIntents{}
	if m, e = decided(); m.Proposed.Text != "gpt-6.2-sol" || !strings.Contains(m.Why, "Marshal's own default") || !strings.Contains(e.Why, "starts with high, Marshal's own default") {
		t.Fatalf("codex, nothing chosen: %+v %+v", m, e)
	}
	if err := h.store.InitProject(t.Context(), model.Project{ID: localProjectID, Repository: root, DefaultBranch: "main", PackVersion: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.SetExecutionModelPreference(t.Context(), model.ExecutionModelPreference{ProjectID: localProjectID, Adapter: "codex", Model: "gpt-6.2", Effort: "medium"}, 0); err != nil {
		t.Fatal(err)
	}
	if m, e = decided(); m.Proposed.Text != "gpt-6.2" || !strings.Contains(m.Why, "selected for this provider") || !strings.Contains(e.Why, "starts with medium, the one selected") {
		t.Fatalf("codex, selected: %+v %+v", m, e)
	}
	h.noCLIRan()
}

// Running workers already hold their memory, so the overall limit counts them.
func TestSettingsObserverCountsRunningWorkers(t *testing.T) {
	s, _ := marshalFixture(t, 2)
	h := observeHost(t, s.Store, s.ProjectID)
	count := func(want int) {
		t.Helper()
		machine := []decide.Machine{{At: h.trace.at}, {At: h.trace.at}}
		h.countWorkers(t.Context(), machine, h.trace.at)
		for _, m := range machine {
			if !m.Workers.Known || m.Workers.Value != want {
				t.Fatalf("workers %+v, want %d", m.Workers, want)
			}
		}
	}
	count(0) // No run.
	startIntegrityRun(t, s, marshal.Budget{})
	count(0)
	setState := func(state marshal.TaskState) {
		t.Helper()
		run, revision, err := s.load(t.Context(), "run")
		if err != nil {
			t.Fatal(err)
		}
		for i := range run.Tasks {
			run.Tasks[i].State = state
		}
		if err := s.save(t.Context(), "run", run, revision); err != nil {
			t.Fatal(err)
		}
	}
	setState(marshal.Dispatched)
	count(0) // They just started: the readings are older than their memory use.
	count(2)
	h.looks(calmReading(), 5)
	if in := decisionInput(h.latest("global-cap"), "workers-running"); in.Value.Text != "2" || in.Source != factFromRun {
		t.Fatalf("recorded %+v", in)
	}
	setState(marshal.Queued)
	count(0)
	h.noCLIRan()
}

// Where the project names no Marshal, the record names the one a start would
// take: the only one that can be it, and none while the owner has to choose.
func TestSettingsObserverNamesTheReadyMarshal(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	h := observeHost(t, s.Store, s.ProjectID)
	settings := marshal.DefaultSettings()
	named := func(out ...string) string {
		facts := map[string]providerFacts{}
		for _, id := range providerspec.WorkerIDs() {
			f := h.provider(t.Context(), settings, h.polling.Quotas(), id, h.trace.at)
			if slices.Contains(out, id) {
				f.provider.SignedIn = decide.Reading[bool]{Known: true}
			}
			facts[id] = f
		}
		chat, _ := h.marshalChat(t.Context(), settings, h.polling.Quotas(), facts, h.trace.at)
		return chat.Provider.Value
	}
	order := MarshalPickOrder()
	if got := named(); got != "" {
		t.Fatalf("with nothing known: %q, want the owner's choice", got)
	}
	last := len(order) - 1
	if got := named(order[:last]...); got != order[last] {
		t.Fatalf("with only %s left: %q", order[last], got)
	}
}
