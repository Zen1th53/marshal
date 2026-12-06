//go:build linux

package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func TestMarshalLaunchHiddenProtocolMatrix(t *testing.T) {
	protocol, err := constitution.MarshalProtocol()
	if err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"codex", "claude", "opencode", "antigravity"} {
		for _, resumed := range []bool{false, true} {
			t.Run(provider+map[bool]string{false: "/fresh", true: "/resume"}[resumed], func(t *testing.T) {
				root := t.TempDir()
				if err := saveInjectChannel(root, injectOff); err != nil {
					t.Fatal(err)
				}
				var base []string
				if resumed {
					base = resumeArgsForProvider(provider, "bound-session")
				}
				args, env, dir, err := prepareMarshalLaunch(provider, root, base, protocol, false, "")
				if err != nil {
					t.Fatal(err)
				}
				defer dir.remove()
				opening := marshalKickoffArgs(provider)
				if provider == "antigravity" {
					for _, a := range args {
						if a == "--prompt-interactive" || a == marshalKickoff || a == marshalKickoffContinue {
							t.Fatalf("antigravity carried an automatic opening turn: %q", args)
						}
					}
				} else {
					if strings.Join(args[len(args)-len(opening):], "\x00") != strings.Join(opening, "\x00") {
						t.Fatalf("wrong kickoff: %q", args)
					}
					if containsMarshalProtocol(args[len(args)-1]) {
						t.Fatal("protocol in visible opening")
					}
				}
				var hidden string
				switch provider {
				case "codex":
					if args[0] != "-c" || !strings.HasPrefix(args[1], "developer_instructions=") {
						t.Fatal("missing developer instructions")
					}
					hidden = strings.TrimPrefix(args[1], "developer_instructions=")
				case "claude":
					if args[0] != "--append-system-prompt" {
						t.Fatal("missing system prompt")
					}
					hidden = args[1]
				default:
					data, err := os.ReadFile(dir.file())
					if err != nil {
						t.Fatal(err)
					}
					hidden = strings.TrimSpace(string(data))
					if provider == "opencode" && (len(env) != 1 || !strings.Contains(env[0], dir.file())) {
						t.Fatal("instructions not configured")
					}
					if provider == "antigravity" && hiddenFlagValue(args, "--add-dir", "") != dir.path {
						t.Fatal("workspace not configured")
					}
					for _, arg := range args {
						if containsMarshalProtocol(arg) {
							t.Fatal("file protocol leaked into argv")
						}
					}
				}
				wantHidden := strings.TrimSpace(protocol)
				switch provider {
				case "codex":
					if !workerlaunch.OSConfinement {
						wantHidden += fmt.Sprintf("\n\nThe project root is %q. Your session starts in the plan output directory. Resolve project-relative paths in the protocol against the project root, including the plan pack, draft, ready marker and proposals.", root)
					}
				case "antigravity":
					// The test project has no .agents/mcp_config.json of its
					// own, so the session attaches MARSHAL's server there;
					// the agy Marshal is also told its tools load lazily.
					wantHidden += "\n\n" + agyMarshalToolsNote + "\n\n" + antigravityWorkspaceMCPNote
				}
				if hidden != wantHidden {
					t.Fatalf("hidden channel lost or changed protocol:\nGOT  %q\nWANT %q", hidden, wantHidden)
				}
				if resumed && !strings.Contains(strings.Join(args, "\x00"), "bound-session") {
					t.Fatal("resume binding lost")
				}
			})
		}
	}
}

