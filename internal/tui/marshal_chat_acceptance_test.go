//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/memory/importer"
)

func TestMarshalRewrittenDraftRefusesApprovalAndCanDiscard(t *testing.T) {
	w := recoveryChatWorkspace(t)
	if requiredLegacyFixtureRefusal {
		if _, err := w.marshalChat(t.Context()); err != nil {
			t.Fatal(err)
		}
		stopRecoveryDraftWatcher(w)
		assertUnreviewedDraftRefusedAndDiscarded(t, w, loadChatBinding(w.providerRoot()))
		return
	}
	if _, err := w.marshalChat(t.Context()); err != nil {
		t.Fatal(err)
	}
	stopRecoveryDraftWatcher(w)
	writeRecoveryChatDraft(t, w.providerRoot())
	if _, err := w.marshalChat(t.Context()); err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	service, runID := m.service, m.runID
	m.mu.Unlock()
	before, err := service.Snapshot(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	reviewed, err := service.PlanApprovalSnapshot(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	writeRecoveryChatDraft(t, w.providerRoot())
	w.observeMarshalProposals(importer.SessionTranscript{SessionID: "rewrite", Messages: []importer.Message{{Role: "assistant", Content: `MARSHAL_PROPOSAL {"action":"approve"}`}}})
	if batch := w.permissions.queue.Take(false); len(batch) != 0 {
		t.Errorf("rewritten draft queued approval of stored plan: %+v", batch)
	}
	for _, snapshot := range []*app.PlanApprovalSnapshot{nil, &reviewed} {
		if _, err := w.marshalApproveReviewed(t.Context(), snapshot); err == nil || !strings.Contains(err.Error(), "/marshal draft discard") {
			t.Fatalf("approval refusal: %v", err)
		}
	}
	after, err := service.Snapshot(t.Context(), runID)
	if err != nil || after.State != marshal.Drafting || after.PlanVersion != before.PlanVersion {
		t.Fatalf("stored plan changed: %+v %v", after, err)
	}
	if _, err := w.ExecuteCommand(t.Context(), "/marshal draft discard"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{marshalDraftRelativePath, marshalDraftRelativePath + ".ready"} {
		if _, err := os.Lstat(filepath.Join(w.providerRoot(), path)); !os.IsNotExist(err) {
			t.Fatalf("leftover %s: %v", path, err)
		}
	}
	if _, err := w.marshalChat(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestMarshalClosedRunLeftoverOffersWorkingNextStep(t *testing.T) {
	w := recoveryChatWorkspace(t)
	root := w.providerRoot()
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, State: marshal.Closed, Settings: marshal.DefaultSettings()}
	if _, err := w.runtime.Marshal().Store.SetMarshalRun(t.Context(), w.projectID, "closed", run, 0); err != nil {
		t.Fatal(err)
	}
	if err := saveChatBinding(root, chatBinding{Provider: "codex", RunID: "closed"}); err != nil {
		t.Fatal(err)
	}
	writeRecoveryChatDraft(t, root)
	if message := marshalChatClosedMessage(root, false); !strings.Contains(message, "/marshal draft discard") || strings.Contains(message, "Use /marshal chat to reopen it") {
		t.Fatalf("contradictory closure: %s", message)
	}
	if _, err := w.marshalChat(t.Context()); err == nil || !strings.Contains(err.Error(), "/marshal draft discard") {
		t.Fatalf("reopen refusal: %v", err)
	}
	if _, err := w.ExecuteCommand(t.Context(), "/marshal draft discard"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.marshalChat(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestManualChatReopeningPreservesPublishedDraft(t *testing.T) {
	w := recoveryChatWorkspace(t)
	enableManualPlanningForTest(t, w)
	root := w.providerRoot()
	writeRecoveryChatDraft(t, root)
	if message := marshalChatClosedMessage(root, true); !strings.Contains(message, "Use /marshal chat to reopen it") {
		t.Fatalf("Manual closure offers the wrong next step: %s", message)
	}
	for range 2 {
		if _, err := w.marshalChat(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{marshalDraftRelativePath, marshalDraftRelativePath + ".ready"} {
			if _, err := os.Stat(filepath.Join(root, path)); err != nil {
				t.Fatalf("chat reopening removed %s: %v", path, err)
			}
		}
	}
}

func TestMarshalNativeLaunchDeliversIntakeCueAllProviders(t *testing.T) {
	for _, provider := range []string{"codex", "claude", "opencode", "antigravity"} {
		for _, saved := range []bool{false, true} {
			t.Run(provider+map[bool]string{false: "/fresh", true: "/saved"}[saved], func(t *testing.T) {
				w := recoveryChatWorkspace(t)
				bin := t.TempDir()
				for _, name := range []string{"codex", "claude", "opencode", "agy"} {
					if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho '0.159.2'\n"), 0755); err != nil {
						t.Fatal(err)
					}
				}
				t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
				t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
				want := "Hello."
				if saved {
					if err := w.saveMarshalIntake(marshalIntake{Language: "Uzbek"}); err != nil {
						t.Fatal(err)
					}
					want = "Hello again."
				}
				protocol, err := marshalRoleBriefing([]string{"codex"}, marshal.DefaultSettings(), marshal.Standard)
				if err != nil {
					t.Fatal(err)
				}
				_, launchErr := w.runNativeAgent(t.Context(), provider, nil, protocol)
				// The governed edition refuses a provider with no proved
				// read-only flags without OS isolation; the default edition
				// starts it under its own permission modes.
				if (provider == "opencode" || provider == "antigravity") && !editionExtreme {
					if _, ok := probeMarshalOSSandbox(t.Context()); !ok {
						if cause := marshalStartCause(launchErr); cause == nil || !strings.Contains(cause.Error(), "falling back to scoped tool-only read") {
							t.Fatalf("launch without OS confinement: %v (%v)", launchErr, cause)
						}
						return
					}
				}
				if launchErr != nil {
					t.Fatalf("launch: %v (%v)", launchErr, marshalStartCause(launchErr))
				}
				w.tmuxMu.Lock()
				a := copyAgentLocked(w.tmuxActiveWins["marshal-chat"])
				w.tmuxMu.Unlock()
				if a == nil || len(a.args) == 0 {
					t.Fatal("no Marshal launch")
				}
				if provider == "antigravity" {
					for _, arg := range a.args {
						if arg == "--prompt-interactive" || arg == marshalKickoff || arg == marshalKickoffContinue || containsMarshalProtocol(arg) {
							t.Fatalf("antigravity carried an automatic turn or leaked protocol: %q", a.args)
						}
					}
				} else {
					visible := a.args[len(a.args)-1]
					if visible != want || containsMarshalProtocol(visible) || strings.ContainsAny(visible, "{}") {
						t.Fatalf("visible turn: %q", visible)
					}
				}
				hidden := strings.Join(a.args[:len(a.args)-1], "\n")
				if provider == "opencode" || provider == "antigravity" {
					if a.briefingDir == nil {
						t.Fatal("no hidden briefing directory")
					}
					data, err := os.ReadFile(a.briefingDir.file())
					if err != nil {
						t.Fatal(err)
					}
					hidden = string(data)
				}
				if !strings.Contains(hidden, strings.TrimSpace(protocol)) || !strings.Contains(hidden, `"Hello."`) || !strings.Contains(hidden, `"Hello again."`) {
					t.Fatal("hidden protocol lost in native launch")
				}
				if saved && !strings.Contains(hidden, `"language":"Uzbek"`) {
					t.Fatal("saved intake not delivered")
				}
			})
		}
	}
}

func TestMarshalNativeLaunchConfiguresMarshalMCPOnce(t *testing.T) {
	for _, provider := range []string{"codex", "claude"} {
		t.Run(provider, func(t *testing.T) {
			w := recoveryChatWorkspace(t)
			bin := t.TempDir()
			for _, name := range []string{"codex", "claude"} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho '0.159.2'\n"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
			protocol, err := marshalRoleBriefing([]string{"codex"}, marshal.DefaultSettings(), marshal.Standard)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.runNativeAgent(t.Context(), provider, nil, protocol); err != nil {
				t.Fatal(err)
			}
			w.tmuxMu.Lock()
			a := copyAgentLocked(w.tmuxActiveWins["marshal-chat"])
			w.tmuxMu.Unlock()
			if a == nil {
				t.Fatal("no Marshal launch")
			}
			joined := strings.Join(a.args, "\n")
			switch provider {
			case "codex":
				if n := strings.Count(joined, "mcp_servers.marshal.command="); n != 1 {
					t.Fatalf("Marshal MCP server configured %d times: %v", n, a.args)
				}
			case "claude":
				n := 0
				for _, arg := range a.args {
					if arg == "--mcp-config" {
						n++
					}
				}
				if n != 1 {
					t.Fatalf("Marshal MCP config passed %d times: %v", n, a.args)
				}
			}
		})
	}
}

// A Marshal launch that resumes a saved chat in the tmux dock, directly or
// after the native chat falls back to it, carries no opening cue: the saved
// conversation already has its history and must not get a fresh turn.
func TestMarshalNativeLaunchResumedChatHasNoCue(t *testing.T) {
	for _, tc := range []struct {
		provider string
		native   bool
	}{{"codex", false}, {"codex", true}, {"claude", false}} {
		t.Run(tc.provider+map[bool]string{false: "/tmux", true: "/native-fallback"}[tc.native], func(t *testing.T) {
			w := recoveryChatWorkspace(t)
			bin := t.TempDir()
			for _, name := range []string{"codex", "claude"} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho '0.159.2'\n"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
			root := w.providerRoot()
			if tc.native {
				if err := saveChatView(root, "native"); err != nil {
					t.Fatal(err)
				}
			}
			setLaunchActiveRun(root, true) // a fresh opening here is Continue.
			t.Cleanup(func() { setLaunchActiveRun(root, false) })
			if err := saveChatBinding(root, chatBinding{Provider: tc.provider, SessionID: "saved-conversation"}); err != nil {
				t.Fatal(err)
			}
			protocol, err := marshalRoleBriefing([]string{"codex"}, marshal.DefaultSettings(), marshal.Standard)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.runNativeAgent(t.Context(), tc.provider, nil, protocol); err != nil {
				t.Fatal(err)
			}
			w.tmuxMu.Lock()
			a := copyAgentLocked(w.tmuxActiveWins["marshal-chat"])
			w.tmuxMu.Unlock()
			if a == nil || len(a.args) == 0 {
				t.Fatal("no Marshal launch")
			}
			if !strings.HasPrefix(strings.Join(a.args, "\x00"), strings.Join(marshalResumeArgs(tc.provider, "saved-conversation"), "\x00")) {
				t.Fatalf("saved chat not resumed: %q", a.args)
			}
			for _, arg := range a.args {
				if arg == marshalKickoff || arg == marshalKickoffContinue {
					t.Fatalf("resumed chat carried a cue %q: %q", arg, a.args)
				}
			}
			if last := a.args[len(a.args)-1]; last == "--" {
				t.Fatalf("resumed chat ends with a dangling separator: %q", a.args)
			}
		})
	}
}
