package cloud

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

const telemetryTimeout = 900 * time.Millisecond
const startupTelemetryTimeout = 300 * time.Millisecond
const telemetryInterval = 2 * time.Minute

// registerTimeout bounds `marshal telemetry register`, which the installer
// runs once: a first HTTPS connection from far away can take over a second.
const registerTimeout = 8 * time.Second

// telemetryRetry is how soon a failed attempt is retried before falling back
// to the normal interval, so one dropped connection at start does not leave
// an installation unregistered and invisible for minutes.
var telemetryRetry = []time.Duration{10 * time.Second, 30 * time.Second, time.Minute}

// ActiveMode shares the canonical lease gate and execution bit with the reporter.
// No workspace, prompt or project data crosses this boundary.
type ActiveMode struct {
	mu        sync.RWMutex
	gate      *Gate
	execution func() bool
}

func (m *ActiveMode) Attach(g *Gate) { m.mu.Lock(); m.gate = g; m.mu.Unlock() }

// ObserveExecution distinguishes a held entitlement from active ULTRA work.
func (m *ActiveMode) ObserveExecution(enabled func() bool) {
	m.mu.Lock()
	m.execution = enabled
	m.mu.Unlock()
}

func (m *ActiveMode) Mode() TelemetryMode { return m.modeForInstallation("") }

func (m *ActiveMode) modeForInstallation(installation string) TelemetryMode {
	m.mu.RLock()
	gate, enabled := m.gate, m.execution
	m.mu.RUnlock()
	if gate.Entitled() && (installation == "" || gate.localEntitlement() || gate.installationID == installation) && (enabled == nil || enabled()) {
		return TelemetryUltra
	}
	return TelemetryStandard
}

// withState serializes identity/preference updates across processes using the
// existing private machine-state lock implementation. Never lock across HTTP.
func (s *Store) withState(ctx context.Context, fn func() error) error {
	key := RequestKey{Endpoint: DefaultEndpoint, InstallationID: "inst-0000000000000000", SessionID: "sess-0000000000000000"}
	return NewRequestStore(filepath.Dir(s.path)).locked(ctx, key, func(string) error { return fn() })
}

// TelemetryPreference reads the machine choice, creating the identity if needed.
func (s *Store) TelemetryPreference(ctx context.Context) (State, error) {
	var st State
	err := s.withState(ctx, func() error {
		var err error
		st, err = s.LoadOrCreate()
		return err
	})
	return st, err
}

// TakeTelemetryNotice persists the one-time interactive notice before returning.
func (s *Store) TakeTelemetryNotice(ctx context.Context) bool {
	show := false
	_ = s.withState(ctx, func() error {
		st, err := s.LoadOrCreate()
		if err != nil || st.TelemetryDisabled || st.TelemetryNoticeShown {
			return err
		}
		st.TelemetryNoticeShown = true
		if err := s.Save(st); err != nil {
			return err
		}
		show = true
		return nil
	})
	return show
}

// SetTelemetryEnabled persists the choice before attempting any network call.
// An explicit opt-out is permanent at the server: enable mints a new identity
// and keypair, also invalidating the old identity's cached ULTRA authorization.
func (s *Store) SetTelemetryEnabled(ctx context.Context, enabled bool) (State, bool, error) {
	var st State
	changed := false
	err := s.withState(ctx, func() error {
		var err error
		st, err = s.LoadOrCreate()
		if err != nil || st.TelemetryDisabled == !enabled {
			return err
		}
		if enabled {
			shown, pending := st.TelemetryNoticeShown, st.PendingOptOuts
			if st.TelemetryOptOutPending && st.registered() {
				// The old identity's opt-out did not reach its Cloud yet:
				// keep it, so later starts deliver it after the swap.
				pending = append(pending, PendingOptOut{InstallationID: st.InstallationID, Endpoint: st.RegisteredEndpoint})
			}
			st, err = NewInstallation()
			if err != nil {
				return err
			}
			st.TelemetryNoticeShown = shown
			if len(pending) > maxPendingOptOuts {
				pending = pending[len(pending)-maxPendingOptOuts:]
			}
			st.PendingOptOuts = pending
		} else {
			st.TelemetryDisabled = true
			// Only a Cloud that registered this identity is told about the
			// opt-out; an identity never sent anywhere stays unsent.
			st.TelemetryOptOutPending = st.registered()
		}
		if err := s.Save(st); err != nil {
			return err
		}
		changed = true
		return nil
	})
	return st, changed, err
}

// registered reports whether this identity was enrolled with a Cloud.
func (st State) registered() bool {
	return st.InstallationID != "" && st.RegisteredInstallationID == st.InstallationID && st.RegisteredEndpoint != ""
}

