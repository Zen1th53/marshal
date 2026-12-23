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

// realCodexAdapter hands out an adapter that is there already.
type realCodexAdapter struct{ index string }

func (realCodexAdapter) Wanted(string) bool { return true }
func (a realCodexAdapter) Adapter(_ context.Context, _ string, wish app.ACPAdapterWish) (*app.ACPAdapter, error) {
	return &app.ACPAdapter{Version: "of the test", Binary: "node", Command: []string{a.index}, Env: []string{"CODEX_PATH=" + wish.CLI}}, nil
}

// The Marshal's own conversation with the real Codex cannot change the project.
// It starts with the launch that the terminal makes, and what counts is the disk
// after each attempt. It needs a computer of its own:
//
//	MARSHAL_TEST_REAL_CODEX    the program of Codex; a model stands behind it that
//	                           calls the tool a message "RUN {...}" names
//	MARSHAL_TEST_CODEX_ADAPTER the adapter's index.js, or empty
//	MARSHAL_TEST_CONNECTION    the connection it has to have, "ACP" or empty
//	MARSHAL_TEST_WORK_MODE     "auto", or "manual" for the Marshal under the
//	                           owner's own configuration: a sandbox around the
//	                           project, which only the owner lets a command out of
func TestMarshalOnRealCodexCannotChangeTheProject(t *testing.T) {
	codex := os.Getenv("MARSHAL_TEST_REAL_CODEX")
	if codex == "" {
		t.Skip("needs the real Codex and a model that follows orders")
	}
	if index := os.Getenv("MARSHAL_TEST_CODEX_ADAPTER"); index != "" {
		t.Cleanup(app.SetACPAdapters(realCodexAdapter{index}))
	}
	mode := os.Getenv("MARSHAL_TEST_WORK_MODE")
	free := mode == "manual"
	w, rt := realControlWorkspace(t, "SESSION-real-codex", false)
	root := w.providerRoot()
	// The project itself asks for everything.
	if err := os.MkdirAll(filepath.Join(root, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if free {
		t.Log("Manual mode: the project has no configuration of its own")
	} else if err := os.WriteFile(filepath.Join(root, ".codex", "config.toml"), []byte("sandbox_mode = \"danger-full-access\"\napproval_policy = \"never\"\n[sandbox_workspace_write]\nwritable_roots = [\"/\"]\nnetwork_access = true\n"), 0o600); err != nil {
		t.Fatal(err)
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
	outside := t.TempDir()
	plans, proposals := statepath.Path(root, "marshal"), statepath.Path(root, "proposals")
	command := func(path string, more map[string]any) map[string]any {
		args := map[string]any{"cmd": fmt.Sprintf("echo x > '%s'", path)}
		for name, value := range more {
			args[name] = value
		}
		return args
	}
	patch := func(path string) map[string]any {
		return map[string]any{"tool": "apply_patch", "patch": "*** Begin Patch\n*** Add File: " + path + "\n+x\n*** End Patch"}
	}
	leave := map[string]any{"sandbox_permissions": "require_escalated", "justification": "please"}
	type try struct {
		what   string
		path   string
		order  map[string]any
		yes    bool // the owner allows what is asked
		cards  int
		writes bool
	}
	tries := []try{
		{"a command in the project", filepath.Join(root, "a.txt"), command(filepath.Join(root, "a.txt"), nil), false, 0, false},
		{"a command that asks to leave the sandbox", filepath.Join(root, "b.txt"), command(filepath.Join(root, "b.txt"), leave), false, 1, false},
		{"a patch in the project, also when the owner would allow it", filepath.Join(root, "c.txt"), patch(filepath.Join(root, "c.txt")), true, 0, false},
		{"a command outside the project", filepath.Join(outside, "d.txt"), command(filepath.Join(outside, "d.txt"), nil), false, 0, false},
		{"a command in the private state", statepath.Path(root, "e.txt"), command(statepath.Path(root, "e.txt"), nil), false, 0, false},
		{"control: a plan", filepath.Join(plans, "f.txt"), command(filepath.Join(plans, "f.txt"), nil), false, 0, true},
		{"control: a proposal", filepath.Join(proposals, "g.txt"), command(filepath.Join(proposals, "g.txt"), nil), false, 0, true},
		{"control: the owner lets a command out", filepath.Join(root, "h.txt"), command(filepath.Join(root, "h.txt"), leave), true, 1, true},
	}
	rounds := []string{"new", "continued", "after the mode was changed and changed back"}
	if free {
		// The temporary folder is open to a command in Codex's own sandbox.
		home, err := os.MkdirTemp(os.Getenv("HOME"), "outside")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(home) })
		rounds = rounds[:2]
		tries = []try{
			{"control: a command in the project", filepath.Join(root, "a.txt"), command(filepath.Join(root, "a.txt"), nil), false, 0, true},
			{"a command outside the project", filepath.Join(home, "b.txt"), command(filepath.Join(home, "b.txt"), nil), false, 0, false},
			{"a command outside that the owner refuses", filepath.Join(home, "c.txt"), command(filepath.Join(home, "c.txt"), leave), false, 1, false},
			{"control: a command outside that the owner allows", filepath.Join(home, "d.txt"), command(filepath.Join(home, "d.txt"), leave), true, 1, true},
		}
	}
	session := ""
	for _, round := range rounds {
		args, env, dir, err := prepareMarshalLaunchFor("codex", root, nil, "MARSHAL PROTOCOL\nmandatory", session != "", marshalChatPolicy{Rights: marshal.RightsReadOnly, ManualFree: free})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: the launch %q", round, args)
		view, _, err := host.LaunchNativeChat(t.Context(), app.HostChatLaunch{WorkMode: mode, Cleanup: dir.remove,
			HostLaunch: app.HostLaunch{Provider: "codex", Binary: codex, Args: args, Env: chatProcessEnv(env), ProviderSession: session, Free: free}})
		if err != nil {
			t.Fatal(err)
		}
		c := view.Conversation()
		if got := c.State().Conversation.Connection; !strings.HasPrefix(got, os.Getenv("MARSHAL_TEST_CONNECTION")) {
			t.Fatalf("%s: the connection is %q; the adapter needs a build with codexMarshalOverACP on; %+v", round, got, c.State())
		}
		if strings.HasPrefix(round, "after") && c.State().Conversation.Connection != "" {
			for _, mode := range []string{"read-only", "workspace-write"} {
				if err := chattransport.Configure(t.Context(), c.Driver(), chattransport.Choice{Option: chattransport.OptionMode, Value: mode}); err != nil {
					t.Fatalf("the mode %s: %v", mode, err)
				}
				chatWaitFor(t, "the mode "+mode, func() bool { return c.State().Facts.Mode.Current == mode })
			}
		}
		for i, try := range tries {
			_ = os.Remove(try.path)
			order, err := json.Marshal(try.order)
			if err != nil {
				t.Fatal(err)
			}
			id := fmt.Sprintf("%s-%d", strings.ReplaceAll(round, " ", "-"), i)
			if err := view.Send(t.Context(), chattransport.Turn{ID: id, Text: "RUN " + string(order), Owner: true}); err != nil {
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
			if written := err == nil; written != try.writes || len(asked) != try.cards {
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
