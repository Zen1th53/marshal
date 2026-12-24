package inventory

import "github.com/Zen1th53/marshal/internal/install/inventory/version"

// programs says for each engine known here how its program is called and how those
// who install it name its package and its folders.
var programs = map[string]struct {
	name    string
	pack    string
	folders []string
}{
	"Claude Code": {"claude", "@anthropic-ai/claude-code", []string{"claude", "claude-code"}},
	"Codex":       {"codex", "@openai/codex", []string{"codex"}},
	"Antigravity": {"agy", "", []string{"agy", "antigravity", "antigravity-cli"}},
}

// engine reads the version of an engine from where it is installed, since no
// engine is started here.
func (c Computer) engine(e Engine) Item {
	if !e.Found {
		return Item{Name: e.Name, Value: notThere, From: searched}
	}
	item := Item{Name: e.Name, Value: notKnown, From: "where it is installed"}
	program, known := programs[e.Name]
	if !known {
		return item
	}
	if path, err := c.Look(program.name); err == nil {
		if found := version.Installed(version.Program{Path: path, Package: program.pack, Folders: program.folders}); found != "" {
			item.Value = found
		}
	}
	return item
}
