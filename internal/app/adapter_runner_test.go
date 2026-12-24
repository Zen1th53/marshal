//go:build unix && !governed

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/adapter/claude"
	"github.com/Zen1th53/marshal/internal/adapter/codex"
	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
	"github.com/Zen1th53/marshal/internal/worker"
)

const (
	standInFaceEnv   = "SYNTHETIC_ADAPTER_FACE"
	standInFolderEnv = "SYNTHETIC_ADAPTER_FOLDER" // its scenario and its journal
)

// With this variable the test binary is the adapter. The worker's process above
// it is the test binary too, by the init function of acpworker.
func init() {
	if face := os.Getenv(standInFaceEnv); face != "" {
		os.Exit(standInProcess(face, os.Getenv(standInFolderEnv)))
	}
}

func standInProcess(face, folder string) int {
	raw, err := os.ReadFile(filepath.Join(folder, "scenario.json"))
	if err != nil {
		return 9
	}
	s, err := acptest.Read(raw)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 9
	}
	journal, err := os.OpenFile(filepath.Join(folder, "journal"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 9
	}
	return acptest.Agent{Face: face, Scenario: s, Args: os.Args[1:], Env: os.Environ(),
		Journal: func(e acptest.Entry) { _, _ = fmt.Fprintf(journal, "%s %s\n", e.Kind, e.Data) }}.
		Run(context.Background(), os.Stdin, os.Stdout, os.Stderr)
}

// processAdapters give out the stand-in as a process of its own.
type processAdapters struct {
	provider, folder string
	turns            *int
}

func (processAdapters) Wanted(string) bool { return true }

func (a processAdapters) Adapter(context.Context, string, ACPAdapterWish) (*ACPAdapter, error) {
	self, err := os.Executable()
	return &ACPAdapter{Version: "1.2.3", Binary: self, TurnDone: func() { *a.turns++ },
		Env: []string{standInFaceEnv + "=" + a.provider, standInFolderEnv + "=" + a.folder}}, err
}

// A client of the command line asks its model over the adapter, and reads the
// same answer. The rest of what it does stays on the command line.
func TestProviderClientsAskOverTheAdapter(t *testing.T) {
	for _, provider := range []string{"claude", "codex"} {
		t.Run(provider, func(t *testing.T) {
			hostTestHome(t)
			folder, tree, turns := t.TempDir(), t.TempDir(), 0
			binary := filepath.Join(folder, provider)
			script := "#!/bin/sh\necho \"$1\" >> '" + folder + "/direct'\necho '--model opus --effort low, high'\n"
			if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			steps := []map[string]any{{"say": "MARSHAL_OK"}}
			if provider == "claude" {
				for _, message := range []map[string]any{{"type": "system", "subtype": "init", "model": "claude-opus-5-5"},
					{"type": "result", "subtype": "success", "is_error": false, "session_id": "claude-session-1", "result": "MARSHAL_OK"},
					{"type": "system", "subtype": "session_state_changed", "state": "idle"}} {
					steps = append(steps, map[string]any{"send": claudeRaw(message).Send})
				}
			}
			raw, err := json.Marshal(map[string]any{"turns": []any{map[string]any{"steps": steps}}})
			if err == nil {
				err = os.WriteFile(filepath.Join(folder, "scenario.json"), raw, 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(SetACPAdapters(processAdapters{provider, folder, &turns}))
			runner := overAdapters(provider, worker.New(30*time.Second, time.Second, 1<<20), nil)
			var client adapter.Adapter = claude.New(binary, runner)
			if provider == "codex" {
				client = codex.New(binary, runner)
			}
			result, err := client.Run(t.Context(), adapter.Request{TaskID: "T", Title: "Say MARSHAL_OK", Worktree: tree, Model: map[string]string{"claude": "opus", "codex": "gpt-5.5"}[provider]})
			if err != nil || result.ExitCode != 0 || strings.TrimSpace(result.FinalText) != "MARSHAL_OK" || result.SessionID != provider+"-session-1" {
				t.Fatalf("%v: exit %d, %q, session %q: %s\n%s", err, result.ExitCode, result.FinalText, result.SessionID, result.Stderr, result.Stdout)
			}
			if turns != 1 {
				t.Errorf("%d finished turns were counted", turns)
			}
			if provider == "claude" {
				if _, model, err := claude.DiscoverModels(t.Context(), binary, runner); err != nil || model != "claude-opus-5-5" {
					t.Errorf("the model in use: %q, %v", model, err)
				}
			}
			journal, _ := os.ReadFile(filepath.Join(folder, "journal"))
			if !strings.Contains(string(journal), "Say MARSHAL_OK") {
				t.Errorf("the task did not reach the adapter: %s", journal)
			}
			direct, _ := os.ReadFile(filepath.Join(folder, "direct"))
			for _, first := range strings.Fields(string(direct)) {
				if first == "-p" || first == "exec" {
					t.Errorf("the model was asked on the command line: %s", direct)
				}
			}
		})
	}
}

// Reading the help of the installed program starts no model, so it is not a
// matter of the adapter.
func TestHelpIsReadFromTheProgramItself(t *testing.T) {
	for _, c := range []struct {
		provider, line string
		asks           bool
	}{
		{"codex", "exec --help", false}, {"codex", "exec resume --help", false}, {"codex", "--version", false}, {"codex", "exec --json -", true},
		{"claude", "--help", false}, {"claude", "-p hello", true},
	} {
		if got := asksModel(c.provider, strings.Fields(c.line)); got != c.asks {
			t.Errorf("%s %s: %v", c.provider, c.line, got)
		}
	}
}
