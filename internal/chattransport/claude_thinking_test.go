package chattransport

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestClaudeThinkingArgs(t *testing.T) {
	want := []string{"--thinking=adaptive", "--thinking-display=summarized"}
	for name, c := range map[string]struct {
		version version
		session Session
		want    []string
	}{
		"known version":     {version{2, 1, 354}, Session{Args: []string{"--model", "x"}, Env: []string{"MAX_THINKING_TOKENS="}}, want},
		"older version":     {version{2, 1, 308}, Session{}, nil},
		"unreadable":        {version{}, Session{}, nil},
		"decided by a flag": {version{2, 1, 354}, Session{Args: []string{"--thinking", "disabled"}}, nil},
		"decided outside":   {version{2, 1, 354}, Session{Env: []string{"MAX_THINKING_TOKENS=0"}}, nil},
	} {
		if got := claudeThinkingArgs(c.version, c.session); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// The owner's own Claude Code settings win over what Marshal would ask for.
func TestClaudeThinkingFollowsTheOwnersSettings(t *testing.T) {
	const on, off = `{"alwaysThinkingEnabled":true}`, `{"alwaysThinkingEnabled":false}`
	for name, c := range map[string]struct {
		user, project, local string
		asks                 bool
	}{
		"nothing said":             {"", "", "", true},
		"off":                      {off, "", "", false},
		"the project overrules":    {off, on, "", true},
		"the owner's local file":   {on, on, off, false},
		"a limit":                  {`{"env":{"MAX_THINKING_TOKENS":"0"}}`, "", "", false},
		"a file that is no object": {`[`, "", "", true},
	} {
		t.Run(name, func(t *testing.T) {
			home, dir := t.TempDir(), t.TempDir()
			for path, text := range map[string]string{
				filepath.Join(home, "settings.json"):                 c.user,
				filepath.Join(dir, ".claude", "settings.json"):       c.project,
				filepath.Join(dir, ".claude", "settings.local.json"): c.local,
			} {
				if text == "" {
					continue
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := claudeThinkingArgs(version{2, 1, 354}, Session{Dir: dir, Env: []string{"CLAUDE_CONFIG_DIR=" + home}})
			if (len(got) > 0) != c.asks {
				t.Errorf("asks with %q", got)
			}
		})
	}
}
