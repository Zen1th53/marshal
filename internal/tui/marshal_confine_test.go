//go:build linux

package tui

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

const (
	wantCodexProfile    = `default_permissions="marshal_planner"`
	wantCodexFilesystem = `permissions.marshal_planner.filesystem={":root"="read", ":workspace_roots"={"."="read", ".marshal/marshal"="write", ".marshal/proposals"="write", ".marshal/state.db"="none", ".marshal/state.db-wal"="none", ".marshal/state.db-shm"="none", ".marshal/state.db-journal"="none", ".marshal/host-journal.db"="none", ".marshal/host-journal.db-wal"="none", ".marshal/host-journal.db-shm"="none", ".marshal/host-journal.db-journal"="none", ".marshal/host-journal.db.lock"="none", ".marshal/knowledge"="none", ".marshal/backups"="none", ".marshal/architecture"="none", ".marshal/attempts"="none"}}`
	wantClaudeSettings  = `{"permissions":{"allow":["Edit(./.marshal/marshal/**)","Edit(./.marshal/proposals/**)"]}}`
)

// hasPair reports whether args holds flag immediately followed by value.
func hasPair(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

func hasCodexPlannerSandbox(args []string) bool {
	if workerlaunch.OSConfinement {
		return hasPair(args, "-c", wantCodexProfile) && hasPair(args, "-c", wantCodexFilesystem)
	}
	return hasPair(args, "--sandbox", "workspace-write") && codexConfigOverrides(args, codexPlannerSandboxConfig)
}

// The read-only launch settings each provider's Marshal chat gets, by
// execution rights: every setting but small-tasks confines it.
func TestConfineMarshalChatArgsPerProvider(t *testing.T) {
	for _, rights := range []marshal.ExecutionRights{"", marshal.RightsReadOnly, marshal.RightsNone, marshal.RightsSmallTasks} {
		confined := rights != marshal.RightsSmallTasks
		for _, provider := range []string{"codex", "claude", "opencode", "antigravity", "agy"} {
			root := t.TempDir()
			cue := legacyCueArgs(provider)
			args, err := confineMarshalChat(provider, root, slices.Clone(cue), rights)
			if err != nil {
				t.Fatalf("%s %q: %v", provider, rights, err)
			}
			if !slices.Equal(args[len(args)-len(cue):], cue) {
				t.Fatalf("%s %q: opening cue moved: %q", provider, rights, args)
			}
			switch {
			case !confined:
				if !slices.Equal(args, cue) {
					t.Fatalf("%s small-tasks was confined: %q", provider, args)
				}
			case provider == "codex":
				if !hasCodexPlannerSandbox(args) {
					t.Fatalf("codex %q: missing planner sandbox in %q", rights, args)
				}
				for _, d := range []string{"marshal", "proposals"} {
					if fi, err := os.Stat(filepath.Join(root, ".marshal", d)); err != nil || !fi.IsDir() {
						t.Fatalf("codex %q: .marshal/%s not created: %v", rights, d, err)
					}
				}
			case provider == "claude":
				want := []string{"--permission-mode", "manual", "--restricted", "--tools", "Read,Glob,Grep,Edit,Write,AskUserQuestion", "--", "Hello."}
				if editionExtreme { // the shipped edition
					want = []string{"--permission-mode", "dontAsk", "--settings", wantClaudeSettings, "--restricted", "--tools", "Read,Glob,Grep,Edit,Write", "--", "Hello."}
				}
				if !slices.Equal(args, want) {
					t.Fatalf("claude %q args %q, want %q", rights, args, want)
				}
			default:
				// OpenCode and Antigravity have no path-scoped write limit.
				if !slices.Equal(args, cue) {
					t.Fatalf("%s %q args %q", provider, rights, args)
				}
			}
			// A rebuilt argv that already carries the settings keeps one copy.
			again, err := confineMarshalChat(provider, root, slices.Clone(args), rights)
			if err != nil || !slices.Equal(again, args) {
				t.Fatalf("%s %q not idempotent: %q -> %q (%v)", provider, rights, args, again, err)
			}
		}
	}
}

// The full launch applies the edition's planner sandbox unless rights are small-tasks.
func TestPrepareMarshalLaunchCodexUsesPlannerSandbox(t *testing.T) {
	t.Setenv("MARSHAL_MCP_BINARY", "/bin/marshal")
	for _, rights := range []marshal.ExecutionRights{"", marshal.RightsReadOnly, marshal.RightsSmallTasks} {
		root := t.TempDir()
		args, _, dir, err := prepareMarshalLaunch("codex", root, nil, "MARSHAL PROTOCOL\nmandatory", false, rights)
		if err != nil {
			t.Fatalf("%q: %v", rights, err)
		}
		dir.remove()
		confined := rights != marshal.RightsSmallTasks
		if got := hasCodexPlannerSandbox(args); got != confined {
			t.Fatalf("%q: read-only profile on argv = %v, want %v: %q", rights, got, confined, args)
		}
		workspaceWrite := hasPair(args, "-c", `sandbox_mode="workspace-write"`)
		if confined && workspaceWrite {
			t.Fatalf("%q: workspace-write sandbox beside the read-only profile: %q", rights, args)
		}
		if !confined && editionExtreme && !workspaceWrite {
			t.Fatalf("small-tasks lost its workspace-write sandbox: %q", args)
		}
		if turn := openingTurnArg(args); turn != "" {
			t.Fatalf("%q: launch carries an opening turn %q: %q", rights, turn, args)
		}
	}
}

// Claude's confined launch carries its options and no opening turn: nothing
// positional follows them, and no "--" is needed to keep one positional.
func TestPrepareMarshalLaunchClaudeConfined(t *testing.T) {
	t.Setenv("MARSHAL_MCP_BINARY", "/bin/marshal")
	root := t.TempDir()
	args, _, dir, err := prepareMarshalLaunch("claude", root, nil, "MARSHAL PROTOCOL\nmandatory", false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.remove()
	mode := "manual"
	want := wantClaudeStateSettings
	if editionExtreme {
		mode = "dontAsk"
		want = wantClaudeConfinedStateSettings
	}
	// Since v0.8.16 the Claude settings also carry the UserPromptSubmit hook
	// that hands each message the current task states ("The Marshal knows
	// the task states without asking"); the permissions are unchanged.
	at := slices.Index(args, "--settings")
	if at < 0 || at+1 >= len(args) || strings.Count(strings.Join(args, " "), "--settings") != 1 {
		t.Fatalf("settings %q missing or doubled: %q", want, args)
	}
	var got, wanted map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args[at+1]), &got); err != nil {
		t.Fatalf("settings %q: %v", args[at+1], err)
	}
	if err := json.Unmarshal([]byte(want), &wanted); err != nil {
		t.Fatal(err)
	}
	if string(got["permissions"]) != string(wanted["permissions"]) {
		t.Fatalf("settings permissions %s, want %s", got["permissions"], wanted["permissions"])
	}
	if hooks, ok := got["hooks"]; ok && (!strings.Contains(string(hooks), "mcp states-hook") || !strings.Contains(string(hooks), "UserPromptSubmit")) {
		t.Fatalf("settings hooks other than the task-states hook: %s", hooks)
	}
	for key := range got {
		if key != "permissions" && key != "hooks" {
			t.Fatalf("unexpected settings key %q: %s", key, args[at+1])
		}
	}
	at = slices.Index(args, "--permission-mode")
	if at < 0 || args[at+1] != mode || openingTurnArg(args) != "" {
		t.Fatalf("claude argv %q", args)
	}
}

