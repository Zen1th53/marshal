package app

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Only heat lowers what Auto starts, and nothing lowers what the owner starts in
// Manual. There he reads why the machine is slow; Auto writes nothing.
func TestMachineWarningNamesEveryReason(t *testing.T) {
	const (
		hot  = "The machine is hot: CPU at 96 °C"
		low  = "Memory is running low: 3 GB of 66 GB memory free"
		busy = "The machine is busy: load 42.0 on 28 CPU threads"
		goes = ". The build of next starts as you ordered. "
	)
	for _, tc := range []struct {
		name    string
		reading hostReading
		line    string
		lowers  bool // what Auto starts
	}{
		{"calm", calmReading(), "", false},
		{"busy", hostReading{temp: 55, load: 42, busy: 97, availGiB: 40}, busy + goes + "Let running work finish before starting more.", false},
		{"short of memory", hostReading{temp: 55, load: 3, busy: 10, availGiB: 3}, low + goes + "Close programs you do not need, or use fewer workers.", false},
		{"all at once", hostReading{temp: 96, load: 42, busy: 97, availGiB: 3}, hot + ". " + low + ". " + busy + goes + "Consider fewer workers until it cools.", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			_, r, s := manualOrderRuntime(t)
			polling, play := tracedPolling(t)
			r.pollingService.Store(polling)
			s.LaneCap = polling.HostLaneCap
			play(calmReading(), 40)
			play(tc.reading, 45)
			for _, mode := range []marshal.WorkMode{marshal.WorkModeAuto, marshal.WorkModeManual} {
				settings := marshal.DefaultSettings()
				settings.WorkMode = mode
				_, configured := marshal.EffectiveWorkerLimits(settings)
				held := tc.lowers && mode == marshal.WorkModeAuto
				run, next := marshal.Run{Settings: settings}, marshal.Task{PlanTaskID: "next", Worker: "codex"}
				for i := range HotWorkerCap(configured) {
					run.Tasks = append(run.Tasks, marshal.Task{PlanTaskID: "running-" + string(rune('a'+i)), Worker: "codex", State: marshal.Dispatched})
				}
				if adm, _, _ := s.recoveryAdmission(t.Context(), run, next, nil, time.Now()); adm.Allowed == held {
					t.Errorf("%s with %d of %d running: %+v", mode, len(run.Tasks), configured, adm)
				}
				if n := s.hostLaneCap(run, configured); (n < configured) != held {
					t.Errorf("%s may use %d of %d", mode, n, configured)
				}
				var want, notes []string
				if mode == marshal.WorkModeManual && tc.line != "" {
					want = []string{tc.line}
				}
				s.warnManualHost(run, "build of next", func(line string) { notes = append(notes, line) })
				if !slices.Equal(notes, want) {
					t.Errorf("%s says %q, want %q", mode, notes, want)
				}
			}
		})
	}
}

// An answer that this version cannot read names nobody, so the value counts as the owner's
// and the row in Settings says why.
func TestSettingsRowOfAnUnreadableHistory(t *testing.T) {
	p := newDecidedSettings(t)
	before := p.row("rework-limit").Source
	db, err := sql.Open("sqlite", p.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO audit_events(event_id,event_type,project_id,aggregate_revision,timestamp,data_json)
		VALUES('synthetic','marshal.settings.intent','decided',1,'2026-01-02T03:04:05Z','{"format":2,"answer":"keep"}')`); err != nil {
		t.Fatal(err)
	}
	const words = "pinned: it is not known who set this value, so it counts as yours"
	if now := p.row("rework-limit").Source; strings.Contains(before, words) || !strings.HasSuffix(now, " · "+words) {
		t.Errorf("the row says %q, before %q", now, before)
	}
}
