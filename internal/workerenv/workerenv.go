// Package workerenv decides which of the owner's environment variables a
// provider worker running on the host may inherit.
//
// A host worker (claude, codex, agy, opencode) used to start with the
// owner's whole environment: cloud keys, GITHUB_TOKEN, SSH_AUTH_SOCK and the
// tmux client variables that let a process drive the owner's Board through
// the tmux socket. Safe keeps only what a provider CLI needs to run and
// sign in: the basic process environment, locale, proxy and CA settings,
// the Go toolchain, git identity, each provider's own auth and config
// variables, and Marshal's own MARSHAL_* worker variables. Everything else
// is dropped.
package workerenv

import (
	"context"
	"os"
	"strings"
)

// allowedKeys are inherited by exact name.
var allowedKeys = []string{
	// Process basics. The CLIs read their config dirs under HOME.
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TZ",
	"LANG", "LANGUAGE", "TERM", "COLORTERM", "NO_COLOR",
	"__CF_USER_TEXT_ENCODING",
	// Proxies, both spellings, and the CA bundles behind them.
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY",
	"http_proxy", "https_proxy", "no_proxy", "all_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE",
	// The Go toolchain a worker builds and tests with.
	"GOROOT", "GOPATH", "GOCACHE", "GOMODCACHE", "GOTOOLCHAIN", "GOFLAGS",
	"GOPROXY", "GOSUMDB", "GOPRIVATE", "GONOSUMDB", "GONOPROXY",
	// Git identity and config location for the worker's commits.
	"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL",
	"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM",
	// Other model vendors opencode can be signed in to.
	"DEEPSEEK_API_KEY", "OLLAMA_API_KEY", "OLLAMA_HOST",
	// Claude on Vertex.
	"CLOUD_ML_REGION",
	// Whether Claude loads the services of the account; see NoClaudeServices.
	"ENABLE_CLAUDEAI_MCP_SERVERS",
}

// allowedPrefixes are inherited by name prefix.
var allowedPrefixes = []string{
	"LC_",                   // locale
	"XDG_",                  // opencode keeps its config and auth under the XDG dirs
	"ANTHROPIC_", "CLAUDE_", // claude
	"OPENAI_", "CODEX_", // codex
	"GEMINI_", "GOOGLE_", "AGY_", "ANTIGRAVITY_", // agy
	"OPENCODE_", // opencode
	"MARSHAL_",  // Marshal's own worker variables
}

// deniedPrefixes are never inherited, even when an allow rule or a caller's
// extra key would admit them.
var deniedPrefixes = []string{
	// The tmux client variables: with them a worker could drive the owner's
	// Board through the tmux socket.
	"TMUX",
	// Long-lived credentials that no worker needs.
	"MARSHAL_MASTER_", "MARSHAL_OPERATOR_", "AWS_SECRET", "GITHUB_TOKEN", "SSH_PRIVATE", "DOCKER_AUTH",
}

// NoBytecode keeps Python from writing __pycache__ into the owner's tree. It
// is an environment value only and widens nothing.
const NoBytecode = "PYTHONDONTWRITEBYTECODE=1"

// NoClaudeServices keeps Claude Code from loading the services connected to the
// owner's claude.ai account, whose tools cost tokens in every conversation. It
// goes with --strict-mcp-config, which leaves out every other server that the
// launch does not name.
const NoClaudeServices = "ENABLE_CLAUDEAI_MCP_SERVERS=false"

// Safe returns the entries of inherited that a host worker may keep, in
// their original order. extra admits further exact names; it never admits a
// denied one.
func Safe(inherited, extra []string) []string {
	out := make([]string, 0, len(inherited))
	for _, entry := range inherited {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			continue
		}
		if Allowed(key, extra) {
			out = append(out, entry)
		}
	}
	return out
}

