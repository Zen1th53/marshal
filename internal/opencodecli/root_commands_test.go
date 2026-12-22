package opencodecli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestDenyRootCommandsEnv(t *testing.T) {
	for name, tc := range map[string]struct{ content, bash, edit string }{
		"none":         {},
		"whole string": {content: `{"permission":"ask"}`},
		"bash string":  {content: `{"permission":{"bash":"ask","edit":"deny"}}`, bash: "ask", edit: "deny"},
		"own rules":    {content: `{"model":"m","permission":{"bash":{"*":"allow","git push *":"ask","sudo *":"allow","sudo apt *":"allow","sudo*":"allow","/usr/bin/*":"allow"}}}`, bash: "allow"},
	} {
		env := []string{"A=1"}
		if tc.content != "" {
			env = append(env, configContent+tc.content)
		}
		got, err := DenyRootCommandsEnv(env)
		if err != nil || len(got) != 2 || got[0] != "A=1" {
			t.Fatalf("%s: %q, %v", name, got, err)
		}
		var config struct {
			Model      string
			Permission map[string]any
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(got[1], configContent)), &config); err != nil {
			t.Fatal(err)
		}
		bash := config.Permission["bash"].(map[string]any)
		for _, program := range marshal.RootCommandPrograms() {
			if bash[program+" *"] != "deny" {
				t.Errorf("%s: %s is %v", name, program, bash[program+" *"])
			}
		}
		if own, _ := bash["*"].(string); own != tc.bash {
			t.Errorf("%s: bash * = %q", name, own)
		}
		if edit, _ := config.Permission["edit"].(string); edit != tc.edit {
			t.Errorf("%s: edit = %q", name, edit)
		}
		if name == "whole string" && config.Permission["*"] != "ask" {
			t.Errorf("the whole-tool action was lost: %v", config.Permission)
		}
		if name == "own rules" && (config.Model != "m" || bash["git push *"] != "ask" || bash["sudo apt *"] != "deny" || bash["sudo*"] != "deny" || bash["/usr/bin/*"] != "allow") {
			t.Errorf("own rules: %v", config)
		}
	}
	if _, err := DenyRootCommandsEnv([]string{configContent + "[1]"}); err == nil {
		t.Error("a configuration that is not an object was accepted")
	}
}
