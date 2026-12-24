package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/codexconfig"
)

// A conversation of the owner with Codex over the ACP adapter. The adapter takes
// no launch options. What a command line says with them goes into the
// adapter's environment: the settings as one object, and the mode in which the
// owner approves.

// codexMarshalOverACP is for the Marshal's own conversation that must not change
// the project, in the default edition. Marshal's own connection reads the whole
// sandbox in Codex's reply; the adapter passes on only the name of the mode. So
// every detail has to be in the launch, see codexKeepsToPlans, and the mode has to
// be confirmed. TestMarshalOnRealCodexCannotChangeTheProject shows that the real
// Codex then refuses the writes.
const codexMarshalOverACP = true

// codexManualOverACP is for the Marshal in Manual mode, which works under the
// owner's own Codex configuration. Where that asks nobody or has no sandbox, see
// codexHeldTighter.
const codexManualOverACP = true

func init() {
	registerHostBridge("codex", hostBridge{convert: codexOverACP, anyVersion: func(err error) bool { return errors.Is(err, acp.ErrNotOwnersMode) }})
}

// codexAdapterVars are the variables that the adapter reads. One of the owner's
// environment could choose another mode, account or program.
var codexAdapterVars = []string{"CODEX_CONFIG", "INITIAL_AGENT_MODE", "MODEL_PROVIDER", "DEFAULT_AUTH_REQUEST", "CODEX_ACP_EXTERNAL_SANDBOX", "CODEX_PATH"}

// codexOverACP is the converter of the bridge.
func codexOverACP(l HostLaunch) (bridgedLaunch, error) {
	cell, ok := hostCells[hostCellKey{hostEdition(), l.Role, "codex"}]
	switch {
	case ok && l.Role == HostRoleSession:
	case !ok || l.Role != HostRoleMarshal:
		return bridgedLaunch{}, notCarried("a conversation other than the owner's own")
	case hostEdition() == hostEditionGoverned:
		// The adapter does not know a permission profile that only the launch names.
		return bridgedLaunch{}, notCarried("the Marshal's permission profile")
	}
	if l.Model != "" {
		l.Args = append([]string{"--model", l.Model}, l.Args...)
	}
	// The adapter takes the folders with the session. The rest is made as for
	// Marshal's own connection, so that both have the same sandbox.
	folders, note := l.Folders, l.note
	l.Folders, l.note = nil, nil
	if err := cell.addSettings(&l); err != nil {
		return bridgedLaunch{}, err
	}
	if err := cell.prepare(&l); err != nil {
		return bridgedLaunch{}, err
	}
	l.Folders, l.note = folders, note
	if l.confined() && (cell.confined == nil || !cell.confined(l)) {
		return bridgedLaunch{}, notCarried("a launch without the settings that keep the Marshal from changing the project")
	}
	own, err := readCodexOwn(&l)
	if err != nil {
		return bridgedLaunch{}, notCarried("a Codex configuration that Marshal cannot read")
	}
	// Codex makes its usual folder itself, but does not start without one that
	// CODEX_HOME names. That would look like a fault of the adapter.
	if home := providerspec.EnvSlice(l.Env)("CODEX_HOME"); home != "" {
		if info, err := os.Stat(home); err != nil || !info.IsDir() {
			return bridgedLaunch{}, notCarried("a CODEX_HOME that does not exist")
		}
	}
	config, err := codexSettings(l.Args)
	if err != nil {
		return bridgedLaunch{}, err
	}
	if hostEdition() == hostEditionGoverned {
		if err := codexOwnSandbox(l, own, config); err != nil {
			return bridgedLaunch{}, err
		}
	}
	for _, key := range []string{"default_permissions", "permissions", "profile"} {
		if _, set := config[key]; set {
			return bridgedLaunch{}, notCarried("the Codex setting " + key)
		}
	}
	var notices []string
	if hostEdition() != hostEditionGoverned && !l.confined() {
		if own.profile != "" {
			return bridgedLaunch{}, notCarried("the permission profile in your Codex configuration")
		}
		notices = codexHeldTighter(config)
	}
	if _, set := config["approval_policy"]; !set {
		return bridgedLaunch{}, notCarried("a Codex configuration without approval_policy")
	}
	if approval := config["approval_policy"]; approval != "on-request" {
		return bridgedLaunch{}, notCarried("the Codex setting approval_policy=" + codexSettingText(approval))
	}
	config["approvals_reviewer"] = "user"
	if _, set := config["sandbox_mode"]; !set {
		return bridgedLaunch{}, notCarried("a Codex configuration without sandbox_mode")
	}
	mode, _ := config["sandbox_mode"].(string)
	if mode != acp.CodexReadOnly && mode != acp.CodexWorkspaceWrite {
		return bridgedLaunch{}, notCarried("the Codex setting sandbox_mode=" + codexSettingText(config["sandbox_mode"]))
	}
	if l.confined() && (mode != acp.CodexWorkspaceWrite || !codexKeepsToPlans(l.root, config["sandbox_workspace_write"])) {
		return bridgedLaunch{}, notCarried("a Marshal without its own sandbox")
	}
	if err := codexNamesTrust(l, config); err != nil {
		return bridgedLaunch{}, err
	}

	made := bridgedLaunch{Notices: notices}
	for _, c := range []struct {
		key    string
		option chattransport.Option
	}{{"model", chattransport.OptionModel}, {"model_reasoning_effort", chattransport.OptionLevel}} {
		value, set := config[c.key]
		if !set {
			continue
		}
		// As a choice, one that the account does not have costs a line and not
		// the connection.
		name, text := value.(string)
		if !text || name == "" {
			return bridgedLaunch{}, notCarried("the Codex setting " + c.key + "=" + codexSettingText(value))
		}
		made.Choices = append(made.Choices, chattransport.Choice{Option: c.option, Value: name})
		delete(config, c.key)
	}
	settings, err := json.Marshal(config)
	if err != nil {
		return bridgedLaunch{}, notCarried("a number among the Codex settings")
	}
	made.Env = slices.DeleteFunc(slices.Clone(l.Env), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return slices.Contains(codexAdapterVars, name)
	})
	made.Env = append(made.Env, "CODEX_CONFIG="+string(settings), "INITIAL_AGENT_MODE="+mode)
	if l.Tools != nil {
		for _, name := range l.Tools.Names {
			made.OwnTools = append(made.OwnTools, acp.CodexToolName(l.server, name))
		}
	}
	made.Open = func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		if l.Role == HostRoleSession { // the Marshal's launch has the rule already
			o.Runner = codexHeldRunner(l, o.Runner)
		}
		return acp.NewCodex(acp.CodexOptions{Version: buildversion.Version, Mode: mode, Instructions: l.Instructions, MCPServers: l.servers(), Folders: l.Folders}, o)
	}
	return made, nil
}

