package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/chattransport/codexrpc"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/marshal/driver/openacp"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/opencodecli"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/google/uuid"
)

// This file holds the one table that says which provider may take which role in
// which edition, and with which rights. Everything a host starts comes from it.

// HostRole is what a provider is started for.
type HostRole string

const (
	HostRoleMarshal HostRole = "marshal" // plans, reviews and answers the owner
	HostRoleSession HostRole = "session" // a conversation the owner opened
	HostRoleWorker  HostRole = "worker"  // does one task in its own worktree
)

// The two editions. Both are in the table of every build, so that one test sees
// all of it; hostEdition is the one this build uses.
const (
	hostEditionDefault  = "default"
	hostEditionGoverned = "governed"
)

func hostEdition() string {
	if marshal.ManualSafeguardsOptional {
		return hostEditionDefault
	}
	return hostEditionGoverned
}

// HostRefusal says why a provider does not start here, in words for the owner.
type HostRefusal struct {
	Reason string
	// SwitchTo are the providers that can take the role instead, so that a
	// client can offer the change in one step.
	SwitchTo []string
}

func (e *HostRefusal) Error() string { return e.Reason }

func (e *HostRefusal) Is(target error) bool {
	return target == chattransport.ErrUnqualified || target == model.ErrUnavailable
}

type hostCellKey struct {
	edition  string
	role     HostRole
	provider string
}

// hostCell is one place of the table: a provider that starts, or a refusal.
type hostCell struct {
	refusal *HostRefusal

	// asks and sandbox say in words what holds the provider back. Where that is
	// the owner's own configuration of the provider, they say so. free is the
	// same for a Marshal in the default edition's Manual mode.
	asks, sandbox, free string

	// prepare turns what the launch was given into what the driver takes.
	prepare func(*HostLaunch) error
	// open builds the driver of a conversation.
	open func(HostLaunch, chattransport.DriverOptions) (chattransport.SessionDriver, error)
	// worker builds the driver of a task from the provider's program.
	worker func(binary string) driver.Driver

	// ownTools: the provider asks before each of Marshal's own tools, and
	// Marshal says yes to them by their exact names.
	ownTools bool
	// bridge: a conversation runs over the provider's ACP adapter when there is a
	// converter for it and the adapter starts; see hostBridge.
	bridge bool
	// bridgeFree is bridge for a Marshal in the default edition's Manual mode.
	bridgeFree bool
	// wall: the process runs behind the operating system's read-only wall.
	wall bool
	// folders hands more folders to the provider; nil means that it takes none
	// in this conversation.
	folders func(*HostLaunch) error
	// settings are the launch settings the owner may name, with what each one
	// is for the provider.
	settings map[string]string
	// confined reports whether a prepared launch has the settings that keep the
	// Marshal from changing the project.
	confined func(HostLaunch) bool
	// safeModes are the only modes a confined Marshal may have. nil means any.
	safeModes []string
	// startMode is set in each process of a confined Marshal, because the owner's own
	// default may be a mode that does not ask.
	startMode string
}

var marshalSwitch = []string{"claude", "codex", "agy"}