// The Workspace path (runNativeAgent) confines by the project's rights,
// read-only when no project store is attached, and tells the guard.
func TestWorkspaceMarshalChatConfinement(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	root := t.TempDir()
	args, err := w.confineWorkspaceMarshalChat(context.Background(), "codex", root, []string{"Hello."})
	if err != nil {
		t.Fatal(err)
	}
	if !hasCodexPlannerSandbox(args) {
		t.Fatalf("codex Marshal chat not read-only by default: %q", args)
	}
	// Codex asks, and during a run the owner can say yes.
	if got := w.guard.marshalWrites; got != marshalWritesUnblocked {
		t.Fatalf("guard told %v", got)
	}
	// The default edition starts agy's chat under agy's own permission
	// modes; the governed edition refuses it without OS confinement.
	if _, err := w.confineWorkspaceMarshalChat(context.Background(), "agy", root, []string{"--prompt-interactive", "Hello."}); err == nil {
		if _, supported := probeMarshalOSSandbox(context.Background()); !supported && !editionExtreme {
			t.Fatal("unconfined provider launch was allowed")
		}
	} else if editionExtreme {
		t.Fatalf("default edition refused agy's own chat: %v", err)
	}
	if got := w.guard.marshalWrites; got != marshalWritesUnblocked {
		t.Fatalf("agy: guard told %v", got)
	}
}

