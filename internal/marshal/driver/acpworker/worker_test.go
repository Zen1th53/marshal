//go:build unix && !governed

package acpworker_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/marshal/driver/acpworker"
)

const (
	faceEnv   = "SYNTHETIC_ADAPTER_FACE"
	folderEnv = "SYNTHETIC_ADAPTER_FOLDER" // its scenario, its journal and the beat of its child
)

// The test binary is the worker's process, by the package's own init, and with
// this variable also the adapter below it.
func TestMain(m *testing.M) {
	if face := os.Getenv(faceEnv); face != "" {
		os.Exit(syntheticAdapter(face, os.Getenv(folderEnv)))
	}
	os.Exit(m.Run())
}

func syntheticAdapter(face, folder string) int {
	raw, err := os.ReadFile(filepath.Join(folder, "scenario.json"))
	if err != nil {
		return 9
	}
	s, err := acptest.Read(raw)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 9
	}
	journal, err := os.OpenFile(filepath.Join(folder, "journal"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 9
	}
	return acptest.Agent{Face: face, Scenario: s, Args: os.Args[1:], Env: os.Environ(),
		Journal: func(e acptest.Entry) { _, _ = fmt.Fprintf(journal, "%s %s\n", e.Kind, e.Data) },
		Child: func(string) (func(), error) {
			// Ends for no polite signal and writes as long as it lives.
			child := exec.Command("/bin/sh", "-c", `trap '' TERM HUP INT; while :; do echo beat >> "$0"; sleep 0.05; done`, filepath.Join(folder, "beat"))
			return func() {}, child.Start()
		}}.Run(context.Background(), os.Stdin, os.Stdout, os.Stderr)
}

// bench is a worker with its worktree, its adapter and the provider's command
// line, which here only notes that it ran.
type bench struct {
	t      *testing.T
	folder string
	req    driver.Request
	driver driver.Native
	codex  *acpworker.Codex
	broken bool // the adapter does not start

	mu       sync.Mutex
	lines    []string
	activity driver.WorkerActivity
	todo     marshal.LaneActivity // the last with a list
	ended    []int
}

func newBench(t *testing.T, face, scenario string) *bench {
	t.Helper()
	b := &bench{t: t, folder: t.TempDir()}
	tree := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", tree, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "base")
	b.write("scenario.json", scenario, 0o600)
	b.write("cli", "#!/bin/sh\necho ran >> '"+filepath.Join(b.folder, "cli-ran")+"'\necho '{\"type\":\"result\",\"result\":\"from the command line\"}'\n", 0o700)
	b.req = driver.Request{RunID: "r", Worktree: tree, Brief: "the task", Model: "opus", SkipChecks: true,
		Task: marshal.Task{PlanTaskID: "T1", BaseCommit: git("rev-parse", "HEAD"), Worker: face, Title: "t"}}
	cli := filepath.Join(b.folder, "cli")
	b.driver = driver.Claude(cli)
	if face == acptest.Codex {
		b.req.Model = "gpt-5.5"
		b.driver = driver.Codex(cli)
		b.codex = &acpworker.Codex{Brief: "the task", Mode: "workspace-write", Model: "gpt-5.5", Level: "high"}
	}
	b.driver.Route = func(_ context.Context, _ driver.Request, binary string, args, _ []string) (*driver.Route, error) {
		self, err := os.Executable()
		if err != nil {
			return nil, err
		}
		a := acpworker.Adapter{Marshal: "test", Version: "1.2.3", Command: []string{self}, Codex: b.codex,
			Env: []string{faceEnv + "=" + face, folderEnv + "=" + b.folder, "INITIAL_AGENT_MODE=workspace-write", "HOME=" + b.folder}}
		if b.broken {
			a.Command = []string{"/bin/sh", "-c", "exit 3"}
		}
		made, err := acpworker.Args(a, append([]string{binary}, args...))
		return &driver.Route{Binary: self, Args: made, Line: b.line, Done: func(code int) {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.ended = append(b.ended, code)
		}}, err
	}
	return b
}

func (b *bench) write(name, text string, mode os.FileMode) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.folder, name), []byte(text), mode); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) read(name string) string {
	raw, _ := os.ReadFile(filepath.Join(b.folder, name))
	return string(raw)
}

func (b *bench) line(line []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines = append(b.lines, string(line))
	b.activity.Line(string(line), time.Now())
	if now := b.activity.Now(time.Now()); now.TodoTotal > 0 {
		b.todo = now
	}
}

func (b *bench) work() marshal.HandIn {
	b.t.Helper()
	h, err := b.driver.Launch(b.t.Context(), b.req)
	if err != nil {
		b.t.Fatal(err)
	}
	in, err := b.driver.Wait(b.t.Context(), h)
	if err != nil {
		b.t.Fatalf("%v\n%s", err, strings.Join(b.lines, "\n"))
	}
	return in
}

func (b *bench) journal(kind string) (out []string) {
	for _, line := range strings.Split(b.read("journal"), "\n") {
		if data, ok := strings.CutPrefix(line, kind+" "); ok {
			out = append(out, data)
		}
	}
	return out
}

