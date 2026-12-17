//go:build linux

package tui

import (
	"context"
	"encoding/json"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// confinedChatArgs are the read-only launch settings a surviving Marshal chat
// was started with under the workspace's execution rights; recovery adopts a
// chat only when its saved command still carries them.
func confinedChatArgs(t *testing.T, w *Workspace, provider, root string) []string {
	t.Helper()
	args, err := confineMarshalChat(provider, root, nil, w.marshalExecutionRights(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	return args
}

func TestMarshalChatCapturesDurableConversationAndRestarts(t *testing.T) {
	w := realTmuxWorkspace(t)
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	old := `{"type":"session_meta","payload":{"id":"wrong-old-session","cwd":` + strconv.Quote(w.workDir) + `}}` + "\n"
	old += `{"type":"response_item","payload":{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"Old chat"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(home, "sessions", "0-old.jsonl"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	// A local provider fixture records a real history entry and accepts input.
	checkRoleFixture(t, w, "codex", "codex-cli 0.100.0")
	script := roleCLI("codex-cli 0.100.0") + `
mkdir -p "$CODEX_HOME/sessions"
printf '{"type":"session_meta","payload":{"id":"chat-bound-id","cwd":"%s"}}\n' "$PWD" > "$CODEX_HOME/sessions/chat.jsonl"
printf '{"type":"response_item","payload":{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"Marshal ready"}]}}\n' >> "$CODEX_HOME/sessions/chat.jsonl"
echo CHAT_READY
printf '› \n'
while read line; do echo input:$line; printf '› \n'; done
`
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "run-held"
	m.mu.Unlock()
	if err := w.startMarshalChat(context.Background(), w.workDir); err != nil {
		t.Fatal(err)
	}
	w.tmuxMu.Lock()
	a := w.tmuxActiveWins["marshal-chat"]
	w.tmuxMu.Unlock()
	if a == nil {
		t.Fatal("chat started without an active marshal-chat window")
	}
	defer a.cancel()
	if len(a.args) == 0 {
		t.Fatal("automatic chat has no Marshal role instructions")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, _ := os.ReadFile(filepath.Join(w.workDir, statepath.DirName, "tmux-chat.json"))
		var saved map[string]any
		json.Unmarshal(data, &saved)
		if saved["session_id"] == "chat-bound-id" {
			if saved["run_id"] != "run-held" {
				t.Fatal("automatic chat lost the stored Marshal run")
			}
			break
		}
		if time.Now().After(deadline) {
			out, _ := tmux.CapturePane(context.Background(), a.paneID)
			history, _ := os.ReadFile(filepath.Join(home, "sessions", "chat.jsonl"))
			t.Fatalf("conversation was not captured durably: session=%v pane=%q history=%q", saved["session_id"], out, history)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Since v0.9.8 ("The first launch cannot be answered by typing") keys
	// reach the chat pane only once its startup ends at an empty composer.
	for startup := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		w.tmuxMu.Lock()
		done := a.chatStartup == chatStartupDone
		w.tmuxMu.Unlock()
		if done {
			break
		}
		if time.Now().After(startup) {
			out, _ := tmux.CapturePane(context.Background(), a.paneID)
			t.Fatalf("chat startup never ended: %q", out)
		}
	}
	if _, err := tmux.RunCommand(context.Background(), "send-keys", "-t", a.paneID, "hello", "Enter"); err != nil {
		t.Fatal(err)
	}
	waitForTmuxOutput(t, a.paneID, "input:hello")
	// Use the captured binding, rather than injecting a synthetic ID in the pane.
	w.restartMarshalChat(context.Background(), a, w.workDir)
	w.tmuxMu.Lock()
	args := append([]string(nil), a.args...)
	id := a.sessionID
	w.tmuxMu.Unlock()
	if id != "chat-bound-id" || !strings.Contains(strings.Join(args, " "), "chat-bound-id") {
		t.Fatalf("restart lost conversation binding: %s %v", id, args)
	}
	w.StopAllWorkers(context.Background())
	panes, _ := tmux.ListPanes(context.Background(), w.tmuxSession)
	found := false
	for _, p := range panes {
		if p.PaneID == a.paneID {
			found = true
		}
	}
	if !found {
		t.Fatal("stop-all removed chat")
	}
}

func TestRecoveredChatPreservesHistoryProvenance(t *testing.T) {
	for _, durableBaseline := range []bool{false, true} {
		t.Run(strconv.FormatBool(durableBaseline), func(t *testing.T) {
			w := realTmuxWorkspace(t)
			home := t.TempDir()
			t.Setenv("CODEX_HOME", home)
			dir := filepath.Join(home, "sessions")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			write := func(id string) {
				data := `{"type":"session_meta","payload":{"id":` + strconv.Quote(id) + `,"cwd":` + strconv.Quote(w.workDir) + `}}` + "\n"
				if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write("old")
			binding := chatBinding{Provider: "codex", Binary: "/bin/true", Args: confinedChatArgs(t, w, "codex", w.workDir)}
			if durableBaseline {
				binding.HistoryBaseline = []string{"old"}
				write("new")
			}
			if err := saveChatBinding(w.workDir, binding); err != nil {
				t.Fatal(err)
			}
			panes, err := tmux.ListPanes(context.Background(), w.tmuxSession)
			if err != nil {
				t.Fatal(err)
			}
			a := &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "codex", paneID: panes[0].PaneID, window: statepath.Name}
			if err := saveAgentRecord(w.workDir, w.tmuxSession, a); err != nil {
				t.Fatal(err)
			}
			w.tmuxMu.Lock()
			w.adoptSurvivingWorkers(w.workDir)
			a = w.tmuxActiveWins["marshal-chat"]
			w.tmuxMu.Unlock()
			if a == nil {
				t.Fatal("chat was not adopted")
			}
			if got := loadChatBinding(w.workDir).HistoryBaseline; len(got) != 1 || got[0] != "old" {
				t.Fatalf("recovered provenance was not retained: %v", got)
			}
			defer a.cancel()
			if !durableBaseline {
				time.Sleep(1100 * time.Millisecond)
				if got := loadChatBinding(w.workDir).SessionID; got != "" {
					t.Fatalf("adopted historical conversation %q", got)
				}
				write("new")
			}
			deadline := time.Now().Add(3 * time.Second)
			for loadChatBinding(w.workDir).SessionID != "new" {
				if time.Now().After(deadline) {
					t.Fatalf("recovered binding = %#v", loadChatBinding(w.workDir))
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func TestAutomaticWindowCreationPreservesControlCentreFocus(t *testing.T) {
	w := realTmuxWorkspace(t)
	ctx := context.Background()
	assertControl := func() {
		t.Helper()
		selected, err := tmux.RunCommand(ctx, "display-message", "-p", "-t", w.tmuxSession, "#{window_index}")
		if err != nil || strings.TrimSpace(string(selected)) != "0" {
			t.Fatalf("control centre window 0 is not selected: %q (%v)", selected, err)
		}
	}
	assertControl()
	if err := tmux.NewWindow(ctx, w.tmuxSession, "background-worker", w.workDir, nil, []string{"sleep", "30"}); err != nil {
		t.Fatal(err)
	}
	assertControl()
}

func TestUnconfinedSurvivingChatIsRetired(t *testing.T) {
	w := realTmuxWorkspace(t)
	if err := saveChatBinding(w.workDir, chatBinding{Provider: "codex", Binary: "/bin/true"}); err != nil {
		t.Fatal(err)
	}
	panes, err := tmux.ListPanes(context.Background(), w.tmuxSession)
	if err != nil {
		t.Fatal(err)
	}
	a := &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "codex", paneID: panes[0].PaneID, window: statepath.Name}
	if err := saveAgentRecord(w.workDir, w.tmuxSession, a); err != nil {
		t.Fatal(err)
	}
	w.tmuxMu.Lock()
	w.adoptSurvivingWorkers(w.workDir)
	adopted := w.tmuxActiveWins["marshal-chat"]
	w.tmuxMu.Unlock()
	if adopted != nil {
		adopted.cancel()
		t.Fatal("a chat saved without read-only launch settings was adopted")
	}
}

func TestCodexPlannerRespawnUsesSwitchedHome(t *testing.T) {
	w := realTmuxWorkspace(t)
	home := t.TempDir()
	a, b := filepath.Join(home, ".codex"), filepath.Join(home, ".codex-team")
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", a)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	for _, dir := range []string{a, b} {
		writeLeakCheckCodexHome(t, dir, time.Now())
	}
	binDir := t.TempDir()
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	checkRoleFixture(t, w, "codex", "codex-cli 0.100.0")
	script := roleCLI("codex-cli 0.100.0") + `
case "$1" in
  --version) echo 'codex-cli 0.100.0'; exit ;;
  login) echo 'Logged in using ChatGPT'; exit ;;
esac
printf 'planner home=%s\n' "${CODEX_HOME##*/}"
while read -r line; do :; done
`
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := saveDefaultProvider(w.workDir, "codex"); err != nil {
		t.Fatal(err)
	}
	w.SetPollingService(app.NewQuotaPollingService(w.workDir))
	if err := w.startMarshalChat(t.Context(), w.workDir); err != nil {
		t.Fatal(err)
	}
	w.tmuxMu.Lock()
	agent := w.tmuxActiveWins["marshal-chat"]
	w.tmuxMu.Unlock()
	if agent == nil {
		t.Fatal("planner pane was not registered")
	}
	waitForTmuxOutput(t, agent.paneID, "planner home=.codex")
	reply, err := w.cmd.Handle(t.Context(), "/marshal settings codex-home ~/.codex-team")
	if err != nil || !strings.Contains(reply, "uses the Codex account ~/.codex-team") {
		t.Fatalf("select account: %q, %v", reply, err)
	}
	if err := w.respawnMarshalChat(t.Context(), agent, w.workDir, false); err != nil {
		t.Fatal(err)
	}
	waitForTmuxOutput(t, agent.paneID, "planner home=.codex-team")
}
