//go:build !governed

package tui

const marshalProviderUsage = "codex|claude|agy"

const marshalProviderNames = "codex, claude or agy"

func marshalResumeArgs(provider, session string) []string {
	if provider == "opencode" {
		if session == "" {
			return nil
		}
		return []string{"--session", session}
	}
	return resumeArgsForProvider(provider, session)
}