// SendOptOut makes exactly one bounded attempt, with precisely the five fields
// required by CLIENT-CONTRACT.md. It bypasses the normal disabled-event guard.
func (c *Client) SendOptOut(ctx context.Context, st State) error {
	ctx, cancel := context.WithTimeout(ctx, telemetryTimeout)
	defer cancel()
	return c.post(ctx, "/v1/telemetry/events", []struct {
		Kind           string `json:"kind"`
		InstallationID string `json:"installation_id"`
		ClientVersion  string `json:"client_version"`
		OS             string `json:"os"`
		Arch           string `json:"arch"`
	}{{"telemetry_opt_out", st.InstallationID, c.version, runtime.GOOS, runtime.GOARCH}}, nil)
}

// SendPendingOptOut delivers an opt-out the registering Cloud has not yet
// received: one bounded attempt, and only to the endpoint that registered this
// identity. Any answer from that Cloud settles it; an unreachable Cloud or a
// "too many requests" answer leaves it pending for the next start.
//
// Opt-outs of earlier identities (PendingOptOuts, kept when telemetry was
// enabled again before the opt-out was delivered) are retried the same way,
// each alone and only to the endpoint that registered it, whatever the
// current identity's choice.
func SendPendingOptOut(ctx context.Context, cfg Config, dir, version string, timeout time.Duration) {
	if !cfg.Enabled() {
		return
	}
	store := NewStore(dir)
	st, err := store.Load()
	if err != nil {
		return
	}
	client, err := NewClient(cfg.Endpoint, version)
	if err != nil {
		return
	}
	attempt, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if st.TelemetryDisabled && st.TelemetryOptOutPending && client.Endpoint() == st.RegisteredEndpoint && optOutSettled(client.SendOptOut(attempt, st)) {
		_ = store.withState(ctx, func() error {
			latest, err := store.Load()
			if err != nil || latest.InstallationID != st.InstallationID || !latest.TelemetryOptOutPending {
				return err
			}
			latest.TelemetryOptOutPending = false
			return store.Save(latest)
		})
	}
	for _, earlier := range st.PendingOptOuts {
		if earlier.InstallationID == "" || earlier.Endpoint != client.Endpoint() || attempt.Err() != nil {
			continue
		}
		if !optOutSettled(client.SendOptOut(attempt, State{InstallationID: earlier.InstallationID})) {
			continue
		}
		_ = store.withState(ctx, func() error {
			latest, err := store.Load()
			if err != nil {
				return err
			}
			kept := latest.PendingOptOuts[:0]
			for _, p := range latest.PendingOptOuts {
				if p != earlier {
					kept = append(kept, p)
				}
			}
			latest.PendingOptOuts = kept
			return store.Save(latest)
		})
	}
}

// optOutSettled reports whether an opt-out attempt settled it: any answer
// from the Cloud does, except "too many requests"; an unreachable Cloud
// leaves it pending.
func optOutSettled(err error) bool {
	if errors.Is(err, ErrUnreachable) || errors.Is(err, ErrRateLimited) {
		return false
	}
	if refusal := (*RefusalError)(nil); errors.As(err, &refusal) && refusal.StatusCode == http.StatusTooManyRequests {
		return false
	}
	return true
}

// StartInstallationTelemetry starts a single bounded background worker. Startup
// and shutdown never wait for the network, including for one-shot commands.
// Failures are silent drops; nothing is spooled to disk. An opt-out that did
// not reach the Cloud earlier gets one attempt within the start's own budget.
func StartInstallationTelemetry(ctx context.Context, cfg Config, dir, version string, mode *ActiveMode) context.CancelFunc {
	ctx, cancel := context.WithCancel(ctx)
	if !cfg.Enabled() {
		return cancel
	}
	SendPendingOptOut(ctx, cfg, dir, version, startupTelemetryTimeout)
	store := NewStore(dir)
	started := sendInstallationStart(ctx, cfg, store, version, mode)
	go runInstallationTelemetry(ctx, cfg, store, version, mode, telemetryInterval, started)
	return cancel
}

// StartInstallationHeartbeat keeps reporting that this installation is in
// use without reporting a start. The control centre inside tmux runs it: the
// launcher reported the start, but the launcher exits when the terminal is
// detached or closed while the control centre and its agents keep working.
func StartInstallationHeartbeat(ctx context.Context, cfg Config, dir, version string, mode *ActiveMode) context.CancelFunc {
	ctx, cancel := context.WithCancel(ctx)
	if !cfg.Enabled() {
		return cancel
	}
	go runInstallationTelemetry(ctx, cfg, NewStore(dir), version, mode, telemetryInterval, true)
	return cancel
}

// RegisterInstallation enrolls this machine's anonymous identity now, so an
// install is counted before Marshal is first opened. It honours the opt-out
// and an endpoint switched off, reporting registered false for both.
func RegisterInstallation(ctx context.Context, cfg Config, dir, version string) (bool, error) {
	if !cfg.Enabled() {
		return false, nil
	}
	store := NewStore(dir)
	st, err := store.TelemetryPreference(ctx)
	if err != nil || st.TelemetryDisabled {
		return false, err
	}
	client, err := NewClient(cfg.Endpoint, version)
	if err != nil {
		return false, err
	}
	return registerInstallationClient(ctx, client, store, st)
}