// A Codex worker over the adapter hands in what it hands in from the command
// line: its commands with their exit codes, its last words, its list and its
// tokens. What goes past the sandbox is refused, and the work goes on.
func TestCodexWorkerOverTheAdapter(t *testing.T) {
	b := newBench(t, acptest.Codex, `{"turns":[
		{"steps":[{"say":"I begin."},{"plan":[{"text":"First","state":"completed"},{"text":"Second","state":"in_progress"}]},
			{"tool":{"name":"Bash","input":{"command":"curl example.com"},"output":"no","ask":true}},{"say":"never said"}],"usage":{"input":1,"output":10}},
		{"steps":[{"tool":{"name":"Bash","input":{"command":"go version"},"output":"go1"}},{"tool":{"name":"Bash","input":{"command":"false"},"output":"bad","fails":true}},
			{"say":"FINAL REPLY: done."}],"usage":{"input":2,"output":30}}]}`)
	in := b.work()
	if c, ok := acpworker.ReadConnection([]byte(b.lines[0])); !ok || c.Adapter != "1.2.3" {
		t.Errorf("the first line is %s", b.lines[0])
	}
	var commands []string
	for _, c := range in.WorkerReported {
		commands = append(commands, fmt.Sprintf("%s=%d", c.Command, c.ExitCode))
	}
	if !slices.ContainsFunc(commands, func(c string) bool { return strings.Contains(c, "go version") && strings.HasSuffix(c, "=0") }) ||
		!slices.ContainsFunc(commands, func(c string) bool { return strings.Contains(c, "false") && !strings.HasSuffix(c, "=0") }) {
		t.Errorf("the commands: %q", commands)
	}
	if !slices.Equal(in.Claims, []string{"FINAL REPLY: done."}) {
		t.Errorf("the last words: %q", in.Claims)
	}
	if b.todo.TodoDone != 1 || b.todo.TodoTotal != 2 || b.todo.TodoNow != "Second" {
		t.Errorf("the list: %+v", b.todo)
	}
	if last := b.lines[len(b.lines)-1]; !acpworker.TurnDone([]byte(last)) || !strings.Contains(last, `"output_tokens":40`) {
		t.Errorf("the last line is %s", last)
	}
	if tools := b.journal("tool"); len(tools) != 3 || strings.Contains(tools[0], `"ran":true`) {
		t.Errorf("the tools: %q", tools)
	}
	turns := b.journal("turn")
	if len(turns) != 2 || !strings.Contains(turns[0], `"model":"gpt-5.5"`) || !strings.Contains(turns[0], `"level":"high"`) ||
		!strings.Contains(turns[0], `"mode":"workspace-write"`) || !strings.Contains(turns[1], "Continue the task without it") {
		t.Errorf("the turns: %q", turns)
	}
	if b.read("cli-ran") != "" || !slices.Equal(b.ended, []int{0}) {
		t.Errorf("the command line ran: %q; ended %v", b.read("cli-ran"), b.ended)
	}
}

func claudeSays(message string) string {
	return `{"send":{"method":"_claude/sdkMessage","params":{"sessionId":"{session}","message":` + message + `}}}`
}

// claudeIdle is how Claude Code says that nothing is left to do.
var claudeIdle = claudeSays(`{"type":"system","subtype":"session_state_changed","state":"idle"}`)

// Claude Code's own record comes through as it is, up to its result.
func TestClaudeWorkerOverTheAdapter(t *testing.T) {
	record := []string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"TodoWrite","input":{"todos":[{"content":"First","status":"in_progress"}]}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Write","input":{"file_path":"new.txt"}}]}}`,
		`{"type":"result","is_error":false,"result":"FINAL REPLY","permission_denials":[{"tool_name":"Bash","tool_input":{"command":"go version"}}]}`,
	}
	b := newBench(t, acptest.Claude, `{"turns":[{"steps":[`+strings.Join([]string{
		claudeSays(`{"type":"user","isReplay":true}`), claudeSays(record[0]), claudeSays(record[1]),
		`{"tool":{"name":"Bash","input":{"command":"go version"},"output":"x","ask":true}}`,
		claudeSays(record[2]), claudeSays(`{"type":"system","subtype":"late"}`), claudeIdle}, ",")+`]}]}`)
	in := b.work()
	if len(b.lines) != 4 {
		t.Fatalf("the record: %q", b.lines)
	}
	for i, want := range record {
		var got, wanted any
		_ = json.Unmarshal([]byte(b.lines[i+1]), &got)
		_ = json.Unmarshal([]byte(want), &wanted)
		if fmt.Sprint(got) != fmt.Sprint(wanted) {
			t.Errorf("line %d is %s", i+1, b.lines[i+1])
		}
	}
	if !slices.Equal(in.Claims, []string{"FINAL REPLY"}) || len(in.PermissionDenials) != 1 || len(in.WorkerReported) != 2 {
		t.Errorf("the hand-in: %q, refused %q, reported %+v", in.Claims, in.PermissionDenials, in.WorkerReported)
	}
	if b.todo.TodoTotal != 1 || b.todo.TodoNow != "First" {
		t.Errorf("the list: %+v", b.todo)
	}
	if tools := b.journal("tool"); len(tools) != 1 || strings.Contains(tools[0], `"ran":true`) {
		t.Errorf("nobody could allow it: %q", tools)
	}
	if turn := b.journal("turn")[0]; !strings.Contains(turn, `"mode":"acceptEdits"`) || !strings.Contains(turn, "the task") {
		t.Errorf("the turn: %s", turn)
	}
}

