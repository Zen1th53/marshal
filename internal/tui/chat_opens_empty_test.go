package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// openingTurnArg is the argument of a Marshal chat launch that would hand the
// CLI a first user turn, "" for none: an opening cue of any version, a
// provider's prompt flag, or the "--" that only ever ended the options in
// front of a positional prompt.
func openingTurnArg(args []string) string {
	for _, a := range args {
		switch {
		case isOpeningCue(a), a == "--":
			return a
		case a == "--prompt", strings.HasPrefix(a, "--prompt="), a == "--prompt-interactive", strings.HasPrefix(a, "--prompt-interactive="):
			return a
		}
	}
	return ""
}

// hiddenInstructionArg is the text a Codex or Claude launch carries in its
// hidden instruction option, wherever in argv that option stands; "" for none.
func hiddenInstructionArg(provider string, args []string) string {
	for i := 0; i+1 < len(args); i++ {
		switch {
		case provider == "codex" && args[i] == "-c" && strings.HasPrefix(args[i+1], "developer_instructions="):
			return strings.TrimPrefix(args[i+1], "developer_instructions=")
		case provider == "claude" && args[i] == "--append-system-prompt":
			return args[i+1]
		}
	}
	return ""
}

// The Marshal chat opens empty on every provider, in Auto and in Manual, fresh
// and resumed, with and without saved work: the launch argv carries no opening
// turn, so nothing the owner did not type shows as their first message or
// costs a model call. The protocol still reaches the model through the
// provider's hidden channel.
func TestMarshalChatLaunchCarriesNoOpeningTurn(t *testing.T) {
	auto, err := marshalRoleBriefing([]string{"claude"}, marshal.DefaultSettings(), marshal.Standard)
	if err != nil {
		t.Fatal(err)
	}
	handoff := auto + "\n\n" + app.MarshalGoalHandoffHeader + "\nGoal: ship it\n"
	for _, provider := range []string{"claude", "codex", "opencode", "antigravity"} {
		for _, tc := range []struct {
			name      string
			protocol  string
			policy    marshalChatPolicy
			resume    bool
			intake    bool
			activeRun bool
		}{
			{name: "auto/fresh", protocol: auto},
			{name: "auto/resume", protocol: auto, resume: true},
			{name: "auto/saved-intake", protocol: auto, intake: true},
			{name: "auto/active-run", protocol: auto, activeRun: true},
			{name: "auto/provider-switch-handoff", protocol: handoff, activeRun: true},
			{name: "manual/fresh", protocol: auto, policy: marshalChatPolicy{ManualFree: editionExtreme}},
			{name: "manual/resume", protocol: auto, policy: marshalChatPolicy{ManualFree: editionExtreme}, resume: true},
		} {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				root := t.TempDir()
				if tc.intake {
					if err := os.MkdirAll(filepath.Join(root, statepath.DirName), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(root, statepath.DirName, "marshal-intake.json"), []byte(`{"language":"English"}`), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if tc.activeRun {
					setLaunchActiveRun(root, true)
					t.Cleanup(func() { setLaunchActiveRun(root, false) })
				}
				var base []string
				if tc.resume {
					base = marshalResumeArgs(provider, "saved-session")
				}
				args, _, dir, err := prepareMarshalLaunchFor(provider, root, base, tc.protocol, tc.resume, tc.policy)
				if dir != nil {
					defer dir.remove()
				}
				if err != nil {
					t.Fatalf("launch: %v (%v)", err, marshalStartCause(err))
				}
				if turn := openingTurnArg(args); turn != "" {
					t.Fatalf("launch argv carries an opening turn %q: %q", turn, args)
				}
				// The saved chat record holds that same argv: no cue in it.
				if err := saveChatBinding(root, chatBinding{Provider: provider, Binary: provider, Args: args}); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(filepath.Join(root, statepath.DirName, "tmux-chat.json"))
				if err != nil {
					t.Fatal(err)
				}
				var record struct {
					Args []string `json:"args"`
				}
				if err := json.Unmarshal(data, &record); err != nil {
					t.Fatal(err)
				}
				if turn := openingTurnArg(record.Args); turn != "" || len(record.Args) != len(args) {
					t.Fatalf("saved chat record carries an opening turn %q: %q", turn, record.Args)
				}
				// The protocol went through the hidden channel instead.
				hidden := strings.Join(args, "\n")
				if dir != nil {
					if content, err := os.ReadFile(dir.file()); err == nil {
						hidden += "\n" + string(content)
					}
				}
				if !strings.Contains(hidden, "MARSHAL PROTOCOL") {
					t.Fatalf("protocol was not delivered through the hidden channel: %q", args)
				}
			})
		}
	}
}

// A chat record written by the version that sent "Hello." still ends in the
// cue. Reusing its argv for a resume drops the cue and the separator in front
// of it instead of sending a fresh turn in the owner's name.
func TestSavedLaunchWithOpeningCueIsNeverResent(t *testing.T) {
	for provider, saved := range map[string][]string{
		"claude":      {"--append-system-prompt", "x", "--allowedTools", "mcp__marshal", "--mcp-config", "/c.json", "--", "Hello."},
		"codex":       {"-c", "developer_instructions=x", "Hello again."},
		"opencode":    {"--model", "m", "--prompt", "Hello."},
		"antigravity": {"--add-dir", "/d", "--prompt-interactive", "Hello."},
	} {
		got := dropMarshalCue(provider, saved)
		if turn := openingTurnArg(got); turn != "" {
			t.Fatalf("%s: saved launch still carries %q after the cue is dropped: %q", provider, turn, got)
		}
		if len(got) >= len(saved) || got[0] != saved[0] {
			t.Fatalf("%s: dropped the wrong arguments: %q", provider, got)
		}
	}
}
