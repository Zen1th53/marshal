package codex

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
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

// Free are the modes in which files are changed without asking.
var Free = []string{"workspace-write", "agent", "agent-full-access"}

// Reads is the mode with a sandbox in which nothing can be written without a yes.
const Reads = "read-only"

// EditRequest explains how to ask for an allowed change in the read-only sandbox.
const EditRequest = "Codex is in Read-only mode. If your task calls for a direct file change and your role allows it, " +
	"request permission for that specific change using the command tool's approval option (sandbox_permissions=require_escalated). " +
	"Wait for the user's decision. Respect refusals and all project restrictions. If you cannot ask, explain what remains undone."

// SignInWays are the sign-ins that the adapter does by itself: it opens the user's
// browser and waits.
var SignInWays = []string{"chat-gpt"}

// Helpers are the tools with which Codex gives work to a helper of its own.
var Helpers = []string{"spawnAgent"}

// Retry reads from the _meta of an update why Codex tries a request again. It is ""
// when the update is about something else.
func Retry(meta json.RawMessage) string {
	var in struct {
		Codex struct {
			Error *struct {
				Message string `json:"message"`
				Again   bool   `json:"willRetry"`
			} `json:"error"`
		} `json:"codex"`
	}
	if json.Unmarshal(meta, &in) != nil || in.Codex.Error == nil || !in.Codex.Error.Again {
		return ""
	}
	return in.Codex.Error.Message
}

// Silence is how long Codex waits for the next word of its model. Then it asks again and
// says nothing of the first such try. What had come of a message is lost for it, and the
// model writes another message instead. Settings of a provider can name another time.
const Silence = 5 * time.Minute

// Env is the environment of the adapter, without the variables that would give it
// other settings or another program than the user's Codex has.
func Env(env []string, _ string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains([]string{"CODEX_CONFIG", "INITIAL_AGENT_MODE", "MODEL_PROVIDER", "DEFAULT_AUTH_REQUEST", "CODEX_PATH"}, name)
	})
}
