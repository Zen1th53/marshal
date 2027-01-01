package session

import (
	"slices"
	"strings"
)

// What an engine may see of the user's environment. Everything else stays
// outside: keys and tokens of other programs are not the engine's business.
var (
	seen = []string{
		"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TZ", "LANG", "LANGUAGE", "TERM", "COLORTERM", "NO_COLOR", "__CF_USER_TEXT_ENCODING",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE",
		"GOROOT", "GOPATH", "GOCACHE", "GOMODCACHE", "GOTOOLCHAIN", "GOFLAGS", "GOPROXY", "GOSUMDB", "GOPRIVATE", "GONOSUMDB", "GONOPROXY",
		"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM",
		"CLOUD_ML_REGION",
	}
	seenPrefixes = []string{"LC_", "XDG_", "ANTHROPIC_", "CLAUDE_", "OPENAI_", "CODEX_", "ANTIGRAVITY_", "AGY_"}
	// launching are the variables of an agent session from which Marshal
	// itself may have been started.
	launching = []string{
		"CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_CHILD_NOTES_DIR",
		"CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN", "CLAUDE_CODE_BRIDGE_SESSION_ID", "CLAUDE_PID", "CLAUDE_CODE_EXECUTABLE",
		"ANTIGRAVITY_AGENT",
	}
)

func surroundings(env []string) (out []string) {
	for _, entry := range env {
		name, _, ok := strings.Cut(entry, "=")
		name = variable(name)
		if !ok || slices.Contains(launching, name) {
			continue
		}
		if slices.Contains(seen, name) || systemVariable(name) || slices.ContainsFunc(seenPrefixes, func(p string) bool { return strings.HasPrefix(name, p) }) {
			out = append(out, entry)
		}
	}
	return append(out, "PYTHONDONTWRITEBYTECODE=1") // nothing of Python's in the user's folder
}
