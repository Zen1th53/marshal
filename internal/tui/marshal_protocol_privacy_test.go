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
				if provider == "opencode" {
					if err == nil || !strings.Contains(err.Error(), "OpenCode cannot be the Marshal") || dir != nil || len(args) != 0 || len(env) != 0 {
						t.Fatalf("unsafe OpenCode launch: %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				defer dir.remove()
				if turn := openingTurnArg(args); turn != "" {
					t.Fatalf("%s carried an automatic opening turn %q: %q", provider, turn, args)
				}
				var hidden string
				switch provider {
				case "codex":
					if hidden = hiddenInstructionArg(provider, args); hidden == "" {
						t.Fatal("missing developer instructions")
					}
				case "claude":
					if hidden = hiddenInstructionArg(provider, args); hidden == "" {
						t.Fatal("missing system prompt")
					}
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
	providers := []string{"codex", "claude"}
	if !editionExtreme {
		providers = providers[:1] // Claude cannot be this edition's Marshal yet.
	}
	for _, provider := range providers {
		for _, saved := range []bool{false, true} {
			t.Run(provider+map[bool]string{false: "/fresh", true: "/saved_intake"}[saved], func(t *testing.T) {
				w := NewWorkspace(nil, "project", "session")
				stubRoleModels(t, w, "codex", "claude")
				started := drawnChats(t, w)
				root := w.providerRoot()
				if saved {
					if err := os.WriteFile(filepath.Join(root, statepath.DirName, "marshal-intake.json"), []byte(`{"language":"Uzbek"}`), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if err := saveDefaultProvider(root, provider); err != nil {
					t.Fatal(err)
				}
				if err := saveChatBinding(root, chatBinding{Provider: provider, SessionID: "bound-session", Args: []string{"MARSHAL PROTOCOL\nlegacy visible kickoff"}}); err != nil {
					t.Fatal(err)
				}
				if err := w.startMarshalChat(t.Context(), root); err != nil {
					t.Fatalf("start: %v (%v)", err, marshalStartCause(err))
				}
				session := started()[0].session
				if session.SessionID != "bound-session" {
					t.Fatalf("start lost the bound conversation: %q", session.SessionID)
				}
				// The bound conversation is resumed: it takes no opening cue,
				// and the legacy visible kickoff is never reused.
				for _, arg := range session.Args {
					if arg == "MARSHAL PROTOCOL\nlegacy visible kickoff" || arg == marshalKickoff || arg == marshalKickoffContinue {
						t.Fatalf("a resumed chat carried an opening cue: %q", session.Args)
					}
				}
				flag, prefix := "-c", "developer_instructions="
				if provider == "claude" {
					flag, prefix = "--append-system-prompt", ""
				}
				hidden := hiddenFlagValue(session.Args, flag, prefix)
				if !strings.Contains(hidden, "MARSHAL PROTOCOL") {
					t.Fatalf("start lost the hidden instructions: %q", session.Args)
				}
				if saved && (strings.Count(hidden, "\nPROJECT INTAKE (saved preference data): ") != 1 || !strings.Contains(hidden, `{"language":"Uzbek"}`)) {
					t.Fatal("start lost or duplicated saved intake")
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
			// The edition may add its own launch settings around the
			// provider's, so find the two overrides by value, not by place.
			first, last := -1, -1
			for i, arg := range args {
				if arg == base[1] {
					first = i
				}
				if strings.HasPrefix(arg, base[3]) {
					last = i
				}
			}
			if first < 0 || last < first || !strings.HasPrefix(args[last], base[3]+"\n\nMARSHAL PROTOCOL\nmandatory") {
				t.Fatalf("protocol dropped behind last provider override: %q", args)
			}
		})
	}
}

func TestMarshalHiddenDeliveryRejectsNullOpenCodeConfig(t *testing.T) {
	t.Setenv("OPENCODE_CONFIG_CONTENT", "null")
	args, env, dir, err := prepareMarshalLaunch("opencode", t.TempDir(), nil, "MARSHAL PROTOCOL", false, "")
	// v0.8.14: "The Marshal chat could not start: …" (marshalStartError).
	if err == nil || len(args) != 0 || len(env) != 0 || dir != nil || !strings.Contains(err.Error(), "The Marshal chat could not start") {
		t.Fatalf("null config did not refuse hidden delivery: %v", err)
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
// turn in the provider chat. A launch carries no opening turn at all, fresh or
// with saved intake: the hidden instructions say the chat opens empty, define no
// opening cue, and are the only place the saved intake is delivered.
func TestMarshalProtocolNeverVisibleInProviderChatTurn(t *testing.T) {
	protocol, err := marshalRoleBriefing([]string{"codex"}, marshal.DefaultSettings())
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
				if provider == "opencode" {
					if err == nil || !strings.Contains(err.Error(), "OpenCode cannot be the Marshal") || dir != nil || len(args) != 0 {
						t.Fatalf("unsafe OpenCode launch: %v", err)
					}
					return
				}
				if dir != nil {
					defer dir.remove()
				}
				if err != nil {
					t.Fatal(err)
				}
				if turn := openingTurnArg(args); turn != "" {
					t.Fatalf("%s carried an automatic turn %q: %q", provider, turn, args)
				}
				if provider == "opencode" || provider == "antigravity" {
					for _, a := range args {
						if strings.Contains(a, "Uzbek") || strings.Contains(a, "Begin at step") || strings.Contains(a, "MARSHAL PROTOCOL") {
							t.Fatalf("%s leaked intake or protocol into argv: %q", provider, args)
						}
					}
				}
				// Verify hidden instruction channel delivery
				var hidden string
				switch provider {
				case "codex":
					if hidden = hiddenInstructionArg(provider, args); hidden == "" {
						t.Fatal("missing developer instructions")
					}
				case "claude":
					if hidden = hiddenInstructionArg(provider, args); hidden == "" {
						t.Fatal("missing system prompt")
					}
				default:
					content, err := os.ReadFile(dir.file())
					if err != nil {
						t.Fatal(err)
					}
					hidden = string(content)
				}
				if !strings.Contains(hidden, "MARSHAL sends no opening message") {
					t.Fatal("hidden protocol does not say the chat opens empty")
				}
				if strings.Contains(hidden, `"`+marshalKickoff+`"`) || strings.Contains(hidden, `"`+marshalKickoffContinue+`"`) {
					t.Fatal("hidden protocol still defines an opening cue")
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
