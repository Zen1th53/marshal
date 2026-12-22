package app

import (
	"bufio"
	"context"
	"encoding/hex"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/usage"
)

const (
	ProviderQuotaPollEvery = 30 * time.Second
	HostHealthPollEvery    = time.Second
	hostHealthRingSize     = 120
)

type HostPoller interface {
	Read(context.Context) (hostwatch.Sample, error)
}

// PollingOptions are injectable so polling and event publication can be
// verified without provider CLIs, host hardware, or attached clients.
type PollingOptions struct {
	QuotaJobs []QuotaJob
	Host      HostPoller
	HostEvery time.Duration
	Hub       *control.Hub
	Now       func() time.Time
	// SetCodexHome receives the Codex home put in use by a switch; nil sets
	// the process's CODEX_HOME.
	SetCodexHome func(dir string)
	// CodexSwitchCards overrides the edition's rule for asking the owner about
	// another listed Codex home when the one in use is spent; nil keeps it.
	CodexSwitchCards *bool
}

// PollingService owns provider quota and host-health polling for a project.
// It publishes copied observations through the same bounded event hub used by
// control clients; polling never depends on a subscriber being present.
type PollingService struct {
	quotaJobs  []QuotaJob
	host       HostPoller
	runtime    *Runtime
	hostEvery  time.Duration
	hub        *control.Hub
	hostEvents *control.Hub
	now        func() time.Time

	quotaMu sync.Mutex
	quotas  []usage.Quota
	// kicks asks each account's poller for an explicit refresh.
	kicks      []chan chan LimitRefreshResult
	workerDone []chan struct{}
	// codexActive is the resolved Codex home in use (its job publishes as
	// the dispatch account), codexStart the one MARSHAL was started with and
	// codexNotes the Activity lines about a spent home not yet shown.
	// All are guarded by quotaMu.
	codexActive         string
	codexStart          string
	codexNotes          []string
	codexLastSwitch     CodexSwitchNotice
	codexSwitches       uint64
	codexAutoModel      string
	codexNoEligibleHome bool
	// codexCard is the owner's open question about the spent home in use,
	// nil for none; codexExhausted holds what was already asked, by home and
	// limit; codexCards counts the questions.
	codexSwitchCards bool
	codexCard        *codexOpenCard
	codexExhausted   map[string]codexExhaustion
	codexCards       uint64
	// codexCandidatesAt is when the other Codex homes were last asked for
	// an app-server refresh because the home in use ran low.
	codexCandidatesAt time.Time
	setCodexHome      func(dir string)

	mu      sync.Mutex
	cancel  context.CancelFunc
	started bool
	wg      sync.WaitGroup

	hostMu        sync.Mutex
	ring          *hostwatch.Ring
	policy        hostwatch.Policy
	state         hostwatch.State
	thermalNotice string

	// observer writes down what Marshal would choose (settings_observer.go).
	observer atomic.Pointer[settingsObserver]

	projectionMu sync.Mutex
	warned       map[string]LimitWarned
	planNoted    map[string]bool
}

// StartPollingService starts the single polling service owned by this runtime.
// It is deliberately independent of workspace/client subscriptions.
func (r *Runtime) StartPollingService(ctx context.Context) *PollingService {
	return r.startPollingService(ctx, nil)
}

func (r *Runtime) startPollingService(ctx context.Context, hostEvents *control.Hub) *PollingService {
	if r == nil {
		return nil
	}
	r.ownerMu.Lock()
	defer r.ownerMu.Unlock()
	if r.closed {
		return nil
	}
	service := r.pollingService.Load()
	if service == nil {
		service = NewPollingService(r)
		service.hostEvents = hostEvents
		service.Start(ctx)
		r.pollingService.Store(service)
	}
	return service
}

func NewPollingService(runtime *Runtime) *PollingService {
	root := ""
	if runtime != nil {
		root = runtime.ProjectRoot()
	}
	sampler := hostwatch.NewSampler()
	sampler.GPUEvery = time.Minute
	sampler.NetInterface = hostDefaultRouteInterface("/proc/net/route")
	service := NewPollingServiceWithOptions(PollingOptions{
		QuotaJobs: providerQuotaJobs(root),
		Host:      sampler,
	})
	service.runtime = runtime
	service.bindStartCodexHome(root)
	return service
}

func hostDefaultRouteInterface(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 8 && fields[1] == "00000000" && fields[7] == "00000000" {
			return fields[0]
		}
	}
	return ""
}

