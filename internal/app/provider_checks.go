package app

import (
	"bytes"
	"context"
	"math/rand/v2"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

const (
	providerCheckEvery    = 15 * time.Minute
	providerCheckJitter   = time.Minute
	providerCheckMinRetry = 30 * time.Second
	providerCheckMaxRetry = 30 * time.Minute
)

// ProviderCheck holds metadata from the last background check and the newest
// sign-in evidence observed by Marshal for the configured account.
type ProviderCheck struct {
	CheckedAt   time.Time
	Installed   bool
	Version     string
	Auth        ProviderAuthObservation
	SignedOutAt time.Time
}

type providerCheckKey struct {
	provider, home string
}

type providerChecks struct {
	root   string
	active map[string]providerCheckKey
	checks map[providerCheckKey]*providerCheck
	done   sync.WaitGroup
}

type providerCheck struct {
	report        func(ProviderCheck)
	mu            sync.RWMutex
	wake          chan struct{}
	snapshot      ProviderCheck
	evidence      ProviderAuthObservation
	lastAuth      ProviderAuthObservation
	signedOutAt   time.Time
	signInPending bool
	retry         time.Duration
	generation    uint64
	home          string
}

func newProviderChecks(root string, getenv providerspec.Getenv) *providerChecks {
	// The owner's saved Codex home is in use before the first check reads one.
	applySavedCodexHome()
	c := &providerChecks{root: root, active: map[string]providerCheckKey{}, checks: map[providerCheckKey]*providerCheck{}}
	for _, spec := range providerspec.All() {
		home, _ := spec.StateDirIn(getenv, root)
		key := providerCheckKey{provider: spec.ID, home: home}
		c.active[spec.ID] = key
		c.checks[key] = &providerCheck{wake: make(chan struct{}, 1), home: home, report: func(row ProviderCheck) {
			cacheReportProvider(root, spec.ID, row)
		}}
	}
	return c
}

func (c *providerChecks) start(ctx context.Context) {
	for key, check := range c.checks {
		c.done.Add(1)
		go func() {
			defer c.done.Done()
			check.run(ctx, func(ctx context.Context, home string) (ProviderCheck, bool) {
				return readProviderCheck(ctx, c.root, providerCheckKey{provider: key.provider, home: home})
			})
		}()
	}
}

func (check *providerCheck) run(ctx context.Context, probe func(context.Context, string) (ProviderCheck, bool)) {
	delay := time.Duration(0)
	for ctx.Err() == nil {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-check.wake:
			timer.Stop()
			check.mu.Lock()
			force := check.signInPending
			check.signInPending = false
			wait := check.retry != 0 && !force
			remaining := check.snapshot.CheckedAt.Add(check.retry).Sub(time.Now())
			check.mu.Unlock()
			if wait && remaining > 0 {
				delay = remaining
				continue
			}
		case <-timer.C:
		}
		check.mu.RLock()
		home, generation := check.home, check.generation
		check.mu.RUnlock()
		snapshot, transient := probe(ctx, home)
		if ctx.Err() != nil {
			return
		}
		delay = check.finishGeneration(generation, snapshot, transient, time.Duration(rand.Int64N(int64(2*providerCheckJitter)))-providerCheckJitter)
	}
}

func (check *providerCheck) finishGeneration(generation uint64, snapshot ProviderCheck, transient bool, jitter time.Duration) time.Duration {
	check.mu.Lock()
	defer check.mu.Unlock()
	if generation != check.generation {
		return 0
	}
	check.snapshot = snapshot
	if snapshot.Auth.Status == AuthStatusSignedIn || snapshot.Auth.Status == AuthStatusNotSignedIn {
		check.lastAuth = snapshot.Auth
	}
	if snapshot.Auth.Status == AuthStatusNotSignedIn && snapshot.Auth.ObservedAt.After(check.signedOutAt) {
		check.signedOutAt = snapshot.Auth.ObservedAt
	}
	if snapshot.Auth.Status == AuthStatusSignedIn && !snapshot.Auth.ObservedAt.Before(check.evidence.ObservedAt) {
		check.evidence = ProviderAuthObservation{}
	}
	check.publishLocked()
	if transient {
		check.retry = min(providerCheckMaxRetry, max(providerCheckMinRetry, 2*check.retry))
		return check.retry
	}
	check.retry = 0
	return providerCheckEvery + jitter
}

