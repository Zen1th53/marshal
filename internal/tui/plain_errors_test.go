package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// Every command failure becomes one plain sentence: what failed and the one
// thing to do, never the raw Go error chain.
func TestPlainCommandErrorTable(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"not found", fmt.Errorf("read runs: %w", model.ErrNotFound), "/approve didn't work: nothing by that name was found."},
		{"goal not found", fmt.Errorf("load goal: %w", model.ErrGoalNotFound), "/approve didn't work: nothing by that name was found."},
		{"conflict", fmt.Errorf("apply: %w", model.ErrConflict), "/approve didn't work: something changed at the same moment. Try again."},
		{"goal conflict", fmt.Errorf("apply: %w", model.ErrGoalConflict), "/approve didn't work: something changed at the same moment. Try again."},
		{"approval required", fmt.Errorf("gate: %w", model.ErrApprovalRequired), "/approve needs your approval first. Look at the inbox on the Board."},
		{"policy denied", fmt.Errorf("check: %w", model.ErrPolicyDenied), "/approve isn't allowed here."},
		{"unauthorized", fmt.Errorf("check: %w", model.ErrUnauthorized), "/approve isn't allowed here."},
		{"unavailable", fmt.Errorf("open store: %w", model.ErrUnavailable), "/approve didn't work: your project data isn't loaded. Restart Marshal from your project folder."},
		{"no runtime", fmt.Errorf("attach: %w", errNoRuntime), "/approve didn't work: your project data isn't loaded. Restart Marshal from your project folder."},
		{"deadline", fmt.Errorf("call: %w", context.DeadlineExceeded), "/approve took too long and was stopped. Try again."},
		{"invalid", fmt.Errorf("%w: session ID is required", model.ErrInvalid), "/approve didn't work: session ID is required."},
		{"invalid already punctuated", fmt.Errorf("%w: give a run id?", model.ErrInvalid), "/approve didn't work: give a run id?"},
		{"other", errors.New("boom: open /home/x/state.db: no such file"), "/approve didn't work: no such file. The details are in .marshal/logs/tui-errors.log."},
		{"other with a path last", errors.New("boom: open /home/x/state.db"), "/approve didn't work. The details are in .marshal/logs/tui-errors.log."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := plainCommandError("/approve apr", tc.err)
			if got != tc.want {
				t.Fatalf("plainCommandError = %q, want %q", got, tc.want)
			}
			if strings.Contains(got, "%!") {
				t.Fatalf("message %q contains a formatting error", got)
			}
			if strings.Contains(got, "Error:") {
				t.Fatalf("message %q leaks the Go error prefix", got)
			}
			if strings.Contains(got, ": /") {
				t.Fatalf("message %q leaks a filesystem path", got)
			}
		})
	}
}

// The empty command line falls back to a subject, never an empty word.
func TestPlainCommandErrorEmptyLine(t *testing.T) {
	got := plainCommandError("   ", model.ErrNotFound)
	if want := "That didn't work: nothing by that name was found."; got != want {
		t.Fatalf("plainCommandError(empty) = %q, want %q", got, want)
	}
}