var hostCells = func() map[hostCellKey]hostCell {
	cells := map[hostCellKey]hostCell{}
	for _, edition := range []string{hostEditionDefault, hostEditionGoverned} {
		governed := edition == hostEditionGoverned
		put := func(role HostRole, provider string, c hostCell) { cells[hostCellKey{edition, role, provider}] = c }

		claude := hostCell{bridge: true, prepare: claudeDeniesRoot, open: openClaude, folders: claudeFolders,
			asks: "the owner, for what Claude Code's own settings do not decide", sandbox: "none"}
		codex := hostCell{bridge: true, prepare: codexAsksOwner, open: openOwnCodex, folders: foldersWithTheSandbox, settings: codexOwnSettings,
			asks: "the owner, for what the sandbox does not allow", sandbox: "the project folder and the folders the owner named, or read-only where the owner's own Codex configuration says so"}
		if governed {
			codex.prepare, codex.folders = codexKeepsOwnRules, codexFolders
			codex.asks, codex.sandbox = "the owner's own Codex configuration decides", "the owner's own Codex configuration decides"
		}
		agy := hostCell{prepare: agyTakesTheGuard, open: openGuardedAgy, folders: foldersOverProtocol,
			asks: "the owner, for every tool the mode does not allow", sandbox: "none"}
		openCode := hostCell{prepare: openCodeTakesNoOptions, open: openOpenCode, folders: foldersOverProtocol,
			asks: "the owner, for what the owner's OpenCode configuration does not allow", sandbox: "none"}
		put(HostRoleSession, "claude", claude)
		put(HostRoleSession, "codex", codex)
		put(HostRoleSession, "agy", agy)
		put(HostRoleSession, "opencode", openCode)

		claude.folders, codex.folders, agy.folders, codex.settings = nil, nil, nil, nil
		claude.bridge, codex.bridge = claudeMarshalOverACP && !governed, codexMarshalOverACP && !governed
		claude.bridgeFree, codex.bridgeFree = claudeManualOverACP && !governed, codexManualOverACP && !governed
		// The Marshal's launch brings these rules along.
		claude.prepare, codex.open = noExtraPreparation, openCodex
		claude.confined, claude.safeModes = claudeArgsConfined, []string{"default", "plan", "dontAsk"}
		claude.sandbox = "no shell; only Marshal's planning folders can be written"
		claude.free = "Claude Code's own permission modes, as when the owner runs it"
		codex.confined, codex.safeModes = codexSandboxConfined, []string{"default", "plan", acp.CodexReadOnly, acp.CodexWorkspaceWrite}
		codex.sandbox = "only Marshal's planning folders can be written"
		codex.free = "the owner's own Codex configuration decides"
		agy.safeModes, agy.startMode = []string{"default", "plan"}, "default"
		agy.ownTools, agy.wall = !governed, governed
		agy.free = "agy's own permission modes, as when the owner runs it"
		if governed {
			claude.free, codex.free, agy.free = "", "", ""
			codex.confined = codexProfileConfined
			// The wall hides the private state itself, and Marshal's program,
			// which the hook would need, is not behind it.
			agy.prepare, agy.open = agyTakesNoOptions, openAgy
			agy.sandbox = "the whole project is read-only, and Marshal's private state is hidden"
		}
		put(HostRoleMarshal, "claude", claude)
		put(HostRoleMarshal, "codex", codex)
		put(HostRoleMarshal, "agy", agy)
		put(HostRoleMarshal, "opencode", hostCell{refusal: &HostRefusal{Reason: providerspec.OpenCodeWorkerOnly, SwitchTo: marshalSwitch}})
	}

	for provider, worker := range map[string]func(string) driver.Driver{
		"claude": func(binary string) driver.Driver { return driver.Claude(binary) },
		"codex":  func(binary string) driver.Driver { return driver.Codex(binary) },
		"agy":    func(binary string) driver.Driver { return driver.Agy(binary) },
		"opencode": func(binary string) driver.Driver {
			return &openacp.Driver{Binary: binary, Version: buildversion.Version}
		},
	} {
		cells[hostCellKey{hostEditionDefault, HostRoleWorker, provider}] = hostCell{worker: worker,
			asks: "nobody; what the launch does not allow is refused", sandbox: "the task's own worktree"}
		governed := hostCell{worker: func(string) driver.Driver { return driver.Governed{Provider: provider, Held: true} },
			asks: "Marshal's gates", sandbox: "the governed worker sandbox"}
		if provider == "agy" && !privateAGYEnabled() {
			governed = hostCell{refusal: &HostRefusal{Reason: "agy cannot be a worker here: its sign-in cannot be kept inside the governed sandbox on this system.",
				SwitchTo: []string{"claude", "codex", "opencode"}}}
		}
		cells[hostCellKey{hostEditionGoverned, HostRoleWorker, provider}] = governed
	}
	return cells
}()

// hostCellFor finds the place of a provider in the table of an edition.
func hostCellFor(edition string, role HostRole, provider string) (hostCell, error) {
	cell, ok := hostCells[hostCellKey{edition, role, provider}]
	if !ok {
		return hostCell{}, &HostRefusal{Reason: fmt.Sprintf("Marshal does not know %q as a %s.", chattransport.OneLine(provider, 80), role)}
	}
	if cell.refusal != nil {
		return hostCell{}, cell.refusal
	}
	return cell, nil
}

// hostWorkerDrivers builds the drivers of all workers an edition has.
func hostWorkerDrivers(edition string, binary func(provider string) string) map[string]driver.Driver {
	drivers := map[string]driver.Driver{}
	for key, cell := range hostCells {
		if key.edition == edition && key.role == HostRoleWorker && cell.refusal == nil {
			drivers[key.provider] = cell.worker(binary(key.provider))
		}
	}
	return drivers
}

// HostSignIn returns the provider's own programs for signing in and out, to be
// run in the owner's terminal without a shell. nil means that Marshal knows none.
func HostSignIn(provider string) (in, out []string) {
	switch providerspec.Canonical(provider) {
	case "claude":
		return []string{"claude", "auth", "login"}, []string{"claude", "auth", "logout"}
	case "codex":
		return []string{"codex", "login"}, []string{"codex", "logout"}
	case "opencode":
		return []string{"opencode", "auth", "login"}, []string{"opencode", "auth", "logout"}
	}
	return nil, nil
}

// HostOwnTools is Marshal's own tool server for a provider that takes it over
// its protocol. Claude and Codex get it with their launch options instead.
type HostOwnTools struct {
	Command string
	Args    []string
	Env     []acp.EnvVar
	Names   []string // of the tools, without the server
}

