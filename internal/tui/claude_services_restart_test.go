package tui

import (
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

// Each start of the Marshal's chat reads the setting again: what the owner
// switched on or off counts from the next start.
func TestClaudeServicesFollowTheSettingAtEachStart(t *testing.T) {
	_, root, _ := ruleProject(t, "trusted")
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"", "on", "off", "on"} {
		if value != "" {
			now, err := settingscatalog.ReadPreferences(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := settingscatalog.ApplyPreference(path, settingscatalog.ClaudeChatServicesKey, value, "owner", now.Revision); err != nil {
				t.Fatal(err)
			}
		}
		args, env, dir, err := prepareMarshalLaunchFor("claude", root, nil, "MARSHAL PROTOCOL\nrules", false, marshalChatPolicy{Rights: marshal.RightsReadOnly})
		if err != nil {
			t.Fatal(err)
		}
		dir.remove()
		if only, off := slices.Contains(args, "--strict-mcp-config"), slices.Contains(env, workerenv.NoClaudeServices); only == (value == "on") || off == (value == "on") {
			t.Errorf("after %q: only named servers %v, services off %v", value, only, off)
		}
	}
}
