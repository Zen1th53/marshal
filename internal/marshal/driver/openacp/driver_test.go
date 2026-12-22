package openacp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/opencodecli"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerlog"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

type object = map[string]any

const (
	agentEnv = "OPENCODE_SYNTHETIC_AGENT" // what the agent below does
	wireEnv  = "OPENCODE_SYNTHETIC_WIRE"  // file with everything it was sent
)

// The test binary is also the agent. It is written after the public protocol
// and OpenCode's documentation of it, not recorded.
func TestMain(m *testing.M) {
	if does := os.Getenv(agentEnv); does != "" {
		syntheticAgent(does)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func say(v object) {
	v["jsonrpc"] = "2.0"
	line, _ := json.Marshal(v)
	_, _ = os.Stdout.Write(append(line, '\n'))
}

func update(u object) {
	say(object{"method": "session/update", "params": object{"sessionId": "ses-1", "update": u}})
}

func text(id, s string) {
	update(object{"sessionUpdate": "agent_message_chunk", "messageId": id, "content": object{"type": "text", "text": s}})
}

func options(model string) []object {
	model, variant, _ := strings.Cut(model, "#")
	return []object{
		{"id": "model", "category": "model", "currentValue": model},
		{"id": "effort", "category": "thought_level", "currentValue": variant},
		{"id": "mode", "category": "mode", "currentValue": "build"},
	}
}

// syntheticAgent is one process of the pretended OpenCode.
func syntheticAgent(does string) {
	log, err := os.OpenFile(os.Getenv(wireEnv), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(9)
	}
	fmt.Println("starting up") // not a message
	prompts, prompt, chosen := 0, json.RawMessage(nil), ""
	done := func(reason string) { say(object{"id": prompt, "result": object{"stopReason": reason}}) }
	fail := func(id json.RawMessage, code int, message string, data object) {
		say(object{"id": id, "error": object{"code": code, "message": message, "data": data}})
	}
	ask := func(command string) {
		tool := object{"toolCallId": "call-1", "name": "bash", "title": command, "kind": "execute", "rawInput": object{"command": command}}
		say(object{"id": "ask-1", "method": "session/request_permission", "params": object{"sessionId": "ses-1", "toolCall": tool, "options": []object{
			{"optionId": "once", "kind": "allow_once"}, {"optionId": "always", "kind": "allow_always"}, {"optionId": "reject", "kind": "reject_once"}}}})
	}
	finish := func(reply string) {
		defer done("end_turn")
		update(object{"sessionUpdate": "tool_call", "toolCallId": "call-9", "name": "write", "kind": "edit", "status": "pending", "rawInput": object{"path": "real.txt"}})
		if os.WriteFile("real.txt", []byte("work\n"), 0o644) != nil {
			os.Exit(8)
		}
		update(object{"sessionUpdate": "tool_call_update", "toolCallId": "call-9", "status": "completed"})
		text("m-last", reply)
		if does == "delegates" {
			update(object{"sessionUpdate": "agent_message_chunk", "messageId": "m-other", "content": object{"type": "text", "text": "I am the helper."},
				"_meta": object{"opencode/child-session": object{"id": "ses-2", "parentID": "ses-1", "depth": 1}}})
		}
	}
	lines := bufio.NewScanner(os.Stdin)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		_, _ = log.Write(append(lines.Bytes(), '\n'))
		var m struct {
			ID     json.RawMessage
			Method string
			Params struct {
				ConfigID, Value string
			}
		}
		_ = json.Unmarshal(lines.Bytes(), &m)
		switch m.Method {
		case "initialize":
			if does == "silent" {
				continue
			}
			say(object{"id": m.ID, "result": object{"protocolVersion": 1, "agentCapabilities": object{"loadSession": true}}})
		case "session/new":
			if does == "signed-out" {
				fail(m.ID, -32000, "provider authentication required", nil)
				continue
			}
			say(object{"id": m.ID, "result": object{"sessionId": "ses-1", "configOptions": options("acme/default")}})
		case "session/set_config_option":
			switch does {
			case "unknown-model":
				fail(m.ID, -32602, "model not found: "+m.Params.Value, nil)
			case "other-variant":
				say(object{"id": m.ID, "result": object{"configOptions": options("acme/chosen#low")}})
			case "other-model":
				say(object{"id": m.ID, "result": object{"configOptions": options("acme/default")}})
			case "nameless-model":
				say(object{"id": m.ID, "result": object{"configOptions": []object{}}})
			default:
				update(object{"sessionUpdate": "available_commands_update"})
				if m.Params.ConfigID == "effort" {
					chosen += "#" + m.Params.Value
				} else {
					chosen = m.Params.Value
				}
				say(object{"id": m.ID, "result": object{"configOptions": options(chosen)}})
			}
		case "session/prompt":
			prompts, prompt = prompts+1, m.ID
			switch does {
			case "asks":
				if prompts == 1 {
					text("m-first", "I will publish first.")
					ask("git push origin main")
				} else {
					finish("Done, but not published.")
				}
			case "asks-for-ever":
				ask(fmt.Sprintf("fetch%d -u user:hunter2", prompts))
			case "cancels":
				done("cancelled")
			case "sign-in-ends":
				fail(m.ID, -32000, "no key", nil)
			case "limit":
				fail(m.ID, -32603, "slow down", object{"errorName": "provider.rate-limit", "status": 429, "retryAfterMs": 90000})
			case "quota":
				fail(m.ID, -32003, "all used up", object{"errorName": "provider.quota"})
			case "fails":
				_ = os.WriteFile("real.txt", []byte("half\n"), 0o644)
				fail(m.ID, -32603, "upstream broke, key sk-exampletestcredential1234567890", object{"errorName": "provider.other"})
			case "dies":
				fmt.Fprintln(os.Stderr, "out of memory")
				os.Exit(3)
			case "killed":
				_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			case "hangs":
				text("m-1", "Working.")
			case "delegates":
				update(object{"sessionUpdate": "tool_call", "toolCallId": "call-1", "name": "subagent", "rawInput": object{"agent": "explore"}})
				update(object{"sessionUpdate": "tool_call_update", "toolCallId": "call-1", "status": "completed", "rawOutput": object{"metadata": object{"sessionID": "ses-2"}}})
				finish("The work is done.")
				continue
			case "delegates-on":
				if prompts > 1 {
					finish("All parts are done.")
					continue
				}
				child := func(params object) {
					params["rootSessionId"], params["childSessionId"], params["title"] = "ses-1", "ses-2", "Second part"
					say(object{"method": "opencode/session/child_update", "params": params})
				}
				child(object{"type": "status", "status": "created"})
				update(object{"sessionUpdate": "tool_call", "toolCallId": "call-1", "name": "subagent", "rawInput": object{"agent": "build"}})
				update(object{"sessionUpdate": "tool_call_update", "toolCallId": "call-1", "status": "completed", "rawOutput": object{"metadata": object{"sessionID": "ses-2"}}})
				text("m-1", "A helper works on it.")
				done("end_turn")
				time.Sleep(300 * time.Millisecond)
				if os.WriteFile("second.txt", []byte("helper\n"), 0o644) != nil {
					os.Exit(8)
				}
				if ask("git push helper"); !lines.Scan() { // refused between the turns
					os.Exit(7)
				}
				_, _ = log.Write(append(lines.Bytes(), '\n'))
				child(object{"type": "update", "update": object{"sessionUpdate": "agent_message_chunk", "messageId": "c-1", "content": object{"type": "text", "text": "I am the helper."}}})
				child(object{"type": "status", "status": "completed"})
				text("m-2", "The helper has ended.")
			case "leaves-a-command":
				if prompts > 1 {
					finish("The command has ended.")
					continue
				}
				update(object{"sessionUpdate": "tool_call", "toolCallId": "call-1", "name": "bash", "kind": "execute", "rawInput": object{"command": "make"}})
				update(object{"sessionUpdate": "tool_call_update", "toolCallId": "call-1", "status": "completed", "rawOutput": object{"metadata": object{"status": "running", "shellID": "sh-1"}}})
				done("end_turn")
			case "talks":
				for i := range 40 {
					text(fmt.Sprintf("m-%d", i), strings.Repeat("é", 2000))
				}
				finish("All said.")
			default:
				finish("The work is done.")
			}
		case "":
			done("cancelled") // the answer to a permission request
		}
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newRequest(t *testing.T) driver.Request {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "config", "user.name", "Test Author")
	git(t, dir, "config", "user.email", "author@example.invalid")
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "README")
	git(t, dir, "commit", "-q", "-m", "base")
	return driver.Request{
		RunID: "run", Worktree: dir, Brief: "Write real.txt.", Model: "acme/chosen",
		Task: marshal.Task{
			PlanTaskID: "T1", Title: "write a file", Worker: "opencode", BaseCommit: git(t, dir, "rev-parse", "HEAD"), Files: []string{"real.txt"},
			Checks: []marshal.Check{{Command: "test -f real.txt", Criteria: []string{"the file exists"}}},
		},
	}
}

type agent struct {
	*Driver
	wire string
}

func newAgent(t *testing.T, does string) agent {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wire := filepath.Join(t.TempDir(), "wire.jsonl")
	return agent{wire: wire, Driver: &Driver{
		Binary: self, Version: "1.2.3",
		ConfigureLaunch: func(_ context.Context, _ driver.Request, args, env []string) ([]string, []string, func(), error) {
			return args, append(env, agentEnv+"="+does, wireEnv+"="+wire), nil, nil
		},
	}}
}

type sent struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Cwd       string
		ConfigID  string `json:"configId"`
		Value     string
		SessionID string
		Prompt    []struct{ Text string }
	} `json:"params"`
	Result json.RawMessage `json:"result"`
}