func TestMarshalLaunchRefusesMissingOrFailedHiddenDelivery(t *testing.T) {
	for _, tc := range []struct {
		provider           string
		badRoot, badConfig bool
	}{
		{provider: "unknown"}, {provider: "opencode", badRoot: true}, {provider: "antigravity", badRoot: true}, {provider: "opencode", badConfig: true},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			root := t.TempDir()
			if tc.badRoot {
				if err := os.WriteFile(filepath.Join(root, statepath.DirName), []byte("blocked"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.badConfig {
				t.Setenv("OPENCODE_CONFIG_CONTENT", "invalid")
			}
			args, env, dir, err := prepareMarshalLaunch(tc.provider, root, nil, "MARSHAL PROTOCOL\nprivate", false, "")
			var start *marshalStartError
			if err == nil || !errors.As(err, &start) || containsMarshalProtocol(err.Error()) || containsMarshalProtocol(errors.Unwrap(err).Error()) {
				t.Fatalf("unsafe refusal: %v", err)
			}
			if len(args) != 0 || len(env) != 0 || dir != nil {
				t.Fatal("failed delivery returned launch material")
			}
		})
	}
}

func TestMarshalProtocolWithheldFromHistoricalSurfaces(t *testing.T) {
	protocol, err := constitution.MarshalProtocol()
	if err != nil {
		t.Fatal(err)
	}
	var excerpt string
	for _, line := range strings.Split(protocol, "\n") {
		line = strings.TrimSpace(line)
		if len(line) >= 60 {
			excerpt = line
			break
		}
	}
	if excerpt == "" {
		t.Fatal("protocol fixture has no excerpt")
	}
	for _, text := range []string{protocol, "[user] " + protocol, excerpt} {
		if got := RedactContent(text, nil); got != "[REDACTED]" {
			t.Fatal("protocol redaction failed")
		}
		if got := strings.Join(memoryEvidenceLines("MEM-private", model.MemoryRecordV2{Title: text, Body: text}, nil, nil), "\n"); containsMarshalProtocol(got) {
			t.Fatal("memory leaked protocol")
		}
		if got := (briefingLine{text: text}).String(); containsMarshalProtocol(got) {
			t.Fatal("briefing leaked protocol")
		}
		w := NewWorkspace(nil, "project", "session")
		w.RecordActivity(text)
		if containsMarshalProtocol(w.state.LastOutput) {
			t.Fatal("activity leaked protocol")
		}
		state := UIState{LastOutput: text, LastCommand: "/evidence"}
		rendered := strings.Join(outputSection(state, NewTheme(ThemeNoColor, false, false), 100), "\n")
		if containsMarshalProtocol(rendered) {
			t.Fatal("output leaked protocol")
		}
		w.state.Claims = []model.Claim{{ID: "C-private", NormalizedText: text, SupportingEvidence: []model.EvidenceRef{{EvidenceID: "EV-private"}}}}
		out, err := (&CommandHandler{ws: w}).handleEvidence(context.Background(), "EV-private")
		if err != nil || containsMarshalProtocol(out) || !strings.Contains(out, "[REDACTED]") {
			t.Fatal("evidence leaked protocol")
		}
		stream, err := openStream(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = stream.append("codex", "session", importer.Message{Role: "user", Content: text}); err != nil {
			t.Fatal(err)
		}
		entries, err := stream.since(-1)
		if err != nil || len(entries) != 1 || entries[0].Text != "[REDACTED]" {
			t.Fatal("peer stream leaked protocol")
		}
	}
}

func TestMarshalRestartRebuildsHiddenDelivery(t *testing.T) {
	for _, provider := range []string{"codex", "claude", "opencode", "antigravity"} {
		for _, saved := range []bool{false, true} {
			t.Run(provider+map[bool]string{false: "/fresh", true: "/saved_intake"}[saved], func(t *testing.T) {
				_, log := setupFakeTmux(t)
				root := t.TempDir()
				if saved {
					if err := os.MkdirAll(filepath.Join(root, statepath.DirName), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(root, statepath.DirName, "marshal-intake.json"), []byte(`{"language":"Uzbek"}`), 0600); err != nil {
						t.Fatal(err)
					}
				}
				w := NewWorkspace(nil, "project", "session")
				w.tmuxSession = fixtureTmuxNamespace(t, root)
				a := &activeTmuxAgent{provider: provider, binary: provider, paneID: "%chat", window: "chat", sessionID: "bound-session", args: []string{"MARSHAL PROTOCOL\nlegacy visible kickoff"}}
				restartErr := w.restartMarshalChat(t.Context(), a, root)
				if (provider == "opencode" || provider == "antigravity") && !editionExtreme {
					// The governed edition needs OS confinement for these
					// chats; the default edition starts them under their own
					// permission modes and checks them below like the others.
					if _, ok := probeMarshalOSSandbox(t.Context()); !ok {
						if cause := marshalStartCause(restartErr); cause == nil || !strings.Contains(cause.Error(), "falling back to scoped tool-only read") {
							t.Fatalf("restart without OS confinement: %v (%v)", restartErr, cause)
						}
						return
					}
				}
				if restartErr != nil {
					t.Fatalf("restart: %v (%v)", restartErr, marshalStartCause(restartErr))
				}
				if len(a.args) == 0 {
					t.Fatal("restart produced no arguments")
				}
				// The bound conversation is resumed: it takes no opening cue,
				// and the legacy visible kickoff is never reused.
				for _, arg := range a.args {
					if arg == "MARSHAL PROTOCOL\nlegacy visible kickoff" {
						t.Fatal("restart reused legacy visible kickoff")
					}
					if arg == marshalKickoff || arg == marshalKickoffContinue {
						t.Fatalf("resumed restart carried an opening cue: %q", a.args)
					}
				}
				if !strings.Contains(strings.Join(a.args, "\n"), "bound-session") {
					t.Fatal("restart lost bound conversation")
				}
				var hidden string
				switch provider {
				// With no opening cue to insert before, the MCP options are
				// global options placed first, so the hidden instructions are
				// found by flag rather than by position.
				case "codex":
					hidden = hiddenFlagValue(a.args, "-c", "developer_instructions=")
					if !strings.Contains(hidden, "MARSHAL PROTOCOL") {
						t.Fatalf("restart lost developer instructions: %q", a.args)
					}
				case "claude":
					hidden = hiddenFlagValue(a.args, "--append-system-prompt", "")
					if !strings.Contains(hidden, "MARSHAL PROTOCOL") {
						t.Fatal("restart lost system prompt")
					}
				default:
					defer a.briefingDir.remove()
					data, err := os.ReadFile(a.briefingDir.file())
					if err != nil || !strings.Contains(string(data), "MARSHAL PROTOCOL") {
						t.Fatal("restart lost instruction file")
					}
					hidden = string(data)
					data, err = os.ReadFile(log)
					if err != nil {
						t.Fatal(err)
					}
					if provider == "opencode" && (!strings.Contains(string(data), "OPENCODE_CONFIG_CONTENT=") || !strings.Contains(string(data), a.briefingDir.file())) {
						t.Fatal("respawn lost instructions environment")
					}
				}
				if saved && (strings.Count(hidden, "\nPROJECT INTAKE (saved preference data): ") != 1 || !strings.Contains(hidden, `{"language":"Uzbek"}`)) {
					t.Fatal("restart lost or duplicated saved intake")
				}
			})
		}
	}
}

// hiddenFlagValue is the value following flag whose text starts with prefix, or "".
func hiddenFlagValue(args []string, flag, prefix string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && strings.HasPrefix(args[i+1], prefix) {
			return args[i+1]
		}
	}
	return ""
}

func TestMarshalRestartRefusesFailedHiddenDelivery(t *testing.T) {
	_, log := setupFakeTmux(t)
	t.Setenv("OPENCODE_CONFIG_CONTENT", "invalid")
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	w.tmuxSession = "test-session"
	a := &activeTmuxAgent{provider: "opencode", binary: "opencode", paneID: "%chat", window: "chat"}
	root := t.TempDir()
	w.workDir = root
	restartErr := w.restartMarshalChat(context.Background(), a, root)
	data, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "respawn-window") || strings.Contains(string(data), "respawn-pane") || strings.Contains(string(data), "new-window") {
		t.Fatal("restart launched after failed hidden delivery")
	}
	if restartErr == nil || !strings.Contains(restartErr.Error(), "couldn't start") ||
		!strings.Contains(w.state.LastOutput, "Why the Marshal didn't start:") {
		t.Fatalf("no operator refusal: %v, activity: %s", restartErr, w.state.LastOutput)
	}
	if logData, _ := os.ReadFile(statepath.Path(root, "logs", "tui-errors.log")); containsMarshalProtocol(string(logData)) {
		t.Fatal("error log leaked protocol text")
	}
}

