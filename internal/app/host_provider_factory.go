package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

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
	// wall: the process runs behind the operating system's read-only wall.
	wall bool
	// folders: the owner can add folders outside the project.
	folders bool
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

		claude := hostCell{prepare: noExtraPreparation, open: openClaude, folders: true,
			asks: "the owner, for what Claude Code's own settings do not decide", sandbox: "none"}
		codex := hostCell{prepare: codexAsksOwner, open: openCodex,
			asks: "the owner, for what the sandbox does not allow", sandbox: "the project folder"}
		if governed {
			codex.prepare = codexKeepsOwnRules
			codex.asks, codex.sandbox = "the owner's own Codex configuration decides", "the owner's own Codex configuration decides"
		}
		agy := hostCell{prepare: agyTakesNoOptions, open: openAgy,
			asks: "the owner, for every tool the mode does not allow", sandbox: "none"}
		openCode := hostCell{prepare: openCodeTakesNoOptions, open: openOpenCode,
			asks: "the owner, for what the owner's OpenCode configuration does not allow", sandbox: "none"}
		put(HostRoleSession, "claude", claude)
		put(HostRoleSession, "codex", codex)
		put(HostRoleSession, "agy", agy)
		put(HostRoleSession, "opencode", openCode)

		claude.folders = false
		claude.confined, claude.safeModes = claudeArgsConfined, []string{"default", "plan", "dontAsk"}
		claude.sandbox = "no shell; only Marshal's planning folders can be written"
		claude.free = "Claude Code's own permission modes, as when the owner runs it"
		codex.confined, codex.safeModes = codexSandboxConfined, []string{"default", "plan"}
		codex.sandbox = "only Marshal's planning folders can be written"
		codex.free = "the owner's own Codex configuration decides"
		agy.safeModes, agy.startMode = []string{"default", "plan"}, "default"
		agy.ownTools, agy.wall = !governed, governed
		agy.free = "agy's own permission modes, as when the owner runs it"
		if governed {
			claude.free, codex.free, agy.free = "", "", ""
			codex.confined = codexProfileConfined
			agy.sandbox = "the whole project is read-only"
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
	// Model is a saved model name for agy or OpenCode; the others have it in Args.
	Model string
	// Instructions and Tools are for agy, which takes both over its protocol,
	// and Tools for OpenCode too.
	Instructions string
	Tools        *HostOwnTools
	// Folders are more folders the agent may work in.
	Folders []string
	Secrets func() []string

	root   string // the project
	dir    string // where the agent starts
	server string // the name of the tool server
}

// Launch opens a conversation with the provider and the rights the table gives.
// For one that already runs it returns the running one.
func (s *HostSessions) Launch(ctx context.Context, l HostLaunch) (*HostSession, error) {
	start, err := s.Prepare(ctx, l)
	if err != nil {
		return nil, err
	}
	session, err := s.Open(ctx, start)
	if err != nil {
		return nil, err
	}
	// The owner may have changed the work mode since this conversation started.
	// Its provider still has the rights it was started with.
	if d, ok := session.driver.(*hostedDriver); ok && d.rules.confined != l.confined() {
		return nil, fmt.Errorf("%w: this conversation runs with the rights of another work mode; close it and open it again", model.ErrConflict)
	}
	return session, s.noteLaunch(ctx, start.ID, hostLaunchedAs{l.Role, l.Free})
}

// hostLaunchKind records what a conversation was opened for.
const hostLaunchKind = "conversation.launch"

type hostLaunchedAs struct {
	Role HostRole `json:"role"`
	Free bool     `json:"free,omitempty"`
}

