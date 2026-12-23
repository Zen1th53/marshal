package acpadapter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Policy decides which version Marshal wants.
type Policy int

const (
	FollowRegistry Policy = iota // the newest accepted version of the ACP registry
	StayOnTested                 // the version tested with this Marshal
)

// Manager keeps the adapters of this machine. Several Marshals can share one
// folder. The exported fields are set before the first call.
type Manager struct {
	Dir         string   // the folder with all adapters
	Env         []string // Marshal's environment; its PATH finds node, npm and the provider
	RegistryURL string
	HTTP        *http.Client
	Version     string // Marshal's own version, told to an adapter

	now            func() time.Time
	installTimeout time.Duration
	probeTimeout   time.Duration
	sayEvery       time.Duration // a sign of life while npm works

	refreshing sync.Mutex // one fetch at a time

	mu      sync.Mutex
	offline string // why the last fetch of the registry failed
}

// New returns the manager of the user's adapters.
func New(version string) (*Manager, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	address := strings.TrimSpace(os.Getenv(RegistryEnv))
	if address == "" {
		address = registryAddress
	}
	return newManager(dir, address, version, os.Environ()), nil
}

func newManager(dir, address, version string, env []string) *Manager {
	return &Manager{
		Dir: dir, Env: env, RegistryURL: address, HTTP: registryClient(), Version: version,
		now: time.Now, installTimeout: installTimeout, probeTimeout: probeTimeout, sayEvery: 5 * time.Second,
	}
}

// Dir is the folder of the adapters. It belongs to the machine's user, not to
// a project:
//
//	macOS   ~/Library/Application Support/Marshal/adapters
//	others  $XDG_DATA_HOME/marshal/adapters or ~/.local/share/marshal/adapters
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", errors.New("no home folder for the ACP adapters")
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Marshal", "adapters"), nil
	}
	if data := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(data) {
		return filepath.Join(data, "marshal", "adapters"), nil
	}
	return filepath.Join(home, ".local", "share", "marshal", "adapters"), nil
}

// Options are the wishes for one launch.
type Options struct {
	Policy Policy
	// CLI is the absolute path of the provider program Marshal uses. Without
	// it the PATH decides.
	CLI string
	// NoDownload refuses the first download with NeedsDownload. An adapter
	// that is installed is still kept up to date.
	NoDownload bool
	// Retry is the user's own "try again" or "update now": whatever failed
	// before is tried once more, and the network is asked again.
	Retry bool
	// After is the launch that was just rejected. Its version is left out, and
	// if the one that takes its place opens the session, it was at fault.
	After *Launch
	// Progress is told what happens while the caller waits. It can be called
	// from another goroutine, never from two at once.
	Progress func(Progress)
}

// Progress is one step for the card on the screen.
type Progress struct {
	Title string // "Setting up Codex…"
	Line  string // "Installing …", then how long it takes; always Marshal's own words
}

// NoticeKind tells the notices of a launch apart.
type NoticeKind string

const (
	NoticeOffline      NoticeKind = "offline"       // no check for a newer version
	NoticeUpdateFailed NoticeKind = "update-failed" // the installed version is used
	NoticeSteppedBack  NoticeKind = "stepped-back"  // the new version did not start
)

// Notice is one line to show, although the adapter starts.
type Notice struct {
	Kind NoticeKind
	Text string
}

// Launch is an adapter that can be started: Binary, then Command, then nothing
// else. It keeps its version on the disk until Close, so close it after the
// process has ended.
//
// The caller reports how it went. Confirm, when the session is open: a new
// version is in use only from then on. Reject, when the session could not be
// opened; not for a refused sign-in and not for the user's own stop. If it
// returns a line, launch once more with Options.After. Then, for the first turn,
// TurnDone or TurnCrashed.
type Launch struct {
	Adapter Adapter
	Version string
	Binary  string   // node
	Command []string // the program of the adapter
	Env     []string // what the adapter needs besides Marshal's own environment
	Notices []Notice

	m       *Manager
	after   string // the version it stands in for
	release func()
	once    sync.Once
}