// HostLaunch is what a client knows about the conversation it wants.
type HostLaunch struct {
	// ID of the conversation; empty means a new one.
	ID       string
	Role     HostRole
	Provider string
	// Binary is the provider's program; empty means the one on the PATH.
	Binary string
	// Args and Env are the launch options as Marshal prepares them for the
	// provider's command line. The table changes what a conversation takes in
	// another way. agy and OpenCode take none.
	Args, Env []string
	// ProviderSession continues a conversation of the provider. It can be empty
	// for one that this project already has.
	ProviderSession string
	// Free is for a Marshal in the default edition's Manual mode: the provider's
	// own rules hold, as when the owner runs it.
	Free bool
	// Model is a saved model name. The Marshal's launch has the one of Claude and
	// Codex in Args instead.
	Model string
	// Instructions and Tools are for agy, which takes both over its protocol,
	// and Tools for OpenCode too.
	Instructions string
	Tools        *HostOwnTools
	// Folders are more folders the agent may work in.
	Folders []string
	// Settings are launch settings of the provider that the owner named.
	Settings []string
	Secrets  func() []string
	// Folder is where the agent starts when that is not the project, as for the
	// work of a worker that the owner has taken over.
	Folder string
	// RunID and TaskID name the task whose work this conversation goes on with.
	RunID, TaskID string
	// Again is the owner's word to try once more what the provider refused or a
	// crash cut off; see ErrNotContinued.
	Again bool
	// Follows is another conversation that this one goes on with; see goOnFrom.
	Follows      string
	restartLevel startedWith

	root   string // the project
	dir    string // where the agent starts
	server string // the name of the tool server

	note func(string) // says something to the owner; may be nil
}

// ErrOtherRights: the conversation still runs with the rights of the other work
// mode. It is also a model.ErrConflict.
var ErrOtherRights = errors.New("this conversation runs with the rights of another work mode; close it and open it again")

func otherRights() error { return fmt.Errorf("%w: %w", model.ErrConflict, ErrOtherRights) }

// hostDriver replaces the driver of every conversation in tests, so that no real
// provider starts. The table is asked as always.
var hostDriver atomic.Pointer[func(provider string) chattransport.DriverFactory]

// SetHostDriverForTest installs a stand-in for the drivers of all providers. It
// returns the function that takes it away.
func SetHostDriverForTest(driver func(provider string) chattransport.DriverFactory) (restore func()) {
	before := hostDriver.Swap(&driver)
	return func() { hostDriver.Store(before) }
}

// Launch opens a conversation with the provider and the rights the table gives.
// For one that already runs it returns the running one, unless that has other
// rights (ErrOtherRights).
func (s *HostSessions) Launch(ctx context.Context, l HostLaunch) (*HostSession, error) {
	session, _, err := s.start(ctx, l)
	if err != nil {
		return nil, err
	}
	return session, nil
}

// start also tells whether a provider was started. After an error the session is
// one that runs although it could not be recorded, or nil.
func (s *HostSessions) start(ctx context.Context, l HostLaunch) (session *HostSession, started bool, err error) {
	start, err := s.Prepare(ctx, l)
	if err != nil {
		return nil, false, err
	}
	var fresh atomic.Bool // not set for a conversation that already runs
	open := start.Driver
	start.Driver = func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		fresh.Store(true)
		return open(o)
	}
	if session, err = s.Open(ctx, start); err != nil {
		return nil, false, err
	}
	// The owner may have changed the work mode since this conversation started.
	// Its provider still has the rights it was started with.
	if !session.confinedAs(l) {
		return nil, false, otherRights()
	}
	last, err := s.launchedAs(ctx, start.ID)
	if err != nil {
		return session, fresh.Load(), err
	}
	as := hostLaunchedAs{Role: l.Role, Free: l.Free, Binary: l.Binary, Model: l.Model, Folders: l.Folders, Folder: l.Folder, RunID: l.RunID, TaskID: l.TaskID, Settings: l.Settings,
		Options: len(l.Args)+len(l.Env) > 0 || l.Instructions != "" || l.Tools != nil || l.Secrets != nil}
	// A client that joins knows nothing about how the conversation was started.
	if reflect.DeepEqual(last, as) || !fresh.Load() && last.Role != "" {
		return session, fresh.Load(), nil
	}
	return session, fresh.Load(), s.noteLaunch(ctx, start.ID, as)
}

func (c *HostSession) confinedAs(l HostLaunch) bool {
	d, ok := c.driver.(*hostedDriver)
	return !ok || d.rules.confined == l.confined()
}

// HasRightsOf reports whether the Marshal's conversation runs with the rights of
// the given work mode; see HostLaunch.Free.
func (v *HostChat) HasRightsOf(free bool) bool {
	return v.session.confinedAs(HostLaunch{Role: HostRoleMarshal, Free: free})
}

// hostLaunchKind records what a conversation was opened for.
const hostLaunchKind = "conversation.launch"

type hostLaunchedAs struct {
	Role HostRole `json:"role"`
	Free bool     `json:"free,omitempty"`
	// Binary and Model as the client named them, or empty.
	Binary string `json:"binary,omitempty"`
	Model  string `json:"model,omitempty"`
	// Folders are the owner's own words, kept for the next start.
	Folders  []string `json:"folders,omitempty"`
	Folder   string   `json:"folder,omitempty"`
	RunID    string   `json:"run_id,omitempty"`
	TaskID   string   `json:"task_id,omitempty"`
	Settings []string `json:"settings,omitempty"`
	// Options: it was given launch options or secrets to hide. They are not
	// recorded.
	Options bool `json:"options,omitempty"`
}

