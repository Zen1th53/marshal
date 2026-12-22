//go:build linux

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// A file whose Marshal is gone is cleaned up at the next start, unless its
// session still runs in a pane.
func TestCodexRuleLeftoverIsSwept(t *testing.T) {
	_, root, _ := ruleProject(t, "trusted")
	dead := deadPID(t)
	write := func(name string, pid int) string {
		path := filepath.Join(root, ".codex", "rules", codexRulePrefix+name+".rules")
		ruleWrite(t, path, fmt.Sprintf("%s# marshal-pid=%d folders=2\n%s", codexRuleMarker, pid, marshal.CodexRootDenyRule()))
		return path
	}
	crashed, ended, running, mine := write("crashed", dead), write("ended", dead), write("running", dead), write("mine", os.Getpid())
	session := fixtureTmuxNamespace(t, root)
	for pane, a := range map[string]*activeTmuxAgent{
		"%1": {pid: os.Getpid(), briefingDir: &briefingDir{codexRule: running}},
		"%2": {pid: dead, briefingDir: &briefingDir{codexRule: ended}},
	} {
		a.id, a.paneID = "codex", pane
		if err := saveAgentRecord(root, session, a); err != nil {
			t.Fatal(err)
		}
	}
	sweepCodexRules(root)
	ruleGone(t, crashed)
	ruleGone(t, ended)
	if files := codexRuleFiles(root); !slices.Equal(files, []string{mine, running}) {
		t.Fatalf("kept %q", files)
	}
	adoptedCodexRule(root, filepath.Base(running)).remove()
	(&briefingDir{codexRule: mine}).remove()
	ruleGone(t, filepath.Join(root, ".codex"))
	for _, name := range []string{"", "../config.toml", filepath.Base(running)} {
		if adoptedCodexRule(root, name) != nil {
			t.Fatalf("adopted %q", name)
		}
	}
}

// Opening Codex, and asking for it again while it runs, leaves one rule; it
// survives Marshal's restart with the session and goes when that ends.
func TestCodexRuleFollowsTmuxSession(t *testing.T) {
	w := realTmuxWorkspace(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	panes, err := tmux.ListPanes(t.Context(), w.tmuxSession)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.workDir, ".codex", "rules", codexRulePrefix+"1.rules")
	ruleWrite(t, path, fmt.Sprintf("%s# marshal-pid=%d folders=2\n%s", codexRuleMarker, deadPID(t), marshal.CodexRootDenyRule()))
	if err := saveAgentRecord(w.workDir, w.tmuxSession, &activeTmuxAgent{id: "codex", role: "worker", provider: "codex", paneID: panes[0].PaneID, pid: panes[0].PID, briefingDir: &briefingDir{codexRule: path}}); err != nil {
		t.Fatal(err)
	}
	w.recoverSurvivingWorkers(w.workDir)
	sweepCodexRules(w.workDir)
	w.tmuxMu.Lock()
	a := w.tmuxActiveWins["codex"]
	w.tmuxMu.Unlock()
	if a == nil || a.briefingDir == nil || a.briefingDir.codexRule != path {
		t.Fatalf("the surviving session's rule was not taken over: %+v", a)
	}
	if _, _, exact, ok := readCodexRule(path); !ok || !exact {
		t.Fatal("the surviving session lost its rule")
	}
	a.cancel()
	<-a.doneChan
	cleanupMarshalMCP(a.briefingDir)
	ruleGone(t, filepath.Join(w.workDir, ".codex"))
}