// Allowed reports whether a host worker may inherit the variable key.
func Allowed(key string, extra []string) bool {
	upper := strings.ToUpper(key)
	for _, p := range deniedPrefixes {
		if strings.HasPrefix(upper, p) {
			return false
		}
	}
	for _, k := range allowedKeys {
		if key == k {
			return true
		}
	}
	for _, k := range extra {
		if key == k {
			return true
		}
	}
	for _, p := range allowedPrefixes {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

var providerHomeKeys = []string{
	"HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "CLAUDE_SECURESTORAGE_CONFIG_DIR",
	"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME",
	"OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG", "OPENCODE_DB",
	"GEMINI_CLI_HOME", "GEMINI_HOME",
}

// Environment contains the assignments for a child and the names to clear
// when an intermediary provides its own inherited environment.
type Environment struct {
	Set   []string
	Unset []string
}

// ChildEnv resolves assignments in order. The last assignment wins, and an
// empty value removes the name. Set is always safe to assign to exec.Cmd.Env,
// even when empty, since a nil Cmd.Env would re-inherit the parent's values.
func ChildEnv(entries []string) Environment {
	env := Environment{Set: make([]string, 0, len(entries))}
	keys := make([]string, 0, len(entries))
	values := make(map[string]string, len(entries))
	for _, entry := range entries {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			continue
		}
		if _, seen := values[key]; !seen {
			keys = append(keys, key)
		}
		values[key] = value
	}
	for _, key := range keys {
		if value := values[key]; value != "" {
			env.Set = append(env.Set, key+"="+value)
		} else {
			env.Unset = append(env.Unset, key)
		}
	}
	return env
}

// FromProcess snapshots named variables before applying launch overrides.
func FromProcess(getenv func(string) string, keys, overrides []string) Environment {
	entries := make([]string, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, key+"="+getenv(key))
	}
	return ChildEnv(append(entries, overrides...))
}

// ProviderPaneEnv supplies Marshal's provider directories and any extra
// launcher settings to a pane. Explicit launch settings take precedence.
func ProviderPaneEnv(getenv func(string) string, overrides []string, extraKeys ...string) Environment {
	keys := providerHomeKeys
	if len(extraKeys) > 0 {
		keys = append(append([]string(nil), keys...), extraKeys...)
	}
	return FromProcess(getenv, keys, overrides)
}

type codexHomeKey struct{}

// WithCodexHome pins the selected Codex state directory for one worker launch.
func WithCodexHome(ctx context.Context, home string) context.Context {
	return context.WithValue(ctx, codexHomeKey{}, home)
}

// WorkerGetenv reads the pinned worker home and falls back to the host environment.
func WorkerGetenv(ctx context.Context) func(string) string {
	return func(key string) string {
		if key == "CODEX_HOME" {
			if home, ok := ctx.Value(codexHomeKey{}).(string); ok {
				return home
			}
		}
		return os.Getenv(key)
	}
}

// PinWorkerEnv applies the selected Codex home to a worker command.
func PinWorkerEnv(ctx context.Context, provider string, env []string) []string {
	if home, ok := ctx.Value(codexHomeKey{}).(string); provider == "codex" && ok {
		return append(env, "CODEX_HOME="+home)
	}
	return env
}

// ProviderHomes is the allowlisted directory environment shared by the
// control centre handshake and pane launch.
type ProviderHomes map[string]string

func ReadProviderHomes(getenv func(string) string) ProviderHomes {
	homes := make(ProviderHomes, len(providerHomeKeys))
	for _, key := range providerHomeKeys {
		homes[key] = getenv(key)
	}
	return homes
}

func (homes ProviderHomes) Valid() bool {
	if len(homes) != len(providerHomeKeys) {
		return false
	}
	for _, key := range providerHomeKeys {
		value, ok := homes[key]
		if !ok || strings.ContainsRune(value, 0) || len(value) > 4096 {
			return false
		}
	}
	return true
}

// Apply replaces provider settings only. ChildEnv removes inherited values
// for settings the new launcher left empty.
func (homes ProviderHomes) Apply(env []string) []string {
	entries := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if _, isHome := homes[key]; !isHome {
			entries = append(entries, entry)
		}
	}
	for _, key := range providerHomeKeys {
		if value := homes[key]; value != "" {
			entries = append(entries, key+"="+value)
		}
	}
	return entries
}
