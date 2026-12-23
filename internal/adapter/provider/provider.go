// Package provider describes each provider CLI Marshal can drive by what it
// is rather than by name checks scattered through the application: its
// canonical identifier, the other names it is known by, its executable and
// where it keeps its own state on this machine.
//
// Nothing here runs a process or names a model or a CLI version. The
// capabilities that ask the installed CLI (model catalog, quota) are in
// package providers, which builds on these specs.
package provider

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var workerIDs = []string{"claude", "codex", "agy", "opencode"}

// WorkerIDs lists the canonical providers that can be named for a task.
func WorkerIDs() []string { return slices.Clone(workerIDs) }

// IsWorker reports whether id is a canonical task worker provider.
func IsWorker(id string) bool { return slices.Contains(workerIDs, id) }

// Getenv reads one environment variable; os.Getenv is the usual one.
type Getenv func(string) string

// Spec is one provider's static identity and on-disk layout.
type Spec struct {
	// ID is the canonical identifier used for workers, settings and records.
	ID string
	// Name is the label shown to the operator.
	Name string
	// Binary is the executable looked up on PATH.
	Binary string
	// InstallHint is the one install command Marshal knows for the CLI, or the
	// CLI's own install page when its instructions are more than one plain
	// command (a script piped into a shell is); "" when Marshal knows neither.
	InstallHint string
	// Harness is the key of the provider's harness profile.
	Harness string
	// Aliases are other spellings an operator or a record may use.
	Aliases []string
	// StateEnv, when set in the environment, is the directory the CLI keeps
	// its state under (joined with StateEnvSubdir); "" when the CLI reads
	// no such variable.
	StateEnv       string
	StateEnvSubdir string
	// StateDefault is the state directory relative to the user's home when
	// StateEnv is unset.
	StateDefault string
	// HistorySubdir is the directory under the state directory holding the
	// CLI's JSONL session transcripts; "" when the CLI keeps its sessions in
	// some other form (a database, summaries) directly in its state.
	HistorySubdir string
	// CredentialsFile is the file in the state directory where the CLI keeps
	// its sign-in; "" when it is not known to keep one there.
	CredentialsFile string
}

var specs = []Spec{
	{ID: "codex", Name: "Codex", Binary: "codex", InstallHint: "npm i -g @openai/codex", Harness: "codex", StateEnv: "CODEX_HOME", StateDefault: ".codex", HistorySubdir: "sessions", CredentialsFile: "auth.json"},
	{ID: "claude", Name: "Claude", Binary: "claude", InstallHint: "https://code.claude.com/docs/en/setup", Harness: "claude-code", StateEnv: "CLAUDE_CONFIG_DIR", StateDefault: ".claude", HistorySubdir: "projects", CredentialsFile: ".credentials.json"},
	{ID: "opencode", Name: "OpenCode", Binary: "opencode", InstallHint: "https://opencode.ai", Harness: "opencode", StateEnv: "XDG_DATA_HOME", StateEnvSubdir: "opencode", StateDefault: filepath.Join(".local", "share", "opencode")},
	{ID: "agy", Name: "Antigravity", Binary: "agy", InstallHint: "https://antigravity.google", Harness: "antigravity", Aliases: []string{"antigravity"}, StateDefault: filepath.Join(".gemini", "antigravity-cli"), CredentialsFile: "antigravity-oauth-token"},
}

// All is every registered provider, in the order they are named to the
// operator. The order carries no preference.
func All() []Spec {
	out := make([]Spec, len(specs))
	for i, s := range specs {
		out[i] = s
		out[i].Aliases = append([]string(nil), s.Aliases...)
	}
	return out
}

// IDs is the canonical identifier of every registered provider, in All order.
func IDs() []string {
	ids := make([]string, len(specs))
	for i, s := range specs {
		ids[i] = s.ID
	}
	return ids
}

