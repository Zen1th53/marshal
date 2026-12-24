package settingscatalog

// Claude Code and Codex are reached over an ACP adapter. For each the owner
// decides which versions of it Marshal takes, and in the governed edition also
// whether it is used at all.
const (
	ClaudeAdapterKey        = "claude-adapter"
	CodexAdapterKey         = "codex-adapter"
	ClaudeAdapterUpdatesKey = "claude-adapter-updates"
	CodexAdapterUpdatesKey  = "codex-adapter-updates"

	// AdapterUpdatesRegistry follows the ACP registry.
	AdapterUpdatesRegistry = "registry"
	// AdapterUpdatesTested stays on the version tested with this Marshal.
	AdapterUpdatesTested = "tested"

	// AdapterApplies says when a change of these settings takes effect.
	AdapterApplies = "when a conversation next starts"

	// Used while the owner has not chosen.
	claudeAdapterDefault = "on"
	codexAdapterDefault  = "on"
)

type adapterSetting struct {
	provider, name string
	updates        bool
}

var adapterSettings = map[string]adapterSetting{
	ClaudeAdapterKey:        {provider: "claude", name: "Claude Code"},
	CodexAdapterKey:         {provider: "codex", name: "Codex"},
	ClaudeAdapterUpdatesKey: {provider: "claude", name: "Claude Code", updates: true},
	CodexAdapterUpdatesKey:  {provider: "codex", name: "Codex", updates: true},
}

// AdapterKeys are these settings in the order in which they are shown.
func AdapterKeys() []string {
	if AdapterRequired {
		return []string{ClaudeAdapterUpdatesKey, CodexAdapterUpdatesKey}
	}
	return []string{ClaudeAdapterKey, ClaudeAdapterUpdatesKey, CodexAdapterKey, CodexAdapterUpdatesKey}
}

// adapterSwitchGone reports whether key turned an adapter off in earlier versions
// and does nothing in this edition. A saved value is kept and ignored.
func adapterSwitchGone(key string) bool {
	return AdapterRequired && (key == ClaudeAdapterKey || key == CodexAdapterKey)
}

// AdapterValues are the choices of one of these settings, nil for another key.
func AdapterValues(key string) []string {
	s, ok := adapterSettings[key]
	switch {
	case !ok || adapterSwitchGone(key):
		return nil
	case s.updates:
		return []string{AdapterUpdatesRegistry, AdapterUpdatesTested}
	}
	return []string{"on", "off"}
}

func adapterHelp(key string) string {
	s := adapterSettings[key]
	if s.updates {
		return "registry: Marshal follows the ACP registry and installs a newer " + s.name + " adapter beside the old one. " +
			"tested: it stays on the version tested with this Marshal."
	}
	return "on: your own " + s.name + " conversations run over its ACP adapter, which Marshal downloads into its own folder. " +
		"When the adapter cannot start, Marshal uses its own connection and says why. " +
		"off: they always use Marshal's own connection."
}

// AdapterWanted reports whether conversations of a provider may use its ACP
// adapter. A saved choice that cannot be read counts as off, so a damaged file
// never undoes it. Where the adapter is required there is no choice.
func AdapterWanted(provider string) bool {
	if AdapterRequired {
		return provider == "claude" || provider == "codex"
	}
	return adapterPreference(provider, false) == "on"
}

// AdapterFollowsRegistry reports whether newer adapter versions are taken. A
// saved choice that cannot be read counts as no.
func AdapterFollowsRegistry(provider string) bool {
	return adapterPreference(provider, true) == AdapterUpdatesRegistry
}

func adapterPreference(provider string, updates bool) string {
	for key, s := range adapterSettings {
		if s.provider != provider || s.updates != updates {
			continue
		}
		path, err := PreferencesPath()
		if err != nil {
			return ""
		}
		p, err := ReadPreferences(path)
		if err != nil {
			return ""
		}
		return Preference(p, key)
	}
	return ""
}
