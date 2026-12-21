package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The Codex home in use is one value for the whole process: the process's
// own CODEX_HOME. Every reader already takes it from there (the limit
// reading, the provider check, the worker environment, the chat pane and
// the trust profile), so a home chosen by the owner or by MARSHAL itself is
// put there (setProcessCodexHome) and nothing else has to be told. A worker
// or chat that is already running keeps the home it was started with.

// codexStartEnv is CODEX_HOME as this process was started, before any
// choice replaced it.
var codexStartEnv = os.Getenv("CODEX_HOME")

func init() {
	settingscatalog.SetCodexHomeLister(listedCodexHomeLabels)
}

// setProcessCodexHome makes dir the Codex home of everything this process
// starts or reads from now on.
func setProcessCodexHome(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	_ = os.Setenv("CODEX_HOME", dir)
}

func listedCodexHomes(userHome string) []usage.CodexHome {
	active, err := providerspec.Must("codex").StateDirIn(nil, "")
	if err != nil {
		active = ""
	}
	return usage.CodexHomes(userHome, active)
}

// listedCodexHomeLabels is the labels of the Codex homes MARSHAL lists now,
// the home in use first.
func listedCodexHomeLabels() []string {
	var labels []string
	for _, h := range listedCodexHomes(userHomeDir()) {
		labels = append(labels, h.Label)
	}
	return labels
}

// ResolveCodexHomeChoice returns the preference label for the owner's choice.
func ResolveCodexHomeChoice(value string) (string, error) {
	if value == settingscatalog.CodexHomeStart {
		return value, nil
	}
	userHome := userHomeDir()
	home, err := usage.ResolveCodexHome(listedCodexHomes(userHome), userHome, value)
	return home.Label, err
}

// SavedCodexHome is the listed home a saved codex-home choice puts in use at
// start. It reports false when nothing changes: a CODEX_HOME given at start
// wins for that run, the choice "start" (or none) names no home, a home that
// is no longer listed is not used, and the home already in use needs no
// change.
func SavedCodexHome(startEnv, saved string, homes []usage.CodexHome) (usage.CodexHome, bool) {
	if strings.TrimSpace(startEnv) != "" {
		return usage.CodexHome{}, false
	}
	saved = strings.TrimSpace(saved)
	if saved == "" || saved == settingscatalog.CodexHomeStart {
		return usage.CodexHome{}, false
	}
	home, ok := usage.CodexHomeByLabel(homes, saved)
	if !ok || home.Active {
		return usage.CodexHome{}, false
	}
	return home, true
}

// applySavedCodexHome puts the owner's saved Codex home in use when MARSHAL
// was started without a CODEX_HOME. It is safe to call more than once: after
// the first call the process has a CODEX_HOME.
func applySavedCodexHome() {
	current := os.Getenv("CODEX_HOME")
	if strings.TrimSpace(current) != "" {
		return
	}
	saved := settingscatalog.UserCodexHome()
	if saved == settingscatalog.CodexHomeStart {
		return
	}
	if home, ok := SavedCodexHome(current, saved, usage.CodexHomes(userHomeDir(), "")); ok {
		setProcessCodexHome(home.Dir)
	}
}

// codexCandidateRefreshLeft is the percent left in the home in use at or
// below which the other homes are refreshed from app-server.
const codexCandidateRefreshLeft = 10

// codexHomeLeft is the reading of the tightest window for this model at now.
func codexHomeLeft(q usage.Quota, model string, now time.Time) (int, bool) {
	win, ok := q.ModelBindingAt(model, now)
	if !ok {
		return 0, false
	}
	return QuotaLeft(win), true
}

// HasDispatchRoom keeps automatic routing off a Codex account with only
// one percent left, while preserving the measured percentage for display.
func HasDispatchRoom(provider string, left int) bool {
	if marshalHarnessName(provider) == "codex" {
		return left > 1
	}
	return left > 0
}

// CodexHomeSwitch reports the listed Codex home to use instead of the one in
// use (the reading with Account ""): only when that one is known to lack
// dispatch room and another listed home has a current reading with room.
// Of several it is the one with the most left, the first listed of equals.
// A home whose reading is unknown, failed or stale is never switched to.
func CodexHomeSwitch(qs []usage.Quota, now time.Time) (to usage.Quota, left int, ok bool) {
	return codexHomeSwitchFor(qs, "", now)
}

