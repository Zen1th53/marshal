package adapters

// Adapter is the program that lets Marshal speak with one engine.
type Adapter struct {
	Engine  string // Marshal's name of the engine, and the name of the folder
	Title   string // the engine as people know it
	Package string // of the adapter, at npm
	Version string // the one tested with this Marshal

	Program  string // the engine's own program, which the user installs
	Variable string // tells the adapter where that program is
	Page     string // where the engine's program is downloaded
}

// Table is the only place that names a package or a version. A newer version
// here is an upgrade at the user's next conversation.
var Table = []Adapter{
	{
		Engine: "claude", Title: "Claude Code", Package: "@agentclientprotocol/claude-agent-acp", Version: "0.119.2",
		Program: "claude", Variable: "CLAUDE_CODE_EXECUTABLE", Page: "https://code.claude.com/docs/en/setup",
	},
	{
		Engine: "codex", Title: "Codex", Package: "@agentclientprotocol/codex-acp", Version: "2.17.0",
		Program: "codex", Variable: "CODEX_PATH", Page: "https://developers.openai.com/codex/cli",
	},
}

const (
	oldestNode = 22 // the oldest major version of Node.js that the adapters run on
	nodePage   = "https://nodejs.org/en/download"
)

func lookup(engine string) (Adapter, bool) {
	for _, a := range Table {
		if a.Engine == engine {
			return a, true
		}
	}
	return Adapter{}, false
}
