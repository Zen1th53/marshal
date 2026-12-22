package opencodecli

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

const configContent = "OPENCODE_CONFIG_CONTENT="

// DenyRootCommands makes an OpenCode configuration refuse commands run as
// root. The other permissions stay: OpenCode adds these rules after the ones
// from the person's own files, and a later rule wins. A rule in config itself
// that lets such a command run ("sudo apt *": "allow") is turned into a deny,
// because it could sort after the general one.
func DenyRootCommands(config map[string]any) {
	var permission map[string]any
	switch v := config["permission"].(type) {
	case nil:
		permission = map[string]any{}
	case string:
		permission = map[string]any{"*": v}
	case map[string]any:
		permission = v
	default:
		return
	}
	var rules map[string]any
	switch v := permission["bash"].(type) {
	case nil:
		rules = map[string]any{}
	case string:
		rules = map[string]any{"*": v}
	case map[string]any:
		rules = v
	default:
		return
	}
	for pattern := range rules {
		// "sudo*" names the program too, "*" and "/usr/bin/*" name none.
		if marshal.RunsAsRoot(strings.NewReplacer("*", " ", "?", " ").Replace(pattern), nil) {
			rules[pattern] = "deny"
		}
	}
	for _, program := range marshal.RootCommandPrograms() {
		rules[program+" *"] = "deny"
	}
	permission["bash"] = rules
	config["permission"] = permission
}

// DenyRootCommandsEnv applies DenyRootCommands to the launch configuration in
// env, adding one when there is none.
func DenyRootCommandsEnv(env []string) ([]string, error) {
	config := map[string]any{}
	var out []string
	content := ""
	for _, entry := range env {
		if v, ok := strings.CutPrefix(entry, configContent); ok {
			content = v // the last one is the one a process reads
			continue
		}
		out = append(out, entry)
	}
	if strings.TrimSpace(content) != "" {
		if err := json.Unmarshal([]byte(content), &config); err != nil || config == nil {
			return nil, errors.New("OPENCODE_CONFIG_CONTENT is not a JSON object")
		}
	}
	DenyRootCommands(config)
	data, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	return append(out, configContent+string(data)), nil
}