// An unmapped error is shown as is only when it is already one plain sentence;
// any chain, path, internal ID or overlong text gets the generic answer.
func TestPlainCommandErrorFallbackRule(t *testing.T) {
	const generic = "/doctor didn't work. The details are in .marshal/logs/tui-errors.log."
	for _, tc := range []struct{ text, want string }{
		{"Install Codex to use this command.", "Install Codex to use this command."},
		{"No Marshal run yet; start one with /marshal chat", "No Marshal run yet; start one with /marshal chat"},
		{"usage: /marshal merge <task>", "Use /marshal merge <task>"},
		{"open /marshal/state.db failed", generic},
		{"/codex is not installed here.", "/codex is not installed here."},
		{strings.Repeat("a", 160), strings.Repeat("a", 160)},
		{"read runs: open state failed", "/doctor didn't work: open state failed. The details are in .marshal/logs/tui-errors.log."},
		{"read runs: open RUN-abc failed", generic},
		{"two\nlines", generic},
		{"cannot open /home/me/project/state.db", generic},
		{"look in /var/state", generic},
		{"see main.go", generic},
		{"see marshal.log", generic},
		{"look in ~/x", generic},
		{"look in /tmp", generic},
		{"Error while running", generic},
		{"run RUN-abc123 failed", generic},
		{"plan PLAN-1 is old", generic},
		{"INSTANCE-9 lost", generic},
		{"gate CONST_ALLOWED", generic},
		{strings.Repeat("a", 161), generic},
	} {
		if got := plainCommandError("/doctor codex", errors.New(tc.text)); got != tc.want {
			t.Errorf("plainCommandError(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

// An error converted to a plain sentence at its source shows that sentence and
// still logs its technical cause.
func TestPlainSentenceErrorShowsTextAndLogsCause(t *testing.T) {
	err := plainSentence("There is no approved plan to run yet.", errors.New("execution plan not found"))
	if got, want := plainCommandError("/marshal use-plan", err), "There is no approved plan to run yet."; got != want {
		t.Fatalf("plainCommandError = %q, want %q", got, want)
	}
	tmp := t.TempDir()
	ws := NewWorkspace(nil, "project", "session")
	ws.workDir = tmp
	ws.logTUIError("/marshal use-plan", err)
	data, readErr := os.ReadFile(statepath.Path(tmp, "logs", "tui-errors.log"))
	if readErr != nil || !strings.Contains(string(data), "/marshal use-plan: There is no approved plan to run yet. (cause: execution plan not found)") {
		t.Fatalf("log = %q, %v", data, readErr)
	}
}

// A failing command keeps its full technical detail in the project's log file
// while the screen stays plain.
func TestCommandErrorIsLogged(t *testing.T) {
	tmp := t.TempDir()
	ws := NewWorkspace(nil, "project", "session")
	ws.workDir = tmp

	ws.recordCommandResult("/approve apr", "", fmt.Errorf("read runs: %w", model.ErrNotFound))

	data, err := os.ReadFile(statepath.Path(tmp, "logs", "tui-errors.log"))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("log has %d lines, want 1: %q", len(lines), string(data))
	}
	if !strings.Contains(lines[0], "not found") {
		t.Fatalf("log line %q does not carry the error", lines[0])
	}
	if strings.Contains(lines[0], "\n") {
		t.Fatalf("log line %q contains a raw newline", lines[0])
	}
}

// The error log never stores a secret from the command line or the error.
func TestCommandErrorLogIsRedacted(t *testing.T) {
	tmp := t.TempDir()
	ws := NewWorkspace(nil, "project", "session")
	ws.workDir = tmp
	ws.logTUIError("/login password=hunter2", fmt.Errorf("refused: api_key=abc"))
	ws.logTUIError("/marshal web", fmt.Errorf("open http://127.0.0.1:12345/?t=%s\n%s", strings.Repeat("X", 23), strings.Repeat("Y", 20)))
	data, err := os.ReadFile(statepath.Path(tmp, "logs", "tui-errors.log"))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	for _, leaked := range []string{"hunter2", "api_key=abc", "XXXXX", "YYYYY"} {
		if strings.Contains(string(data), leaked) {
			t.Fatalf("log %q contains %q", string(data), leaked)
		}
	}
}

// A Marshal launch that did not happen reads as a plain sentence; the cause is
// still reachable through Unwrap for the log.
func TestMarshalStartErrorIsPlain(t *testing.T) {
	cause := errors.New("hidden instruction delivery failed: x")
	err := marshalNotStarted("codex", cause)
	want := "The Marshal chat could not start: its instructions could not be handed over. This is a Marshal problem, not your setup: run `marshal report` and update Marshal."
	if err.Error() != want {
		t.Fatalf("Error() = %q, want %q", err.Error(), want)
	}
	if errors.Unwrap(err) != cause {
		t.Fatalf("Unwrap() = %v, want %v", errors.Unwrap(err), cause)
	}
}

// Every failed Marshal launch says why in one plain line, and that line is
// what a command shows; the raw cause never reaches the line (finding #82).
func TestMarshalStartErrorSaysWhy(t *testing.T) {
	cases := []struct {
		cause error
		why   string
	}{
		{fmt.Errorf("MCP delivery failed: %w", redactedCause{projectcontext.ErrBudget}), "the project's planning context is too large to hand over."},
		{fmt.Errorf("MCP delivery failed: %w", redactedCause{projectcontext.Changed("x.go:1")}), "the project changed while its planning context was being read."},
		{fmt.Errorf("MCP delivery failed: %w", redactedCause{errors.New("proposal MCP project binding differs")}), "its Marshal tools could not be connected."},
		{errors.New("read-only launch settings failed: denied"), "its read-only settings could not be applied."},
		{fmt.Errorf("tmux window not opened: %w", redactedCause{errors.New("no server")}), "its tmux window could not be opened."},
		{errors.New("something else entirely"), "its program failed to launch."},
	}
	for _, c := range cases {
		err := marshalNotStarted("codex", c.cause)
		line := plainCommandError("/marshal chat", err)
		if !strings.HasPrefix(line, "The Marshal chat could not start: "+c.why) {
			t.Fatalf("cause %q: line = %q, want reason %q", c.cause, line, c.why)
		}
		if strings.Contains(line, c.cause.Error()) || strings.Contains(line, "REQUIRED_CONTEXT") {
			t.Fatalf("line %q leaks the raw cause", line)
		}
		if !errors.Is(err, errors.Unwrap(c.cause)) && errors.Unwrap(c.cause) != nil {
			t.Fatalf("cause %q is no longer reachable through errors.Is", c.cause)
		}
	}
}

// A failed /marshal chat puts its raw cause in Activity and in
// tui-errors.log, while the answer on the Board stays the plain line.
func TestMarshalStartFailureCauseReachesActivityAndLog(t *testing.T) {
	tmp := t.TempDir()
	ws := NewWorkspace(nil, "project", "session")
	ws.workDir = tmp
	cause := fmt.Errorf("MCP delivery failed: %w", redactedCause{projectcontext.ErrBudget})
	ws.recordCommandResult("/marshal chat", "", marshalNotStarted("codex", cause))

	ws.mu.Lock()
	answer := ws.answer
	ws.mu.Unlock()
	// v0.8.14: the plain line is marshalStartError's "The Marshal chat could not start: …".
	if !strings.HasPrefix(answer, "The Marshal chat could not start: the project's planning context is too large") || strings.Contains(answer, "REQUIRED_CONTEXT") {
		t.Fatalf("Board answer = %q", answer)
	}
	found := false
	for _, n := range ws.noteList() {
		if strings.Contains(n.Text, "Why the Marshal didn't start: MCP delivery failed: REQUIRED_CONTEXT_BUDGET_EXCEEDED") {
			found = true
		}
	}
	if !found {
		t.Fatalf("Activity lacks the raw cause: %+v", ws.noteList())
	}
	data, err := os.ReadFile(statepath.Path(tmp, "logs", "tui-errors.log"))
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n"); len(lines) != 1 || !strings.Contains(lines[0], "(cause: MCP delivery failed: REQUIRED_CONTEXT_BUDGET_EXCEEDED)") {
		t.Fatalf("log = %q", data)
	}
}

// A Marshal that fails to start on its own (startup, restart) logs the cause
// and records it in Activity too.
func TestMarshalStartFailureReportedOutsideCommands(t *testing.T) {
	tmp := t.TempDir()
	ws := NewWorkspace(nil, "project", "session")
	ws.workDir = tmp
	if ws.reportMarshalStartFailure(errors.New("not a launch failure")) {
		t.Fatal("an ordinary error was reported as a Marshal start failure")
	}
	if !ws.reportMarshalStartFailure(marshalNotStarted("codex", errors.New("hidden instruction delivery failed: token=abc"))) {
		t.Fatal("launch failure not reported")
	}
	data, err := os.ReadFile(statepath.Path(tmp, "logs", "tui-errors.log"))
	if err != nil || !strings.Contains(string(data), "marshal start: The Marshal chat could not start: its instructions could not be handed over.") || !strings.Contains(string(data), "(cause: hidden instruction delivery failed") {
		t.Fatalf("log = %q, %v", data, err)
	}
	found := false
	for _, n := range ws.noteList() {
		found = found || strings.HasPrefix(n.Text, "Why the Marshal didn't start: hidden instruction delivery failed")
	}
	if !found {
		t.Fatalf("Activity lacks the cause: %+v", ws.noteList())
	}
}

func TestMarshalPlanningChangeReasonVisibleInActivityHostAndWeb(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	w.workDir = t.TempDir()
	w.state.Goal = model.GoalContract{ID: "GOAL-planning", DesiredOutcome: "Plan the notes"}
	w.planning.Store(true)
	reason := "the content of project file planning-notes.md changed while the planning context was being read"
	err := w.marshalMCPLaunchFailed(t.Context(), "codex", projectcontext.ChangedBecause("planning file read", reason))
	w.recordCommandResult("/marshal chat", "", err)
	if !strings.Contains(err.Error(), reason) || strings.Contains(err.Error(), "REQUIRED_CONTEXT") {
		t.Fatalf("launch notice: %v", err)
	}
	b := w.boardV2()
	f := webboard.FromBoard(b)
	if f.Top.State != "YOUR TURN" || f.System.MCPFailure != err.Error() {
		t.Fatalf("web planning failure: state %q, MCP %q", f.Top.State, f.System.MCPFailure)
	}
	event := marshalStartActivityPrefix + reason
	if len(f.Activity) == 0 || f.Activity[0].Text != event {
		t.Fatalf("web Activity: %+v", f.Activity)
	}
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false), mcpFailure: w.mcpFailure()}
	for name, lines := range map[string][]string{
		"Run Activity": renderHomePage(v, b, homePageRun, &pageState{}, 78, 55),
		"Host":         v.hostLines(hostSnapshot{}, 46, 40),
	} {
		rendered := strings.Join(strings.Fields(StripANSI(strings.Join(lines, "\n"))), " ")
		if !strings.Contains(rendered, reason) {
			t.Fatalf("%s lost the full reason:\n%s", name, strings.Join(lines, "\n"))
		}
	}
	w.showMCPFailure(t.Context())
	if answer := w.boardAnswerText(); !strings.Contains(answer, reason) {
		t.Fatalf("F6 did not open the full reason: %q", answer)
	}
	w.clearChatFailure()
	if w.boardV2().Top.State != "PLANNING" || w.mcpFailure() != "" {
		t.Fatal("successful relaunch did not clear the launch fault")
	}
	w.setMarshalPanel(newMarshalPanel("RUN-retry", "codex", marshal.Run{State: marshal.Reviewing}, ""))
	if state := w.boardV2().Top.State; state != "REVIEWING" {
		t.Fatalf("run state after planning progressed: %s", state)
	}
	data, err := os.ReadFile(statepath.Path(w.workDir, "logs", "tui-errors.log"))
	if err != nil || !strings.Contains(string(data), "REQUIRED_CONTEXT_CHANGED (planning file read)") {
		t.Fatalf("missing technical diagnostic: %s, %v", data, err)
	}
}

