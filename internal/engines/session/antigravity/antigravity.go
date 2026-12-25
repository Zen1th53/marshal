package antigravity

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/engines/session/antigravity/groups"
)

// UsualGroups are the groups of models with a limit of their own.
var UsualGroups = groups.Usual

// Group is the group whose limit a model uses, or "".
func Group(model string) string { return groups.Of(model) }

const (
	Title = "Antigravity"
	// SignInPage explains how to sign in.
	SignInPage = "https://antigravity.google/docs/get-started"
)

// Modes are the ID, name and description of each permission mode as the built-in
// server of Antigravity 1.5.10 reported them, in its order. They are shown until a
// session tells its own. Its descriptions are known only from a session.
var Modes = [][3]string{
	{"default", "Default", ""},
	{"accept-edits", "Accept edits", ""},
	{"auto", "Auto", ""},
	{"plan", "Plan", ""},
}

// UsualMode is the one that a session starts in.
const UsualMode = "default"

// Free are the modes in which files are changed without asking.
var Free = []string{"accept-edits", "auto"}

// Loose is why nothing surely keeps Antigravity from changing files. In its mode Plan it is
// only told so. In Default it asks, but "per your permission settings", as it says itself,
// and agy acp takes no other settings than the user's own.
const Loose = "its own settings decide what it changes without asking, so Marshal cannot surely hold it back. It can be the lead."

// SignInWays are the sign-ins that the server does by itself: it opens the user's
// browser and waits.
var SignInWays = []string{"oauth-personal"}

// SignedIn reports that the reply to an opening names the plan of an account.
func SignedIn(meta json.RawMessage) bool {
	var in struct {
		Antigravity struct {
			Tier struct {
				Name string `json:"name"`
			} `json:"tier"`
		} `json:"antigravity"`
	}
	return json.Unmarshal(meta, &in) == nil && in.Antigravity.Tier.Name != ""
}

// Env prepares the environment of agy acp. Auto updates are switched
// off so a running child process does not update itself mid-session, and API keys stay out so the user's own sign-in is used.
func Env(env []string, _ string) (out []string) {
	const disableUpdate = "AGY_CLI_DISABLE_AUTO_UPDATE"
	hasDisable := false
	out = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		if name == disableUpdate {
			hasDisable = true
		}
		return name == "GEMINI_API_KEY" || name == "GOOGLE_API_KEY"
	})
	if !hasDisable {
		out = append(out, disableUpdate+"=true")
	}
	return out
}

// SystemPrompt formats Marshal's instructions for agy acp's _meta extension
// when the server does not advertise the standard systemPrompt capability.
func SystemPrompt(instructions string) map[string]any {
	return map[string]any{
		"antigravity": map[string]any{
			"systemPrompt": map[string]any{"append": instructions},
		},
	}
}
