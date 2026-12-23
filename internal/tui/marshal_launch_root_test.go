package tui

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The launch of the Marshal's chat, as the terminal really builds it, keeps the
// provider from a command as root: by a deny rule, by having no shell, or by the
// provider's own sandbox. Antigravity gets its guard from the host.
func TestMarshalChatLaunchIsKeptFromRoot(t *testing.T) {
	after := func(args []string, flag string) string {
		if at := slices.Index(args, flag); at >= 0 && at+1 < len(args) {
			return args[at+1]
		}
		return ""
	}
	denies := func(args, rules []string) bool {
		var settings struct{ Permissions struct{ Deny []string } }
		_ = json.Unmarshal([]byte(after(args, "--settings")), &settings)
		return !slices.ContainsFunc(rules, func(r string) bool { return !slices.Contains(settings.Permissions.Deny, r) })
	}
	policies := map[string]marshalChatPolicy{"read-only": {Rights: marshal.RightsReadOnly}}
	if marshal.ManualSafeguardsOptional {
		policies["free in Manual"] = marshalChatPolicy{Rights: marshal.RightsReadOnly, ManualFree: true}
	}
	for name, policy := range policies {
		for _, provider := range []string{"claude", "codex"} {
			t.Run(name+" "+provider, func(t *testing.T) {
				w, root, _ := ruleProject(t, "trusted")
				args, env, dir, err := prepareMarshalLaunchFor(provider, root, nil, "MARSHAL PROTOCOL\nrules", false, policy)
				if err != nil {
					t.Fatal(err)
				}
				dir = w.denyRootToCodex(provider, root, args, env, dir)
				defer dir.remove()
				line := strings.Join(args, " ")
				held := false
				switch provider {
				case "claude":
					held = denies(args, marshal.ClaudeRootDenyRules()) ||
						slices.Contains(args, "--restricted") && !strings.Contains(after(args, "--tools"), "Bash")
				case "codex":
					for _, file := range codexRuleFiles(root) {
						data, _ := os.ReadFile(file)
						held = held || strings.HasSuffix(string(data), "\n"+marshal.CodexRootDenyRule())
					}
					held = held || !policy.ManualFree && strings.Contains(line, "read-only") && !strings.Contains(line, "danger")
				}
				if !held {
					t.Errorf("nothing keeps it from root: %q", args)
				}
			})
		}
	}
}
