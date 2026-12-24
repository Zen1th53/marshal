package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

// claudeOverACPByDefault says whether conversations with Claude Code use the ACP
// adapter while the owner of the machine has not chosen in Settings.
const claudeOverACPByDefault = true

// claudeMarshalOverACP is for the Marshal's own conversation that must not change
// the project, in the default edition. The adapter confirms the mode but not the
// list of tools. TestMarshalOnRealClaudeCannotChangeTheProject shows that the
// real Claude Code, started by the adapter, has no shell and refuses the writes.
const claudeMarshalOverACP = true

// claudeManualOverACP is for the Marshal in Manual mode, where Claude Code's own
// permission modes hold.
const claudeManualOverACP = true

// SwitchClaudeOverACP gives Claude Code its place among the adapters, together
// with the switch for it. chosen reads the saved choice; set is false while
// nobody has chosen. It is asked at each start of a process. What this returns
// goes to SetACPAdapters, once at program start: before that no conversation
// with Claude Code uses the adapter.
func SwitchClaudeOverACP(a ACPAdapters, chosen func() (on, set bool)) ACPAdapters {
	registerHostBridge("claude", hostBridge{convert: claudeOverACP, anyVersion: claudeRefusesAnyVersion})
	return claudeACPSwitch{a, chosen}
}

type claudeACPSwitch struct {
	ACPAdapters
	chosen func() (on, set bool)
}

func (s claudeACPSwitch) Wanted(provider string) bool {
	if provider != "claude" {
		return s.ACPAdapters.Wanted(provider)
	}
	on, set := s.chosen()
	if !set {
		on = claudeOverACPByDefault
	}
	return on && s.ACPAdapters.Wanted(provider)
}

// claudeRefusesAnyVersion: Claude Code itself says no, to a model or mode or to
// a session that it does not have. The version of the adapter is not the cause.
func claudeRefusesAnyVersion(err error) bool {
	return errors.Is(err, chattransport.ErrNotOffered) || errors.Is(err, acp.ErrSessionGone)
}

// claudeOverACP turns a launch of the Claude Code command line into one for the
// adapter. An option it does not know keeps the conversation on Marshal's own
// connection, so that none is lost without a word.
func claudeOverACP(l HostLaunch) (bridgedLaunch, error) {
	switch {
	case l.Role == HostRoleSession, l.Role == HostRoleMarshal && l.Free:
	case l.Role != HostRoleMarshal:
		return bridgedLaunch{}, fmt.Errorf("a %s on Claude Code does not use the ACP adapter", l.Role)
	case !claudeArgsConfined(l):
		return bridgedLaunch{}, errors.New("the Marshal's launch lacks the settings that keep it from changing the project")
	}
	if l.Binary == "" {
		// Without its name the adapter would use a Claude Code of its own.
		return bridgedLaunch{}, errors.New("the installed Claude Code was not found")
	}
	if len(l.Settings) > 0 {
		return bridgedLaunch{}, notCarried("the launch setting " + chattransport.OneLine(l.Settings[0], 80))
	}
	o := acp.ClaudeOptions{Version: buildversion.Version, Model: l.Model, Instructions: l.Instructions, MCPServers: l.servers(),
		Folders: slices.Clone(l.Folders), Deny: slices.Concat(marshal.ClaudeRootDenyRules(), marshal.ClaudeOperatorDenyRules())}
	args := l.Args
	if l.Role == HostRoleMarshal {
		var err error
		if args, err = claudeMarshalArgsOverACP(&o, args); err != nil {
			return bridgedLaunch{}, err
		}
	}
	if err := claudeArgsOverACP(&o, args); err != nil {
		return bridgedLaunch{}, err
	}
	if o.Model == "" {
		// Claude Code's own default can be Fable, which only the owner names.
		o.Model = roleDefaultModel(string(HostRoleSession), "claude", providers.Catalog{})
	}
	made := bridgedLaunch{Env: claudeEnvOverACP(l), Open: func(d chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		return acp.NewClaude(o, d)
	}}
	if o.Level != "" {
		made.Choices = []chattransport.Choice{{Option: chattransport.OptionLevel, Value: o.Level}}
	}
	if l.Tools != nil {
		for _, tool := range l.Tools.Names {
			made.OwnTools = append(made.OwnTools, acp.ClaudeToolName(l.server, tool))
		}
	}
	return made, nil
}