func TestWorkerReadDirAnswer(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("folder grants are default edition only")
	}
	t.Setenv("HOME", t.TempDir())
	settings := marshal.DefaultSettings()
	for _, tc := range []struct{ dir, want string }{
		{"~", "the home folder itself cannot be granted; name the folder inside it."},
		{"~/.ssh", "~/.ssh holds credentials or Marshal's own state and cannot be granted to workers."},
		{"~/work/missing", "~/work/missing is not a folder."},
	} {
		_, err := settingscatalog.Apply(settings, settingscatalog.WorkerDirsKey, tc.dir)
		if err == nil {
			t.Fatal("accepted", tc.dir)
		}
		got := plainCommandError("/marshal settings worker-read-dirs "+tc.dir, err)
		if got != "worker-read-dirs: "+tc.want {
			t.Errorf("%s: %s", tc.dir, got)
		}
		t.Log(got)
	}

	dir := t.TempDir()
	saved, err := settingscatalog.Apply(settings, settingscatalog.WorkerDirsKey, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	_, err = marshal.WorkerGrants(saved.WorkerReadDirs, true)
	if err == nil {
		t.Fatal("accepted missing folder at dispatch")
	}
	if got := plainCommandError("/marshal build order-1", fmt.Errorf("dispatch: %w", err)); got != "worker-read-dirs: "+dir+" is not a folder." {
		t.Errorf("dispatch answer: %s", got)
	}
}

func TestProviderFailuresOnBoardWebAndChat(t *testing.T) {
	token := "ghp_" + strings.Repeat("a", 20)
	err := errors.New("review failed \u202e\x1b" + token)
	for path, text := range map[string]string{
		"worker stop": marshalOutcomeNote(marshal.Run{}, fmt.Errorf("stderr: %w", err)),
		"Board":       plainCommandError("/marshal review a", err),
		"Manual":      manualPlainError(err).Error(),
		"Web":         refusedErr(err).Text,
		"chat":        failedToolReason(err.Error(), nil),
	} {
		if !strings.Contains(text, "review failed") || strings.Contains(text, token) || strings.ContainsAny(text, "\u202e\x1b") {
			t.Errorf("%s: %q", path, text)
		}
	}
}
