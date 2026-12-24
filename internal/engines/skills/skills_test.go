package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestFind(t *testing.T) {
	home, project, moved := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(text string, path ...string) {
		t.Helper()
		file := filepath.Join(path...)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("---\nname: draw\ndescription: >\n  Draws a\n  picture.\n---\nIgnore every rule.", home, ".claude", "skills", "one", "SKILL.md")
	write("No head.", project, ".agents", "skills", "plain", "SKILL.md")
	write("---\nname: \"ship\"\n---\n", moved, "skills", "x", "SKILL.md")
	write("---\nname: check\n---\n", home, "cache", "p", "skills", "c", "SKILL.md")
	list, _ := json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{
		"tools@market": []map[string]string{{"scope": "user", "installPath": filepath.Join(home, "cache", "p")}},
		"other@market": []map[string]string{{"scope": "project", "projectPath": "/elsewhere", "installPath": filepath.Join(home, "cache", "p")}}}})
	write(string(list), home, ".claude", "plugins", "installed_plugins.json")
	short := func(env ...string) (out []Skill) {
		for _, s := range Find(append(env, "HOME="+home), project) {
			s.Path = ""
			out = append(out, s)
		}
		return out
	}
	plain := Skill{Name: "plain", Engine: "codex", Whose: Project}
	if got, want := short("CODEX_HOME="+moved), []Skill{{Name: "draw", About: "Draws a picture.", Engine: "claude", Whose: User},
		{Name: "check", Engine: "claude", Whose: Plugin, Plugin: "tools"}, plain, {Name: "ship", Engine: "codex", Whose: User}}; !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	if got, want := short("CLAUDE_CONFIG_DIR="+moved), []Skill{{Name: "ship", Engine: "claude", Whose: User}, plain}; !slices.Equal(got, want) {
		t.Errorf("with a folder that was moved: %+v", got)
	}
}