// A helper or a command in the background is still at work when Claude Code has
// answered. The worker stays until Claude Code has gone on by itself, and hands in
// what came last. Beside a command Claude Code says that it is idle.
func TestClaudeWorkerWaitsForItsBackground(t *testing.T) {
	tasks := func(list string) string {
		return claudeSays(`{"type":"system","subtype":"background_tasks_changed","tasks":[` + list + `]}`)
	}
	for name, first := range map[string][]string{"a helper": nil, "a command": {claudeIdle}} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, acptest.Claude, `{"turns":[{"steps":[`+strings.Join(append([]string{
				tasks(`{"task_id":"a"}`), claudeSays(`{"type":"result","result":"I wait."}`)}, first...), ",")+`],"after":[`+strings.Join([]string{
				`{"wait":"300ms"}`, tasks(""), `{"wait":"100ms"}`, claudeSays(`{"type":"assistant","message":{"content":[{"type":"text","text":"It is done."}]}}`),
				`{"tool":{"name":"Bash","input":{"command":"go version"},"output":"x","ask":true}}`,
				claudeSays(`{"type":"result","result":"FINAL REPLY"}`), claudeIdle}, ",")+`]}]}`)
			in := b.work()
			if last := b.lines[len(b.lines)-1]; !strings.Contains(last, "FINAL REPLY") || len(b.lines) != 6 || !slices.Contains(in.Claims, "FINAL REPLY") {
				t.Errorf("the record: %q; handed in %q", b.lines, in.Claims)
			}
			if tools := b.journal("tool"); len(tools) != 1 || strings.Contains(tools[0], `"ran":true`) {
				t.Errorf("nobody could allow it: %q", tools)
			}
		})
	}
}

// Without a session, and after a crash during the task, nothing takes the place of
// the adapter: the provider's command line never runs the task.
func TestNothingTakesThePlaceOfTheAdapter(t *testing.T) {
	for _, face := range []string{acptest.Claude, acptest.Codex} {
		t.Run(face, func(t *testing.T) {
			b := newBench(t, face, `{}`)
			b.broken = true
			b.work()
			if c, ok := acpworker.ReadConnection([]byte(b.lines[0])); !ok || c.Adapter != "" || c.Reason == "" {
				t.Errorf("the first line is %s", b.lines[0])
			}
			if got := b.read("cli-ran"); got != "" || !slices.Equal(b.ended, []int{acpworker.NotOpened}) {
				t.Errorf("the command line ran %q, ended %v: %q", got, b.ended, b.lines)
			}

			b = newBench(t, face, `{"turns":[{"steps":[{"say":"I begin."},{"crash":"lost"}]}]}`)
			b.work()
			if got := b.read("cli-ran"); got != "" || !slices.Equal(b.ended, []int{acpworker.AdapterEnded}) || len(b.journal("turn")) != 1 {
				t.Errorf("after the crash the command line ran %q, ended %v, turns %q", got, b.ended, b.journal("turn"))
			}
		})
	}
}

// Stop ends the worker, its adapter and what runs below that, also when the
// worker's own process is killed.
func TestStopEndsTheWorkerAndItsAdapter(t *testing.T) {
	for _, face := range []string{acptest.Claude, acptest.Codex} {
		for _, how := range []string{"stop", "kill"} {
			t.Run(face+" "+how, func(t *testing.T) {
				b := newBench(t, face, `{"child":"stubborn","turns":[{"steps":[{"say":"I begin."},{"hold":true}]}]}`)
				h, err := b.driver.Launch(t.Context(), b.req)
				if err != nil {
					t.Fatal(err)
				}
				for end := time.Now().Add(20 * time.Second); len(b.journal("turn")) == 0 || b.read("beat") == ""; time.Sleep(20 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatalf("the worker did not begin: %q", b.lines)
					}
				}
				if how == "stop" {
					if err := b.driver.Cancel(h); err != nil {
						t.Fatal(err)
					}
				} else if out, err := exec.Command("pkill", "-KILL", "-f", "__marshal_acp_worker .*"+filepath.Base(filepath.Dir(b.folder))).CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
				_, _ = b.driver.Wait(t.Context(), h)
				time.Sleep(1500 * time.Millisecond)
				before := b.read("beat")
				time.Sleep(500 * time.Millisecond)
				if after := b.read("beat"); after != before {
					t.Error("a program below the adapter still runs")
				}
				if b.read("cli-ran") != "" {
					t.Error("the command line ran after the stop")
				}
			})
		}
	}
}