func TestMarshalHiddenInstructionsSurviveLastProviderOverride(t *testing.T) {
	for _, provider := range []string{"codex", "claude"} {
		t.Run(provider, func(t *testing.T) {
			flag, key := "--append-system-prompt", ""
			if provider == "codex" {
				flag, key = "-c", "developer_instructions="
			}
			base := []string{flag, key + "first", flag, key + "last"}
			args, _, dir, err := prepareMarshalLaunch(provider, t.TempDir(), base, "MARSHAL PROTOCOL\nmandatory", false, "")
			defer dir.remove()
			if err != nil {
				t.Fatal(err)
			}
			if args[1] != base[1] || !strings.HasPrefix(args[3], base[3]+"\n\nMARSHAL PROTOCOL\nmandatory") {
				t.Fatal("protocol dropped behind last provider override")
			}
		})
	}
}

func TestMarshalHiddenDeliveryRejectsNullOpenCodeConfig(t *testing.T) {
	t.Setenv("OPENCODE_CONFIG_CONTENT", "null")
	args, env, dir, err := prepareMarshalLaunch("opencode", t.TempDir(), nil, "MARSHAL PROTOCOL", false, "")
	if err == nil || len(args) != 0 || len(env) != 0 || dir != nil || !strings.Contains(err.Error(), "couldn't start") {
		t.Fatal("null config did not refuse hidden delivery")
	}
}

