// Package acpadapter keeps the ACP adapters of Claude Code and Codex on this
// machine: programs that let Marshal speak one protocol, the Agent Client
// Protocol, with both. It downloads an adapter with the user's own npm into a
// folder that Marshal owns, never into a project and never with sudo.
//
// A new version is installed beside the old one and is handed out only after
// it answered the first request of the protocol. Marshal goes back to the last
// version that worked when a new one does not.
//
// The package knows no screen. Manager.Launch says what to start, or why the
// adapter cannot be used on this machine.
package acpadapter

import (
	"strings"

	"golang.org/x/mod/semver"
)

// ID names an adapter. It is also the name of its folder.
type ID string

const (
	Claude ID = "claude"
	Codex  ID = "codex"
)

// Adapter is one row of the version table.
type Adapter struct {
	ID   ID
	Name string // the provider as the user knows it

	RegistryID string // its id in the ACP registry
	Package    string // its npm package
	Pin        string // the version tested with this Marshal
	Major      string // the only major version accepted from the registry

	MinNode int // the oldest major version of Node.js

	CLI         string // the provider's own program
	CLIVariable string // tells the adapter where that program is
	MinCLI      string // the oldest version of it that the adapter works with
}

// table is the only place that names a package, a version or a minimum.
var table = []Adapter{
	{
		ID: Claude, Name: "Claude Code",
		RegistryID: "claude-acp", Package: "@agentclientprotocol/claude-agent-acp",
		Pin: "0.119.2", Major: "v0", MinNode: 22,
		CLI: "claude", CLIVariable: "CLAUDE_CODE_EXECUTABLE", MinCLI: "2.1.327",
	},
	{
		ID: Codex, Name: "Codex",
		RegistryID: "codex-acp", Package: "@agentclientprotocol/codex-acp",
		Pin: "2.17.0", Major: "v2", MinNode: 22,
		CLI: "codex", CLIVariable: "CODEX_PATH", MinCLI: "0.166.0",
	},
}

// Lookup returns the row of an adapter.
func Lookup(id ID) (Adapter, bool) {
	for _, a := range table {
		if a.ID == id {
			return a, true
		}
	}
	return Adapter{}, false
}

// accepts reports whether Marshal takes this version: a plain release of the
// accepted major version that is not older than the tested one. The version
// becomes a folder name and an argument of npm, so nothing else passes.
func (a Adapter) accepts(version string) bool {
	return plainVersion(version) && semver.Major("v"+version) == a.Major && !older(version, a.Pin)
}

// plainVersion reports whether version is exactly MAJOR.MINOR.PATCH.
func plainVersion(version string) bool {
	return strings.Trim(version, "0123456789.") == "" && semver.IsValid("v"+version) && semver.Canonical("v"+version) == "v"+version
}

func older(version, than string) bool { return semver.Compare("v"+version, "v"+than) < 0 }