func clean(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// Lookup finds a provider by its ID or an alias, ignoring case and
// surrounding space. Harness profile keys are not accepted; see ByHarness.
func Lookup(name string) (Spec, bool) {
	name = clean(name)
	for _, s := range specs {
		if s.ID == name {
			return s, true
		}
		for _, a := range s.Aliases {
			if a == name {
				return s, true
			}
		}
	}
	return Spec{}, false
}

// ByHarness finds a provider by its ID, an alias or its harness profile key.
func ByHarness(name string) (Spec, bool) {
	if s, ok := Lookup(name); ok {
		return s, true
	}
	name = clean(name)
	for _, s := range specs {
		if s.Harness == name {
			return s, true
		}
	}
	return Spec{}, false
}

// Canonical is the ID of the provider name refers to, or name lowercased and
// trimmed when it names no registered provider.
func Canonical(name string) string {
	if s, ok := Lookup(name); ok {
		return s.ID
	}
	return clean(name)
}

// HarnessName is the harness profile key of the provider name refers to, or
// name unchanged when it names no registered provider.
func HarnessName(name string) string {
	if s, ok := Lookup(name); ok {
		return s.Harness
	}
	return name
}

// ErrNoHistoryDir reports a provider that keeps no JSONL transcript
// directory under its state directory.
var ErrNoHistoryDir = errors.New("provider keeps no JSONL history directory")

// StateDir is where the provider keeps its own state. When the provider's
// variable is set (to anything but space), its trimmed value is used as
// given, possibly relative, and overridden is true; otherwise the default
// under the user's home is used.
func (s Spec) StateDir(getenv Getenv) (dir string, overridden bool, err error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if s.StateEnv != "" {
		if v := strings.TrimSpace(getenv(s.StateEnv)); v != "" {
			if s.StateEnvSubdir != "" {
				v = filepath.Join(v, s.StateEnvSubdir)
			}
			return v, true, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, err
	}
	if home == "" {
		return "", false, errors.New("user home directory is unknown")
	}
	return filepath.Join(home, s.StateDefault), false, nil
}

// StateDirIn is StateDir with a relative override resolved against root.
func (s Spec) StateDirIn(getenv Getenv, root string) (string, error) {
	dir, _, err := s.StateDir(getenv)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, dir)
	}
	return dir, nil
}

// HistoryDir is the directory holding the provider's session transcripts,
// with a relative state override resolved against root.
func (s Spec) HistoryDir(getenv Getenv, root string) (string, error) {
	if s.HistorySubdir == "" {
		return "", ErrNoHistoryDir
	}
	dir, err := s.StateDirIn(getenv, root)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, s.HistorySubdir), nil
}

// EnvSlice is a Getenv over a command environment: the last assignment of a
// variable in env wins, and a variable env does not assign falls back to
// the process environment.
func EnvSlice(env []string) Getenv {
	return func(key string) string {
		for i := len(env) - 1; i >= 0; i-- {
			if v, ok := strings.CutPrefix(env[i], key+"="); ok && strings.TrimSpace(v) != "" {
				return v
			}
		}
		return os.Getenv(key)
	}
}

// Must returns the registered spec for id and panics when there is none; it
// is for package-level references to a provider's own spec.
func Must(id string) Spec {
	s, ok := Lookup(id)
	if !ok {
		panic("provider: unregistered provider " + id)
	}
	return s
}

// CanBeMarshal applies to planning and chat, independently of worker and review eligibility.
func CanBeMarshal(id string) bool {
	s, ok := Lookup(id)
	return ok && (s.ID == "codex" || s.ID == "claude" || s.ID == "agy")
}

// AgyNotGovernedMarshal is why the Marshal's chat does not start with agy in the
// governed edition, and what to choose instead.
const AgyNotGovernedMarshal = "Antigravity cannot be the Marshal in the governed edition yet, because Marshal cannot confirm it inside its boundary. Choose Claude Code or Codex with /marshal model claude or /marshal model codex (Ctrl+K → Change the Marshal)."

const OpenCodeWorkerOnly = "OpenCode cannot be the Marshal because Marshal uses it only as a worker. Choose the Marshal with /marshal model claude, codex or agy (Ctrl+K → Change the Marshal). OpenCode tasks keep running as before."