// A chat that cannot be taken over is closed, and its rule goes with it.
func TestCodexRuleGoesWithRetiredChat(t *testing.T) {
	w := realTmuxWorkspace(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	if err := saveChatBinding(w.workDir, chatBinding{Provider: "codex", Binary: "/bin/true"}); err != nil {
		t.Fatal(err)
	}
	recordedCodexRule(t, w, "marshal-chat")
	w.recoverSurvivingWorkers(w.workDir)
	w.tmuxMu.Lock()
	adopted := w.tmuxActiveWins["marshal-chat"]
	w.tmuxMu.Unlock()
	if adopted != nil {
		adopted.cancel()
		t.Fatal("the chat was adopted")
	}
	ruleGone(t, filepath.Join(w.workDir, ".codex"))
}

// With a shared execution host quitting leaves the chat open. Its rule stays
// as long as the chat does and goes when the control centre's session ends.
func TestCodexRuleStaysWithHostChat(t *testing.T) {
	w := realTmuxWorkspace(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	w.executionHost = &app.ExecutionHost{}
	path, agent := recordedCodexRule(t, w, "marshal-chat")
	w.tmuxMu.Lock()
	w.tmuxActiveWins["marshal-chat"] = agent
	w.tmuxMu.Unlock()
	if err := w.stopWorkspaceTmuxChat(); err != nil {
		t.Fatal(err)
	}
	sweepCodexRules(w.workDir)
	if _, _, exact, ok := readCodexRule(path); !ok || !exact {
		t.Fatal("the open chat lost its rule")
	}
	w.tmuxMu.Lock()
	delete(w.tmuxActiveWins, "marshal-chat")
	w.tmuxMu.Unlock()
	if err := tmux.KillPane(t.Context(), agent.paneID); err != nil {
		t.Fatal(err)
	}
	RemoveEndedCodexRules(w.workDir)
	ruleGone(t, filepath.Join(w.workDir, ".codex"))
}

// recordedCodexRule leaves what an earlier Marshal leaves: a running pane, its
// record and its rules file.
func recordedCodexRule(t *testing.T, w *Workspace, id string) (string, *activeTmuxAgent) {
	t.Helper()
	panes, err := tmux.ListPanes(t.Context(), w.tmuxSession)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.workDir, ".codex", "rules", codexRulePrefix+"1.rules")
	ruleWrite(t, path, fmt.Sprintf("%s# marshal-pid=%d folders=2\n%s", codexRuleMarker, deadPID(t), marshal.CodexRootDenyRule()))
	agent := &activeTmuxAgent{id: id, role: id, provider: "codex", paneID: panes[0].PaneID, pid: panes[0].PID, window: statepath.Name, briefingDir: &briefingDir{codexRule: path}}
	if err := saveAgentRecord(w.workDir, w.tmuxSession, agent); err != nil {
		t.Fatal(err)
	}
	return path, agent
}

func TestCodexSessionReopenedKeepsOneRule(t *testing.T) {
	setupFakeTmux(t)
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")
	t.Setenv("CODEX_HOME", t.TempDir())
	w := NewWorkspace(nil, "test-proj", "test-session")
	w.workDir = t.TempDir()
	cleanupTmuxWorkspace(t, w)
	w.tmuxSession = fixtureTmuxNamespace(t, w.workDir)
	w.InitTmux(w.workDir)
	open := func(args ...string) error {
		_, err := w.runNativeAgentInTmux(t.Context(), nativeLaunchOperator, "codex", "Codex", w.workDir, "echo", args, nil, nil, nil, nil, nil, nil, nil)
		return err
	}
	if err := open("hello"); err != nil {
		t.Fatal(err)
	}
	files := codexRuleFiles(w.workDir)
	if len(files) != 1 {
		t.Fatalf("rules files %q", files)
	}
	w.tmuxMu.Lock()
	pane := w.tmuxActiveWins["codex"].paneID
	w.tmuxMu.Unlock()
	if record, err := loadAgentRecord(w.workDir, pane); err != nil || record.CodexRule != filepath.Base(files[0]) {
		t.Fatalf("record %+v, %v", record, err)
	}
	if err := open(); err != nil {
		t.Fatal(err)
	}
	if err := open("review"); err == nil {
		t.Fatal("arguments applied to a running session")
	}
	if again := codexRuleFiles(w.workDir); !slices.Equal(again, files) {
		t.Fatalf("rules files %q, then %q", files, again)
	}
}

// A restarted Marshal chat has its new rule when the old launch's goes.
func TestCodexChatRestartKeepsRule(t *testing.T) {
	w := realTmuxWorkspace(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	checkRoleFixture(t, w, "codex", "codex-cli 0.100.0")
	script := roleCLI("codex-cli 0.100.0") + `
case "$1" in login) echo 'Logged in using ChatGPT'; exit ;; esac
printf 'rules=%s\n' "$(ls .codex/rules | wc -l | tr -d ' ')"
while read -r line; do :; done
`
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveDefaultProvider(w.workDir, "codex"); err != nil {
		t.Fatal(err)
	}
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	if err := w.startMarshalChat(t.Context(), w.workDir); err != nil {
		t.Fatal(err)
	}
	w.tmuxMu.Lock()
	agent := w.tmuxActiveWins["marshal-chat"]
	w.tmuxMu.Unlock()
	first := codexRuleFiles(w.workDir)
	if agent == nil || len(first) != 1 {
		t.Fatalf("rules files %q", first)
	}
	waitForTmuxOutput(t, agent.paneID, "rules=1")
	if err := w.respawnMarshalChat(t.Context(), agent, w.workDir, false); err != nil {
		t.Fatal(err)
	}
	second := codexRuleFiles(w.workDir)
	if len(second) != 1 || second[0] == first[0] {
		t.Fatalf("rules files %q, then %q", first, second)
	}
	if err := w.stopTmuxChat(t.Context()); err != nil {
		t.Fatal(err)
	}
	ruleGone(t, filepath.Join(w.workDir, ".codex"))
}