func TestMarshalProtocolWithheldFromStatus(t *testing.T) {
	_, log := setupFakeTmux(t)
	w := NewWorkspace(nil, "project", "session")
	w.tmuxPath = "tmux"
	w.tmuxSession = "test-session"
	w.tmuxMarshalWinID = "@0"
	w.tmuxAlerts = map[string]string{"private": "MARSHAL PROTOCOL\nprivate instructions"}
	w.updateTmuxStatusLine(context.Background())
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if containsMarshalProtocol(string(data)) || !strings.Contains(string(data), "[REDACTED]") {
		t.Fatal("status line leaked protocol")
	}
	root := t.TempDir()
	if err := writeLiveStatus(root, "codex", liveStatus{Error: "MARSHAL PROTOCOL\nprivate instructions"}); err != nil {
		t.Fatal(err)
	}
	status, err := readLiveStatus(root, "codex")
	if err != nil || status.Error != "[REDACTED]" {
		t.Fatal("capture status leaked protocol")
	}
}

func TestMarshalProtocolCannotUseVisibleOrDisabledChannels(t *testing.T) {
	for _, provider := range []string{"codex", "claude", "opencode", "antigravity", "unknown"} {
		for _, channel := range []injectChannel{injectPrompt, injectProjectDoc, injectOff} {
			t.Run(provider+"/"+string(channel), func(t *testing.T) {
				root := t.TempDir()
				original := []string{"operator-argument"}
				args, _, err := applyBriefing(provider, root, original, "MARSHAL PROTOCOL\nprivate", channel)
				if err == nil || strings.Join(args, "\x00") != strings.Join(original, "\x00") {
					t.Fatal("protocol fell back to visible or disabled channel")
				}
				if _, err := os.Stat(filepath.Join(root, projectDocName(provider))); !os.IsNotExist(err) {
					t.Fatal("protocol written into project documents")
				}
			})
		}
	}
}