// codexHeldTighter changes the settings under which nobody is asked, or nothing
// holds Codex: the adapter knows no mode for them that leaves approvals to the
// owner. The owner reads what is different. Every other value stays, and is
// refused when the adapter cannot take it.
func codexHeldTighter(config map[string]any) (notices []string) {
	switch approval := config["approval_policy"]; approval {
	case nil:
		config["approval_policy"] = "on-request"
	case "never", "on-failure":
		config["approval_policy"] = "on-request"
		notices = append(notices, "Codex asks you here before it does more than its sandbox allows. Your setting approval_policy="+codexSettingText(approval)+" does not exist over the ACP adapter.")
	}
	switch mode := config["sandbox_mode"]; mode {
	case nil:
		config["sandbox_mode"] = acp.CodexWorkspaceWrite
	case "danger-full-access":
		config["sandbox_mode"] = acp.CodexWorkspaceWrite
		notices = append(notices, "Codex works in its workspace-write sandbox here and asks you for anything more. Your setting sandbox_mode="+codexSettingText(mode)+" does not exist over the ACP adapter.")
	}
	return notices
}

// codexKeepsToPlans reports that these details of the sandbox, as the adapter
// gets them, leave nothing to write but the planning folders. Codex's own reply
// does not come through the adapter, so each detail has to be there.
func codexKeepsToPlans(root string, details any) bool {
	given, _ := details.(map[string]any)
	roots, ok := given["writable_roots"].([]any)
	if !ok || len(given) != 4 || given["network_access"] != false || given["exclude_slash_tmp"] != true || given["exclude_tmpdir_env_var"] != true {
		return false
	}
	return !slices.ContainsFunc(roots, func(folder any) bool {
		path, _ := folder.(string)
		return !filepath.IsAbs(path) || !planningPath(root, path)
	})
}