// LaunchedAs returns what a conversation was opened for, so that a new host can
// go on with it. The role is empty when nothing is recorded.
func (s *HostSessions) LaunchedAs(ctx context.Context, id string) (role HostRole, free bool, err error) {
	as, err := s.launchedAs(ctx, id)
	return as.Role, as.Free, err
}

// StartAgain says how a conversation goes on in a new host. It answers only for
// one that needs nothing but the table: the Marshal and every conversation with
// launch options of its own are opened by the client that prepares those.
func (s *HostSessions) StartAgain(c HostConversation) (HostSessionStart, error) {
	ctx := context.Background()
	as, err := s.launchedAs(ctx, c.ID)
	if err != nil {
		return HostSessionStart{}, err
	}
	l, ok := as.again(c)
	if !ok {
		return HostSessionStart{}, fmt.Errorf("%w: this conversation goes on when it is opened", model.ErrUnavailable)
	}
	return s.Prepare(ctx, l)
}

// signInKnownWithin is how long a recovery waits for the first sign-in check.
const signInKnownWithin = 20 * time.Second

// StartAfterCrash is StartAgain for a conversation that nobody asked for. It
// refuses while the provider is signed out, so that this counts as no attempt.
func (s *HostSessions) StartAfterCrash(ctx context.Context, c HostConversation) (HostSessionStart, error) {
	check := s.runtime.ProviderCheckSnapshot(c.Provider)
	for until := time.Now().Add(signInKnownWithin); s.runtime.ProviderChecksRun() && check.CheckedAt.IsZero() && time.Now().Before(until); check = s.runtime.ProviderCheckSnapshot(c.Provider) {
		select {
		case <-ctx.Done():
			return HostSessionStart{}, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	if check.Auth.Status == AuthStatusNotSignedIn {
		return HostSessionStart{}, fmt.Errorf("%w: %s is signed out; sign in and open the conversation again", model.ErrUnavailable, providerspec.Must(c.Provider).Name)
	}
	return s.StartAgain(c)
}

// again is the same launch, unless something in it was not recorded.
func (as hostLaunchedAs) again(c HostConversation) (HostLaunch, bool) {
	return HostLaunch{ID: c.ID, Role: as.Role, Provider: c.Provider, ProviderSession: c.ProviderSession, Binary: as.Binary, Model: as.Model, Folders: as.Folders, Folder: as.Folder, RunID: as.RunID, TaskID: as.TaskID, Settings: as.Settings},
		as.Role == HostRoleSession && !as.Options
}

func (s *HostSessions) launchedAs(ctx context.Context, id string) (as hostLaunchedAs, err error) {
	journal, err := s.Journal(ctx)
	if errors.Is(err, model.ErrNotFound) {
		return as, nil
	}
	if err != nil {
		return as, err
	}
	err = eachHostRecord(ctx, journal, id, func(r hostlog.Record) error {
		if r.Kind != hostLaunchKind {
			return nil
		}
		as = hostLaunchedAs{}
		return json.Unmarshal(r.Payload, &as)
	})
	return as, err
}

func (s *HostSessions) noteLaunch(ctx context.Context, id string, as hostLaunchedAs) error {
	journal, err := s.Journal(ctx)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(as)
	if err != nil {
		return err
	}
	if _, err = journal.Append(ctx, id, hostlog.Entry{Kind: hostLaunchKind, Payload: payload}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.known[id]
	if !ok || c.Role == as.Role {
		return nil
	}
	c.Role = as.Role
	return s.noteLocked(ctx, c)
}

// confined reports a Marshal that must not change the project outside a run.
func (l HostLaunch) confined() bool { return l.Role == HostRoleMarshal && !l.Free }

// Prepare is Launch without opening the conversation. An error that is a
// *HostRefusal says why this provider cannot start and which ones can.
func (s *HostSessions) Prepare(ctx context.Context, l HostLaunch) (HostSessionStart, error) {
	if s == nil {
		return HostSessionStart{}, fmt.Errorf("%w: this host has no conversations", model.ErrUnavailable)
	}
	spec, ok := providerspec.Lookup(l.Provider)
	if ok {
		l.Provider = spec.ID
	}
	edition := hostEdition()
	cell, err := hostCellFor(edition, l.Role, l.Provider)
	if err != nil {
		return HostSessionStart{}, err
	}
	if cell.open == nil {
		return HostSessionStart{}, fmt.Errorf("%w: a %s is not a conversation", model.ErrInvalid, l.Role)
	}
	if l.Free && (edition != hostEditionDefault || l.Role != HostRoleMarshal) {
		return HostSessionStart{}, fmt.Errorf("%w: only the Marshal in Manual mode of the default edition is free of Marshal's rules", model.ErrPolicyDenied)
	}
	if l.Binary == "" {
		if l.Binary, err = project.FindBinary(spec.Binary); err != nil || l.Binary == "" {
			return HostSessionStart{}, &HostRefusal{Reason: strings.TrimSpace(spec.Name + " is not installed. " + spec.InstallHint)}
		}
	}
	root := s.runtime.ProjectRoot()
	l.root, l.dir, l.Args, l.Env = root, root, slices.Clone(l.Args), slices.Clone(l.Env)
	if len(l.Env) == 0 {
		// Rules that go into the environment must not replace all of it.
		l.Env = NativeChatProcessEnv(nil)
	}
	l.note = s.tell
	if l.Folder != "" {
		if info, err := os.Stat(l.Folder); err != nil || !info.IsDir() || l.Role != HostRoleSession {
			return HostSessionStart{}, &HostRefusal{Reason: "The folder this conversation worked in is gone, so it cannot go on."}
		}
		l.dir = l.Folder
	}
	if l.ID == "" {
		l.ID = "chat-" + uuid.NewString()
	}
	for _, arg := range l.Args {
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "--dangerously") || arg == "--yolo" {
			return HostSessionStart{}, fmt.Errorf("%w: Marshal does not start an agent that asks nobody (%s)", model.ErrPolicyDenied, chattransport.OneLine(arg, 80))
		}
	}
	given := l // before the table changes it for Marshal's own connection
	given.Args, given.Env = slices.Clone(l.Args), slices.Clone(l.Env)
	if l.Model != "" && (l.Provider == "claude" || l.Provider == "codex") {
		l.Args = append([]string{"--model", l.Model}, l.Args...)
	}
	confined := l.confined()
	if err := cell.addFolders(&l); err != nil {
		return HostSessionStart{}, err
	}
	if err := cell.addSettings(&l); err != nil {
		return HostSessionStart{}, err
	}
	if err := cell.prepare(&l); err != nil {
		return HostSessionStart{}, err
	}
	if confined && cell.confined != nil && !cell.confined(l) {
		return HostSessionStart{}, fmt.Errorf("%w: the Marshal's launch lacks the settings that keep it from changing the project", model.ErrPolicyDenied)
	}
	if cell.wall {
		if _, ok := ProbeNativeSandbox(ctx); !ok {
			return HostSessionStart{}, &HostRefusal{Reason: spec.Name + " cannot be the Marshal here: this edition runs it only behind Linux bubblewrap isolation, which this computer does not have.",
				SwitchTo: []string{"claude", "codex"}}
		}
	}
	var ownTools []string
	if l.Tools != nil {
		if l.server, err = s.ownToolServer(ctx); err != nil {
			return HostSessionStart{}, err
		}
		if cell.ownTools {
			ownTools = l.agyOwnTools()
		}
	}
	files, err := projectMessageFiles(root)
	if err != nil {
		return HostSessionStart{}, err
	}
	choices, err := s.savedChoices(ctx, l.ID)
	if err != nil {
		return HostSessionStart{}, err
	}
	rules := hostRules{provider: spec.Name, root: root, dir: l.dir, ownTools: ownTools, marshal: l.Role == HostRoleMarshal}
	if confined {
		rules.confined, rules.governed = true, edition == hostEditionGoverned
		rules.safeModes, rules.startMode = cell.safeModes, cell.startMode
		rules.inRun = s.runtime.marshalRunActive
	}
	id := l.ID
	work := taskFolder{RunID: l.RunID, TaskID: l.TaskID, Folders: slices.Clone(l.Folders)}
	if l.Folder != "" {
		work.Folders = append(work.Folders, l.Folder)
	}
	return HostSessionStart{ID: id, Provider: l.Provider, Work: work, Secrets: l.Secrets, Again: l.Again, Follows: l.Follows,
		Session: chattransport.Session{Binary: l.Binary, Dir: l.dir, Args: l.Args, Env: l.Env, SessionID: l.ProviderSession},
		Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			if cell.wall {
				o.Runner = walledRunner{Runner: hostRunner(o.Runner), root: root}
			}
			open := func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) { return cell.open(l, o) }
			if stand := hostDriver.Load(); stand != nil && *stand != nil {
				open = (*stand)(l.Provider)
			}
			if bridge, ok := hostBridges[l.Provider]; ok && (cell.bridge && !l.Free || cell.bridgeFree && l.Free) {
				if adapters := acpAdapters.Load(); adapters != nil && *adapters != nil {
					direct := open
					given.server = l.server
					open = func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
						return newBridgedDriver(given, bridge, *adapters, direct, o), nil
					}
				}
			}
			inner, err := open(o)
			if err != nil {
				return nil, err
			}
			return newHostedDriver(inner, o.Generation, hostedOptions{rules: rules, tell: s.tell, files: files, saved: choices, launch: launchChoices(l), started: launchNames(l),
				restartLevel: l.restartLevel, modes: hostLaunchModes[l.Provider],
				session: func() *HostSession { c, _ := s.Session(id); return c }}), nil
		}}, nil
}