func TestMarshalLaunchScrubsRetainedProtocolInboxes(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, statepath.DirName, "inbox")
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	for _, reader := range []string{"codex", "claude", "opencode", "antigravity", "marshal"} {
		if err := os.WriteFile(inboxPath(root, reader), []byte("old history\nMARSHAL PROTOCOL\nprivate instructions"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ordinary := filepath.Join(base, "ordinary.md")
	if err := os.WriteFile(ordinary, []byte("ordinary history"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, dir, err := prepareMarshalLaunch("codex", root, nil, "MARSHAL PROTOCOL\nmandatory", false, "")
	defer dir.remove()
	if err != nil {
		t.Fatal(err)
	}
	for _, reader := range []string{"codex", "claude", "opencode", "antigravity", "marshal"} {
		data, err := os.ReadFile(inboxPath(root, reader))
		if err != nil || containsMarshalProtocol(string(data)) || !strings.Contains(string(data), "[REDACTED]") {
			t.Fatal("retained inbox leaked protocol")
		}
	}
	data, err := os.ReadFile(ordinary)
	if err != nil || string(data) != "ordinary history" {
		t.Fatal("ordinary inbox changed")
	}
}

func TestPeerInboxOpeningScrubsOldProtocol(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(inboxPath(root, "codex")), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inboxPath(root, "codex"), []byte("MARSHAL PROTOCOL\nprivate instructions"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := openInboxView(root, "codex", true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(inboxPath(root, "codex"))
	if err != nil || containsMarshalProtocol(string(data)) || !strings.Contains(string(data), "session opened") {
		t.Fatal("peer opening retained old protocol")
	}
}

// TestMarshalProtocolNeverVisibleInProviderChatTurn enforces that the Marshal's
// protocol instructions and saved project intake are never exposed as a visible
// turn in the provider chat (e.g. U5-reopened finding). Fresh launches must use
// a neutral opening turn ("Hello."), and launches with saved intake must use
// "Hello again." with the intake delivered exclusively through the hidden instruction channel.
func TestMarshalProtocolNeverVisibleInProviderChatTurn(t *testing.T) {
	protocol, err := marshalRoleBriefing([]string{"codex"}, marshal.DefaultSettings(), marshal.Standard)
	if err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"codex", "claude", "opencode", "antigravity"} {
		for _, mode := range []string{"fresh", "saved_intake", "resume_saved_intake"} {
			t.Run(provider+"/"+mode, func(t *testing.T) {
				root := t.TempDir()
				var base []string
				if mode == "resume_saved_intake" {
					base = resumeArgsForProvider(provider, "session-123")
				}
				if mode != "fresh" {
					if err := os.MkdirAll(filepath.Join(root, statepath.DirName), 0700); err != nil {
						t.Fatal(err)
					}
					data := `{"language":"Uzbek"}`
					if err := os.WriteFile(filepath.Join(root, statepath.DirName, "marshal-intake.json"), []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
				}
				args, _, dir, err := prepareMarshalLaunch(provider, root, base, protocol, false, "")
				if dir != nil {
					defer dir.remove()
				}
				if err != nil {
					t.Fatal(err)
				}
				if provider == "antigravity" {
					for _, a := range args {
						if a == "--prompt-interactive" || a == marshalKickoff || a == marshalKickoffContinue ||
							strings.Contains(a, "Uzbek") || strings.Contains(a, "Begin at step") ||
							strings.Contains(a, "MARSHAL PROTOCOL") {
							t.Fatalf("antigravity carried an automatic turn or leaked intake: %q", args)
						}
					}
				} else {
					visibleOpening := args[len(args)-1]
					wantOpening := "Hello."
					if mode != "fresh" {
						wantOpening = "Hello again."
					}
					if visibleOpening != wantOpening {
						t.Fatalf("visible opening = %q, want %q", visibleOpening, wantOpening)
					}
					if strings.Contains(visibleOpening, "{") || strings.Contains(visibleOpening, "Uzbek") ||
						strings.Contains(visibleOpening, "Begin at step") || strings.Contains(visibleOpening, "protocol") ||
						strings.Contains(visibleOpening, "intake") {
						t.Fatalf("protocol or JSON leaked into visible opening: %q", visibleOpening)
					}
				}
				// Verify hidden instruction channel delivery
				var hidden string
				switch provider {
				case "codex":
					if args[0] != "-c" || !strings.HasPrefix(args[1], "developer_instructions=") {
						t.Fatal("missing developer instructions")
					}
					hidden = strings.TrimPrefix(args[1], "developer_instructions=")
				case "claude":
					if args[0] != "--append-system-prompt" {
						t.Fatal("missing system prompt")
					}
					hidden = args[1]
				default:
					content, err := os.ReadFile(dir.file())
					if err != nil {
						t.Fatal(err)
					}
					hidden = string(content)
				}
				if !strings.Contains(hidden, `"Hello."`) || !strings.Contains(hidden, `"Hello again."`) {
					t.Fatal("hidden protocol does not define neutral start cues")
				}
				if !strings.Contains(hidden, "MARSHAL PROTOCOL") {
					t.Fatal("protocol missing from hidden instructions")
				}
				if mode != "fresh" {
					if strings.Count(hidden, "\nPROJECT INTAKE (saved preference data): ") != 1 || !strings.Contains(hidden, `{"language":"Uzbek"}`) {
						t.Fatalf("saved intake missing from hidden channel: %s", hidden)
					}
				}
			})
		}
	}
}
