package tui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func ruleGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return string(out)
}

// ruleProject is a repository whose folder Codex has trust on record for
// ("" for none), with an empty Codex home of its own.
func ruleProject(t *testing.T, trust string) (w *Workspace, root, home string) {
	t.Helper()
	root, home = t.TempDir(), t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", home)
	t.Setenv("MARSHAL_MCP_BINARY", "/usr/bin/true")
	ruleGit(t, root, "init", "-q")
	if trust != "" {
		ruleWrite(t, filepath.Join(home, "config.toml"), fmt.Sprintf("model = \"x\"\n\n[projects.%q]\ntrust_level = %q\n", root, trust))
	}
	return NewWorkspace(nil, "demo", "session"), root, home
}

func ruleWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func ruleActivity(w *Workspace) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.state.LastOutput
}

func ruleGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s is still there (%v)", path, err)
	}
}

// deadPID is the ID of a process that has ended.
func deadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// The Marshal chat that keeps the person's own Codex approvals (Manual in the
// default edition, every chat in the governed one) and a Codex session with
// the person's own flags have the rule for as long as they last.
func TestCodexSessionHasRootRuleWhileItLasts(t *testing.T) {
	for _, name := range []string{"chat", "session"} {
		t.Run(name, func(t *testing.T) {
			w, root, _ := ruleProject(t, "trusted")
			var args, env []string
			var dir *briefingDir
			var err error
			if name == "chat" {
				policy := marshalChatPolicy{Rights: marshal.RightsReadOnly, ManualFree: marshal.ManualSafeguardsOptional}
				args, env, dir, err = prepareMarshalLaunchFor("codex", root, nil, "MARSHAL PROTOCOL\nrules", false, policy)
			} else {
				args, env, dir, err = configureMarshalMCP("codex", root, []string{"-a", "on-request"}, nil, nil, "session", "SESSION-x")
			}
			if err != nil {
				t.Fatal(err)
			}
			dir = w.denyRootToCodex("codex", root, args, env, dir)
			files := codexRuleFiles(root)
			if len(files) != 1 || dir.codexRule != files[0] {
				t.Fatalf("rules files %q, session owns %q", files, dir.codexRule)
			}
			data, _ := os.ReadFile(files[0])
			if !strings.HasSuffix(string(data), "\n"+marshal.CodexRootDenyRule()) || !strings.Contains(string(data), `[["sudo","doas","/usr/bin/sudo",`) {
				t.Fatalf("rules file:\n%s", data)
			}
			if out := ruleGit(t, root, "status", "--porcelain", "-uall", "--", ".codex"); out != "" {
				t.Fatalf("git offers to commit it: %s", out)
			}
			snap, err := guardStatusAt(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			for path := range snap.files {
				if strings.HasPrefix(path, ".codex") {
					t.Fatalf("the plan-only guard sees Marshal's own file as a project change: %s", path)
				}
			}
			if out := ruleActivity(w); out != "" {
				t.Fatalf("the owner was told %q in a trusted project", out)
			}
			if again := w.denyRootToCodex("codex", root, args, env, dir); again != dir || len(codexRuleFiles(root)) != 1 {
				t.Fatal("a second call for the same session wrote another file")
			}
			dir.remove()
			ruleGone(t, filepath.Join(root, ".codex"))
		})
	}
}

// Codex's sandbox already keeps a launch that asks nobody from becoming root,
// and other providers have rules of their own.
func TestCodexRootRuleOnlyWhereNeeded(t *testing.T) {
	never := []string{"-c", `approval_policy="never"`, "-c", `sandbox_mode="workspace-write"`}
	for name, tc := range map[string]struct {
		provider string
		args     []string
		want     bool
	}{
		"sandboxed":           {"codex", never, false},
		"claude":              {"claude", nil, false},
		"own configuration":   {"codex", nil, true},
		"own approval flag":   {"codex", append([]string{"-aon-request"}, never...), true},
		"no sandbox":          {"codex", append([]string{"-s", "danger-full-access"}, never...), true},
		"no sandbox attached": {"codex", append([]string{"--sandbox=danger-full-access"}, never...), true},
		"bypass":              {"codex", append([]string{"--dangerously-bypass-approvals-and-sandbox"}, never...), true},
	} {
		t.Run(name, func(t *testing.T) {
			w, root, _ := ruleProject(t, "trusted")
			dir := w.denyRootToCodex(tc.provider, root, tc.args, nil, nil)
			if got := len(codexRuleFiles(root)) == 1; got != tc.want {
				t.Fatalf("rule written: %t", got)
			}
			dir.remove()
		})
	}
	if marshal.ManualSafeguardsOptional {
		_, root, _ := ruleProject(t, "trusted")
		args, err := confineMarshalChat("codex", root, nil, marshal.RightsReadOnly)
		if err != nil || !codexSandboxedWithoutAsking(args) {
			t.Fatalf("the Auto chat is not recognised as sandboxed: %q, %v", args, err)
		}
	}
}

// The person's own rules files, one with a name like Marshal's included, stay
// byte for byte, and so do the folders they are in.
func TestCodexRootRuleLeavesOwnerFiles(t *testing.T) {
	w, root, _ := ruleProject(t, "trusted")
	rules := filepath.Join(root, ".codex", "rules")
	own := map[string]string{
		filepath.Join(rules, "default.rules"):              "prefix_rule(pattern = [\"sudo\"], decision = \"allow\")\r\n# no newline at the end",
		filepath.Join(rules, codexRulePrefix+"mine.rules"): "# mine\n",
		filepath.Join(root, ".codex", "config.toml"):       "model = \"x\"\n",
	}
	for path, text := range own {
		ruleWrite(t, path, text)
	}
	first := w.denyRootToCodex("codex", root, nil, nil, nil)
	second := w.denyRootToCodex("codex", root, nil, nil, nil)
	kept := second.codexRule
	first.remove()
	if _, _, exact, ok := readCodexRule(kept); !ok || !exact {
		t.Fatal("one session's end took the other one's rule")
	}
	second.remove()
	ruleGone(t, kept)
	sweepCodexRules(root)
	for path, text := range own {
		if data, err := os.ReadFile(path); err != nil || string(data) != text {
			t.Fatalf("%s changed: %q, %v", path, data, err)
		}
	}
	entries, _ := os.ReadDir(rules)
	if len(entries) != 2 {
		t.Fatalf("left behind: %v", entries)
	}
}

// Folders Marshal created go with the last of several sessions, whichever
// that is.
func TestCodexRuleFoldersGoWithLastSession(t *testing.T) {
	w, root, _ := ruleProject(t, "trusted")
	first := w.denyRootToCodex("codex", root, nil, nil, nil)
	second := w.denyRootToCodex("codex", root, nil, nil, nil)
	first.remove()
	if len(codexRuleFiles(root)) != 1 {
		t.Fatal("the second session lost its rule")
	}
	second.remove()
	ruleGone(t, filepath.Join(root, ".codex"))
}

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

// Where the rule does not hold the owner reads so in one line, and Marshal
// writes nothing that Codex would not read or that reaches further.
func TestCodexRootRuleSaysWhereItDoesNotHold(t *testing.T) {
	const could = "sudo is not blocked in this Codex chat: Marshal could not add its rule in .codex/rules. Decline a sudo prompt there."
	for name, tc := range map[string]struct {
		trust string
		args  []string
		setup func(t *testing.T, root, home string)
		want  string
		files int
	}{
		"undecided": {want: "sudo is not blocked in this Codex chat unless Codex trusts this project. Decline a sudo prompt there.", files: 1},
		"untrusted": {trust: "untrusted", want: "sudo is not blocked in this Codex chat: Codex does not trust this project. Decline a sudo prompt there."},
		"elsewhere": {trust: "trusted", args: []string{"-C", "/tmp"}, want: "sudo is not blocked in this Codex chat: it works in another folder. Decline a sudo prompt there."},
		"symlink": {trust: "trusted", want: could, setup: func(t *testing.T, root, _ string) {
			if err := os.Symlink(t.TempDir(), filepath.Join(root, ".codex")); err != nil {
				t.Fatal(err)
			}
		}},
		"codex home": {trust: "trusted", want: could, setup: func(t *testing.T, root, home string) {
			own := filepath.Join(root, ".codex")
			if err := os.Rename(home, own); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CODEX_HOME", own)
		}},
		"brought back by .gitignore": {trust: "trusted", want: could, setup: func(t *testing.T, root, _ string) {
			ruleWrite(t, filepath.Join(root, ".gitignore"), "!.codex/rules/*\n")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w, root, home := ruleProject(t, tc.trust)
			if tc.setup != nil {
				tc.setup(t, root, home)
			}
			dir := w.denyRootToCodex("codex", root, tc.args, nil, nil)
			if got := ruleActivity(w); got != tc.want {
				t.Fatalf("the owner reads %q", got)
			}
			if files := codexRuleFiles(root); len(files) != tc.files {
				t.Fatalf("rules files %q", files)
			}
			dir.remove()
		})
	}
}

// A project in a folder of a larger repository is kept out of git too.
func TestCodexRootRuleInRepositoryFolder(t *testing.T) {
	w, top, home := ruleProject(t, "")
	root := filepath.Join(top, "apps", "web [1]")
	ruleWrite(t, filepath.Join(root, "main.go"), "package main\n")
	ruleWrite(t, filepath.Join(home, "config.toml"), fmt.Sprintf("[projects.%q]\ntrust_level = \"trusted\"\n", top))
	dir := w.denyRootToCodex("codex", root, nil, nil, nil)
	if len(codexRuleFiles(root)) != 1 || ruleActivity(w) != "" {
		t.Fatalf("files %q, told %q", codexRuleFiles(root), ruleActivity(w))
	}
	if out := ruleGit(t, top, "status", "--porcelain", "-uall"); strings.Contains(out, ".codex") {
		t.Fatalf("git offers to commit it: %s", out)
	}
	dir.remove()
}

func TestCodexProjectTrust(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	config := filepath.Join(home, "config.toml")
	table := func(level string) string {
		return fmt.Sprintf("[projects.%q] # note\ntrust_level = %q # note\n[other]\ntrust_level = \"wrong\"\n", root, level)
	}
	if got := codexProjectTrust(root, home, nil); got != "" {
		t.Fatalf("no configuration: %q", got)
	}
	ruleWrite(t, config, table("untrusted"))
	ruleWrite(t, filepath.Join(home, "marshal-trust-1.config.toml"), "[projects.'"+root+"']\ntrust_level = 'trusted'\n")
	for want, args := range map[string][]string{"untrusted": {"--", "-p", "marshal-trust-1"}, "trusted": {"-p", "marshal-trust-1"}} {
		if got := codexProjectTrust(root, home, args); got != want {
			t.Fatalf("%q: %q", args, got)
		}
	}
	// A profile name never leads out of the Codex home.
	other := filepath.Join(home, "other")
	ruleWrite(t, filepath.Join(other, "config.toml"), table("untrusted"))
	for _, profile := range []string{"../marshal-trust-1", "..", "sub/../../marshal-trust-1"} {
		if got := codexProjectTrust(root, other, []string{"-p", profile}); got != "untrusted" {
			t.Fatalf("profile %q: %q", profile, got)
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