// claudeMarshalArgsOverACP takes from the Marshal's launch what only that has:
// its tools, its settings and the server of its own tools. It returns the rest.
func claudeMarshalArgsOverACP(o *acp.ClaudeOptions, args []string) (rest []string, err error) {
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		if name == "--restricted" && !joined {
			o.Restricted = true
			continue
		}
		if !slices.Contains([]string{"--tools", "--allowedTools", "--settings", "--mcp-config", "--permission-mode"}, name) {
			rest = append(rest, args[i])
			if !joined && name != "--strict-mcp-config" && strings.HasPrefix(name, "--") && i+1 < len(args) {
				i++
				rest = append(rest, args[i])
			}
			continue
		}
		if !joined {
			if i++; i == len(args) {
				return nil, fmt.Errorf("the launch option %s has no value", name)
			}
			value = args[i]
		}
		switch name {
		case "--tools":
			if value == "default" {
				return nil, notCarried("the tool list default")
			}
			o.Tools = claudeToolNames(value)
		case "--allowedTools":
			if strings.ContainsAny(value, "( ") {
				return nil, notCarried("the allowed tool " + chattransport.OneLine(value, 80))
			}
			o.Allowed = append(o.Allowed, claudeToolNames(value)...)
		case "--settings":
			if o.Settings, err = claudeSettingsWith(value, o.Deny); err != nil {
				return nil, err
			}
		case "--mcp-config":
			if o.Servers, err = claudeServersIn(value); err != nil {
				return nil, err
			}
		case "--permission-mode":
			if value == "dontAsk" {
				// The adapter does not have this mode. In the one that asks, the
				// rules of the confined Marshal answer each question at once.
				value = "default"
			}
			rest = append(rest, name, value)
		}
	}
	return rest, nil
}

func claudeToolNames(list string) []string {
	names := []string{} // not nil: an empty list is no tool at all
	for _, name := range strings.Split(list, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// claudeSettingsWith returns the settings of a launch with every rule of deny
// in them.
func claudeSettingsWith(given string, deny []string) (json.RawMessage, error) {
	var settings map[string]any
	if err := json.Unmarshal([]byte(given), &settings); err != nil || settings == nil {
		return nil, notCarried("a settings file")
	}
	permissions, ok := settings["permissions"].(map[string]any)
	if settings["permissions"] == nil {
		permissions, ok = map[string]any{}, true
	}
	rules, listed := permissions["deny"].([]any)
	if !ok || permissions["deny"] != nil && !listed {
		return nil, notCarried("the permission rules of the launch")
	}
	for _, rule := range deny {
		if !slices.Contains(rules, any(rule)) {
			rules = append(rules, rule)
		}
	}
	permissions["deny"], settings["permissions"] = rules, permissions
	return json.Marshal(settings)
}

// claudeServersIn reads the servers of a --mcp-config file.
func claudeServersIn(path string) (map[string]json.RawMessage, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("Marshal's own tools could not be read for the ACP adapter: %w", err)
	}
	var config struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &config); err != nil || len(config.Servers) == 0 {
		return nil, errors.New("the launch names no server of Marshal's own tools")
	}
	return config.Servers, nil
}

func claudeArgsOverACP(o *acp.ClaudeOptions, args []string) error {
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		if name == "--strict-mcp-config" && !joined {
			o.OnlyMCPServers = true
			continue
		}
		var set func(string) error
		switch name {
		case "--model":
			set = func(v string) error { o.Model = v; return nil }
		case "--effort":
			set = func(v string) error { o.Level = v; return nil }
		case "--add-dir":
			set = func(v string) error { o.Folders = append(o.Folders, v); return nil }
		case "--append-system-prompt":
			set = func(v string) error {
				o.Instructions = strings.TrimSpace(o.Instructions + "\n\n" + v)
				return nil
			}
		case "--permission-mode":
			set = func(v string) error {
				mode, ok := map[string]string{"default": "default", "manual": "default", "plan": "plan", "acceptEdits": "acceptEdits"}[v]
				if !ok {
					return notCarried("the permission mode " + chattransport.OneLine(v, 40))
				}
				o.Mode = mode
				return nil
			}
		default:
			if !strings.HasPrefix(name, "-") || name == "--" {
				return notCarried("a message in the launch options")
			}
			return notCarried("the option " + chattransport.OneLine(name, 80))
		}
		if !joined {
			if i++; i == len(args) {
				return fmt.Errorf("the launch option %s has no value", name)
			}
			value = args[i]
		}
		if err := set(value); err != nil {
			return err
		}
	}
	return nil
}

// claudeEnvOverACP is the environment of the launch with what the adapter reads
// from it: the owner's own Claude Code, no services of the claude.ai account,
// and the readable thinking that Marshal's own connection asks for too. The
// sign-in is Claude Code's own; nothing here reads or names it.
func claudeEnvOverACP(l HostLaunch) []string {
	const program, thinking = "CLAUDE_CODE_EXECUTABLE", "CLAUDE_CODE_THINKING_DISPLAY"
	services, _, _ := strings.Cut(workerenv.NoClaudeServices, "=")
	chosen := false
	env := slices.DeleteFunc(slices.Clone(l.Env), func(entry string) bool {
		name, value, _ := strings.Cut(entry, "=")
		chosen = chosen || name == thinking && value != ""
		return name == program || name == services
	})
	env = append(env, program+"="+l.Binary, workerenv.NoClaudeServices)
	if !chosen && chattransport.ClaudeShowsThinking(chattransport.Session{Dir: l.dir, Args: l.Args, Env: l.Env}) {
		env = append(env, thinking+"=summarized")
	}
	return env
}
