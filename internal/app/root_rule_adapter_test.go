package app

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
)

// adapterRootLaunch is a conversation as its ACP adapter gets it, in the words
// of the command line.
func adapterRootLaunch(t *testing.T, l HostLaunch, held func() bool) rootLaunch {
	t.Helper()
	l.Binary = "/bin/" + l.Provider
	if l.Provider == "claude" {
		if l.Role == HostRoleSession {
			l.Args = nil // cell.prepare puts the rule there for the command line; the adapter gets it by itself
		}
		o, err := claudeOptionsFor(l)
		if err != nil {
			t.Fatal(err)
		}
		return claudeRootLaunch(t, o)
	}
	made, err := codexOverACP(l)
	if err != nil {
		t.Fatal(err)
	}
	var got rootLaunch
	d, err := made.Open(chattransport.DriverOptions{Runner: &startRunner{look: func(_ string, _, env []string) {
		got = codexRootLaunch(made.Env)
		got.codexRule = held()
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Start(t.Context(), chattransport.Session{Binary: "adapter", Dir: l.dir, Env: made.Env}); !errors.Is(err, errNotStarted) {
		t.Fatal(err)
	}
	return got
}

// adapterReviewerLaunch is the call of a reviewer as its adapter gets it.
func adapterReviewerLaunch(t *testing.T, provider string) rootLaunch {
	t.Helper()
	turn := roleTurn{provider: provider, binary: "/bin/" + provider, dir: t.TempDir(), schema: marshalReviewSchema}
	about, q, err := turn.question()
	if err != nil {
		t.Fatal(err)
	}
	if provider == "claude" {
		return claudeRootLaunch(t, q.Claude)
	}
	return codexRootLaunch(about.Env)
}

func claudeRootLaunch(t *testing.T, o acp.ClaudeOptions) rootLaunch {
	t.Helper()
	settings, err := json.Marshal(map[string]any{"permissions": map[string]any{"deny": o.Deny}})
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--settings", string(settings)}
	if o.Restricted {
		args = append(args, "--restricted", "--tools", strings.Join(o.Tools, ","))
	}
	return rootLaunch{args: args}
}

func codexRootLaunch(env []string) rootLaunch {
	at := slices.IndexFunc(env, func(v string) bool { return strings.HasPrefix(v, "CODEX_CONFIG=") })
	var config struct {
		Sandbox string `json:"sandbox_mode"`
	}
	if at < 0 || json.Unmarshal([]byte(strings.TrimPrefix(env[at], "CODEX_CONFIG=")), &config) != nil || !slices.Contains(env, "INITIAL_AGENT_MODE="+config.Sandbox) {
		return rootLaunch{}
	}
	if config.Sandbox == acp.CodexReadOnly {
		return rootLaunch{args: []string{"-s", "read-only"}}
	}
	return rootLaunch{args: []string{`sandbox_mode="` + config.Sandbox + `"`}}
}