// signal coalesces repeated auth failures until new sign-in evidence arrives
// or the check confirms sign-in. A sign-in completion can interrupt backoff.
func (check *providerCheck) signal(provider string, status ProviderAuthStatus, source string, now time.Time) {
	check.mu.Lock()
	defer check.mu.Unlock()
	if status == AuthStatusNotSignedIn && check.evidence.Status == status {
		return
	}
	if status == AuthStatusNotSignedIn {
		check.signedOutAt = now
	}
	if status != "" {
		check.evidence = ProviderAuthObservation{Provider: provider, Status: status, Source: source, ObservedAt: now}
		check.publishLocked()
	}
	if status != AuthStatusNotSignedIn {
		check.signInPending = true
	}
	select {
	case check.wake <- struct{}{}:
	default:
	}
}

// ProviderChecksRun reports whether this runtime checks provider metadata at
// all: not with MARSHAL_NO_USAGE_PROBES set, nor in a process without the
// owner lock.
func (r *Runtime) ProviderChecksRun() bool { return r != nil && r.providerChecks != nil }

// ProviderCheckSnapshot is a memory-only read for presentation.
func (r *Runtime) ProviderCheckSnapshot(provider string) ProviderCheck {
	if r == nil || r.providerChecks == nil {
		return ProviderCheck{}
	}
	c := r.providerChecks
	check := c.checks[c.active[providerHealthKey(provider)]]
	if check == nil {
		return ProviderCheck{}
	}
	check.mu.RLock()
	defer check.mu.RUnlock()
	return check.snapshotLocked()
}

func (check *providerCheck) publishLocked() {
	if check.report != nil {
		check.report(check.snapshotLocked())
	}
}

// CacheBoardSignIn records the Board's additional evidence (for example
// a live chat or a quota reading) for reports only. Never feed it back into
// admission or let an old frame overwrite a newer probe or account switch.
func (r *Runtime) CacheBoardSignIn(name string, observed ProviderCheck, status ProviderAuthStatus) {
	if !r.ProviderChecksRun() {
		return
	}
	c := r.providerChecks
	check := c.checks[c.active[name]]
	if check == nil {
		return
	}
	check.mu.Lock()
	defer check.mu.Unlock()
	if check.snapshotLocked() == observed {
		observed.Auth.Status = status
		cacheReportProvider(c.root, name, observed)
	}
}

func cacheReportProvider(root, name string, row ProviderCheck) {
	version := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSuffix(row.Version, " (Claude Code)"), "codex-cli "), "v")
	login := ""
	switch row.Auth.Status {
	case AuthStatusSignedIn:
		login = "logged_in"
	case AuthStatusNotSignedIn:
		login = "logged_out"
	}
	if version != "" || login != "" {
		bugreport.CacheProvider(root, bugreport.Provider{Name: name, Version: version, Login: login})
	}
}

func (check *providerCheck) snapshotLocked() ProviderCheck {
	row := check.snapshot
	row.SignedOutAt = check.signedOutAt
	if !check.lastAuth.ObservedAt.IsZero() {
		row.Auth = check.lastAuth
	}
	if check.evidence.ObservedAt.After(row.Auth.ObservedAt) || (!check.evidence.ObservedAt.IsZero() &&
		(row.Auth.Status == AuthStatusTimeout || row.Auth.Status == AuthStatusError)) {
		row.Auth = check.evidence
	}
	return row
}

