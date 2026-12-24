package version

import (
	"os"
	"path/filepath"
	"testing"
)

// The ways in which the three engines are installed. No program is started: they are
// empty files.
func TestInstalled(t *testing.T) {
	claude := Program{Package: "@anthropic-ai/claude-code", Folders: []string{"claude", "claude-code"}}
	codex := Program{Package: "@openai/codex", Folders: []string{"codex"}}
	antigravity := Program{Folders: []string{"agy", "antigravity", "antigravity-cli"}}
	for name, c := range map[string]struct {
		of    Program
		links []string // from the first to the program itself, below one folder
		pack  string   // a package.json to write, and what is in it
		text  string
		want  string
	}{
		"own installer":     {of: claude, links: []string{"bin/claude", "claude/versions/2.1.358"}, want: "2.1.358"},
		"link in the way":   {of: claude, links: []string{"bin/claude", "claude/versions/2.1.358", "elsewhere/x/claude"}, want: "2.1.358"},
		"bundle":            {of: claude, links: []string{"bin/claude", "claude/versions/bundles/2.1.358@2e91/claude.app/claude"}, want: "2.1.358"},
		"Homebrew":          {of: codex, links: []string{"bin/codex", "Caskroom/codex/0.180.0/bin/codex"}, want: "0.180.0"},
		"early version":     {of: codex, links: []string{"Cellar/codex/0.181.0-alpha.2/bin/codex"}, want: "0.181.0-alpha.2"},
		"two numbers":       {of: antigravity, links: []string{"bin/agy", "Caskroom/antigravity-cli/1.5.10,5253/.wrappers/agy"}, want: "1.5.10"},
		"npm":               {of: codex, links: []string{"bin/codex", "node/22.5.0/lib/node_modules/@openai/codex/bin/codex.js"}, pack: "node/22.5.0/lib/node_modules/@openai/codex/package.json", text: `{"name":"@openai/codex","version":"0.180.0"}`, want: "0.180.0"},
		"package of others": {of: codex, links: []string{"tools/codex"}, pack: "tools/package.json", text: `{"name":"codex-tools","version":"3.0.0"}`},
		"package, no name":  {of: antigravity, links: []string{"tools/agy"}, pack: "tools/package.json", text: `{"version":"3.0.0"}`},
		"of another":        {of: codex, links: []string{"node/22.5.0/bin/codex"}},
		"nothing told":      {of: codex, links: []string{"bin/codex"}},
	} {
		root := t.TempDir()
		at := func(name string) string {
			path := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			return path
		}
		last := len(c.links) - 1
		if err := os.WriteFile(at(c.links[last]), nil, 0o700); err != nil {
			t.Fatal(err)
		}
		for i := range last {
			if err := os.Symlink(at(c.links[i+1]), at(c.links[i])); err != nil {
				t.Fatal(err)
			}
		}
		if c.pack != "" {
			if err := os.WriteFile(at(c.pack), []byte(c.text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		c.of.Path = at(c.links[0])
		if got := Installed(c.of); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
