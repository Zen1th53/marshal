package codex

import (
	"slices"
	"strings"
)

const (
	Title = "Codex"
	// SignInPage explains how to sign in.
	SignInPage = "https://developers.openai.com/codex/auth"
	// OwnWords is the end of the name of a form field for the user's own words.
	OwnWords = "_note"
	// Asks stands over every form with questions of Codex itself.
	Asks = "Codex needs your input to continue."
	// Abort is the ID of the no that ends Codex's turn. For the change of a file its
	// adapter offers no other one.
	Abort = "cancel"
)

// Modes are the ID, name and description of each permission mode in the source of the
// adapter 2.17.0, in its order. They are shown until a session tells its own, which
// can also hold the user's own permission profiles.
var Modes = [][3]string{
	{"read-only", "Read-only", "Requires approval to edit files and access the internet."},
	{"workspace-write", "Workspace access", "Edit workspace files; ask before writing outside the workspace or accessing the network."},
	{"agent", "Auto review", "Only ask for actions detected as potentially unsafe"},
	{"agent-full-access", "Full access", "Unrestricted access to the internet and any file on your computer"},
}

// UsualMode is the one that a session starts in when the user's settings name none.
const UsualMode = "agent"

// Env is the environment of the adapter, without the variables that would give it
// other settings or another program than the user's Codex has.
func Env(env []string, _ string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains([]string{"CODEX_CONFIG", "INITIAL_AGENT_MODE", "MODEL_PROVIDER", "DEFAULT_AUTH_REQUEST", "CODEX_PATH"}, name)
	})
}