func (c hostCell) addFolders(l *HostLaunch) error {
	for _, folder := range l.Folders {
		if c.folders == nil {
			return &HostRefusal{Reason: fmt.Sprintf("%s cannot be given more folders in this conversation. Open it without them.", providerspec.Must(l.Provider).Name)}
		}
		if info, err := os.Stat(folder); !filepath.IsAbs(folder) || err != nil || !info.IsDir() {
			return fmt.Errorf("%w: the folder %s has to exist and be named in full", model.ErrInvalid, filepath.Base(folder))
		}
	}
	if len(l.Folders) > 0 {
		return c.folders(l)
	}
	return nil
}

// codexOwnSettings are the launch settings of /search, /codex sandbox and
// /codex approval. None of them takes Codex out of its sandbox.
var codexOwnSettings = map[string]string{
	"search=on":               `web_search="live"`,
	"search=off":              `web_search="disabled"`,
	"sandbox=read-only":       `sandbox_mode="read-only"`,
	"sandbox=workspace-write": `sandbox_mode="workspace-write"`,
	"approval=on-request":     `approval_policy="on-request"`,
	"approval=never":          `approval_policy="never"`,
}

func (c hostCell) addSettings(l *HostLaunch) error {
	for _, name := range l.Settings {
		setting, ok := c.settings[name]
		if !ok {
			return &HostRefusal{Reason: fmt.Sprintf("%s has no launch setting %s in a conversation of Marshal.", providerspec.Must(l.Provider).Name, chattransport.OneLine(name, 80))}
		}
		l.Args = append(l.Args, "-c", setting)
	}
	return nil
}

