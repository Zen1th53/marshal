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
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The Codex home in use is one value for the whole process: the process's
// own CODEX_HOME. Every reader already takes it from there (the limit
// reading, the provider check, the worker environment, the chat pane and
// the trust profile), so a home chosen by the owner is put there
// (setProcessCodexHome) and nothing else has to be told. A worker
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

// CodexHomeSwitch reports the listed Codex home the owner could use instead
// of the one in use (the reading with Account ""): only when that one is
// known to lack dispatch room and another listed home has a current reading
// with room. Of several it is the one with the most left, the first listed of
// equals. A home whose reading is unknown, failed or stale is never offered.
// It changes nothing.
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
		if q.CodexStaleAt(now) || q.Err != "" {
			continue
		}
		if l, room := codexCandidateLeft(q, model, now); room && (!ok || l > left) {
			to, left, ok = q, l, true
		}
	}
	return to, left, ok
}

// codexCandidateLeft is the limit left for model on a home not in use, and
// whether that is room to work with. A model needs a known paid plan.
func codexCandidateLeft(q usage.Quota, model string, now time.Time) (int, bool) {
	if q.Provider != "codex" || q.Account == "" {
		return 0, false
	}
	if plan := strings.TrimSpace(q.Plan); model != "" && (plan == "" || strings.EqualFold(plan, "Free")) {
		return 0, false
	}
	left, known := codexHomeLeft(q, model, now)
	return left, known && HasDispatchRoom(q.Provider, left)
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
	// Choosing another home answers the question about this one.
	s.closeCodexCardLocked(true)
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

// CodexSwitchCard is the owner's question about a spent Codex home: keep it
// and wait for its reset, or use the other home from now on. MARSHAL never
// answers it; without an answer the home in use stays. The labels are the
// masked ones usage.CodexHomes gives, never a path or an e-mail.
type CodexSwitchCard struct {
	// ID names one exhaustion. It stays the same while the figures change; a
	// reset that moves later is a new one.
	ID string
	// Account is the spent home in use, Candidate the listed home with the
	// most limit left.
	Account, Candidate CodexSwitchAccount
	// Model is the model whose own limit is spent, "" for the account's
	// main limit.
	Model string
	// ResetsAt is when every spent window of that limit has reset.
	ResetsAt time.Time
	OpenedAt time.Time
}

// CodexSwitchAccount is one account of the card: its masked label, its plan
// ("" unknown) and the percent left of the limit in question.
type CodexSwitchAccount struct {
	Label, Plan string
	Left        int
}

// CodexSwitchChoice is an answer to the card.
type CodexSwitchChoice string

const (
	// CodexSwitchHome uses the candidate for Codex work started from now on.
	CodexSwitchHome CodexSwitchChoice = "switch"
	// CodexSwitchWait keeps the home in use until its reset.
	CodexSwitchWait CodexSwitchChoice = "wait"
)

// ErrCodexSwitchStale refuses an answer to a card that is no longer the one
// shown.
var ErrCodexSwitchStale = errors.New("this Codex account question has changed or is closed")

// codexExhaustion remembers that one limit of one home ran out, so it is
// asked about once. until is the reset the owner was shown and candidate the
// home the Activity line named.
type codexExhaustion struct {
	id, candidate string
	until         time.Time
	answered      bool
}

// codexOpenCard is the open card with what it is judged on.
type codexOpenCard struct {
	CodexSwitchCard
	key, model, candidate string
}

// codexResetDrift is how far two readings of one reset may lie apart.
const codexResetDrift = 5 * time.Minute

// codexSpentLimit reports the limit of model that lacks dispatch room at now:
// its bucket ("" is the main one) and when the last of its spent windows
// resets. known is false when the reading says nothing about it.
func codexSpentLimit(q usage.Quota, model string, now time.Time) (bucket string, until time.Time, spent, known bool) {
	win, known := q.ModelBindingAt(model, now)
	if !known {
		return "", time.Time{}, false, false
	}
	if HasDispatchRoom("codex", QuotaLeft(win)) {
		return win.LimitID, time.Time{}, false, true
	}
	windows, _ := q.ModelWindows(model)
	for _, w := range windows {
		if w = w.At(now); w.Known() && !HasDispatchRoom("codex", QuotaLeft(w)) && w.ResetsAt.After(until) {
			until = w.ResetsAt
		}
	}
	return win.LimitID, until, true, true
}

func (s *PollingService) codexLimitKeyLocked(bucket string) string {
	return s.codexActive + "\x00" + bucket
}

// askCodexSwitchLocked opens the owner's card when the home in use is spent
// for model and another listed home has room, once per exhaustion. It never
// changes the home. It reports whether the card changed.
func (s *PollingService) askCodexSwitchLocked(model string, now time.Time) bool {
	if !s.codexSwitchCards || s.codexActive == "" {
		return false
	}
	changed := s.refreshCodexCardLocked(now)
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
	qs := s.quotaSnapshotLocked()
	active, _ := usage.DispatchQuota(qs, "codex")
	bucket, until, spent, known := codexSpentLimit(active, model, now)
	if known && !spent {
		s.endCodexExhaustionLocked(bucket, model, now)
	}
	to, left, ok := codexHomeSwitchFor(qs, model, now)
	if !ok {
		activeLeft, _ := codexHomeLeft(active, model, now)
		if known && activeLeft <= codexCandidateRefreshLeft {
			// Other homes refresh from app-server only on demand: ask now, so
			// the next reading can offer one with current figures.
			s.refreshCodexCandidatesLocked(model, now)
		}
		if model == "" || known && !spent {
			s.codexNoEligibleHome = false
		} else if spent && !s.codexNoEligibleHome && !s.codexAskedLocked(bucket, until, now) {
			s.codexNoEligibleHome = true
			s.noteCodexHomeLocked("Codex has too little limit left to dispatch the worker model. Marshal kept the current account because no other account has a verified paid plan with room for that model.")
		}
		return changed
	}
	key := s.codexLimitKeyLocked(bucket)
	asked := s.codexAskedLocked(bucket, until, now)
	if s.codexCard != nil || asked && s.codexExhausted[key].answered {
		return changed
	}
	if !asked {
		s.newCodexExhaustionLocked(key)
	}
	s.codexNoEligibleHome = false
	card := &codexOpenCard{key: key, model: model, candidate: to.Account}
	card.OpenedAt = now
	if bucket != "" {
		card.Model = model
	}
	card.Account.Label, card.Account.Plan = active.Label, active.Plan
	card.Account.Left, _ = codexHomeLeft(active, model, now)
	card.Candidate = CodexSwitchAccount{Label: to.Label, Plan: to.Plan, Left: left}
	s.codexCard = card
	s.setCodexCardResetLocked(until)
	s.noteCodexCardLocked(now)
	return true
}

func (s *PollingService) newCodexExhaustionLocked(key string) {
	if s.codexExhausted == nil {
		s.codexExhausted = map[string]codexExhaustion{}
	}
	s.codexCards++
	s.codexExhausted[key] = codexExhaustion{id: fmt.Sprintf("codex-switch:%s:%d", s.Cursor().HostEpoch, s.codexCards)}
}

// noteCodexCardLocked writes the open card's Activity line, once per
// exhaustion and candidate.
func (s *PollingService) noteCodexCardLocked(now time.Time) {
	card := s.codexCard
	if ex := s.codexExhausted[card.key]; ex.candidate != card.Candidate.Label {
		ex.candidate = card.Candidate.Label
		s.codexExhausted[card.key] = ex
		s.noteCodexHomeLocked(codexSwitchQuestion(card.CodexSwitchCard, s.codexNameLocked, now))
	}
}

// codexAskedLocked reports whether the exhaustion of bucket, read now as
// lasting to until, already has its card. After the reset it was shown with,
// a limit that is still spent is a new one.
func (s *PollingService) codexAskedLocked(bucket string, until, now time.Time) bool {
	ex, ok := s.codexExhausted[s.codexLimitKeyLocked(bucket)]
	return ok && (now.Before(ex.until) || !until.After(ex.until.Add(codexResetDrift)))
}

func (s *PollingService) setCodexCardResetLocked(until time.Time) {
	ex := s.codexExhausted[s.codexCard.key]
	s.codexCard.ID, s.codexCard.ResetsAt = ex.id, until
	ex.until = until
	s.codexExhausted[s.codexCard.key] = ex
}

// refreshCodexCardLocked brings the open card up to the readings, or closes
// it when its question no longer stands. It judges the card on its own model,
// so work on another model does not close it. It reports whether it changed.
func (s *PollingService) refreshCodexCardLocked(now time.Time) bool {
	card := s.codexCard
	if card == nil {
		return false
	}
	before := card.CodexSwitchCard
	qs := s.quotaSnapshotLocked()
	active, _ := usage.DispatchQuota(qs, "codex")
	bucket, until, spent, known := codexSpentLimit(active, card.model, now)
	if !spent || s.codexLimitKeyLocked(bucket) != card.key {
		if known && !spent {
			s.endCodexExhaustionLocked(bucket, card.model, now)
		}
		s.closeCodexCardLocked(false)
		return true
	}
	// The candidate shown stays while it has room: an owner about to answer
	// does not see it replaced by one with a little more.
	left, room := 0, false
	for _, q := range qs {
		if q.Provider == "codex" && q.Account == card.candidate {
			if left, room = codexCandidateLeft(q, card.model, now); room {
				card.Candidate = CodexSwitchAccount{Label: q.Label, Plan: q.Plan, Left: left}
			}
			break
		}
	}
	if !room {
		to, left, ok := codexHomeSwitchFor(qs, card.model, now)
		if !ok {
			s.closeCodexCardLocked(false)
			return true
		}
		card.candidate = to.Account
		card.Candidate = CodexSwitchAccount{Label: to.Label, Plan: to.Plan, Left: left}
	}
	card.Account.Plan = active.Plan
	card.Account.Left, _ = codexHomeLeft(active, card.model, now)
	later := until.After(card.ResetsAt.Add(codexResetDrift))
	if later {
		// A longer window ran out too. That is another question: an answer
		// to the shorter wait must not count for this one.
		s.newCodexExhaustionLocked(card.key)
		card.OpenedAt = now
	}
	s.setCodexCardResetLocked(until)
	if later {
		s.noteCodexCardLocked(now)
	}
	return card.CodexSwitchCard != before
}

// closeCodexCardLocked withdraws the open card. An answered exhaustion is not
// asked about again; one whose card lost its candidate is, when a home has
// room again.
func (s *PollingService) closeCodexCardLocked(answered bool) {
	if s.codexCard == nil {
		return
	}
	if ex, ok := s.codexExhausted[s.codexCard.key]; ok && answered {
		ex.answered = true
		s.codexExhausted[s.codexCard.key] = ex
	}
	s.codexCard = nil
}

// endCodexExhaustionLocked forgets the exhaustion of bucket on the home in
// use, which has room again for model. Dispatch keeps a model it read as spent
// out for a fixed time that can outlast the reset (markKnownEmptyFor); that
// hold ends here, so waiting work starts after the reset.
func (s *PollingService) endCodexExhaustionLocked(bucket, model string, now time.Time) {
	delete(s.codexExhausted, s.codexLimitKeyLocked(bucket))
	if model != "" {
		providerHealth.endKnownEmpty(modelHealthKey("codex", model), "no limit left for "+model, now)
	}
	if bucket == "" {
		providerHealth.endKnownEmpty("codex", providerReadEmpty, now)
	}
}

// endKnownEmpty ends key's cooldown at now when it was recorded for reason.
// The entry stays, so new starts are still paced after it.
func (h *ProviderHealth) endKnownEmpty(key, reason string, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key = quotaHealthKey(providerHealthKey(key), "")
	if e, ok := h.entries[key]; ok && e.reason == reason && e.until.After(now) {
		e.until = now
		h.entries[key] = e
	}
}

// CodexSwitchCard is the open question about a spent Codex home, for the
// Board to show; false when there is none.
func (s *PollingService) CodexSwitchCard() (CodexSwitchCard, bool) {
	if s == nil {
		return CodexSwitchCard{}, false
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	s.refreshCodexCardLocked(s.now())
	if s.codexCard == nil {
		return CodexSwitchCard{}, false
	}
	return s.codexCard.CodexSwitchCard, true
}

// AnswerCodexSwitch applies the owner's answer to the card shown as id with
// candidate (its label). Only the owner's own click or key may call it. An
// answer to a card that has changed since is refused, so MARSHAL never uses a
// home the owner was not shown. Workers and chats already running keep their
// home, and the saved codex-home choice is not changed. It returns the label
// of the home in use.
func (s *PollingService) AnswerCodexSwitch(id, candidate string, choice CodexSwitchChoice) (string, error) {
	if s == nil {
		return "", ErrCodexSwitchStale
	}
	if choice != CodexSwitchHome && choice != CodexSwitchWait {
		return "", fmt.Errorf("%w: unknown answer %q", model.ErrInvalid, choice)
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	now := s.now()
	changed := s.refreshCodexCardLocked(now)
	card := s.codexCard
	next := -1
	if card != nil {
		next = s.codexJobLocked(card.candidate)
	}
	if card == nil || next < 0 || card.ID != id || card.Candidate.Label != candidate {
		if changed {
			s.hub.PublishObservation(control.Observation{Quotas: s.quotaSnapshotLocked()})
		}
		return "", ErrCodexSwitchStale
	}
	label := card.Account.Label
	if choice == CodexSwitchWait {
		s.closeCodexCardLocked(true)
		s.noteCodexHomeLocked(fmt.Sprintf("You chose to wait. MARSHAL keeps the Codex account %s until its limit resets (%s).", s.codexNameLocked(label), QuotaResetClock(card.ResetsAt, now)))
	} else {
		label = s.quotaJobs[next].Label
		s.useCodexHomeLocked(next)
		s.codexAutoModel = card.model
		s.noteCodexHomeLocked(fmt.Sprintf("You switched the Codex account. MARSHAL now uses %s (%d%% left) for the Codex limit and for Codex workers and the Codex planner started from now on; the ones already running keep theirs.", s.codexNameLocked(label), card.Candidate.Left))
	}
	s.hub.PublishObservation(control.Observation{Quotas: s.quotaSnapshotLocked()})
	return label, nil
}

// codexNameLocked names a Codex account in a text: its masked email, or the
// label of its home while the email is unknown.
func (s *PollingService) codexNameLocked(label string) string {
	for _, q := range s.quotaSnapshotLocked() {
		if q.Provider == "codex" && q.Label == label && q.Email != "" {
			return q.Email
		}
	}
	return label
}

// codexSwitchQuestion is the card as one Activity line. Only the command that
// switches names the home.
func codexSwitchQuestion(card CodexSwitchCard, name func(label string) string, now time.Time) string {
	account := name(card.Account.Label)
	reason := "has no limit left"
	if card.Account.Left > 0 {
		reason = fmt.Sprintf("has too little limit left to dispatch (%d%% left)", card.Account.Left)
	}
	if card.Model != "" {
		reason += " for " + card.Model
	}
	return fmt.Sprintf("Codex account %s %s (resets %s). %s has %d%% left. MARSHAL keeps %s until you choose. To switch: /marshal settings %s %s",
		account, reason, QuotaResetClock(card.ResetsAt, now), name(card.Candidate.Label), card.Candidate.Left, account, settingscatalog.CodexHomeKey, card.Candidate.Label)
}

func (s *PollingService) noteCodexHomeLocked(note string) {
	s.codexNotes = append(s.codexNotes, note)
	s.codexSwitches++
	s.codexLastSwitch = CodexSwitchNotice{ID: fmt.Sprintf("%s:%d", s.Cursor().HostEpoch, s.codexSwitches), Text: note}
}

// AskCodexSwitchForModel checks the account in use for the model dispatch is
// about to use, before model cooldowns are considered. It never changes the
// account: when that one is spent for the model and another has room, it opens
// the owner's card. It reports whether the card changed.
func (s *PollingService) AskCodexSwitchForModel(model string, now time.Time) bool {
	if s == nil || model == "" {
		return false
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	if !s.askCodexSwitchLocked(model, now) {
		return false
	}
	s.hub.PublishObservation(control.Observation{Quotas: s.quotaSnapshotLocked()})
	return true
}

// CodexHomeNotes returns the Activity lines about a spent Codex home and the
// owner's answer that are not yet shown, and forgets them.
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

// bindStartCodexHome records the launch home before polling starts.
func (s *PollingService) bindStartCodexHome(root string) {
	if start := startCodexHomeDir(root); start != "" {
		s.codexStart = start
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