// Close lets go of the version. It can be called repeatedly.
func (l *Launch) Close() { l.once.Do(l.release) }

// Launch finds, installs or updates an adapter and returns how to start it. It
// uses the registry as it was last fetched. The error is a *Problem, or the end
// of ctx.
func (m *Manager) Launch(ctx context.Context, id ID, options Options) (*Launch, error) {
	a, ok := Lookup(id)
	if !ok {
		return nil, fmt.Errorf("no ACP adapter for %q", id)
	}
	if err := os.MkdirAll(m.folder(a), 0o700); err != nil {
		return nil, &Problem{Reason: InstallFailed, Adapter: a, Detail: "Marshal's adapter folder cannot be written"}
	}
	node, err := m.findNode(ctx, a)
	if err != nil {
		return nil, err
	}
	cli, err := m.findCLI(ctx, a, options.CLI)
	if err != nil {
		return nil, err
	}
	o := &opening{m: m, a: a, options: options, node: node, cli: cli}

	// Nothing to do in the usual case, so nobody is waited for. A retry also
	// forgets what was held against the version.
	s := m.load(a)
	if first := o.candidates(s); !options.Retry && len(first) > 0 && (first[0] == s.Current || first[0] == s.Trying) {
		if l := o.take(first[0]); l != nil {
			return o.done(l), nil
		}
	}
	return o.prepare(ctx)
}

// opening is one call of Launch.
type opening struct {
	m         *Manager
	a         Adapter
	options   Options
	node, cli string
	notices   []Notice
}

// wanted is the version Marshal would use if every version worked.
func (o *opening) wanted(s state) string {
	if o.options.Policy == FollowRegistry {
		if version := o.m.registryVersion(o.a); version != "" {
			return version
		}
		// Without a registry there is no reason to leave a newer version.
		if o.a.accepts(s.Current) {
			return s.Current
		}
	}
	return o.a.Pin
}

// candidates are the versions to try, in order.
func (o *opening) candidates(s state) []string {
	want := o.wanted(s)
	var out []string
	for _, version := range []string{want, s.Current, s.Trying, s.LastGood, o.a.Pin} {
		held := !o.options.Retry && (slices.Contains(s.Bad, version) || s.pauses(version, o.m.now()))
		if version != "" && version != o.after() && !held && !slices.Contains(out, version) {
			out = append(out, version)
		}
	}
	return out
}

// after is the version that the caller just rejected.
func (o *opening) after() string {
	if o.options.After == nil {
		return ""
	}
	return o.options.After.Version
}

// take holds an installed version for the caller, or returns nil when it is
// not there.
func (o *opening) take(version string) *Launch {
	dir := o.m.versionFolder(o.a, version)
	release, _, err := holdFolder(dir)
	if err != nil {
		return nil
	}
	// It can have been removed until the moment it was held.
	program, err := entry(o.a, dir, version)
	if err != nil {
		release()
		return nil
	}
	return &Launch{
		Adapter: o.a, Version: version, Binary: o.node, Command: []string{program},
		Env: []string{o.a.CLIVariable + "=" + o.cli}, m: o.m, after: o.after(), release: release,
	}
}

func (o *opening) done(l *Launch) *Launch {
	if why := o.m.offlineReason(); why != "" && len(o.notices) == 0 && o.options.Policy == FollowRegistry {
		o.notices = append(o.notices, Notice{NoticeOffline,
			fmt.Sprintf("Could not check for a newer %s adapter: %s. Using %s.", o.a.Name, why, l.Version)})
	}
	l.Notices = o.notices
	return l
}