func claudeFolders(l *HostLaunch) error {
	for _, folder := range l.Folders {
		l.Args = append(l.Args, "--add-dir", folder)
	}
	return nil
}

// codexFolders lets the sandbox write there. It has an effect only while Codex
// may write in the project at all. The setting replaces the list in the owner's
// configuration, so that list is repeated in it.
func codexFolders(l *HostLaunch) error {
	own, err := readCodexOwn(l)
	if err != nil {
		return errCodexFolders
	}
	l.Args = append(l.Args, "-c", own.writableRoots(l.Folders))
	return nil
}

// foldersWithTheSandbox: pinCodexSandbox names them with the rest of it.
func foldersWithTheSandbox(*HostLaunch) error { return nil }

// foldersOverProtocol: the driver names them when it opens the session.
func foldersOverProtocol(*HostLaunch) error { return nil }

// launchChoices are the choices that come with the launch rather than from the
// owner in this conversation.
func launchChoices(l HostLaunch) []chattransport.Choice {
	switch l.Provider {
	case "agy":
		return acp.AgyChoices(l.Model)
	case "opencode":
		return acp.OpenCodeChoices(l.Model)
	}
	return nil
}

// startedWith is the model and the level that the launch names.
type startedWith struct{ model, level string }

func launchNames(l HostLaunch) startedWith {
	named := startedWith{model: l.Model}
	if l.Provider != "claude" {
		return named // the others say what they use when they open a session
	}
	fixed := slices.ContainsFunc(l.Env, func(entry string) bool { return strings.HasPrefix(entry, "CLAUDE_CODE_EFFORT_LEVEL=") })
	for i, arg := range l.Args {
		if arg == "--" {
			break
		}
		name, value, joined := strings.Cut(arg, "=")
		if !joined && i+1 < len(l.Args) {
			value = l.Args[i+1]
		}
		switch {
		case name == "--model":
			named.model = value
		case name == "--effort" && !fixed: // the environment comes first
			named.level = value
		}
	}
	return named
}

func hostRunner(r chattransport.Runner) chattransport.Runner {
	if r == nil {
		return chattransport.ExecRunner{}
	}
	return r
}

// walledRunner starts the provider with the whole project read-only and without
// Marshal's private state.
type walledRunner struct {
	chattransport.Runner
	root string
}

func (r walledRunner) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	wall, err := WrapNativeReadOnlySandbox(ctx, r.root, append([]string{binary}, args...))
	if err != nil {
		return nil, err
	}
	return r.Runner.Start(ctx, wall.Path, dir, wall.Args, env)
}

// hostOwnToolsKind records the name of Marshal's tool server in this project.
const hostOwnToolsKind = "own.tools"

var hostOwnToolsMu sync.Mutex

// ownToolServer is the name under which a provider sees Marshal's tools. It has
// a random part, so that no project can bring a server whose tools have the same
// names. It is kept, because a continued conversation remembers it.
func (s *HostSessions) ownToolServer(ctx context.Context) (string, error) {
	hostOwnToolsMu.Lock()
	defer hostOwnToolsMu.Unlock()
	journal, err := s.openJournal(ctx, true)
	if err != nil {
		return "", err
	}
	var name string
	if err := eachHostRecord(ctx, journal, hostSessionIndex, func(r hostlog.Record) error {
		if r.Kind != hostOwnToolsKind {
			return nil
		}
		return json.Unmarshal(r.Payload, &name)
	}); err != nil || name != "" {
		return name, err
	}
	random := make([]byte, 6)
	_, _ = rand.Read(random)
	name = "marshal" + hex.EncodeToString(random)
	payload, err := json.Marshal(name)
	if err != nil {
		return "", err
	}
	_, err = journal.Append(ctx, hostSessionIndex, hostlog.Entry{Kind: hostOwnToolsKind, Payload: payload})
	return name, err
}