// RecheckProviderSignIn wakes the metadata check when Marshal's sign-in
// window closes. The window closing alone is no evidence of a sign-in.
func (r *Runtime) RecheckProviderSignIn(provider string) {
	r.signalProviderCheck(provider, "", "")
}

// NoteProviderAuthFailure requests a metadata check after a provider rejects auth.
func (r *Runtime) NoteProviderAuthFailure(provider string) {
	r.signalProviderCheck(provider, AuthStatusNotSignedIn, "Provider rejected sign-in")
}

// NoteProviderSignedIn records evidence from an existing successful provider session.
func (r *Runtime) NoteProviderSignedIn(provider, source string) {
	r.signalProviderCheck(provider, AuthStatusSignedIn, source)
}

func (r *Runtime) noteProviderSessionSucceeded(provider string) {
	if r == nil || r.providerChecks == nil {
		return
	}
	c := r.providerChecks
	key := c.active[providerHealthKey(provider)]
	if check := c.checks[key]; check != nil {
		check.mu.Lock()
		check.evidence = ProviderAuthObservation{Provider: key.provider, Status: AuthStatusSignedIn, Source: "Successful provider session", ObservedAt: time.Now()}
		check.publishLocked()
		check.mu.Unlock()
	}
}

func (r *Runtime) signalProviderCheck(provider string, status ProviderAuthStatus, source string) {
	if r == nil || r.providerChecks == nil {
		return
	}
	c := r.providerChecks
	key := c.active[providerHealthKey(provider)]
	if check := c.checks[key]; check != nil {
		check.signal(key.provider, status, source, time.Now())
	}
}

func readProviderCheck(ctx context.Context, root string, key providerCheckKey) (ProviderCheck, bool) {
	start := time.Now()
	row := ProviderCheck{CheckedAt: start}
	binary, err := exec.LookPath(providerspec.Must(key.provider).Binary)
	if err != nil {
		return row, false
	}
	row.Installed = true
	cmdCtx, cancel := context.WithTimeout(ctx, defaultAuthProbeTimeout)
	out, err := providerMetadataOutput(cmdCtx, root, key, binary, "--version")
	cancel()
	if err == nil {
		row.Version = checkedProviderVersion(out)
	}
	transient := row.Version == ""
	if key.provider == "codex" {
		row.Auth = probeCodexAuthIn(ctx, root, key, binary, start)
		transient = transient || row.Auth.Status == AuthStatusTimeout || row.Auth.Status == AuthStatusError
	}
	row.CheckedAt = time.Now()
	return row, transient
}

// Known CLI decorations are allowed around a bounded version number.
var providerVersionLine = regexp.MustCompile(`^(codex-cli )?v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?( \(Claude Code\))?$`)

func checkedProviderVersion(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if len(line) <= 80 && providerVersionLine.MatchString(line) {
			return line
		}
	}
	return ""
}

// Metadata output is bounded even if a CLI writes without limit or leaves
// its pipes open in a child process.
func providerMetadataOutput(ctx context.Context, root string, key providerCheckKey, binary string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = root
	cmd.WaitDelay = 50 * time.Millisecond
	cmd.Env = append(cmd.Environ(), "NO_COLOR=1")
	if key.provider == "codex" && key.home != "" {
		cmd.Env = append(cmd.Env, "CODEX_HOME="+key.home)
	}
	var output providerMetadataBuffer
	cmd.Stdout = &output
	if len(args) > 0 && args[0] != "--version" {
		cmd.Stderr = &output
	}
	err := workerlaunch.RunProviderProbe(cmd)
	return output.buf.String(), err
}

type providerMetadataBuffer struct{ buf bytes.Buffer }

func (b *providerMetadataBuffer) Write(p []byte) (int, error) {
	const maxOutput = 8 * 1024
	b.buf.Write(p[:min(len(p), maxOutput-b.buf.Len())])
	return len(p), nil
}