// When only the protocol stopped the Marshal chat, the guard says plainly
// that the Marshal changed the files, recommends undo, and tells the
// Marshal to recommend undo as well.
func TestGuardSaysTheMarshalChangedFiles(t *testing.T) {
	// The classic inbox card; the v2 card is boardv2_cards_owner_test.go.
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.noteMarshalWrites("opencode", "")
	files := guardFiles("notes.txt", " M", "1")
	w.guardSource = func(context.Context) (guardSnapshot, error) {
		return guardSnapshot{top: "/p", files: maps.Clone(files)}, nil
	}
	var told []string
	w.guardTell = func(text string) { told = append(told, text) }
	ctx := t.Context()
	w.guardTick(ctx, true)
	files["calc.py"] = guardEntry{status: " M", stamp: "2"}
	files["test_calc.py"] = guardEntry{status: "??", stamp: "3"}
	w.guardTick(ctx, true)
	notes := w.noteList()
	if len(notes) != 1 || notes[0].Text != "The Marshal changed project files while planning: calc.py, test_calc.py — only workers may change them. [u] undo (recommended)  [K] keep" {
		t.Fatalf("notes %+v", notes)
	}
	if len(told) != 1 || !strings.Contains(told[0], "you changed project files") || !strings.Contains(told[0], "recommend undoing them") || !strings.Contains(strings.ToLower(told[0]), "never recommend keeping") {
		t.Fatalf("told the Marshal %q", told)
	}
	if text := frameText(w, 120, 40); !strings.Contains(text, "Guard · the Marshal changed project files — ^K decide opens it here · w opens the web") {
		t.Errorf("From you does not name the changed files:\n%s", text)
	}
}

// A read-only CLI cannot have made the change: the guard keeps its neutral
// wording, and still tells the Marshal to recommend undo for its own edits.
func TestGuardNeutralWhenTheMarshalCannotWrite(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.guard.marshalWrites = marshalWritesBlocked
	files := guardFiles()
	w.guardSource = func(context.Context) (guardSnapshot, error) {
		return guardSnapshot{top: "/p", files: maps.Clone(files)}, nil
	}
	var told []string
	w.guardTell = func(text string) { told = append(told, text) }
	w.guardTick(t.Context(), true)
	files["calc.py"] = guardEntry{status: " M", stamp: "2"}
	w.guardTick(t.Context(), true)
	notes := w.noteList()
	if len(notes) != 1 || !strings.HasPrefix(notes[0].Text, "Project files changed outside a run (Marshal chat open): calc.py") {
		t.Fatalf("notes %+v", notes)
	}
	if len(told) != 1 || !strings.Contains(strings.ToLower(told[0]), "if you changed any of them yourself, say so and recommend undo") {
		t.Fatalf("told %q", told)
	}
}