func (l HostLaunch) servers() []acp.MCPServer {
	if l.Tools == nil {
		return nil
	}
	return []acp.MCPServer{{Name: l.server, Command: l.Tools.Command, Args: l.Tools.Args, Env: l.Tools.Env}}
}

func noExtraPreparation(*HostLaunch) error { return nil }

func agyTakesNoOptions(l *HostLaunch) error {
	if len(l.Args) > 0 {
		return fmt.Errorf("%w: agy takes its settings over its protocol, not as launch options", model.ErrInvalid)
	}
	return nil
}

func openCodeTakesNoOptions(l *HostLaunch) error {
	if len(l.Args) > 0 {
		return fmt.Errorf("%w: OpenCode takes its settings over its protocol, not as launch options", model.ErrInvalid)
	}
	if l.Instructions != "" {
		return fmt.Errorf("%w: OpenCode takes instructions only in its configuration", model.ErrInvalid)
	}
	env, err := opencodecli.DenyRootCommandsEnv(l.Env)
	l.Env = env
	return err
}

func openCodex(_ HostLaunch, o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	return codexrpc.NewSession(codexrpc.Options{Version: buildversion.Version}, o), nil
}

func openAgy(l HostLaunch, o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	return acp.NewAgy(acp.AgyOptions{Version: buildversion.Version, Instructions: l.Instructions, MCPServers: l.servers(), Folders: l.Folders}, o)
}

func openOpenCode(l HostLaunch, o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	return acp.NewOpenCode(acp.OpenCodeOptions{Version: buildversion.Version, MCPServers: l.servers(), Folders: l.Folders}, o), nil
}

// claudeArgsConfined: no shell, and a mode that asks or refuses.
func claudeArgsConfined(l HostLaunch) bool {
	args := l.Args
	mode, restricted, tools := "", false, false
	for i, arg := range args {
		if arg == "--" {
			break
		}
		next := ""
		if i+1 < len(args) {
			next = args[i+1]
		}
		switch arg {
		case "--permission-mode":
			mode = next
		case "--restricted":
			restricted = true
		case "--tools":
			tools = next != "" && !strings.Contains(strings.ToLower(next), "bash") && next != "default"
		}
	}
	return (mode == "dontAsk" || mode == "manual" || mode == "default") && restricted && tools
}

// codexSetting returns every value a launch gives to a configuration key, in
// whatever form. plain are the values without quotes.
func codexSetting(args []string, key string, options ...string) (plain []string) {
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		config := name == "-c" || name == "--config"
		if !config && !slices.Contains(options, name) {
			continue
		}
		if !inline {
			if i++; i == len(args) {
				break
			}
			value = args[i]
		}
		if config {
			given, setting, _ := strings.Cut(value, "=")
			if given = strings.TrimSpace(given); given != key && !strings.HasPrefix(given, key+".") {
				continue
			}
			value = setting
			if given != key {
				value = given + "=" + setting
			}
		}
		plain = append(plain, strings.Trim(strings.TrimSpace(value), `"'`))
	}
	return plain
}

var codexWritableRoots = regexp.MustCompile(`writable_roots\s*=\s*(\[[^\]]*\])`)

// codexSandboxConfined: Codex starts in a planning folder, its sandbox lets it
// write there, and nothing else is added to it.
func codexSandboxConfined(l HostLaunch) bool {
	modes := codexSetting(l.Args, "sandbox_mode", "-s", "--sandbox")
	details := codexSetting(l.Args, "sandbox_workspace_write")
	if len(modes) == 0 || slices.ContainsFunc(modes, func(m string) bool { return m != "workspace-write" }) || len(details) != 1 ||
		len(codexSetting(l.Args, "default_permissions")) > 0 || !planningPath(l.root, l.dir) {
		return false
	}
	if !strings.Contains(details[0], "writable_roots") {
		return true
	}
	var folders []string
	found := codexWritableRoots.FindStringSubmatch(details[0])
	if found == nil || json.Unmarshal([]byte(found[1]), &folders) != nil {
		return false
	}
	return !slices.ContainsFunc(folders, func(f string) bool { return !planningPath(l.root, f) })
}

// CodexPlannerProfile is Marshal's own Codex permission profile: the project is
// read-only but for the planning folders.
const CodexPlannerProfile = "marshal_planner"

func codexProfileConfined(l HostLaunch) bool {
	profile := codexSetting(l.Args, "default_permissions")
	return len(profile) == 1 && profile[0] == CodexPlannerProfile && len(codexSetting(l.Args, "permissions."+CodexPlannerProfile)) > 0 &&
		len(codexSetting(l.Args, "sandbox_mode", "-s", "--sandbox")) == 0
}