// LaunchedAs returns what a conversation was opened for, so that a new host can
// go on with it. The role is empty when nothing is recorded.
func (s *HostSessions) LaunchedAs(ctx context.Context, id string) (role HostRole, free bool, err error) {
	journal, err := s.Journal(ctx)
	if errors.Is(err, model.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	var as hostLaunchedAs
	err = eachHostRecord(ctx, journal, id, func(r hostlog.Record) error {
		if r.Kind != hostLaunchKind {
			return nil
		}
		as = hostLaunchedAs{}
		return json.Unmarshal(r.Payload, &as)
	})
	return as.Role, as.Free, err
}

func (s *HostSessions) noteLaunch(ctx context.Context, id string, as hostLaunchedAs) error {
	role, free, err := s.LaunchedAs(ctx, id)
	if err != nil || role == as.Role && free == as.Free {
		return err
	}
	journal, err := s.Journal(ctx)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(as)
	if err != nil {
		return err
	}
	_, err = journal.Append(ctx, id, hostlog.Entry{Kind: hostLaunchKind, Payload: payload})
	return err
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
	confined := l.confined()
	if err := cell.addFolders(&l); err != nil {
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
			for _, tool := range l.Tools.Names {
				ownTools = append(ownTools, acp.AgyToolName(l.server, tool))
			}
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
	rules := hostRules{provider: spec.Name, root: root, dir: l.dir, ownTools: ownTools}
	if confined {
		rules.confined, rules.governed = true, edition == hostEditionGoverned
		rules.safeModes, rules.startMode = cell.safeModes, cell.startMode
		rules.inRun = s.runtime.marshalRunActive
	}
	id := l.ID
	return HostSessionStart{ID: id, Provider: l.Provider, Secrets: l.Secrets,
		Session: chattransport.Session{Binary: l.Binary, Dir: l.dir, Args: l.Args, Env: l.Env, SessionID: l.ProviderSession},
		Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			if cell.wall {
				o.Runner = walledRunner{Runner: hostRunner(o.Runner), root: root}
			}
			inner, err := cell.open(l, o)
			if err != nil {
				return nil, err
			}
			return newHostedDriver(inner, o.Generation, hostedOptions{rules: rules, files: files, saved: choices, launch: launchChoices(l),
				session: func() *HostSession { c, _ := s.Session(id); return c }}), nil
		}}, nil
}

func (c hostCell) addFolders(l *HostLaunch) error {
	for _, folder := range l.Folders {
		if !c.folders {
			return &HostRefusal{Reason: fmt.Sprintf("%s cannot be given more folders in this conversation. Open it without them.", providerspec.Must(l.Provider).Name)}
		}
		if info, err := os.Stat(folder); !filepath.IsAbs(folder) || err != nil || !info.IsDir() {
			return fmt.Errorf("%w: the folder %s has to exist and be named in full", model.ErrInvalid, filepath.Base(folder))
		}
		l.Args = append(l.Args, "--add-dir", folder)
	}
	return nil
}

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

func hostRunner(r chattransport.Runner) chattransport.Runner {
	if r == nil {
		return chattransport.ExecRunner{}
	}
	return r
}

// walledRunner starts the provider with the whole project read-only.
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
	return acp.NewAgy(acp.AgyOptions{Version: buildversion.Version, Instructions: l.Instructions, MCPServers: l.servers()}, o)
}

func openOpenCode(l HostLaunch, o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	return acp.NewOpenCode(acp.OpenCodeOptions{Version: buildversion.Version, MCPServers: l.servers()}, o), nil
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

// codexAsksOwner makes Codex ask for what its sandbox does not allow. Its
// command line gets "never" from Marshal, because it can ask nobody there; a
// conversation can, and Marshal answers by its rules.
func codexAsksOwner(l *HostLaunch) error {
	if l.Free {
		return codexConversation(l, "")
	}
	return codexConversation(l, "on-request")
}

// codexKeepsOwnRules leaves the approvals to the owner's own configuration, as
// this edition does everywhere.
func codexKeepsOwnRules(l *HostLaunch) error { return codexConversation(l, "") }

// codexConversation turns options of the Codex command line into those of a
// conversation. The folder becomes the folder of the process, and the profile in
// which Marshal marks the project as trusted becomes a setting.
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
			if !strings.HasPrefix(value, "marshal-trust-") {
				return fmt.Errorf("%w: a Codex conversation takes no profile", model.ErrInvalid)
			}
			out = append(out, "-c", codexTrust(l.root))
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

// claudePipeLine bounds one line of output, as the driver does.
const claudePipeLine = 16 << 20

// claudeOnPipe lets Claude Code ask for permission on the pipes that Marshal
// already holds. Without it Claude would ask through a tool of Marshal's server,
// which has no way to the host's conversations.
type claudeOnPipe struct {
	*chattransport.ClaudeSession
	runner *claudePipeRunner
}

type claudePipeRunner struct {
	chattransport.Runner
	mu         sync.Mutex
	generation uint64 // of the process that starts next
	session    *chattransport.ClaudeSession
}

func openClaude(_ HostLaunch, o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	r := &claudePipeRunner{Runner: hostRunner(o.Runner), generation: max(o.Generation, 1)}
	o.Runner = r
	r.session = chattransport.NewClaudeSession(o)
	return &claudeOnPipe{r.session, r}, nil
}

func (d *claudeOnPipe) Start(ctx context.Context, s chattransport.Session) error {
	return d.runner.started(d.ClaudeSession.Start(ctx, s))
}

func (d *claudeOnPipe) Resume(ctx context.Context, ref chattransport.SessionRef) error {
	return d.runner.started(d.ClaudeSession.Resume(ctx, ref))
}

// started counts like the driver: only a process that started takes a number.
func (r *claudePipeRunner) started(err error) error {
	if err == nil {
		r.mu.Lock()
		r.generation++
		r.mu.Unlock()
	}
	return err
}

func (r *claudePipeRunner) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	args = slices.Clone(args)
	at := slices.Index(args, "--permission-prompt-tool")
	if at < 0 || at+1 == len(args) || args[at+1] != chattransport.ClaudePermissionTool {
		return nil, errors.New("the Claude Code launch names no way to ask for permission")
	}
	args[at+1] = "stdio"
	proc, err := r.Runner.Start(ctx, binary, dir, args, env)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	asker := r.session.Asker(r.generation)
	r.mu.Unlock()
	p := &claudePipe{Process: proc, asker: asker, out: bufio.NewReaderSize(proc.Stdout(), 64<<10), asks: map[string]context.CancelFunc{}}
	p.ctx, p.end = context.WithCancel(context.Background())
	return p, nil
}

