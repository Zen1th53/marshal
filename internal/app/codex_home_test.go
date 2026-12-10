package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/usage"
)

// codexHomeQuota is a current Codex reading with left percent of its week.
func codexHomeQuota(label string, left float64, now time.Time) usage.Quota {
	return usage.Quota{Known: true, AsOf: now, Label: label,
		Windows: []usage.Window{{Label: "wk", LeftPercent: left, ResetsAt: now.Add(24 * time.Hour)}}}
}

// codexHomeService is a polling service over two listed Codex homes that
// never touches the process environment: ~/.codex is the home in use at
// start and ~/.codex-5 is listed beside it. set receives every home put in
// use.
func codexHomeService(t *testing.T, autoSwitch bool, set *[]string) (*PollingService, []QuotaJob) {
	t.Helper()
	jobs := []QuotaJob{
		{Provider: "codex", Label: "~/.codex", Home: "/homes/a"},
		{Provider: "codex", Account: "~/.codex-5", Label: "~/.codex-5", Home: "/homes/b"},
		{Provider: "claude"},
	}
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: jobs, CodexAutoSwitch: &autoSwitch,
		SetCodexHome: func(dir string) { *set = append(*set, dir) }})
	return service, jobs
}

// A CODEX_HOME given at start decides which home is the Codex dispatch
// account: its reading is the one the limit decision reads, the Codex
// sign-in check runs in it, and Codex workers and the Codex planner get it,
// because they take the process environment. ~/.codex, spent, is only
// listed beside it.
func TestStartCodexHomeDecidesLimitReadingAndLaunchEnvironment(t *testing.T) {
	home := isolateCodexHomes(t)
	now := time.Now()
	writeFakeCodexHome(t, filepath.Join(home, ".codex"), "developer@example.com", "team", 0, now)
	five := filepath.Join(home, ".codex-5")
	writeFakeCodexHome(t, five, "five@example.com", "team", 53, now)
	t.Setenv("CODEX_HOME", five)
	root := t.TempDir()

	var jobs []QuotaJob
	for _, job := range providerQuotaJobsIn(root, home) {
		if job.Provider == "codex" {
			jobs = append(jobs, job)
		}
	}
	if len(jobs) != 2 || jobs[0].Account != "" || jobs[0].Label != "~/.codex-5" || jobs[1].Account != "~/.codex" {
		t.Fatalf("codex jobs = %+v, want the start home ~/.codex-5 as the dispatch account and ~/.codex listed", jobs)
	}
	if resolved, err := filepath.EvalSymlinks(five); err != nil || jobs[0].Home != resolved {
		t.Fatalf("dispatch home = %q, want %q (%v)", jobs[0].Home, resolved, err)
	}

	var set []string
	off := false
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: jobs, CodexAutoSwitch: &off,
		SetCodexHome: func(dir string) { set = append(set, dir) }})
	for i, job := range jobs {
		service.publishQuota(i, job, job.Read(t.Context(), now), now)
	}
	q, ok := usage.DispatchQuota(service.Quotas(), "codex")
	if !ok || q.Label != "~/.codex-5" {
		t.Fatalf("limit decision reads %+v (%v), want the start home ~/.codex-5", q, ok)
	}
	if left, known := codexHomeLeft(q, "", now); !known || left != 53 {
		t.Fatalf("codex limit left = %d (%v), want the start home's 53", left, known)
	}
	if got := service.CodexHomeLabel(); got != "~/.codex-5" {
		t.Fatalf("home in use = %q", got)
	}
	if len(set) != 0 {
		t.Fatalf("the home in use was changed: %q", set)
	}

	// Workers (driver: workerenv.Host(os.Environ())) and the planner's chat
	// take the process environment; the sign-in check is given the home.
	if !slices.Contains(os.Environ(), "CODEX_HOME="+five) {
		t.Fatal("the launch environment lost the start CODEX_HOME")
	}
	if got := newProviderChecks(root, os.Getenv).active["codex"].home; got != five {
		t.Fatalf("codex sign-in check home = %q, want %q", got, five)
	}
}