// A read-only Claude chat ends its options with "--" before the opening cue.
// The MCP flags added after that must still land before the separator, or
// Claude reads them as prompt text and starts without MARSHAL's tools.
func TestConfinedClaudeChatKeepsMCPFlagsBeforeSeparator(t *testing.T) {
	root := t.TempDir()
	args, err := confineMarshalChat("claude", root, legacyCueArgs("claude"), marshal.RightsReadOnly)
	if err != nil {
		t.Fatal(err)
	}
	mcpFlags := append(claudeMarshalToolAllowFlags(), "--mcp-config", filepath.Join(root, "claude_mcp.json"))
	got := insertBeforeKickoff("claude", root, args, mcpFlags)
	sep := slices.Index(got, "--")
	if sep < 0 {
		t.Fatalf("no option separator before the cue: %q", got)
	}
	want := []string{"--tools", "--permission-mode"}
	for _, f := range mcpFlags {
		if strings.HasPrefix(f, "--") {
			want = append(want, f)
		}
	}
	for _, flag := range want {
		if i := slices.Index(got, flag); i < 0 || i > sep {
			t.Fatalf("%s is not an option (index %d, separator at %d): %q", flag, i, sep, got)
		}
	}
	if n := strings.Count(strings.Join(got, "\x00"), "\x00--\x00"); n != 1 {
		t.Fatalf("want exactly one separator, got %d: %q", n, got)
	}
	if !slices.Equal(got[sep+1:], legacyCueArgs("claude")[len(legacyCueArgs("claude"))-1:]) {
		t.Fatalf("cue is not the only positional argument: %q", got[sep+1:])
	}
}

// The Marshal saves its plan pack under .marshal/marshal, so a confined Claude
// chat keeps Edit and Write but never the shell.
func TestConfinedClaudeChatCanWritePlanFilesButHasNoShell(t *testing.T) {
	args, err := confineMarshalChat("claude", t.TempDir(), legacyCueArgs("claude"), marshal.RightsReadOnly)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.Index(args, "--tools")
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("no --tools: %q", args)
	}
	tools := strings.Split(args[i+1], ",")
	for _, want := range []string{"Edit", "Write"} {
		if !slices.Contains(tools, want) {
			t.Fatalf("confined chat cannot %s its plan files: %q", want, args[i+1])
		}
	}
	if slices.Contains(tools, "Bash") {
		t.Fatalf("confined chat got a shell: %q", args[i+1])
	}
	// A chat saved with the earlier read-only list is still accepted.
	if _, err := confineMarshalChat("claude", t.TempDir(), []string{"--restricted", "--tools", "Read,Glob,Grep"}, marshal.RightsReadOnly); err != nil {
		t.Fatalf("earlier read-only list refused: %v", err)
	}
}

func TestConfineMarshalLaunch(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(statepath.Path(root), 0o700); err != nil {
		t.Fatal(err)
	}
	const binary = "/providers/codex"
	args := []string{"/other/program", "--", "two words", ""}
	policy := marshalChatPolicy{Rights: marshal.RightsReadOnly}
	launch, err := confineMarshalLaunch(t.Context(), "codex", root, policy, binary, slices.Clone(args))
	if err != nil || launch.Path != binary || !slices.Equal(launch.Args, args) {
		t.Fatalf("provider launch = %q %q, err = %v", launch.Path, launch.Args, err)
	}

	denied := marshalChatPolicy{Rights: marshal.RightsSmallTasks}
	launch, err = confineMarshalLaunch(t.Context(), "codex", root, denied, binary, args)
	if err == nil || launch.Path != "" {
		t.Fatalf("unscoped launch = %q, err = %v", launch.Path, err)
	}

	t.Run("bubblewrap", func(t *testing.T) {
		path, available := probeMarshalOSSandbox(t.Context())
		if !available {
			t.Skip("requires governed Linux with bubblewrap")
		}
		launch, err := confineMarshalLaunch(t.Context(), "opencode", root, policy, "/providers/opencode", slices.Clone(args))
		// This launch grants no worker sockets, so the provider follows the zero count.
		want := append([]string{"--", "/run/marshal-worker-launch", "__marshal_worker_socket_supervisor", "0", "/providers/opencode"}, args...)
		sep := slices.Index(launch.Args, "--")
		if err != nil || launch.Path != path || sep < 0 || !slices.Equal(launch.Args[sep:], want) {
			t.Fatalf("sandbox launch = %q %q, err = %v", launch.Path, launch.Args, err)
		}
	})
}