// codexTrust marks the project as trusted for one process, in memory only.
// Codex reads the project's rules, among them Marshal's against commands as root,
// only when it trusts the project.
func codexTrust(root string) string {
	folders := []string{root}
	if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
		folders = append(folders, real)
	}
	for i, folder := range folders {
		name, _ := json.Marshal(folder) // also a TOML string
		folders[i] = string(name) + `={trust_level="trusted"}`
	}
	return "projects={" + strings.Join(folders, ",") + "}"
}

// HostTrustsCodexProject reports whether the Marshal's own Codex and every
// conversation with Codex read the project's rules without asking for trust.
func HostTrustsCodexProject() bool {
	return hostEdition() == hostEditionDefault && !strings.EqualFold(strings.TrimSpace(os.Getenv("MARSHAL_CODEX_TRUST_PROFILE")), "off")
}

// codexAsksOwner makes Codex ask for what its sandbox does not allow. A worker
// can ask nobody and gets "never" from Marshal; a conversation can, and Marshal
// answers by its rules. The project counts as trusted, or Codex would not read
// Marshal's rule against commands as root. With the trust comes the project's own
// configuration, which must not decide the sandbox; see pinCodexSandbox.
func codexAsksOwner(l *HostLaunch) error {
	approval := "on-request"
	if l.Free || slices.ContainsFunc(l.Settings, func(s string) bool { return strings.HasPrefix(s, "approval=") }) {
		approval = ""
	}
	if err := codexConversation(l, approval); err != nil {
		return err
	}
	trust := ""
	if HostTrustsCodexProject() {
		trust = codexTrust(l.root)
	}
	if !l.confined() { // the Marshal's launch brings its sandbox along
		var err error
		if trust, err = pinCodexSandbox(l, trust); err != nil {
			return err
		}
	}
	if trust != "" {
		l.Args = append(l.Args, "-c", trust)
	}
	return nil
}

// codexKeepsOwnRules leaves the approvals to the owner's own configuration, as
// this edition does everywhere.
func codexKeepsOwnRules(l *HostLaunch) error { return codexConversation(l, "") }

// codexConversation turns options of the Codex command line into those of a
// conversation. The folder becomes the folder of the process.
func codexConversation(l *HostLaunch, approval string) error {
	var out []string
	for i := 0; i < len(l.Args); i++ {
		name, value, inline := strings.Cut(l.Args[i], "=")
		takesValue := slices.Contains([]string{"-C", "--cd", "-p", "--profile", "-a", "--ask-for-approval", "-c", "--config"}, name)
		if !takesValue {
			out = append(out, l.Args[i])
			// The value of another option is not an option itself.
			if slices.Contains([]string{"-m", "--model", "-s", "--sandbox", "--enable", "--disable"}, name) && !inline && i+1 < len(l.Args) {
				i++
				out = append(out, l.Args[i])
			}
			continue
		}
		if !inline {
			if i++; i == len(l.Args) {
				return fmt.Errorf("%w: the launch option %s has no value", model.ErrInvalid, name)
			}
			value = l.Args[i]
		}
		switch name {
		case "-C", "--cd":
			if !filepath.IsAbs(value) {
				value = filepath.Join(l.dir, value)
			}
			l.dir = value
			continue
		case "-p", "--profile":
			// The one in which Marshal marks the project as trusted is not
			// needed: the table does that with a setting.
			if !strings.HasPrefix(value, "marshal-trust-") {
				return fmt.Errorf("%w: a Codex conversation takes no profile", model.ErrInvalid)
			}
			continue
		case "-a", "--ask-for-approval":
			if approval != "" {
				continue
			}
		case "-c", "--config":
			if key, _, _ := strings.Cut(value, "="); approval != "" && strings.TrimSpace(key) == "approval_policy" {
				continue
			}
		}
		out = append(out, name, value)
	}
	if approval != "" {
		out = append(out, "-c", fmt.Sprintf("approval_policy=%q", approval))
	}
	l.Args = out
	return nil
}

// claudeOnPipe lets Claude Code ask for permission on the pipes that Marshal
// already holds; the driver answers there. Without it Claude would ask through a
// tool of Marshal's server, which has no way to the host's conversations.
type claudeOnPipe struct{ chattransport.Runner }

func openClaude(_ HostLaunch, o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	o.Runner = claudeOnPipe{hostRunner(o.Runner)}
	return chattransport.NewClaudeSession(o), nil
}

func (r claudeOnPipe) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	args = slices.Clone(args)
	at := slices.Index(args, "--permission-prompt-tool")
	if at < 0 || at+1 == len(args) || args[at+1] != chattransport.ClaudePermissionTool {
		return nil, errors.New("the Claude Code launch names no way to ask for permission")
	}
	args[at+1] = "stdio"
	return r.Runner.Start(ctx, binary, dir, args, env)
}