// A home put in use after the start is the process's CODEX_HOME, which is
// what every Codex launch and reading takes.
func TestChosenCodexHomeIsTheLaunchEnvironment(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	dir := filepath.Join(t.TempDir(), ".codex-5")
	setProcessCodexHome(dir)
	if got := os.Getenv("CODEX_HOME"); got != dir {
		t.Fatalf("CODEX_HOME = %q, want %q", got, dir)
	}
	if !slices.Contains(os.Environ(), "CODEX_HOME="+dir) {
		t.Fatal("the launch environment does not name the chosen home")
	}
}

// At start a CODEX_HOME given on the command line wins over the saved
// codex-home choice; without one the saved choice names a listed home, and
// a home that is not listed is never used.
func TestSavedCodexHomeYieldsToStartCodexHome(t *testing.T) {
	homes := []usage.CodexHome{
		{Dir: "/homes/a", Label: "~/.codex", Active: true},
		{Dir: "/homes/b", Label: "~/.codex-5"},
	}
	if h, ok := SavedCodexHome("", "~/.codex-5", homes); !ok || h.Dir != "/homes/b" {
		t.Fatalf("saved choice = %+v, %v; want ~/.codex-5", h, ok)
	}
	for name, c := range map[string]struct{ start, saved string }{
		"start CODEX_HOME given": {"/homes/c", "~/.codex-5"},
		"choice is start":        {"", settingscatalog.CodexHomeStart},
		"no choice":              {"", ""},
		"home not listed":        {"", "~/.codex-9"},
		"a path, not a label":    {"", "/homes/b"},
		"already in use":         {"", "~/.codex"},
	} {
		if h, ok := SavedCodexHome(c.start, c.saved, homes); ok {
			t.Fatalf("%s: chose %+v", name, h)
		}
	}
}

// The switch decision: only when the home in use is spent, and only to a
// listed home with a current reading and limit left, the one with the most.
func TestCodexHomeSwitchChoosesListedHomeWithLimit(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	account := func(q usage.Quota, account string) usage.Quota {
		q.Provider, q.Account = "codex", account
		return q
	}
	stale := account(codexHomeQuota("~/.codex-3", 90, now), "~/.codex-3")
	stale.Stale = true
	spent := account(codexHomeQuota("~/.codex", 0, now), "")
	qs := []usage.Quota{
		account(codexHomeQuota("~/.codex-2", 10, now), "~/.codex-2"),
		spent,
		stale,
		account(codexHomeQuota("~/.codex-5", 53, now), "~/.codex-5"),
		{Provider: "claude", Account: "", Known: true, Windows: []usage.Window{{Label: "wk", LeftPercent: 99, ResetsAt: now.Add(time.Hour)}}},
	}
	to, left, ok := CodexHomeSwitch(qs, now)
	if !ok || to.Label != "~/.codex-5" || left != 53 {
		t.Fatalf("switch = %q %d%% (%v), want ~/.codex-5 with 53%%", to.Label, left, ok)
	}
	note := CodexHomeSwitchNote("~/.codex", to.Label, left)
	if !strings.Contains(note, "~/.codex has no limit left") || !strings.Contains(note, "~/.codex-5 (53% left)") {
		t.Fatalf("note = %q", note)
	}

	withLimit := slices.Clone(qs)
	withLimit[1] = account(codexHomeQuota("~/.codex", 7, now), "")
	if to, _, ok := CodexHomeSwitch(withLimit, now); ok {
		t.Fatalf("left a home that has limit for %q", to.Label)
	}
	if to, _, ok := CodexHomeSwitch([]usage.Quota{spent, stale, account(codexHomeQuota("~/.codex-4", 0, now), "~/.codex-4")}, now); ok {
		t.Fatalf("switched to %q, which has no current limit", to.Label)
	}
	if _, _, ok := CodexHomeSwitch(qs[:1], now); ok {
		t.Fatal("switched before the home in use was read")
	}
}