func codexHomeSwitchFor(qs []usage.Quota, model string, now time.Time) (to usage.Quota, left int, ok bool) {
	active, found := usage.DispatchQuota(qs, "codex")
	if !found {
		return usage.Quota{}, 0, false
	}
	if activeLeft, known := codexHomeLeft(active, model, now); !known || HasDispatchRoom(active.Provider, activeLeft) {
		return usage.Quota{}, 0, false
	}
	for _, q := range qs {
		if q.Provider != "codex" || q.Account == "" || q.CodexStaleAt(now) || q.Err != "" {
			continue
		}
		if plan := strings.TrimSpace(q.Plan); model != "" && (plan == "" || strings.EqualFold(plan, "Free")) {
			continue
		}
		if l, known := codexHomeLeft(q, model, now); known && HasDispatchRoom(q.Provider, l) && (!ok || l > left) {
			to, left, ok = q, l, true
		}
	}
	return to, left, ok
}

// CodexHomeSwitchNote is the Activity line of an automatic switch. It names
// both homes by label only.
func CodexHomeSwitchNote(from, to string, left int) string {
	return codexHomeSwitchNote(from, to, "", 0, left)
}

func codexHomeSwitchNote(from, to, model string, activeLeft, left int) string {
	if from == "" {
		from = "in use"
	}
	reason := "has no limit left"
	if activeLeft > 0 {
		reason = fmt.Sprintf("has too little limit left to dispatch (%d%% left)", activeLeft)
	}
	if model != "" {
		reason += " for " + model
	}
	return fmt.Sprintf("Codex account %s %s. MARSHAL now uses %s (%d%% left) for the Codex limit and for Codex workers and the Codex planner started from now on.", from, reason, to, left)
}

// jobAccountLocked is the account key job i publishes with. A Codex home's
// job is the dispatch account ("") exactly while its home is the one in
// use, and is keyed by its label otherwise; every other job keeps its own.
func (s *PollingService) jobAccountLocked(i int) string {
	job := s.quotaJobs[i]
	if job.Home == "" || s.codexActive == "" {
		return job.Account
	}
	if job.Home == s.codexActive {
		return ""
	}
	if job.Label != "" {
		return job.Label
	}
	return job.Account
}

// useCodexHomeLocked puts job i's home in use: its readings become the
// dispatch account's, and the process's CODEX_HOME names it.
func (s *PollingService) useCodexHomeLocked(i int) {
	s.codexAutoModel = ""
	s.codexNoEligibleHome = false
	s.codexActive = s.quotaJobs[i].Home
	for j := range s.quotas {
		if s.quotas[j].Provider != "" {
			s.quotas[j].Account = s.jobAccountLocked(j)
		}
	}
	if s.setCodexHome != nil {
		s.setCodexHome(s.codexActive)
	}
	if s.runtime != nil {
		s.runtime.codexHomeChanged(s.codexActive)
	}
}

// codexJobLocked is the Codex home job publishing as account, -1 when none.
func (s *PollingService) codexJobLocked(account string) int {
	for i, job := range s.quotaJobs {
		if job.Provider == "codex" && job.Home != "" && s.jobAccountLocked(i) == account {
			return i
		}
	}
	return -1
}

// autoSwitchCodexHomeLocked moves to another listed home when the one in
// use is spent (CodexHomeSwitch) and queues the Activity line. It reports
// whether it switched.
func (s *PollingService) autoSwitchCodexHomeLocked(model string, now time.Time) bool {
	if !s.codexAutoSwitch || s.codexActive == "" {
		return false
	}
	qs := s.quotaSnapshotLocked()
	if model != "" {
		s.codexAutoModel = model
	} else {
		model = s.codexAutoModel
		if model == "" && s.runtime != nil && s.runtime.store != nil {
			settings := marshal.DefaultSettings()
			if saved, err := s.runtime.store.GetMarshalSettings(context.Background(), s.runtime.ProjectID()); err == nil {
				settings = saved.Value
			}
			model, _ = settings.WorkerDefault("codex")
		}
	}
	active, _ := usage.DispatchQuota(qs, "codex")
	activeLeft, known := codexHomeLeft(active, model, now)
	to, left, ok := codexHomeSwitchFor(qs, model, now)
	if !ok && known && activeLeft <= codexCandidateRefreshLeft {
		// Other homes refresh from app-server only on demand: ask now, so
		// the next reading can switch to one with current figures.
		s.refreshCodexCandidatesLocked(model, now)
	}
	if !ok {
		if model == "" || known && HasDispatchRoom(active.Provider, activeLeft) {
			s.codexNoEligibleHome = false
		} else if known && !s.codexNoEligibleHome {
			s.codexNoEligibleHome = true
			s.noteCodexHomeLocked("Codex has too little limit left to dispatch the worker model. Marshal kept the current account because no other account has a verified paid plan with room for that model.")
		}
		return false
	}
	next := s.codexJobLocked(to.Account)
	if next < 0 {
		return false
	}
	from := ""
	if current := s.codexJobLocked(""); current >= 0 {
		from = s.quotaJobs[current].Label
	}
	s.useCodexHomeLocked(next)
	s.codexAutoModel = model
	s.noteCodexHomeLocked(codexHomeSwitchNote(from, s.quotaJobs[next].Label, model, activeLeft, left))
	return true
}

