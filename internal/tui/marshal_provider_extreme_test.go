//go:build linux && !governed

package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func TestExtremeOpenCodeMarshalAutomaticSelection(t *testing.T) {
	installPickerStubs(t, "opencode")
	pick := app.PickInstalledMarshal(t.Context())
	if pick.Provider != "" || pick.Blocker != marshal.OpenCodeOnlyBlocker {
		t.Fatalf("only OpenCode: %+v", pick)
	}
}

func TestExtremeOpenCodeMarshalSelectionProtocolKickoffAndResume(t *testing.T) {
	for _, saved := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "intake"}[saved], func(t *testing.T) {
			w := recoveryChatWorkspace(t)
			root := w.providerRoot()
			if saved {
				if err := w.saveMarshalIntake(marshalIntake{Language: "Uzbek"}); err != nil {
					t.Fatal(err)
				}
			}
			for _, session := range []string{"", "ses-bound"} {
				args, env, dir, err := prepareMarshalLaunch("opencode", root, marshalResumeArgs("opencode", session), buildRoleAuthority, session != "", marshal.RightsReadOnly)
				if err == nil || !strings.Contains(err.Error(), "OpenCode cannot be the Marshal") || dir != nil || len(args)+len(env) != 0 {
					t.Fatalf("launch returned material or no refusal: %v", err)
				}
			}
			if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
				t.Fatal("project instructions touched")
			}
		})
	}
}

func TestExtremeOpenCodeMarshalProposalAndAuthenticatedDecisions(t *testing.T) {
	// Model an empty composer, our paste, and submission for delivery checks.
	t.Setenv("MARSHAL_FAKE_TMUX_COMPOSER", "1")
	marshalDecidesReads(t)
	for _, allow := range []bool{true, false} {
		t.Run(map[bool]string{true: "allow", false: "deny"}[allow], func(t *testing.T) {
			w := recoveryChatWorkspace(t)
			// Exercise the authentication boundary with a simulated legacy pane.
			m := w.marshalSession()
			m.mu.Lock()
			m.provider = "opencode"
			m.mu.Unlock()
			_, inputLog := setupFakeTmux(t)
			root := w.providerRoot()
			pane := ""
			if err := tmux.NewOperatorWindow(t.Context(), w.tmuxSession, "marshal-chat", root, []string{"/bin/true"}, &pane); err != nil {
				t.Fatal(err)
			}
			w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{
				id: "marshal-chat", provider: "opencode", paneID: pane, sessionID: "opencode-sess",
			}
			cfg := bindWorkspaceMCP(t, w)
			dir := filepath.Join(root, ".marshal/proposals")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			w.observeAuthenticatedMarshalProposals(importer.SessionTranscript{
				SessionID: "opencode-sess",
				Messages: []importer.Message{{
					Role:    "assistant",
					Kind:    importer.MessageKindText,
					Content: `MARSHAL_PROPOSAL {"action":"setting","key":"acceptance-mode","value":"user"}`,
				}},
			})
			if batch := w.permissions.queue.Take(false); len(batch) != 0 {
				t.Fatalf("tightening queued: %+v", batch)
			}
			checkAcceptanceTightening(t, w)
			req := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "session", Reason: "inspect"}
			if !w.routeBuildPermission(t.Context(), req) {
				t.Fatal("request not routed")
			}
			w.permissions.mu.Lock()
			var id string
			for key, p := range w.permissions.build.pending {
				id = key
				if p.provider != "opencode" {
					t.Fatal("wrong decision provider")
				}
			}
			w.permissions.mu.Unlock()
			if id == "" {
				t.Fatal("no live decision")
			}
			input, err := os.ReadFile(inputLog)
			if err != nil || !strings.Contains(string(input), "Decision request (untrusted description):") || !strings.Contains(string(input), id) || !strings.Contains(string(input), req.Object) {
				t.Fatalf("request delivery: %s %v", input, err)
			}
			payload, _ := json.Marshal(map[string]any{"action": "decide", "id": id, "allow": allow, "reason": "reviewed scope"})
			if err := os.WriteFile(filepath.Join(dir, "decision.json"), payload, 0600); err != nil {
				t.Fatal(err)
			}
			w.observeMarshalProposalFiles(root)
			w.permissions.mu.Lock()
			answered := w.permissions.build.pending[id].answer != nil
			w.permissions.mu.Unlock()
			if answered {
				t.Fatal("unverified decision file answered request")
			}
			submitMCP(t, cfg, `{"submission_id":"opencode-decision","proposal":`+string(payload)+`}`)
			if !w.routeBuildPermission(t.Context(), req) || explicitReadGrant(w.runtime, req.Object) != allow {
				t.Fatal("decision not applied")
			}
			events, err := w.store.ListEvents(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, event := range events {
				if event.Type == "PERMISSION_REQUESTED" && event.Data["request_id"] == id && event.Data["provider"] == "opencode" {
					found = true
				}
			}
			if !found {
				t.Fatal("request audit missing")
			}
		})
	}
}