// codexHeldRunner keeps Marshal's rule against commands as root in the folder
// while the adapter runs, as openOwnCodex does for Codex itself.
func codexHeldRunner(l HostLaunch, runner chattransport.Runner) chattransport.Runner {
	return heldRunner{Runner: hostRunner(runner), hold: func(context.Context) (func(), []string, error) {
		if CodexRootRule == nil {
			return func() {}, nil, nil
		}
		remove, note := CodexRootRule(l.dir, l.Args, HostTrustsCodexProject())
		if note != "" && l.note != nil {
			l.note(note)
		}
		return remove, nil, nil
	}}
}

func codexSettingText(value any) string {
	return chattransport.OneLine(codexconfig.Format(value), 80)
}

var codexBareWord = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)

// codexSettings turns the options of a launch into one object. A later option
// replaces the value of an earlier one, as in Codex.
func codexSettings(args []string) (map[string]any, error) {
	config := map[string]any{}
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		key := map[string]string{"-c": "", "--config": "", "-m": "model", "--model": "model", "-s": "sandbox_mode", "--sandbox": "sandbox_mode",
			"-a": "approval_policy", "--ask-for-approval": "approval_policy", "--enable": "features", "--disable": "features"}
		at, known := key[name]
		if !known {
			return nil, notCarried("the option " + chattransport.OneLine(name, 80))
		}
		if !inline {
			if i++; i == len(args) {
				return nil, notCarried("the option " + name + " without a value")
			}
			value = args[i]
		}
		var setting any = value
		switch at {
		case "features":
			at, setting = "features."+value, name == "--enable"
		case "":
			var given bool
			if at, value, given = strings.Cut(value, "="); !given {
				return nil, notCarried("a Codex setting without a value")
			}
			at, value = strings.TrimSpace(at), strings.TrimSpace(value)
			parsed, err := codexconfig.Parse("value = " + value)
			switch {
			case err == nil && len(parsed) == 1:
				setting = parsed["value"]
			case codexBareWord.MatchString(value) || at == "developer_instructions":
				setting = value // Codex takes what is no value as text
			default:
				return nil, notCarried("the Codex setting " + chattransport.OneLine(at, 80))
			}
		}
		if err := codexPut(config, at, setting); err != nil {
			return nil, err
		}
	}
	return config, nil
}

func codexPut(config map[string]any, key string, value any) error {
	refuse := notCarried("the Codex setting " + chattransport.OneLine(key, 80))
	value, ok := codexJSON(value)
	if !ok || strings.ContainsAny(key, `"'`) {
		return refuse
	}
	path := strings.Split(key, ".")
	for _, name := range path[:len(path)-1] {
		if name == "" {
			return refuse
		}
		table, ok := config[name].(map[string]any)
		if !ok {
			if _, other := config[name]; other {
				return refuse
			}
			table = map[string]any{}
			config[name] = table
		}
		config = table
	}
	last := path[len(path)-1]
	if last == "" {
		return refuse
	}
	config[last] = value
	return nil
}

// codexJSON makes a value of a configuration one of JSON. A date has none.
func codexJSON(value any) (any, bool) {
	switch v := value.(type) {
	case codexconfig.Bare:
		return json.Number(v), json.Valid([]byte(v))
	case []any:
		list := make([]any, len(v))
		for i := range v {
			var ok bool
			if list[i], ok = codexJSON(v[i]); !ok {
				return nil, false
			}
		}
		return list, true
	case map[string]any:
		table := make(map[string]any, len(v))
		for name := range v {
			var ok bool
			if table[name], ok = codexJSON(v[name]); !ok {
				return nil, false
			}
		}
		return table, true
	}
	return value, true
}