// When the Codex home in use reads as spent and another listed home has
// limit, the service uses that one by itself: its reading becomes the one
// the limit decision reads, the launch environment is given its directory,
// and one Activity line says so, naming both homes by label.
func TestPollingServiceUsesAnotherCodexHomeWhenSpent(t *testing.T) {
	now := time.Now()
	var set []string
	service, jobs := codexHomeService(t, true, &set)
	service.publishQuota(1, jobs[1], codexHomeQuota("~/.codex-5", 53, now), now)
	if len(set) != 0 || service.CodexHomeLabel() != "~/.codex" {
		t.Fatalf("switched before the home in use was spent: %q", set)
	}
	service.publishQuota(0, jobs[0], codexHomeQuota("~/.codex", 0, now), now)

	if len(set) != 1 || set[0] != "/homes/b" {
		t.Fatalf("launch environment given %q, want the home with limit /homes/b", set)
	}
	qs := service.Quotas()
	q, ok := usage.DispatchQuota(qs, "codex")
	if !ok || q.Label != "~/.codex-5" {
		t.Fatalf("limit decision reads %+v (%v), want ~/.codex-5", q, ok)
	}
	if left, known := codexHomeLeft(q, "", now); !known || left != 53 {
		t.Fatalf("codex limit left = %d (%v), want 53", left, known)
	}
	for _, other := range qs {
		if other.Provider == "codex" && other.Label == "~/.codex" && other.Account != "~/.codex" {
			t.Fatalf("the spent home is still the dispatch account: %+v", other)
		}
	}
	notes := service.CodexHomeNotes()
	if len(notes) != 1 || !strings.Contains(notes[0], "~/.codex has no limit left") || !strings.Contains(notes[0], "now uses ~/.codex-5 (53% left)") {
		t.Fatalf("Activity lines = %q", notes)
	}
	if strings.Contains(notes[0], "/homes/") || strings.Contains(notes[0], "@") {
		t.Fatalf("the Activity line shows a path or an e-mail: %q", notes[0])
	}
	if again := service.CodexHomeNotes(); len(again) != 0 {
		t.Fatalf("the switch was said twice: %q", again)
	}
	// The same readings again change nothing and say nothing.
	service.publishQuota(0, jobs[0], codexHomeQuota("~/.codex", 0, now), now)
	if len(set) != 1 || len(service.CodexHomeNotes()) != 0 {
		t.Fatalf("switched again: %q", set)
	}

	// Where MARSHAL does not switch by itself the spent home stays in use.
	var kept []string
	manual, jobs := codexHomeService(t, false, &kept)
	manual.publishQuota(1, jobs[1], codexHomeQuota("~/.codex-5", 53, now), now)
	manual.publishQuota(0, jobs[0], codexHomeQuota("~/.codex", 0, now), now)
	if len(kept) != 0 || manual.CodexHomeLabel() != "~/.codex" || len(manual.CodexHomeNotes()) != 0 {
		t.Fatalf("switched with the automatic switch off: %q", kept)
	}
}

func TestCodexHomeSwitchRequiresPaidPlanForWorkerModel(t *testing.T) {
	now := time.Now()
	const model = "gpt-6.2-sol"
	var set []string
	service, jobs := codexHomeService(t, true, &set)
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Polling must respect the configured worker model before dispatch runs.
	service.runtime = &Runtime{store: st}
	free := codexHomeQuota(jobs[1].Label, 90, now)
	free.Plan = "Free"
	service.publishQuota(1, jobs[1], free, now)
	spent := codexHomeQuota(jobs[0].Label, 0, now)
	spent.Plan = "Plus"
	service.publishQuota(0, jobs[0], spent, now)
	if service.SwitchCodexHomeForModel(model, now) || len(set) != 0 || service.CodexHomeLabel() != jobs[0].Label {
		t.Fatal("switched to the Free account for a configured model")
	}
	if notes := service.CodexHomeNotes(); len(notes) != 1 || !strings.Contains(notes[0], "kept the current account") {
		t.Fatalf("expected one explanation about keeping the account, got %q", notes)
	}

	paid := codexHomeQuota("~/.codex-paid", 20, now)
	paid.Provider, paid.Account, paid.Plan = "codex", paid.Label, "Pro"
	qs := append(service.Quotas(), paid)
	if to, left, ok := codexHomeSwitchFor(qs, model, now); !ok || to.Account != paid.Account || left != 20 {
		t.Fatalf("expected the paid account with 20%% left, got %q, %d%%, %v", to.Account, left, ok)
	}
	if to, _, ok := codexHomeSwitchFor(qs, "", now); !ok || to.Plan != "Free" {
		t.Fatalf("expected the most limit left with no model selected, got plan %q, %v", to.Plan, ok)
	}
}