func NewPollingServiceWithOptions(options PollingOptions) *PollingService {
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.HostEvery <= 0 {
		options.HostEvery = HostHealthPollEvery
	}
	if options.Hub == nil {
		options.Hub = control.NewHub(randomHostEpoch(), 32)
	}
	policy := hostwatch.DefaultPolicy()
	policy.PackageTempTriggerC, _ = strconv.ParseFloat(settingscatalog.UserPreference("thermal-trigger"), 64)
	policy.PackageTempReleaseC, _ = strconv.ParseFloat(settingscatalog.UserPreference("thermal-release"), 64)
	policy.PackageTempWindowSeconds, _ = strconv.Atoi(settingscatalog.UserPreference("thermal-window"))
	policy.ThermalDisabled = settingscatalog.UserPreference("thermal-enabled") == "off"
	defaults := hostwatch.DefaultPolicy()
	if policy.PackageTempTriggerC <= 0 || policy.PackageTempReleaseC <= 0 || policy.PackageTempReleaseC >= policy.PackageTempTriggerC {
		policy.PackageTempTriggerC, policy.PackageTempReleaseC = defaults.PackageTempTriggerC, defaults.PackageTempReleaseC
	}
	if policy.PackageTempWindowSeconds <= 0 || policy.PackageTempWindowSeconds > 60 {
		policy.PackageTempWindowSeconds = defaults.PackageTempWindowSeconds
	}
	kicks := make([]chan chan LimitRefreshResult, len(options.QuotaJobs))
	workerDone := make([]chan struct{}, len(kicks))
	quotas := make([]usage.Quota, len(kicks))
	for i := range kicks {
		kicks[i] = make(chan chan LimitRefreshResult, 1)
		workerDone[i] = make(chan struct{}, 1)
		quotas[i] = options.QuotaJobs[i].initial
	}
	codexActive := ""
	for _, job := range options.QuotaJobs {
		if job.Provider == "codex" && job.Home != "" && job.Account == "" {
			codexActive = job.Home
			break
		}
	}
	if options.SetCodexHome == nil {
		options.SetCodexHome = setProcessCodexHome
	}
	switchCards := codexHomeSwitchCards
	if options.CodexSwitchCards != nil {
		switchCards = *options.CodexSwitchCards
	}
	return &PollingService{
		codexActive:      codexActive,
		codexStart:       codexActive,
		codexSwitchCards: switchCards,
		setCodexHome:     options.SetCodexHome,

		kicks:      kicks,
		workerDone: workerDone,
		quotaJobs:  slices.Clone(options.QuotaJobs),
		quotas:     quotas,
		host:       options.Host,
		hostEvery:  options.HostEvery,
		hub:        options.Hub,
		now:        options.Now,
		ring:       hostwatch.NewRing(hostHealthRingSize),
		policy:     policy,
	}
}

func randomHostEpoch() string {
	b := randomEpoch()
	return hex.EncodeToString(b[:])
}

// Start is idempotent. The service lifetime belongs to the application host,
// not to an individual subscription or TUI workspace.
func (s *PollingService) Start(parent context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	s.cancel, s.started = cancel, true
	if s.runtime != nil {
		s.thermalNotice = s.runtime.RepairThermalCap(ctx)
		if s.thermalNotice != "" {
			s.publishHost(&control.HostObservation{ThermalNotice: s.thermalNotice})
		}
	}
	s.wg.Add(len(s.quotaJobs))
	for i, job := range s.quotaJobs {
		go s.runQuotaPoller(ctx, i, job)
	}
	if s.host != nil {
		s.wg.Add(1)
		go s.runHostPoller(ctx)
	}
	s.startSettingsObserver(ctx)
}

func (s *PollingService) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *PollingService) runHostPoller(ctx context.Context) {
	defer s.wg.Done()
	defer s.clearHostGuard()
	ticker := time.NewTicker(s.hostEvery)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		s.pollHost(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *PollingService) pollHost(ctx context.Context) {
	sample, err := s.host.Read(ctx)
	if err != nil || ctx.Err() != nil {
		return
	}
	if sample.At.IsZero() {
		sample.At = time.Now()
	}
	s.hostMu.Lock()
	s.ring.Push(sample)
	all := s.ring.Samples()
	cut := all[len(all)-1].At.Add(-time.Minute)
	first := 0
	for first < len(all)-1 && all[first].At.Before(cut) {
		first++
	}
	next, actions := s.policy.Evaluate(all[first:], s.state)
	next.ActiveRules[HostRuleBusy] = hostBusy(all, s.state.ActiveRules[HostRuleBusy])
	s.state = next
	observation := &control.HostObservation{
		Sample:        sample,
		State:         next,
		Actions:       append([]hostwatch.Action(nil), actions...),
		ThermalNotice: s.thermalNotice,
	}
	s.hostMu.Unlock()
	s.publishHost(observation)
}

func (s *PollingService) publishHost(host *control.HostObservation) {
	observation := control.Observation{Host: host}
	s.hub.PublishObservation(observation)
	if s.hostEvents != nil {
		s.hostEvents.PublishObservation(observation)
	}
}

// PublishesHost reports whether this service samples host health (and runs
// the thermal repair). A quota-only collector does not: a screen attached
// to one keeps its own host sampler.
func (s *PollingService) PublishesHost() bool { return s != nil && s.host != nil }

func (s *PollingService) Cursor() control.Cursor { return s.hub.Cursor() }

func (s *PollingService) Subscribe(ctx context.Context, cursor control.Cursor) (control.Subscription, error) {
	return s.hub.Subscribe(ctx, cursor)
}

func (s *PollingService) Latest() (control.Observation, bool) {
	return s.hub.LatestObservation()
}

func (s *PollingService) LowQuotaNotes(qs []usage.Quota, waiting map[string]int, now time.Time) []string {
	s.projectionMu.Lock()
	defer s.projectionMu.Unlock()
	if s.warned == nil {
		s.warned = make(map[string]LimitWarned)
	}
	return LowQuotaNotes(qs, waiting, s.warned, now)
}

func (s *PollingService) PlanNoted(key string) bool {
	s.projectionMu.Lock()
	defer s.projectionMu.Unlock()
	return s.planNoted[key]
}

func (s *PollingService) MarkPlanNoted(key string) bool {
	s.projectionMu.Lock()
	defer s.projectionMu.Unlock()
	if s.planNoted == nil {
		s.planNoted = make(map[string]bool)
	}
	if s.planNoted[key] {
		return false
	}
	s.planNoted[key] = true
	return true
}