// prepare installs what is missing and asks what is new, under the lock of the
// adapter: a second Marshal waits here and then finds the version installed.
func (o *opening) prepare(ctx context.Context) (*Launch, error) {
	m, a := o.m, o.a
	unlock, err := waitLock(ctx, filepath.Join(m.folder(a), ".lock"))
	if ctx.Err() != nil {
		if unlock != nil {
			unlock()
		}
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, &Problem{Reason: InstallFailed, Adapter: a, Detail: "Marshal's adapter folder cannot be locked"}
	}
	defer unlock()
	m.sweep(a)

	s := m.load(a) // another Marshal may have changed it meanwhile
	copies := slices.DeleteFunc([]string{s.Current, s.Trying, s.LastGood}, func(version string) bool { return !m.installed(a, version) })
	list := o.candidates(s)
	if len(list) == 0 {
		return nil, &Problem{Reason: NoneStarts, Adapter: a}
	}
	want := list[0]
	var stepped, detail string // the version that did not start; why a download failed
	var failed []string        // versions that did not answer, by their own fault or not
	var cause error            // what the first of them said
	for _, version := range list {
		fresh := !m.installed(a, version)
		if fresh {
			if len(copies) == 0 && o.options.NoDownload {
				return nil, &Problem{Reason: NeedsDownload, Adapter: a, Version: version}
			}
			if len(copies) > 0 && version != want {
				continue // an installed one follows
			}
			err := o.download(ctx, s, version, len(copies) > 0)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil && len(failed) > 0 && len(copies) == 0 {
				continue // the version that is there did not start: that is the news
			}
			if err != nil && len(copies) == 0 {
				return nil, o.problem(err, version)
			}
			if err != nil {
				o.notices = append(o.notices, Notice{NoticeUpdateFailed, ""}) // the text needs the version used
				detail = err.Error()
				continue
			}
		}
		// After a failure a version that worked is asked too: if it fails as
		// well, the new one is not to blame.
		if fresh || len(failed) > 0 || !slices.Contains(copies, version) {
			program, err := entry(a, m.versionFolder(a, version), version)
			if err == nil {
				err = m.probe(ctx, a, o.node, o.cli, program)
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errors.Is(err, errProtocol) {
				if _, err := m.update(a, func(s *state) { s.reject(version) }); err != nil {
					return nil, o.problem(err, version)
				}
				_ = m.discard(a, version)
				stepped = version
				continue
			}
			if err != nil {
				if cause == nil {
					cause = err
				}
				failed = append(failed, version)
				if errors.Is(err, errSilent) { // waited for long enough today
					if _, err := m.update(a, func(s *state) { s.pause(version, m.now()) }); err != nil {
						return nil, o.problem(err, version)
					}
				}
				if _, named := m.userFault(a, err.Error()); named && len(copies) == 0 {
					break // another download would meet the same
				}
				continue
			}
		}
		l := o.take(version)
		if l == nil {
			continue
		}
		var guilty []string
		_, err := m.update(a, func(s *state) {
			s.clear(version)
			for _, other := range failed {
				if !s.opened(other) { // one that worked before is not to blame
					s.clear(other)
					s.reject(other)
					guilty = append(guilty, other)
				}
			}
			if s.Current != version {
				s.Trying = version
			}
			if fresh {
				s.Runner, s.InstalledAt = "node", m.now().UTC()
			}
		})
		if err != nil {
			l.Close()
			return nil, o.problem(err, version)
		}
		for _, other := range guilty {
			_ = m.discard(a, other)
		}
		if len(failed) > 0 {
			stepped = failed[0]
		}
		if stepped != "" {
			o.notices = append(o.notices, Notice{NoticeSteppedBack, a.steppedBack(stepped, version)})
		}
		for i := range o.notices {
			if o.notices[i].Kind == NoticeUpdateFailed {
				o.notices[i].Text = fmt.Sprintf("Could not update the %s adapter: %s. Using %s.", a.Name, detail, version)
			}
		}
		if fresh {
			l.Notices = o.notices
			return l, nil
		}
		return o.done(l), nil
	}
	return nil, m.notStarted(a, cause)
}

func (a Adapter) steppedBack(from, to string) string {
	return fmt.Sprintf("%s adapter %s did not start. Marshal went back to %s.", a.Name, from, to)
}

func (o *opening) problem(err error, version string) error {
	var problem *Problem
	if errors.As(err, &problem) {
		return problem
	}
	p := &Problem{Reason: InstallFailed, Adapter: o.a, Version: version, Detail: "Marshal's adapter folder cannot be written"}
	var failed *installError
	if errors.As(err, &failed) {
		p.Detail = failed.detail
		if failed.offline {
			p.Reason = Offline
		}
	}
	return p
}

// download installs a version and tells the caller about it. Without a network
// it ends at once, and a download that just failed is not repeated at every
// opening. The user's own retry always goes to npm.
func (o *opening) download(ctx context.Context, s state, version string, copies bool) error {
	m := o.m
	if !o.options.Retry {
		if s.Missed == version && s.Download.holds(m.now()) && (copies || s.Download.Offline) {
			return &installError{offline: s.Download.Offline, detail: s.Download.Why}
		}
		if err := m.reach(ctx); err != nil {
			return err
		}
	}
	title := "Setting up " + o.a.Name + "…"
	if copies && s.Current != "" {
		title = fmt.Sprintf("Updating the %s adapter %s → %s", o.a.Name, s.Current, version)
	}
	err := m.install(ctx, o.a, version, func(line string) {
		if o.options.Progress != nil {
			o.options.Progress(Progress{Title: title, Line: line})
		}
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var failed *installError
	if err != nil && !errors.As(err, &failed) {
		return err // npm was not started
	}
	_, saved := m.update(o.a, func(s *state) {
		if failed == nil {
			s.Missed, s.Download = "", miss{}
			return
		}
		if s.Missed != version {
			s.Download = miss{}
		}
		s.Missed, s.Download = version, s.Download.again(m.now(), failed.detail, failed.offline)
	})
	return errors.Join(err, saved)
}

func (m *Manager) setOffline(why string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.offline = why
}

func (m *Manager) offlineReason() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.offline
}

// Confirm says that the session is open: the version is taken into use and
// versions that nobody needs any more are deleted. The version that was rejected
// just before is not used again: this one worked in its place.
func (l *Launch) Confirm() error {
	if l.after == "" && l.m.load(l.Adapter).Trying != l.Version {
		return nil
	}
	if _, err := l.m.update(l.Adapter, func(s *state) {
		if l.after != "" && !s.opened(l.after) {
			s.reject(l.after)
		}
		s.confirm(l.Version)
	}); err != nil {
		return err
	}
	l.m.prune(l.Adapter)
	return nil
}

// Reject says that the session could not be opened, and with which error. The
// version is not condemned for it: the user's own setup can be the cause. With a
// line for the screen there is another version to try, by Launch with
// Options.After; without one, Explain may know what is wrong, and Marshal's own
// connection is next.
func (l *Launch) Reject(cause error) (string, error) {
	s := l.m.load(l.Adapter)
	if s.opened(l.Version) || l.after != "" {
		return "", nil // it worked before, or it already was the other version
	}
	if errors.Is(cause, context.DeadlineExceeded) {
		// Nobody waits that long at every opening.
		if _, err := l.m.update(l.Adapter, func(s *state) { s.pause(l.Version, l.m.now()) }); err != nil {
			return "", err
		}
	}
	named := false
	if cause != nil {
		_, named = l.m.userFault(l.Adapter, cause.Error())
	}
	for _, version := range []string{s.Current, s.LastGood, l.Adapter.Pin} {
		if version == "" || version == l.Version || slices.Contains(s.Bad, version) || s.pauses(version, l.m.now()) {
			continue
		}
		// The tested version is worth a download, unless it would meet the same.
		if l.m.installed(l.Adapter, version) || version == l.Adapter.Pin && !named {
			return l.Adapter.steppedBack(l.Version, version), nil
		}
	}
	return "", nil
}

// TurnDone says that a turn was finished. Only the first one matters.
func (l *Launch) TurnDone() error {
	if s := l.m.load(l.Adapter); s.Current != l.Version || s.Worked {
		return nil
	}
	_, err := l.m.update(l.Adapter, func(s *state) {
		if s.Current == l.Version {
			s.Worked, s.Crashes = true, 0
		}
	})
	return err
}

// TurnCrashed says that the adapter ended or broke the protocol inside a turn.
// A version that does so twice before it finished one is not used again, or
// rests for a while when there is no version before it; then the line for the
// screen is not empty.
func (l *Launch) TurnCrashed() (string, error) {
	line := ""
	_, err := l.m.update(l.Adapter, func(s *state) {
		if s.Current != l.Version || s.Worked {
			return
		}
		if s.Crashes++; s.Crashes < maxFirstTurnCrashes {
			return
		}
		if l.m.installed(l.Adapter, s.LastGood) {
			s.reject(l.Version)
			line = l.Adapter.steppedBack(l.Version, s.Current)
			return
		}
		s.Crashes = 0
		s.pause(l.Version, l.m.now())
		line = fmt.Sprintf("%s adapter %s ended twice in its first turn. Marshal uses its own connection for an hour.", l.Adapter.Name, l.Version)
	})
	if err != nil {
		return "", err
	}
	return line, nil
}

// prune deletes the versions that the state does not name and nobody uses. A
// running install is left alone; the next switch cleans up.
func (m *Manager) prune(a Adapter) {
	unlock, _, err := tryLock(filepath.Join(m.folder(a), ".lock"))
	if err != nil {
		return
	}
	defer unlock()
	s := m.load(a)
	m.clean(a, s.Current, s.LastGood, s.Trying)
}

// clean deletes all versions except keep. The caller holds the lock.
func (m *Manager) clean(a Adapter, keep ...string) {
	folders, _ := os.ReadDir(m.folder(a))
	for _, folder := range folders {
		version := folder.Name()
		if !folder.IsDir() || !plainVersion(version) || slices.Contains(keep, version) {
			continue
		}
		release, _, err := claimFolder(m.versionFolder(a, version))
		if err != nil {
			continue // a conversation runs on it
		}
		_ = m.discard(a, version)
		release()
	}
}

// Status is what the settings show about an adapter.
type Status struct {
	Adapter     Adapter
	Installed   string // the version in use, or ""
	Previous    string // the version Marshal would go back to
	Available   string // the version Marshal would use now
	Runner      string
	InstalledAt time.Time
}

// Status reads the disk only.
func (m *Manager) Status(id ID, policy Policy) (Status, error) {
	a, ok := Lookup(id)
	if !ok {
		return Status{}, fmt.Errorf("no ACP adapter for %q", id)
	}
	s := m.load(a)
	o := opening{m: m, a: a, options: Options{Policy: policy}}
	status := Status{Adapter: a, Runner: s.Runner, InstalledAt: s.InstalledAt}
	if list := o.candidates(s); len(list) > 0 {
		status.Available = list[0]
	}
	for _, version := range []string{s.Current, s.Trying} {
		if status.Installed == "" && m.installed(a, version) {
			status.Installed = version
		}
	}
	if s.LastGood != status.Installed && m.installed(a, s.LastGood) {
		status.Previous = s.LastGood
	}
	return status, nil
}

// Remove deletes the installed versions and what Marshal remembers about them.
// A version that a conversation runs on is deleted at a later switch.
func (m *Manager) Remove(ctx context.Context, id ID) error {
	a, ok := Lookup(id)
	if !ok {
		return fmt.Errorf("no ACP adapter for %q", id)
	}
	if _, err := os.Stat(m.folder(a)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	unlock, err := waitLock(ctx, filepath.Join(m.folder(a), ".lock"))
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := m.update(a, func(s *state) { *s = state{} }); err != nil {
		return err
	}
	m.sweep(a)
	m.clean(a)
	return nil
}