func registerInstallationClient(ctx context.Context, client *Client, store *Store, st State) (bool, error) {
	client.store = store
	client.telemetryOnly = true
	attempt, cancel := context.WithTimeout(ctx, registerTimeout)
	defer cancel()
	if _, err := client.ensureRegistered(attempt, st, false); err != nil {
		return false, err
	}
	return true, nil
}

// sendInstallationStart makes one bounded foreground attempt so short-lived
// commands have a chance to report their start. Every failure is deliberately
// silent; telemetry never changes command success.
func sendInstallationStart(ctx context.Context, cfg Config, store *Store, version string, mode *ActiveMode) bool {
	if !cfg.Enabled() {
		return false
	}
	client, err := NewClient(cfg.Endpoint, version)
	if err != nil {
		return false
	}
	client.store = store
	client.telemetryOnly = true
	attempt, cancel := context.WithTimeout(ctx, startupTelemetryTimeout)
	defer cancel()
	return sendInstallationStartClient(attempt, client, store, version, mode)
}

func sendInstallationStartClient(ctx context.Context, client *Client, store *Store, version string, mode *ActiveMode) bool {
	client.store = store
	client.telemetryOnly = true
	st, err := store.TelemetryPreference(ctx)
	if err != nil || st.TelemetryDisabled {
		return false
	}
	if _, err := client.ensureRegistered(ctx, st, false); err != nil {
		return false
	}
	reporter := NewReporter(client, st.InstallationID, "", version, nil)
	reporter.Record(KindAppStart, mode.modeForInstallation(st.InstallationID), "")
	reporter.Record(KindHeartbeat, mode.modeForInstallation(st.InstallationID), "")
	return reporter.Flush(ctx) == nil
}

func runInstallationTelemetry(ctx context.Context, cfg Config, store *Store, version string, mode *ActiveMode, interval time.Duration, started bool) {
	client, err := NewClient(cfg.Endpoint, version)
	if err != nil {
		return
	}
	runInstallationTelemetryClientStarted(ctx, client, store, version, mode, interval, started)
}

func runInstallationTelemetryClient(ctx context.Context, client *Client, store *Store, version string, mode *ActiveMode, interval time.Duration) {
	runInstallationTelemetryClientStarted(ctx, client, store, version, mode, interval, false)
}

func runInstallationTelemetryClientStarted(ctx context.Context, client *Client, store *Store, version string, mode *ActiveMode, interval time.Duration, started bool) {
	client.store = store
	client.telemetryOnly = true
	st, err := store.TelemetryPreference(ctx)
	if err != nil {
		return
	}
	reporter := NewReporter(client, st.InstallationID, "", version, nil)
	wait := func(d time.Duration) bool {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		}
	}
	if started && !wait(interval) {
		return
	}
	failures := 0
	for {
		current, err := store.Load()
		if err != nil {
			return
		}
		if current.InstallationID != st.InstallationID {
			st = current
			reporter = NewReporter(client, st.InstallationID, "", version, nil)
			started = false
		}
		if !current.TelemetryDisabled {
			attempt, cancel := context.WithTimeout(ctx, telemetryTimeout)
			_, err = client.ensureRegistered(attempt, st, false)
			cancel()
			sent := false
			if err == nil {
				if !started {
					reporter.Record(KindAppStart, mode.modeForInstallation(st.InstallationID), "")
					started = true
				}
				reporter.Record(KindHeartbeat, mode.modeForInstallation(st.InstallationID), "")
				// A fresh bound for the flush: on a slow link the registration
				// round trip can consume most of one budget, so sharing it would
				// drop the first app_start/heartbeat and defer them a full
				// interval. Each network op still stays within telemetryTimeout.
				flush, flushCancel := context.WithTimeout(ctx, telemetryTimeout)
				sent = reporter.Flush(flush) == nil
				flushCancel()
			}
			if sent {
				failures = 0
			} else {
				failures++
			}
			// No retries/backlog: a later heartbeat describes current activity.
			reporter.mu.Lock()
			reporter.queue = nil
			reporter.mu.Unlock()
		}
		next := interval
		if failures > 0 && failures <= len(telemetryRetry) && telemetryRetry[failures-1] < interval {
			next = telemetryRetry[failures-1]
		}
		if !wait(next) {
			return
		}
	}
}

// TelemetryActive reports whether this machine sends anonymous telemetry
// now: an endpoint is configured and the owner has not disabled it. It only
// reads; a missing identity counts as on, because the next start creates
// one with telemetry on. An unreadable identity counts as off, because the
// reporter stops on it too.
func TelemetryActive() bool {
	if !LoadConfig().Enabled() {
		return false
	}
	base, err := userConfigDir()
	if err != nil {
		return false
	}
	store := NewStore(filepath.Join(base, machineConfigName))
	if _, err := os.Stat(store.Path()); errors.Is(err, fs.ErrNotExist) {
		return true
	}
	st, err := store.Load()
	return err == nil && !st.TelemetryDisabled
}