func (s *PollingService) noteCodexHomeLocked(note string) {
	s.codexNotes = append(s.codexNotes, note)
	s.codexSwitches++
	s.codexLastSwitch = CodexSwitchNotice{ID: fmt.Sprintf("%s:%d", s.Cursor().HostEpoch, s.codexSwitches), Text: note}
}

// SwitchCodexHomeForModel checks the account for the model dispatch is about
// to use, before considering model cooldowns.
func (s *PollingService) SwitchCodexHomeForModel(model string, now time.Time) bool {
	if s == nil || model == "" {
		return false
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	if !s.autoSwitchCodexHomeLocked(model, now) {
		return false
	}
	s.hub.PublishObservation(control.Observation{Quotas: s.quotaSnapshotLocked()})
	return true
}

// CodexHomeNotes returns the Activity lines of automatic Codex home
// switches not yet shown, and forgets them.
func (s *PollingService) CodexHomeNotes() []string {
	if s == nil {
		return nil
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	notes := s.codexNotes
	s.codexNotes = nil
	return notes
}

// CodexHomeLabel is the label of the Codex home in use ("~/.codex-5"), ""
// when no Codex home is read.
func (s *PollingService) CodexHomeLabel() string {
	if s == nil {
		return ""
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	if i := s.codexJobLocked(""); i >= 0 {
		return s.quotaJobs[i].Label
	}
	return ""
}

// ErrCodexHomeNotListed refuses a Codex home MARSHAL does not list.
var ErrCodexHomeNotListed = errors.New("not a listed Codex home")

// UseCodexHome puts the listed home shown as label in use now, by the
// owner's choice; "start" is the home MARSHAL was started with. A label
// that is not listed is refused. It returns the label now in use.
func (s *PollingService) UseCodexHome(label string) (string, error) {
	if s == nil {
		return "", ErrCodexHomeNotListed
	}
	label = strings.TrimSpace(label)
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	next := s.codexChoiceLocked(label)
	if next < 0 {
		return "", fmt.Errorf("%w: %s", ErrCodexHomeNotListed, label)
	}
	if s.quotaJobs[next].Home != s.codexActive {
		s.useCodexHomeLocked(next)
		s.hub.PublishObservation(control.Observation{Quotas: s.quotaSnapshotLocked()})
	}
	return s.quotaJobs[next].Label, nil
}

func (s *PollingService) codexChoiceLocked(label string) int {
	for i, job := range s.quotaJobs {
		if job.Provider != "codex" || job.Home == "" {
			continue
		}
		if label == settingscatalog.CodexHomeStart && job.Home == s.codexStart || label != settingscatalog.CodexHomeStart && job.Label == label {
			return i
		}
	}
	return -1
}

// bindStartCodexHome records the launch home before polling starts. An
// explicit launch home is an owner choice, so polling and dispatch keep it
// even when another account has room.
func (s *PollingService) bindStartCodexHome(root string) {
	if start := startCodexHomeDir(root); start != "" {
		s.codexStart = start
	}
	if strings.TrimSpace(codexStartEnv) != "" {
		s.codexAutoSwitch = false
	}
}

// startCodexHomeDir is the resolved home MARSHAL was started with: the
// start CODEX_HOME, else ~/.codex.
func startCodexHomeDir(root string) string {
	getenv := func(key string) string {
		if key == "CODEX_HOME" {
			return codexStartEnv
		}
		return os.Getenv(key)
	}
	dir, err := providerspec.Must("codex").StateDirIn(getenv, root)
	if err != nil {
		return ""
	}
	if homes := usage.CodexHomes("", dir); len(homes) > 0 {
		return homes[0].Dir
	}
	return ""
}

// codexHomeChanged has the Codex sign-in check read the home now in use.
func (r *Runtime) codexHomeChanged(home string) {
	if r == nil || r.providerChecks == nil {
		return
	}
	c := r.providerChecks
	if check := c.checks[c.active["codex"]]; check != nil {
		check.mu.Lock()
		check.home = home
		check.generation++
		bugreport.CacheProvider(r.ProjectRoot(), bugreport.Provider{Name: "codex", Login: "unknown"})
		check.snapshot = ProviderCheck{Installed: check.snapshot.Installed, Version: check.snapshot.Version}
		check.evidence, check.lastAuth = ProviderAuthObservation{}, ProviderAuthObservation{}
		check.signedOutAt, check.retry, check.signInPending = time.Time{}, 0, true
		check.mu.Unlock()
		select {
		case check.wake <- struct{}{}:
		default:
		}
	}
}
