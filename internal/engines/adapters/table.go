package adapters

// Adapter is the program that lets Marshal speak with one engine.
type Adapter struct {
	Engine  string // Marshal's name of the engine, and the name of the folder
	Title   string // the engine as people know it
	Package string // of the adapter, at npm; empty when the engine speaks ACP itself
	Version string // the one tested with this Marshal; empty when built in

	Program  string   // the engine program
	Args     []string // passed to Program when Package is empty (built-in ACP)
	Variable string   // tells the adapter where that program is
	Page     string   // where the engine's program is downloaded
	Own      string   // the name of Program's own package at npm; empty when it has none
	Release  string   // version of the vendor program for a new installation
	Folders  []string // how installers name the folder that holds the versions of Program
}

// Table is the only place that names a package or a version. A newer adapter version
// here is an upgrade at the user's next conversation.
var Table = []Adapter{
	{
		Engine: "claude", Title: "Claude Code", Package: "@agentclientprotocol/claude-agent-acp", Version: "0.119.2",
		Program: "claude", Variable: "CLAUDE_CODE_EXECUTABLE", Page: "https://code.claude.com/docs/en/setup",
		Own: "@anthropic-ai/claude-code", Release: "2.1.358", Folders: []string{"claude", "claude-code"},
	},
	{
		Engine: "codex", Title: "Codex", Package: "@agentclientprotocol/codex-acp", Version: "2.17.0",
		Program: "codex", Variable: "CODEX_PATH", Page: "https://developers.openai.com/codex/cli",
		Own: "@openai/codex", Release: "0.180.0", Folders: []string{"codex"},
	},
	{
		Engine: "antigravity", Title: "Antigravity",
		Program: "agy", Args: []string{"acp"}, Page: "https://antigravity.google/download",
		Folders: []string{"agy", "antigravity", "antigravity-cli"},
	},
}

const (
	oldestNode = 22 // the oldest major version of Node.js that the adapters run on
	nodePage   = "https://nodejs.org/en/download"
	builtIn    = "built-in" // reported when the engine speaks ACP itself
)

func lookup(engine string) (Adapter, bool) {
	for _, a := range Table {
		if a.Engine == engine {
			return a, true
		}
	}
	return Adapter{}, false
}
