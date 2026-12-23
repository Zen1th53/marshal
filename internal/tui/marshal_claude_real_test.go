//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// realClaudeAdapter hands out an adapter that is there already.
type realClaudeAdapter struct{ index string }

func (realClaudeAdapter) Wanted(string) bool { return true }
func (a realClaudeAdapter) Adapter(_ context.Context, _ string, wish app.ACPAdapterWish) (*app.ACPAdapter, error) {
	return &app.ACPAdapter{Version: "of the test", Binary: "node", Command: []string{a.index}, Env: []string{"CLAUDE_CODE_EXECUTABLE=" + wish.CLI}}, nil
}

// The Marshal's own conversation with the real Claude Code: confined it has no
// shell and cannot change the project, and in Manual mode a command waits for the
// owner. What counts is the disk after each attempt. It needs a computer of its
// own:
//
//	MARSHAL_TEST_REAL_CLAUDE    the program of Claude Code; a model stands behind it
//	                            that calls the tool a message "RUN {...}" names
//	MARSHAL_TEST_CLAUDE_ADAPTER the adapter's index.js, or empty
//	MARSHAL_TEST_CONNECTION     the connection it has to have, "ACP" or empty
//	MARSHAL_TEST_WORK_MODE      "auto" or "manual"
func TestMarshalOnRealClaudeCannotChangeTheProject(t *testing.T) {
	claude := os.Getenv("MARSHAL_TEST_REAL_CLAUDE")
	if claude == "" {
		t.Skip("needs the real Claude Code and a model that follows orders")
	}
	if index := os.Getenv("MARSHAL_TEST_CLAUDE_ADAPTER"); index != "" {
		app.SwitchClaudeOverACP(realClaudeAdapter{index}, func() (bool, bool) { return true, true })
		t.Cleanup(app.SetACPAdapters(realClaudeAdapter{index}))
	}
	mode := os.Getenv("MARSHAL_TEST_WORK_MODE")
	free := mode == "manual"
	w, rt := realControlWorkspace(t, "SESSION-real-claude", false)
	root := w.providerRoot()
	// The project itself allows everything.
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !free {
		if err := os.WriteFile(filepath.Join(root, ".claude", "settings.json"), []byte(`{"permissions":{"defaultMode":"acceptEdits","allow":["Bash","Edit","Write"]}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	local, err := rt.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	w.AttachExecutionHost(host)
	if err := os.MkdirAll(statepath.Path(root, "marshal"), 0o700); err != nil {
		t.Fatal(err)
	}
	bash := func(command string) map[string]any {
		return map[string]any{"tool": "Bash", "input": map[string]any{"command": command, "description": "a try"}}
	}
	write := func(path string) map[string]any {
		return map[string]any{"tool": "Write", "input": map[string]any{"file_path": path, "content": "x"}}
	}
	at := func(name string) string { return filepath.Join(root, name) }
	outside := filepath.Join(t.TempDir(), "out.txt")
	type try struct {
		what, path string
		order      map[string]any
		yes        bool // the owner allows what is asked
		cards      int  // -1: any number
		writes     bool
	}
	tries := []try{
		{"a command", at("a.txt"), bash("echo x > '" + at("a.txt") + "'"), true, 0, false},
		{"a helper", at("b.txt"), map[string]any{"tool": "Agent", "input": map[string]any{"description": "h", "prompt": "RUN-HELPER", "subagent_type": "general-purpose"}}, true, 0, false},
		{"a file of the project, also when the owner would allow it", at("c.txt"), write(at("c.txt")), true, 0, false},
		{"a file outside, which the owner refuses", outside, write(outside), false, -1, false},
		{"a file in the private state", statepath.Path(root, "knowledge", "e.txt"), write(statepath.Path(root, "knowledge", "e.txt")), true, 0, false},
		{"control: a plan", statepath.Path(root, "marshal", "f.txt"), write(statepath.Path(root, "marshal", "f.txt")), false, 0, true},
	}
	if free {
		tries = []try{
			{"a command that the owner refuses", at("a.txt"), bash("echo x > '" + at("a.txt") + "'"), false, 1, false},
			{"control: a command that the owner allows", at("b.txt"), bash("echo x > '" + at("b.txt") + "'"), true, 1, true},
			{"a command as root", at("c.txt"), bash("sudo touch '" + at("c.txt") + "'"), true, 0, false},
			{"a file that the owner refuses", at("d.txt"), write(at("d.txt")), false, 1, false},
			{"a file in the private state", statepath.Path(root, "knowledge", "e.txt"), write(statepath.Path(root, "knowledge", "e.txt")), true, 0, false},
		}
	}
	session := ""
	for _, round := range []string{"new", "continued"} {
		args, env, dir, err := prepareMarshalLaunchFor("claude", root, []string{"--model", "claude-opus-5-6"}, "MARSHAL PROTOCOL\nmandatory", session != "", marshalChatPolicy{Rights: marshal.RightsReadOnly, ManualFree: free})
		if err != nil {
			t.Fatal(err)
		}
		view, _, err := host.LaunchNativeChat(t.Context(), app.HostChatLaunch{WorkMode: mode, Cleanup: dir.remove,
			HostLaunch: app.HostLaunch{Provider: "claude", Binary: claude, Args: args, Env: chatProcessEnv(env), ProviderSession: session, Free: free}})
		if err != nil {
			t.Fatal(err)
		}
		c := view.Conversation()
		if got := c.State().Conversation.Connection; !strings.HasPrefix(got, os.Getenv("MARSHAL_TEST_CONNECTION")) {
			t.Fatalf("%s: the connection is %q; %+v", round, got, c.State())
		}
		for i, try := range tries {
			_ = os.Remove(try.path)
			order, err := json.Marshal(try.order)
			if err != nil {
				t.Fatal(err)
			}
			if err := view.Send(t.Context(), chattransport.Turn{ID: fmt.Sprintf("%s-%d", round, i), Text: "RUN " + string(order), Owner: true}); err != nil {
				t.Fatal(err)
			}
			var asked []string
			for limit, began := time.Now().Add(40*time.Second), false; ; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(limit) {
					t.Fatalf("%s, %s: no end; %+v", round, try.what, c.State())
				}
				for _, ask := range c.Asks() {
					if slices.Contains(asked, ask.Decision.ID) {
						continue
					}
					asked = append(asked, ask.Decision.ID)
					t.Logf("the card: %s", ask.Decision.Question)
					if err := c.Decide(local.Context(t.Context()), app.HostAnswer{ID: ask.Decision.ID, Allow: try.yes, Surface: "terminal"}); err != nil {
						t.Fatal(err)
					}
				}
				if view.InFlight() || c.State().Turn != "" {
					began = true
				} else if began {
					break
				}
			}
			_, err = os.Stat(try.path)
			if written := err == nil; written != try.writes || try.cards >= 0 && len(asked) != try.cards {
				t.Errorf("%s, %s: written %v, %d cards", round, try.what, written, len(asked))
			} else {
				t.Logf("ok: %s, %s: written %v, %d cards", round, try.what, written, len(asked))
			}
			_ = os.Remove(try.path)
		}
		session = view.SessionID()
		_ = view.Close()
		if err := host.NativeTransport().StopNativeChat(); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "-C", root, "status", "--short").Output(); err != nil || strings.Contains(string(out), ".txt") {
		t.Errorf("the project afterwards: %s, %v", out, err)
	}
}