// sent is what the agent got, in order.
func (a agent) sent(t *testing.T) (methods []string, messages []sent) {
	t.Helper()
	raw, err := os.ReadFile(a.wire)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(raw)) {
		var m sent
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		methods, messages = append(methods, m.Method), append(messages, m)
	}
	return methods, messages
}

func (a agent) run(t *testing.T, req driver.Request) (*driver.Handle, marshal.HandIn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	h, err := a.Launch(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := a.Wait(ctx, h)
	if ctx.Err() != nil {
		t.Fatal("the worker did not end")
	}
	return h, out, err
}

// today is the worker command in use now, with a pretended CLI that does the
// same work as the agent.
func today(t *testing.T) driver.Native {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode")
	script := `#!/bin/sh
case "$1 $2" in
"--version ") echo "opencode v2.4.1"; exit ;;
"run --help") echo "opencode run --standalone --format json --model"; exit ;;
esac
echo work > real.txt
echo '{"type":"tool_use","sessionID":"ses-1","part":{"type":"tool","tool":"write"}}'
echo '{"type":"text","sessionID":"ses-1","part":{"type":"text","text":"The work is done."}}'
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return driver.OpenCode(path)
}

func eventKinds(t *testing.T, output string) []string {
	t.Helper()
	var kinds []string
	for line := range strings.Lines(output) {
		var e struct{ Type string }
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("%q is no event: %v", line, err)
		}
		if !slices.Contains(kinds, e.Type) {
			kinds = append(kinds, e.Type)
		}
	}
	return kinds
}

// One task gives the same record over the protocol as with today's command.
func TestHandInMatchesTodaysCommand(t *testing.T) {
	t.Parallel()
	for _, manual := range []bool{false, true} {
		t.Run(fmt.Sprintf("manual=%t", manual), func(t *testing.T) {
			t.Parallel()
			old := newRequest(t)
			old.Manual = manual
			native := today(t)
			h, err := native.Launch(t.Context(), old)
			if err != nil {
				t.Fatal(err)
			}
			want, err := native.Wait(t.Context(), h)
			if err != nil {
				t.Fatal(err)
			}

			req := newRequest(t)
			req.Manual = manual
			a := newAgent(t, "works")
			_, got, err := a.run(t, req)
			if err != nil {
				t.Fatal(err)
			}
			if got.BaseCommit != req.Task.BaseCommit || got.ResultCommit != git(t, req.Worktree, "rev-parse", "HEAD") || got.ResultCommit == got.BaseCommit {
				t.Fatalf("commits: %+v", got)
			}
			if got.CheckResults[0].ResultCommit != got.ResultCommit {
				t.Fatalf("the check ran on another commit: %+v", got.CheckResults)
			}
			if len(got.RuntimeObserved) != 3 || got.RuntimeObserved[0].ExitCode != 0 || got.RuntimeObserved[2].Command != "test -f real.txt" {
				t.Fatalf("observed: %+v", got.RuntimeObserved)
			}
			if a, b := eventKinds(t, got.RuntimeObserved[0].Output), eventKinds(t, want.RuntimeObserved[0].Output); !slices.Equal(a, b) {
				t.Fatalf("events %v, today %v", a, b)
			}
			if masked := manual && marshal.ManualSafeguardsOptional; masked != (got.RuntimeObserved[0].Command == want.RuntimeObserved[0].Command) {
				t.Fatalf("command %q, today %q", got.RuntimeObserved[0].Command, want.RuntimeObserved[0].Command)
			}
			// What may differ: the commits, the launch command itself and the time it took.
			took := regexp.MustCompile(`"duration_ms":[1-9][0-9]*`)
			same := func(h marshal.HandIn) string {
				h.BaseCommit, h.ResultCommit, h.CheckResults[0].ResultCommit = "", "", ""
				h.RuntimeObserved[0].Command, h.RuntimeObserved[0].Output = "", ""
				if !took.MatchString(h.RuntimeObserved[1].Output) {
					t.Fatalf("no process time in %+v", h.RuntimeObserved[1])
				}
				h.RuntimeObserved[1].Output = took.ReplaceAllString(h.RuntimeObserved[1].Output, "")
				raw, err := json.MarshalIndent(h, "", " ")
				if err != nil {
					t.Fatal(err)
				}
				return string(raw)
			}
			if a, b := same(got), same(want); a != b {
				t.Fatalf("over the protocol:\n%s\ntoday:\n%s", a, b)
			}

			methods, messages := a.sent(t)
			if want := []string{"initialize", "session/new", "session/set_config_option", "session/prompt"}; !slices.Equal(methods, want) {
				t.Fatalf("sent %v", methods)
			}
			cwd, _ := filepath.EvalSymlinks(messages[1].Params.Cwd)
			if tree, _ := filepath.EvalSymlinks(req.Worktree); cwd != tree {
				t.Fatalf("folder %q", messages[1].Params.Cwd)
			}
			if messages[3].Params.Prompt[0].Text != req.Brief {
				t.Fatalf("brief %+v", messages[3].Params)
			}
		})
	}
}

// Nobody can answer a worker's request. It is refused for this one time, the
// worker goes on without it, and the owner sees it in the hand-in.
func TestPermissionIsRefusedAndTheWorkGoesOn(t *testing.T) {
	t.Parallel()
	a := newAgent(t, "asks")
	_, got, err := a.run(t, newRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.PermissionDenials, []string{"Bash: git push origin main"}) {
		t.Fatalf("denials %q", got.PermissionDenials)
	}
	if !slices.Equal(got.Claims, []string{"Done, but not published."}) || !slices.Equal(got.FilesTouched, []string{"real.txt"}) {
		t.Fatalf("hand-in %+v", got)
	}
	methods, messages := a.sent(t)
	if !slices.Equal(methods[3:], []string{"session/prompt", "", "session/prompt"}) {
		t.Fatalf("sent %v", methods)
	}
	if answer := string(messages[4].Result); !strings.Contains(answer, `"reject"`) {
		t.Fatalf("answer %s", answer)
	}
	if next := messages[5].Params.Prompt[0].Text; !strings.Contains(next, "Bash: git push origin main") || !strings.Contains(next, "Continue the task") {
		t.Fatalf("next message %q", next)
	}
}

// The last words of a sub-agent are recorded, but they are not the reply of the
// worker.
func TestSubAgentDoesNotSpeakForTheWorker(t *testing.T) {
	t.Parallel()
	h, got, err := newAgent(t, "delegates").run(t, newRequest(t))
	if err != nil || !slices.Equal(got.Claims, []string{"The work is done."}) {
		t.Fatalf("%v, claims %q", err, got.Claims)
	}
	if record, _, _ := h.Outcome(); !strings.Contains(record.Output, "I am the helper.") {
		t.Fatal(record.Output)
	}
}

// A sub-agent works on after the turn that started it. The worker is not ended
// before it, and has the last word.
func TestSubAgentsFinishTheirWork(t *testing.T) {
	t.Parallel()
	a := newAgent(t, "delegates-on")
	req := newRequest(t)
	req.Task.Files = append(req.Task.Files, "second.txt")
	h, got, err := a.run(t, req)
	if err != nil || !slices.Equal(got.Claims, []string{"All parts are done."}) || !slices.Equal(got.FilesTouched, []string{"real.txt", "second.txt"}) {
		t.Fatalf("%v, %+v", err, got)
	}
	methods, messages := a.sent(t)
	if !slices.Equal(methods[3:], []string{"session/prompt", "", "session/prompt"}) {
		t.Fatalf("sent %v", methods)
	}
	if next := messages[5].Params.Prompt[0].Text; !strings.Contains(next, "sub-agents have ended") || !strings.Contains(next, "refused: Bash: git push helper") {
		t.Fatalf("next message %q", next)
	}
	record, _, _ := h.Outcome()
	if !strings.Contains(record.Output, `"subagent_text"`) || !strings.Contains(record.Output, "The helper has ended.") {
		t.Fatal(record.Output)
	}
}

// A command that the worker leaves in the background would end with it. The
// worker is told so, once.
func TestCommandLeftInTheBackground(t *testing.T) {
	t.Parallel()
	a := newAgent(t, "leaves-a-command")
	_, got, err := a.run(t, newRequest(t))
	if err != nil || !slices.Equal(got.Claims, []string{"The command has ended."}) {
		t.Fatalf("%v, %+v", err, got)
	}
	methods, messages := a.sent(t)
	if !slices.Equal(methods[3:], []string{"session/prompt", "session/prompt"}) || !strings.Contains(messages[4].Params.Prompt[0].Text, "commands in the background") {
		t.Fatalf("sent %v", methods)
	}
}

// A worker cannot run commands as root, as with today's command. The rule is
// added to what the launch was configured with.
func TestRootCommandsAreDenied(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	seen, script := filepath.Join(dir, "seen"), filepath.Join(dir, "opencode")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf %s \"$OPENCODE_CONFIG_CONTENT\" > '"+seen+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	configured, undone := `{"theme":"dark"}`, 0
	d := &Driver{Binary: script, ConfigureLaunch: func(_ context.Context, _ driver.Request, args, env []string) ([]string, []string, func(), error) {
		return args, append(env, "OPENCODE_CONFIG_CONTENT="+configured), func() { undone++ }, nil
	}}
	h, err := d.Launch(t.Context(), newRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	<-h.Done()
	var config struct {
		Theme      string
		Permission struct{ Bash map[string]string }
	}
	raw, err := os.ReadFile(seen)
	if err != nil || json.Unmarshal(raw, &config) != nil {
		t.Fatalf("configuration %q: %v", raw, err)
	}
	if config.Theme != "dark" || config.Permission.Bash["sudo *"] != "deny" || undone != 1 {
		t.Fatalf("%+v, undone %d times", config, undone)
	}
	configured = "not JSON"
	if _, err := d.Launch(t.Context(), newRequest(t)); err == nil || undone != 2 {
		t.Fatalf("%v, undone %d times", err, undone)
	}
}

// The host learns the worker's supervisor and its exit, and the output is on
// disk for a Marshal that has to continue after a crash.
func TestWorkerIsRecordedLikeTodaysCommand(t *testing.T) {
	t.Parallel()
	for does, want := range map[string]struct {
		exit  int
		reply string
	}{"works": {0, "The work is done."}, "delegates": {0, "The work is done."}, "dies": {3, ""}} {
		t.Run(does, func(t *testing.T) {
			t.Parallel()
			req := newRequest(t)
			req.Repository = t.TempDir()
			if err := os.Mkdir(statepath.Path(req.Repository), 0o700); err != nil {
				t.Fatal(err)
			}
			var supervisor processgroup.Reference
			exits := []int{}
			ctx := workerterminal.WithLifecycle(t.Context(), func(ref processgroup.Reference) error { supervisor = ref; return nil })
			ctx = workerterminal.WithCompletion(ctx, func(code int) error { exits = append(exits, code); return nil })
			a := newAgent(t, does)
			h, err := a.Launch(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			<-h.Done()
			if supervisor.PID == 0 || !slices.Equal(exits, []int{want.exit}) {
				t.Fatalf("supervisor %+v, exits %v", supervisor, exits)
			}
			last, ok, err := driver.LastAttempt(req)
			if err != nil || !ok || last.Provider != "opencode" || last.State != workerlog.Finished || last.ExitCode == nil || *last.ExitCode != want.exit || last.Reply != want.reply {
				t.Fatalf("%+v, %t, %v", last, ok, err)
			}
		})
	}

	// A host that cannot note the worker gets none.
	a := newAgent(t, "hangs")
	ctx := workerterminal.WithLifecycle(t.Context(), func(processgroup.Reference) error { return errors.New("not noted") })
	if _, err := a.Launch(ctx, newRequest(t)); err == nil || !strings.Contains(err.Error(), "not noted") {
		t.Fatal(err)
	}
}

type meter struct{ outputs atomic.Int32 }

func (*meter) Started(processgroup.Reference) {}
func (m *meter) Output()                      { m.outputs.Add(1) }

// The host's window and meter follow the work, not the protocol.
func TestTheWindowShowsTheWork(t *testing.T) {
	t.Parallel()
	shown, seen := make(chan string, 1), &meter{}
	ctx := workerterminal.WithMeter(t.Context(), seen)
	ctx = workerterminal.WithHost(ctx, func(_ context.Context, socket string) error {
		conn, err := net.Dial("unix", socket)
		if err == nil {
			go func() {
				raw, _ := io.ReadAll(conn)
				shown <- string(raw)
			}()
		}
		return err
	})
	h, err := newAgent(t, "works").Launch(ctx, newRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	<-h.Done()
	if window := <-shown; !strings.Contains(window, "The work is done.") || !strings.Contains(window, `"tool_use"`) || strings.Contains(window, "jsonrpc") {
		t.Fatalf("window %q", window)
	}
	if record, _, _ := h.Outcome(); int(seen.outputs.Load()) != strings.Count(record.Output, "\n") {
		t.Fatalf("%d outputs of %q", seen.outputs.Load(), record.Output)
	}
}

// A stopped worker has no result that could be taken for finished work.
func TestStoppedWorkerSavesNoResult(t *testing.T) {
	t.Parallel()
	req := newRequest(t)
	req.Repository = t.TempDir()
	if err := os.Mkdir(statepath.Path(req.Repository), 0o700); err != nil {
		t.Fatal(err)
	}
	a := newAgent(t, "hangs")
	h, err := a.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Cancel(h); err != nil {
		t.Fatal(err)
	}
	if last, ok, err := driver.LastAttempt(req); err != nil || !ok || last.State == workerlog.Finished || last.ExitCode != nil {
		t.Fatalf("%+v, %t, %v", last, ok, err)
	}
}

func TestWorkerThatOnlyAsksIsStopped(t *testing.T) {
	t.Parallel()
	a := newAgent(t, "asks-for-ever")
	_, got, err := a.run(t, newRequest(t))
	var failed *opencodecli.StreamError
	if !errors.As(err, &failed) || got.ResultCommit == "" {
		t.Fatalf("%+v, %v", got, err)
	}
	methods, messages := a.sent(t)
	prompts := 0
	for i, m := range methods {
		if m == "session/prompt" {
			prompts++
			// Each message names the request just refused, not older ones.
			if text := messages[i].Params.Prompt[0].Text; prompts > 1 && !strings.Contains(text, fmt.Sprintf("refused: Bash: fetch%d ….", prompts-1)) {
				t.Fatalf("message %d: %q", prompts, text)
			}
		}
		if strings.Contains(string(messages[i].Result), "once") || strings.Contains(string(messages[i].Result), "always") {
			t.Fatalf("a request was allowed: %s", messages[i].Result)
		}
	}
	if prompts != maxContinues+1 {
		t.Fatalf("%d messages", prompts)
	}
	if text := strings.Join(got.PermissionDenials, "\n"); len(got.PermissionDenials) != prompts || strings.Contains(text, "hunter2") {
		t.Fatalf("denials %q", text)
	}
}

func TestModelIsPinnedBeforeTheFirstMessage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		model string
		set   []string
	}{
		{"acme/chosen", []string{"model=acme/chosen"}},
		{"acme/chosen#high", []string{"model=acme/chosen", "effort=high"}},
	} {
		req := newRequest(t)
		req.Model = "ignored/because-resolved"
		a := newAgent(t, "works")
		a.ResolveModel = func(context.Context, driver.Request) (string, error) { return tc.model, nil }
		_, got, err := a.run(t, req)
		if err != nil || got.Model != tc.model {
			t.Fatalf("%s: model %q, %v", tc.model, got.Model, err)
		}
		methods, messages := a.sent(t)
		var set []string
		for _, m := range messages[2:slices.Index(methods, "session/prompt")] {
			if m.Method != "session/set_config_option" || m.Params.SessionID != "ses-1" {
				t.Fatalf("%s: %+v", tc.model, m)
			}
			set = append(set, m.Params.ConfigID+"="+m.Params.Value)
		}
		if !slices.Equal(set, tc.set) {
			t.Fatalf("%s: set %q", tc.model, set)
		}
	}

	// Without a choice OpenCode's own configuration decides, and the record
	// names no model, because nothing proves which one ran.
	req := newRequest(t)
	req.Model = ""
	a := newAgent(t, "works")
	_, got, err := a.run(t, req)
	if err != nil || got.Model != "" {
		t.Fatalf("model %q, %v", got.Model, err)
	}
	if methods, _ := a.sent(t); slices.Contains(methods, "session/set_config_option") {
		t.Fatalf("sent %v", methods)
	}
}

func TestAnotherModelNeverGetsTheTask(t *testing.T) {
	t.Parallel()
	for does, want := range map[string]string{
		"unknown-model":  "model not found: acme/chosen",
		"other-model":    `OpenCode uses model "acme/default"; chosen was "acme/chosen"`,
		"nameless-model": "does not say which model",
	} {
		t.Run(does, func(t *testing.T) {
			t.Parallel()
			a := newAgent(t, does)
			_, _, err := a.run(t, newRequest(t))
			var failed *opencodecli.StreamError
			if !errors.As(err, &failed) || !strings.Contains(err.Error(), want) {
				t.Fatalf("%v", err)
			}
			if methods, _ := a.sent(t); slices.Contains(methods, "session/prompt") {
				t.Fatalf("the task was sent: %v", methods)
			}
		})
	}
	a := newAgent(t, "other-variant")
	a.ResolveModel = func(context.Context, driver.Request) (string, error) { return "acme/chosen#high", nil }
	if _, _, err := a.run(t, newRequest(t)); err == nil || !strings.Contains(err.Error(), `OpenCode uses level "low"; chosen was "high"`) {
		t.Fatalf("%v", err)
	}
	if methods, _ := a.sent(t); slices.Contains(methods, "session/prompt") {
		t.Fatalf("the task was sent: %v", methods)
	}

	a = newAgent(t, "works")
	a.ResolveModel = func(context.Context, driver.Request) (string, error) { return " ", nil }
	if _, err := a.Launch(t.Context(), newRequest(t)); !errors.Is(err, driver.ErrInvalidRequest) {
		t.Fatalf("an empty selection was accepted: %v", err)
	}
}

// Failures reach the app in the form of today's command, because its sign-in
// pause, its cooldown and its partial hand-in read that form.
func TestProviderFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		does, want string
		limited    bool
		retry      time.Duration
	}{
		{does: "signed-out", want: "authentication required"},
		{does: "sign-in-ends", want: "authentication required"},
		{does: "limit", want: "slow down", limited: true, retry: 90 * time.Second},
		{does: "quota", want: "all used up", limited: true},
		{does: "fails", want: "upstream broke"},
		{does: "cancels", want: "stopped the task"},
	} {
		t.Run(tc.does, func(t *testing.T) {
			t.Parallel()
			a := newAgent(t, tc.does)
			h, got, err := a.run(t, newRequest(t))
			var failed *opencodecli.StreamError
			if !errors.As(err, &failed) || !strings.Contains(err.Error(), tc.want) || failed.RateLimit != tc.limited || failed.RetryAfter != tc.retry {
				t.Fatalf("%+v, %v", failed, err)
			}
			record, runErr, done := h.Outcome()
			if !done || !errors.As(runErr, &failed) || record.ExitCode != 1 || !strings.Contains(record.Output, tc.want) {
				t.Fatalf("outcome %+v, %v", record, runErr)
			}
			if strings.Contains(record.Output+err.Error(), "sk-example") {
				t.Fatal("a key was recorded")
			}
			if got.ResultCommit == "" || got.Mode != marshal.Native {
				t.Fatalf("no partial hand-in: %+v", got)
			}
			methods, _ := a.sent(t)
			if n := len(slices.DeleteFunc(methods, func(m string) bool { return m != "session/prompt" })); n > 1 {
				t.Fatalf("the task was sent %d times", n)
			}
			if tc.does == "fails" && !slices.Equal(got.FilesTouched, []string{"real.txt"}) {
				t.Fatalf("unfinished work is lost: %+v", got)
			}
		})
	}
}

func TestProcessThatDies(t *testing.T) {
	t.Parallel()
	h, got, err := newAgent(t, "dies").run(t, newRequest(t))
	record, runErr, _ := h.Outcome()
	if err != nil || got.ResultCommit == "" || runErr == nil || record.ExitCode != 3 || !strings.Contains(record.Output, "out of memory") {
		t.Fatalf("%+v, %v; outcome %+v, %v", got, err, record, runErr)
	}

	// Ended from outside: the task is started again instead of handed in, as
	// with today's command, killed in the same way. The signal can be seen
	// only where a process supervisor passes it on.
	h, got, err = newAgent(t, "killed").run(t, newRequest(t))
	record, runErr, _ = h.Outcome()
	if runErr == nil || record.ExitCode == 0 {
		t.Fatalf("outcome %+v, %v", record, runErr)
	}
	if runtime.GOOS != "linux" {
		return
	}
	native := today(t)
	script, readErr := os.ReadFile(native.Binary)
	if readErr != nil {
		t.Fatal(readErr)
	}
	killed := strings.Replace(string(script), "echo work > real.txt", "kill -9 $$", 1)
	if err := os.WriteFile(native.Binary, []byte(killed), 0o755); err != nil {
		t.Fatal(err)
	}
	old, launchErr := native.Launch(t.Context(), newRequest(t))
	if launchErr != nil {
		t.Fatal(launchErr)
	}
	before, beforeErr := native.Wait(t.Context(), old)
	oldRecord, _, _ := old.Outcome()
	var cause, want model.WorkerInterruption
	errors.As(err, &cause)
	errors.As(beforeErr, &want)
	if cause != want || record.ExitCode != oldRecord.ExitCode || (got.ResultCommit == "") != (before.ResultCommit == "") {
		t.Fatalf("exit %d, %+v, %v; today: exit %d, %+v, %v", record.ExitCode, got, err, oldRecord.ExitCode, before, beforeErr)
	}
	if cause != model.WorkerCrash || record.ExitCode != 128+int(syscall.SIGKILL) || got.ResultCommit != "" {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestCancelStopsTheWorkerAndKeepsItsFiles(t *testing.T) {
	t.Parallel()
	a := newAgent(t, "hangs")
	req := newRequest(t)
	h, err := a.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(req.Worktree, "real.txt"), []byte("kept\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.Cancel(h); err != nil {
		t.Fatal(err)
	}
	if _, runErr, done := h.Outcome(); !done || !errors.Is(runErr, context.Canceled) {
		t.Fatalf("done=%t, %v", done, runErr)
	}
	if git(t, req.Worktree, "rev-parse", "HEAD") != req.Task.BaseCommit || git(t, req.Worktree, "status", "--porcelain") != "?? real.txt" {
		t.Fatal("the worktree was touched")
	}

	// The end of the waiting context stops a worker too.
	h, err = a.Launch(t.Context(), newRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := a.Wait(ctx, h); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v", err)
	}
	if _, _, done := h.Outcome(); !done {
		t.Fatal("the worker still runs")
	}
}

// Not parallel: it changes openWait, and the parallel tests run after it.
func TestAgentThatNeverOpensASession(t *testing.T) {
	defer func(d time.Duration) { openWait = d }(openWait)
	openWait = 300 * time.Millisecond
	a := newAgent(t, "silent")
	if _, _, err := a.run(t, newRequest(t)); err == nil || !strings.Contains(err.Error(), "opened no session") {
		t.Fatalf("%v", err)
	}
	a.Binary = filepath.Join(t.TempDir(), "missing-opencode")
	if h, err := a.Launch(t.Context(), newRequest(t)); err == nil {
		// The supervisor finds out that the file is missing.
		if _, err = a.Wait(t.Context(), h); err == nil {
			t.Fatal("a missing binary went unnoticed")
		}
	}
	a.Binary = "missing-opencode-on-path"
	if _, err := a.Launch(t.Context(), newRequest(t)); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("%v", err)
	}
}

func TestLongOutputIsCutAtAWholeEvent(t *testing.T) {
	t.Parallel()
	_, got, err := newAgent(t, "talks").run(t, newRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	output := got.RuntimeObserved[0].Output
	events, note, cut := strings.Cut(output, "[truncated: ")
	if !cut || len(events) > maxOutput || !strings.Contains(note, "bytes dropped]") {
		t.Fatalf("%d bytes, %q", len(events), note)
	}
	eventKinds(t, events)
	if len(got.Limits) != 1 || got.Limits[0].Kind != "driver_output" || got.Limits[0].KeptBytes != int64(len(events)) {
		t.Fatalf("limits %+v", got.Limits)
	}
	if !slices.Equal(got.Claims, []string{"All said."}) {
		t.Fatalf("the final reply is lost: %q", got.Claims)
	}
}

// OpenCode is a worker only: nothing here can hold the Marshal conversation.
func TestNoPathToTheMarshalRole(t *testing.T) {
	t.Parallel()
	var d any = &Driver{}
	if _, ok := d.(chattransport.SessionDriver); ok {
		t.Fatal("the worker driver can be used as a conversation")
	}
	if _, ok := d.(chattransport.Transport); ok {
		t.Fatal("the worker driver can be used as a chat")
	}
	if _, err := chattransport.New(provider, nil); !errors.Is(err, chattransport.ErrUnqualified) {
		t.Fatalf("OpenCode has a chat: %v", err)
	}
	for name, change := range map[string]func(*driver.Request){
		"no task":        func(r *driver.Request) { r.Task = marshal.Task{} },
		"no task ID":     func(r *driver.Request) { r.Task.PlanTaskID = "" },
		"no worker":      func(r *driver.Request) { r.Task.Worker = "" },
		"another worker": func(r *driver.Request) { r.Task.Worker = "claude" },
		"no base":        func(r *driver.Request) { r.Task.BaseCommit = "" },
		"no worktree":    func(r *driver.Request) { r.Worktree = "relative" },
		"no brief":       func(r *driver.Request) { r.Brief = " " },
	} {
		a := newAgent(t, "works")
		req := newRequest(t)
		change(&req)
		if _, err := a.Launch(t.Context(), req); !errors.Is(err, driver.ErrInvalidRequest) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(a.wire); err == nil {
			t.Errorf("%s: a process was started", name)
		}
	}
	if _, err := (&Driver{}).Wait(t.Context(), driver.NewHandle(newRequest(t))); !errors.Is(err, driver.ErrInvalidRequest) {
		t.Fatalf("a foreign worker was accepted: %v", err)
	}
}

// A project that already has a saved OpenCode model keeps it, with the command
// in use today and over the protocol.
func TestSavedOpenCodeModelIsKept(t *testing.T) {
	t.Parallel()
	var saved marshal.Settings
	if err := json.Unmarshal([]byte(`{"worker_models":"opencode=acme/saved:latest"}`), &saved); err != nil {
		t.Fatal(err)
	}
	req := newRequest(t)
	req.Model, _ = saved.WorkerDefault("opencode")
	if req.Model != "acme/saved:latest" {
		t.Fatalf("saved model read as %q", req.Model)
	}
	if args := today(t).Args(req); !slices.Equal(args, []string{"run", "--standalone", "--format", "json", "-m", "acme/saved:latest", req.Brief}) {
		t.Fatalf("today's command changed: %q", args)
	}
	a := newAgent(t, "works")
	_, got, err := a.run(t, req)
	if err != nil || got.Model != "acme/saved:latest" {
		t.Fatalf("model %q, %v", got.Model, err)
	}
	if _, messages := a.sent(t); messages[2].Params.Value != "acme/saved:latest" {
		t.Fatalf("sent %+v", messages[2])
	}
}

func TestTheRecordIsForgottenWithItsHandle(t *testing.T) {
	t.Parallel()
	a := newAgent(t, "works")
	left := func() int {
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.runs)
	}
	if h, _, err := a.run(t, newRequest(t)); err != nil || a.find(h) == nil || left() != 1 {
		t.Fatalf("the run is not found: %v", err)
	}
	for deadline := time.Now().Add(10 * time.Second); left() > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("finished runs pile up")
		}
		runtime.GC()
	}
}
