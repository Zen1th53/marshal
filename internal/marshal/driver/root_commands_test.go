package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Every worker launch of either edition denies commands run as root, also
// when the owner's own provider settings allow them.
func TestWorkersNeverRunAsRoot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path, err := marshal.AgySettingsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"permissions":{"allow":["command(sudo)","command(mytool)"],"ask":["command(ssh)"],"deny":["command(curl)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, manual := range []bool{true, false} {
		req := Request{Manual: manual, Worktree: "/w", Brief: "do it", Task: marshal.Task{Checks: []marshal.Check{{Command: "go test ./..."}}}}
		for provider, tc := range map[string]struct {
			args []string
			deny []string
		}{
			"claude": {Claude("claude").Args(req), []string{"Bash(sudo:*)", "Bash(doas:*)", "Bash(/usr/bin/sudo:*)"}},
			"agy":    {Agy("agy").Args(req), []string{"command(sudo)", "command(doas)", "command(/usr/bin/sudo)", "command(curl)"}},
		} {
			i := slices.Index(tc.args, "--settings")
			if i < 0 {
				t.Fatalf("%s: no settings: %q", provider, tc.args)
			}
			var settings sessionSettings
			if err := json.Unmarshal([]byte(tc.args[i+1]), &settings); err != nil {
				t.Fatal(err)
			}
			rules := settings.Permissions
			for _, want := range tc.deny {
				if !slices.Contains(rules.Deny, want) {
					t.Errorf("%s manual=%t: deny lacks %s: %q", provider, manual, want, rules.Deny)
				}
			}
			if provider == "agy" && !slices.Contains(rules.Allow, "command(mytool)") {
				t.Errorf("agy lost the owner's allow rule: %q", rules.Allow)
			}
			if provider == "agy" && !marshal.ManualSafeguardsOptional && !slices.Contains(rules.Ask, "command(ssh)") {
				t.Errorf("governed agy lost the owner's ask rule: %q", rules.Ask)
			}
		}
	}
}
