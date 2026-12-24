package antigravity

import (
	"slices"
	"strings"
)

const (
	Title = "Antigravity"
	// SignInPage explains how to sign in.
	SignInPage = "https://antigravity.google/docs/get-started"

	// The modes that Marshal uses. In the first Antigravity asks the user before
	// file changes and commands; in the second it changes files in the folder
	// without asking and still asks for commands. Its own "auto" mode is never
	// chosen.
	asks   = "default"
	writes = "accept-edits"
	plan   = "plan"
)

// UserDecides reports a mode in which the user approves what goes further.
// With askFirst only modes that ask before edits are accepted.
func UserDecides(mode string, askFirst bool) bool {
	return mode == asks || mode == plan || mode == writes && !askFirst
}

// Env prepares the environment of agy acp and chooses the session mode. Auto
// updates are switched off so a running child process does not update itself
// mid-session, and API keys stay out so the user's own sign-in is used.
func Env(env []string, _ string, askFirst bool) (out []string, mode, problem string) {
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
	if askFirst {
		return out, asks, ""
	}
	return out, writes, ""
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