// claudePipe takes the permission requests out of the output of one process.
// Every other line passes unchanged.
type claudePipe struct {
	chattransport.Process
	asker chattransport.ClaudeAsker
	ctx   context.Context // ends with the output
	end   context.CancelFunc

	out  *bufio.Reader // only the reader of the output uses these
	rest []byte
	err  error

	writing sync.Mutex // one line at a time on the input

	mu   sync.Mutex
	asks map[string]context.CancelFunc // by request ID
}

func (p *claudePipe) Stdin() io.WriteCloser { return claudePipeInput{p} }
func (p *claudePipe) Stdout() io.Reader     { return claudePipeOutput{p} }

type claudePipeInput struct{ p *claudePipe }

func (in claudePipeInput) Write(b []byte) (int, error) {
	in.p.writing.Lock()
	defer in.p.writing.Unlock()
	return in.p.Process.Stdin().Write(b)
}

// Close does not wait for a blocked write; closing is what ends it.
func (in claudePipeInput) Close() error { return in.p.Process.Stdin().Close() }

type claudePipeOutput struct{ p *claudePipe }

func (o claudePipeOutput) Read(b []byte) (int, error) {
	p := o.p
	for len(p.rest) == 0 {
		if p.err != nil {
			return 0, p.err
		}
		var line []byte
		if line, p.err = p.line(); p.err != nil {
			p.end() // no request of this process can be answered any more
		}
		if !p.take(line) {
			p.rest = line
		}
	}
	n := copy(b, p.rest)
	p.rest = p.rest[n:]
	return n, nil
}

func (p *claudePipe) line() ([]byte, error) {
	var line []byte
	for {
		part, err := p.out.ReadSlice('\n')
		line = append(line, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
		if len(line) > claudePipeLine {
			return nil, bufio.ErrTooLong
		}
	}
}

// take handles a line about a permission and reports whether it was one. Other
// requests of Claude stay in the output; the driver refuses them.
func (p *claudePipe) take(line []byte) bool {
	if !bytes.Contains(line, []byte(`"can_use_tool"`)) && !bytes.Contains(line, []byte(`"control_cancel_request"`)) {
		return false
	}
	var l struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype   string          `json:"subtype"`
			ToolName  string          `json:"tool_name"`
			Input     json.RawMessage `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
		} `json:"request"`
	}
	if json.Unmarshal(line, &l) != nil {
		return false
	}
	if l.Type == "control_cancel_request" {
		p.mu.Lock()
		cancel := p.asks[l.RequestID]
		p.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return true
	}
	if l.Type != "control_request" || l.Request.Subtype != "can_use_tool" || l.Request.ToolName == "" || l.RequestID == "" {
		return false
	}
	ask := chattransport.PermissionAsk{ID: l.Request.ToolUseID, ToolName: l.Request.ToolName, Input: l.Request.Input}
	if ask.ID == "" {
		ask.ID = "request:" + l.RequestID
	}
	ctx, cancel := context.WithCancel(p.ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.asks[l.RequestID] != nil {
		cancel()
		return true // the first one is still open and gets the answer
	}
	p.asks[l.RequestID] = cancel
	go p.answer(ctx, l.RequestID, ask)
	return true
}

// answer waits for the owner, for as long as the request is open.
func (p *claudePipe) answer(ctx context.Context, id string, ask chattransport.PermissionAsk) {
	decision, err := p.asker.Ask(ctx, ask)
	p.mu.Lock()
	open := ctx.Err() == nil
	p.asks[id]()
	delete(p.asks, id)
	p.mu.Unlock()
	if !open {
		return // taken back, or the process has ended
	}
	if err != nil {
		decision = chattransport.Decision{Message: "Marshal could not ask the owner: " + err.Error()}
	}
	line, err := json.Marshal(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": id, "response": chattransport.ClaudePermissionResult(ask.Input, decision),
	}})
	if err == nil {
		_, _ = p.Stdin().Write(append(line, '\n'))
	}
}