// The owner's choice puts a listed home in use at once and refuses a home
// that is not listed, a path included; "start" goes back to the home
// MARSHAL was started with.
func TestUseCodexHomeSelectsListedHomeAndRefusesUnlisted(t *testing.T) {
	now := time.Now()
	var set []string
	service, jobs := codexHomeService(t, false, &set)
	service.publishQuota(0, jobs[0], codexHomeQuota("~/.codex", 80, now), now)
	service.publishQuota(1, jobs[1], codexHomeQuota("~/.codex-5", 53, now), now)

	for _, bad := range []string{"~/.codex-9", "/homes/b", "", "claude"} {
		if label, err := service.UseCodexHome(bad); !errors.Is(err, ErrCodexHomeNotListed) {
			t.Fatalf("%q was accepted as %q (%v)", bad, label, err)
		}
	}
	if len(set) != 0 || service.CodexHomeLabel() != "~/.codex" {
		t.Fatalf("a refused choice changed the home in use: %q", set)
	}

	label, err := service.UseCodexHome("~/.codex-5")
	if err != nil || label != "~/.codex-5" {
		t.Fatalf("listed home refused: %q, %v", label, err)
	}
	if len(set) != 1 || set[0] != "/homes/b" {
		t.Fatalf("launch environment given %q, want /homes/b", set)
	}
	if q, ok := usage.DispatchQuota(service.Quotas(), "codex"); !ok || q.Label != "~/.codex-5" {
		t.Fatalf("limit decision reads %+v (%v), want ~/.codex-5", q, ok)
	}
	// Choosing the home already in use changes nothing.
	if _, err = service.UseCodexHome("~/.codex-5"); err != nil || len(set) != 1 {
		t.Fatalf("re-choosing the home in use: %v, %q", err, set)
	}

	label, err = service.UseCodexHome(settingscatalog.CodexHomeStart)
	if err != nil || label != "~/.codex" || len(set) != 2 || set[1] != "/homes/a" {
		t.Fatalf("start = %q, %v, %q; want the start home ~/.codex", label, err, set)
	}
	if q, ok := usage.DispatchQuota(service.Quotas(), "codex"); !ok || q.Label != "~/.codex" {
		t.Fatalf("limit decision reads %+v (%v), want ~/.codex", q, ok)
	}
}

func TestCodexHomeSwitchRespectsEdition(t *testing.T) {
	now := time.Now()
	jobs := []QuotaJob{
		{Provider: "codex", Home: "/homes/a", Label: "a"},
		{Provider: "codex", Home: "/homes/b", Label: "b", Account: "b"},
	}
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: jobs, SetCodexHome: func(string) {}})
	service.publishQuota(0, jobs[0], codexHomeQuota("a", 0, now), now)
	service.publishQuota(1, jobs[1], codexHomeQuota("b", 53, now), now)
	want := "a"
	if settingscatalog.EditionLabel == "default" {
		want = "b"
	}
	if got := service.CodexHomeLabel(); got != want {
		t.Fatalf("active home %q, want %q for this edition", got, want)
	}
}

func TestCodexHomeSwitchDiscardsOldAuthEvidence(t *testing.T) {
	now := time.Now()
	var switched []string
	service, _ := codexHomeService(t, false, &switched)
	key := providerCheckKey{provider: "codex", home: "/homes/a"}
	check := &providerCheck{home: key.home, wake: make(chan struct{}, 1)}
	rt := &Runtime{providerChecks: &providerChecks{
		active: map[string]providerCheckKey{"codex": key},
		checks: map[providerCheckKey]*providerCheck{key: check},
	}}
	service.runtime = rt
	old := ProviderCheck{CheckedAt: now, Installed: true, Auth: ProviderAuthObservation{
		Status: AuthStatusNotSignedIn, ObservedAt: now,
	}}
	check.finishGeneration(0, old, true, 0)
	if _, err := service.UseCodexHome("~/.codex-5"); err != nil {
		t.Fatal(err)
	}
	check.finishGeneration(0, old, true, 0) // The old in-flight probe completes after the switch.
	if got := rt.ProviderCheckSnapshot("codex"); got.Auth.Status != "" || !got.SignedOutAt.IsZero() || !got.Installed {
		t.Fatalf("new account inherited old auth evidence: %+v", got)
	}
	if check.home != "/homes/b" || check.retry != 0 || len(check.wake) != 1 {
		t.Fatalf("check did not restart for B: home=%q retry=%s", check.home, check.retry)
	}
}