// codexOwnSandbox is for the governed edition, where the owner's configuration
// decides. The adapter always sets a mode, so that configuration has to name the
// whole of it; what it leaves to Codex, the adapter would decide.
func codexOwnSandbox(l HostLaunch, own codexOwn, config map[string]any) error {
	if own.profile != "" {
		return notCarried("the permission profile in your Codex configuration")
	}
	decided, err := codexDecidedTrust(&l, config)
	if err != nil {
		return err
	}
	if level, top := codexTrustOf(l.dir, decided); level == "trusted" {
		for at := l.dir; ; at = filepath.Dir(at) {
			if _, err := os.Lstat(filepath.Join(at, ".codex", "config.toml")); !errors.Is(err, os.ErrNotExist) {
				return notCarried("this project's own Codex configuration")
			}
			if at == top || at == filepath.Dir(at) {
				break
			}
		}
	}
	put := func(key string, value any) {
		if _, set := config[key]; !set {
			config[key] = value
		}
	}
	if own.mode != "" {
		put("sandbox_mode", own.mode)
	}
	if own.approval != "" {
		approval, err := codexconfig.Parse("value = " + own.approval)
		if err != nil {
			return notCarried("the approval policy in your Codex configuration")
		}
		if value, ok := codexJSON(approval["value"]); ok {
			put("approval_policy", value)
		}
	}
	roots := []any{}
	for _, folder := range own.roots {
		roots = append(roots, folder)
	}
	details := map[string]any{"network_access": own.network, "writable_roots": roots, "exclude_tmpdir_env_var": own.noTmpdir, "exclude_slash_tmp": own.noSlashTmp}
	if given, ok := config["sandbox_workspace_write"].(map[string]any); ok {
		maps.Copy(details, given)
	}
	config["sandbox_workspace_write"] = details
	return nil
}

// codexNamesTrust names the trust in the folder of the conversation and in each
// one more. The adapter trusts by itself a folder about which nothing is
// recorded, and its .codex folder would then be read without the owner's word.
func codexNamesTrust(l HostLaunch, config map[string]any) error {
	decided, err := codexDecidedTrust(&l, config)
	if err != nil {
		return err
	}
	projects, _ := config["projects"].(map[string]any)
	if projects = maps.Clone(projects); projects == nil {
		projects = map[string]any{}
	}
	for _, folder := range append([]string{l.dir}, l.Folders...) {
		level, _ := codexTrustOf(folder, decided)
		if level == "" {
			level = "untrusted"
		}
		for _, name := range codexSpellings(folder) {
			if _, set := projects[name]; !set {
				projects[name] = map[string]any{"trust_level": level}
			}
		}
	}
	config["projects"] = projects
	return nil
}

// codexDecidedTrust are the recorded decisions about folders: those of the
// configuration files, and over them those of the launch.
func codexDecidedTrust(l *HostLaunch, config map[string]any) (map[string]string, error) {
	home, err := providerspec.Must("codex").StateDirIn(providerspec.EnvSlice(l.Env), l.dir)
	if err != nil {
		return nil, notCarried("an unknown Codex folder")
	}
	decided := map[string]string{}
	add := func(config map[string]any) {
		projects, _ := config["projects"].(map[string]any)
		for folder, p := range projects {
			project, _ := p.(map[string]any)
			if level, _ := project["trust_level"].(string); level != "" {
				decided[folder] = level
			}
		}
	}
	for _, file := range []string{codexSystemConfig, filepath.Join(home, "config.toml")} {
		text, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var of map[string]any
		if err == nil {
			of, err = codexconfig.Parse(string(text))
		}
		if err != nil {
			return nil, notCarried("a Codex configuration that Marshal cannot read")
		}
		add(of)
	}
	add(config)
	return decided, nil
}

// codexTrustOf finds the decision that holds for a folder as Codex does: the one
// about the folder, about the top of its repository, or about the repository that
// a worktree belongs to. top is the top of the repository, or the folder.
func codexTrustOf(folder string, decided map[string]string) (level, top string) {
	top = folder
	places := []string{folder}
	for at := folder; ; at = filepath.Dir(at) {
		git := filepath.Join(at, ".git")
		info, err := os.Lstat(git)
		if err == nil {
			top = at
			places = append(places, at)
			if text, err := os.ReadFile(git); err == nil && info.Mode().IsRegular() {
				dir, linked := strings.CutPrefix(strings.TrimSpace(string(text)), "gitdir:")
				if dir = strings.TrimSpace(dir); !filepath.IsAbs(dir) {
					dir = filepath.Join(at, dir)
				}
				if worktrees := filepath.Dir(dir); linked && filepath.Base(worktrees) == "worktrees" && filepath.Base(filepath.Dir(worktrees)) == ".git" {
					places = append(places, filepath.Dir(filepath.Dir(worktrees)))
				}
			}
			break
		}
		if at == filepath.Dir(at) {
			break
		}
	}
	for _, place := range places {
		for _, name := range codexSpellings(place) {
			if level := decided[name]; level != "" {
				return level, top
			}
		}
	}
	return "", top
}

// codexSpellings are the folder as it was named and without links.
func codexSpellings(folder string) []string {
	if real, err := filepath.EvalSymlinks(folder); err == nil && real != folder {
		return []string{folder, real}
	}
	return []string{folder}
}
