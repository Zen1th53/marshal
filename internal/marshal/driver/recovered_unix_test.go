//go:build linux || darwin

package driver

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerlog"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

const attemptHostRole = "__test_attempt_host"

// The test binary plays the Marshal process that is killed.
func init() {
	if len(os.Args) != 5 || os.Args[1] != attemptHostRole {
		return
	}
	repository, marker, script := os.Args[2], os.Args[3], os.Args[4]
	// The worker's exit is known, and Marshal gets no further.
	ctx := workerterminal.WithCompletion(context.Background(), func(int) error {
		lifelineMust(os.WriteFile(marker, nil, 0o600))
		select {}
	})
	_, err := attemptWorker("codex", script).Launch(ctx, attemptRequest(repository))
	lifelineMust(err)
	time.Sleep(2 * time.Minute)
	os.Exit(0)
}

func attemptWorker(provider, script string) Native {
	parse := map[string]func([]byte) []marshal.CommandRecord{"codex": parseCodex, "claude": parseClaude, "agy": parseAgy}[provider]
	return Native{Provider: provider, Binary: "/bin/sh", Parse: parse, Args: func(Request) []string { return []string{"-c", script} }}
}

func attemptRequest(repository string) Request {
	return Request{RunID: "run/1", Task: marshal.Task{PlanTaskID: "T1", Worker: "codex", BaseCommit: "base"},
		Repository: repository, Worktree: statepath.Path(repository, "worktrees", "T1"), Brief: "work"}
}

func attemptRepository(t *testing.T) string {
	t.Helper()
	repository := t.TempDir()
	if err := os.MkdirAll(statepath.Path(repository, "worktrees", "T1"), 0o700); err != nil {
		t.Fatal(err)
	}
	return repository
}

func runAttempt(t *testing.T, ctx context.Context, n Native, req Request) *Handle {
	t.Helper()
	h, err := n.Launch(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.done:
	case <-time.After(10 * time.Minute): // masking many MB is slow under the race detector
		t.Fatal("the worker never ended")
	}
	return h
}

func lastAttempt(t *testing.T, req Request) RecoveredAttempt {
	t.Helper()
	last, ok, err := LastAttempt(req)
	if err != nil || !ok {
		t.Fatalf("nothing recovered: %v", err)
	}
	return last
}

func attemptDirs(t *testing.T, repository string) []string {
	t.Helper()
	dirs, err := filepath.Glob(statepath.Path(repository, attemptsDir, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return dirs
}

// Recording changes nothing in what the driver returns, and the saved output
// parses to the same result as the live one.
func TestRecordedOutputParsesLikeLiveOutput(t *testing.T) {
	long := string(streamOfSize(maxStream+3<<20, terminalRecord))
	for name, tc := range map[string]struct {
		provider, stream string
		ended            bool
	}{
		"codex":        {"codex", string(fixture(t, "codex-exec.jsonl")), true},
		"agy":          {"agy", string(fixture(t, "agy-print.jsonl")), true},
		"agy denials":  {"agy", string(fixture(t, "agy-denials.jsonl")), false},
		"claude":       {"claude", claudeStream, true},
		"past the cap": {"codex", long, false},
		"at the cap":   {"codex", string(streamOfSize(maxStream, terminalRecord)), false},
		"too long end": {"codex", string(streamOfSize(maxStream+1, `{"pad":"`+strings.Repeat("y", maxTerminalRecord)+`"}`)), false},
		"no output":    {"claude", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			worker := attemptWorker(tc.provider, `cat "$0"; echo problem >&2; exit 3`)
			file := streamFile(t, tc.stream)
			worker.Args = func(Request) []string {
				return []string{"-c", `cat "$0"; echo problem >&2; exit 3`, file}
			}
			req := attemptRequest(attemptRepository(t))
			plain := req
			plain.Repository = ""
			want, got := runAttempt(t, t.Context(), worker, plain), runAttempt(t, t.Context(), worker, req)
			for field, pair := range map[string][2]any{
				"observed": {want.observed, got.observed}, "raw output": {want.rawOutput, got.rawOutput}, "reported": {want.reported, got.reported},
				"claims": {want.claims, got.claims}, "denials": {want.denials, got.denials}, "limits": {want.limits, got.limits},
			} {
				if !reflect.DeepEqual(pair[0], pair[1]) {
					t.Errorf("%s changed by recording", field)
				}
			}
			dirs := attemptDirs(t, req.Repository)
			if len(dirs) != 1 {
				t.Fatalf("attempts = %v", dirs)
			}
			record, err := workerlog.Load(dirs[0])
			if err != nil {
				t.Fatal(err)
			}
			stream := recordedStream(record)
			reported, limits := stream.result(worker.Parse)
			var live []any
			for _, limit := range got.limits {
				if strings.HasPrefix(limit.Kind, "worker_stream") {
					live = append(live, limit)
				}
			}
			if !reflect.DeepEqual(reported, got.reported) || len(limits) != len(live) || len(limits) == 1 && !reflect.DeepEqual(any(limits[0]), live[0]) {
				t.Errorf("saved output parses to %d actions and %+v, live %d and %+v", len(reported), limits, len(got.reported), live)
			}
			last := lastAttempt(t, req)
			if last.State != workerlog.Finished || last.ExitCode == nil || *last.ExitCode != 3 || last.Provider != tc.provider || last.Ended != tc.ended {
				t.Errorf("recovered = %+v", last)
			}
			if reply := strings.Join(got.claims, ""); last.Reply != reply {
				t.Errorf("reply = %q, live %q", last.Reply, reply)
			}
			if len(last.Denials) != len(got.denials) {
				t.Errorf("denials = %q, live %q", last.Denials, got.denials)
			}
		})
	}
}

func startAttemptHost(t *testing.T, repository, script string) (*exec.Cmd, string) {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "exited")
	host := exec.Command(os.Args[0], attemptHostRole, repository, marker, script)
	host.Stderr = os.Stderr
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Process.Kill(); _ = host.Wait() })
	return host, marker
}

func waitAttempt(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: waited too long", what)
		}
	}
}

// The worker had ended when Marshal was killed: everything is there.
func TestKilledHostKeepsEndedAttempt(t *testing.T) {
	t.Parallel()
	repository := attemptRepository(t)
	host, marker := startAttemptHost(t, repository, "cat <<'END'\n"+string(fixture(t, "codex-exec.jsonl"))+"\nEND\nexit 4")
	waitAttempt(t, "worker exit", func() bool { _, err := os.Stat(marker); return err == nil })
	_ = host.Process.Kill()
	_ = host.Wait()
	last := lastAttempt(t, attemptRequest(repository))
	if last.State != workerlog.Finished || last.ExitCode == nil || *last.ExitCode != 4 || !last.Ended || last.Reply != "done" || len(last.Reported) != 1 {
		t.Fatalf("recovered = %+v", last)
	}
}

// Marshal was killed before it knew the exit: the reply is there, and the exit
// code stays unknown.
func TestKilledHostNeverGuessesTheExit(t *testing.T) {
	t.Parallel()
	repository := attemptRepository(t)
	host, _ := startAttemptHost(t, repository, "cat <<'END'\n"+string(fixture(t, "codex-exec.jsonl"))+"\nEND\nsleep 120")
	req := attemptRequest(repository)
	waitAttempt(t, "final record", func() bool { last, ok, err := LastAttempt(req); return err == nil && ok && last.Ended })
	_ = host.Process.Kill()
	_ = host.Wait()
	last := lastAttempt(t, req)
	if last.State != workerlog.Unfinished || last.ExitCode != nil || !last.Ended || last.Reply != "done" {
		t.Fatalf("recovered = %+v", last)
	}
}

// The files are private, and what is read back is masked, also a value written
// with JSON escapes, and whatever the work mode is.
func TestRecoveredAttemptIsMasked(t *testing.T) {
	const secret = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	escaped := strings.Replace(secret, "g", `\u0067`, 1)
	stream := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"tool --token ` + escaped + `"}}]}}
{"type":"result","result":"used ` + escaped + ` for owner@example.com","permission_denials":[{"tool_name":"Bash","tool_input":{"command":"tool --token ` + escaped + `"}}]}
`
	for _, manual := range []bool{false, true} {
		req := attemptRequest(attemptRepository(t))
		req.Manual = manual
		runAttempt(t, t.Context(), attemptWorker("claude", "cat <<'END'\n"+stream+"END"), req)
		last := lastAttempt(t, req)
		text, err := json.Marshal(last)
		if err != nil {
			t.Fatal(err)
		}
		if last.Reply == "" || len(last.Reported) != 1 || len(last.Denials) != 1 {
			t.Fatalf("recovered = %s", text)
		}
		for _, private := range []string{secret, secret[4:], "owner@example.com"} {
			if strings.Contains(string(text), private) {
				t.Errorf("manual %v: %q shown in %s", manual, private, text)
			}
		}
		if err := filepath.WalkDir(statepath.Path(req.Repository, attemptsDir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := entry.Info()
			if err == nil && (entry.IsDir() && info.Mode().Perm() != 0o700 || !entry.IsDir() && info.Mode().Perm() != 0o600) {
				t.Errorf("%s has mode %v", entry.Name(), info.Mode())
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// A terminal window still gets the worker's output while it is recorded.
func TestRecordedOutputReachesTheWindow(t *testing.T) {
	var mu sync.Mutex
	var shown strings.Builder
	ctx := workerterminal.WithHost(t.Context(), func(_ context.Context, socket string) error {
		c, err := net.Dial("unix", socket)
		if err != nil {
			return err
		}
		go func() {
			defer c.Close()
			for buf := make([]byte, 4096); ; {
				n, err := c.Read(buf)
				mu.Lock()
				shown.Write(buf[:n])
				mu.Unlock()
				if err != nil {
					return
				}
			}
		}()
		return nil
	})
	req := attemptRequest(attemptRepository(t))
	runAttempt(t, ctx, attemptWorker("codex", "echo to-the-window; echo problem >&2"), req)
	waitAttempt(t, "window output", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return strings.Contains(shown.String(), "to-the-window") && strings.Contains(shown.String(), "problem")
	})
	if last := lastAttempt(t, req); last.State != workerlog.Finished {
		t.Fatalf("recovered = %+v", last)
	}
}

// Work that was stopped never reads as finished, even if the CLI exits with 0.
func TestStoppedAttemptHasNoResult(t *testing.T) {
	req := attemptRequest(attemptRepository(t))
	h, err := attemptWorker("codex", "trap 'exit 0' TERM; echo ready; while :; do sleep 0.05; done").Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	waitAttempt(t, "worker output", func() bool {
		record, err := workerlog.Load(attemptDirs(t, req.Repository)[0])
		return err == nil && len(record.Stdout.Head) > 0
	})
	if err := (Native{}).Cancel(h); err != nil {
		t.Fatal(err)
	}
	if last := lastAttempt(t, req); last.State != workerlog.Unfinished || last.ExitCode != nil {
		t.Fatalf("recovered = %+v", last)
	}
}

// Every launch of a task has its own record and the newest is read. A refused
// launch leaves none: the start time shows that what is read is older.
func TestEachLaunchHasItsOwnRecord(t *testing.T) {
	req := attemptRequest(attemptRepository(t))
	for _, reply := range []string{"first", "second"} {
		time.Sleep(2 * time.Millisecond)
		before := time.Now().Truncate(time.Millisecond)
		runAttempt(t, t.Context(), attemptWorker("claude", `echo '{"type":"result","result":"`+reply+`"}'`), req)
		if last := lastAttempt(t, req); last.Reply != reply || last.Started.Before(before) || last.Started.After(time.Now()) {
			t.Fatalf("recovered = %+v, launched at %v", last, before)
		}
	}
	time.Sleep(2 * time.Millisecond)
	secondEnded := time.Now()
	dirs := attemptDirs(t, req.Repository)
	refused := func(what string) {
		t.Helper()
		if now := attemptDirs(t, req.Repository); !slices.Equal(now, dirs) || len(dirs) != 2 {
			t.Fatalf("%s: attempts = %v, before %v", what, now, dirs)
		}
		if last := lastAttempt(t, req); last.Reply != "second" || !last.Started.Before(secondEnded) {
			t.Fatalf("%s: recovered = %+v", what, last)
		}
	}
	refused("after two launches")
	missing := attemptWorker("claude", "")
	missing.Binary = filepath.Join(t.TempDir(), "missing")
	if h, err := missing.Launch(t.Context(), req); err == nil {
		<-h.done // the supervisor started and reported the missing program
		dirs = attemptDirs(t, req.Repository)
		if last := lastAttempt(t, req); last.ExitCode == nil || *last.ExitCode == 0 {
			t.Fatalf("missing program: recovered = %+v", last)
		}
		if err := os.RemoveAll(dirs[len(dirs)-1]); err != nil {
			t.Fatal(err)
		}
		dirs = dirs[:len(dirs)-1]
	}
	refused("program missing")
	ctx := workerterminal.WithLifecycle(t.Context(), func(processgroup.Reference) error { return errors.New("not accepted") })
	if _, err := attemptWorker("claude", "sleep 60").Launch(ctx, req); err == nil {
		t.Fatal("a refused launch succeeded")
	}
	refused("launch refused")
	if governedHoldAvailable() {
		start, err := attemptWorker("claude", "echo ran").LaunchHeld(t.Context(), req, "attempt-key")
		if err != nil {
			t.Fatal(err)
		}
		if err := start.Abort(); err != nil {
			t.Fatal(err)
		}
		refused("held launch aborted")
		if start, err = attemptWorker("claude", `echo '{"type":"result","result":"held"}'`).LaunchHeld(t.Context(), req, "attempt-key"); err != nil {
			t.Fatal(err)
		}
		h, err := start.Release()
		if err != nil {
			t.Fatal(err)
		}
		<-h.done
		if last := lastAttempt(t, req); last.Reply != "held" || last.State != workerlog.Finished {
			t.Fatalf("held launch: recovered = %+v", last)
		}
	}
}

// Output that cannot be saved is said once, without a private path, and the
// worker runs on.
func TestUnsavedOutputNeverStopsTheWorker(t *testing.T) {
	req := attemptRequest(attemptRepository(t))
	outside := t.TempDir()
	if err := os.Symlink(outside, statepath.Path(req.Repository, attemptsDir)); err != nil {
		t.Fatal(err)
	}
	var said []string
	req.RecordActivity = func(text string) { said = append(said, text) }
	h := runAttempt(t, t.Context(), attemptWorker("claude", `echo '{"type":"result","result":"fine"}'`), req)
	if h.runErr != nil || !slices.Equal(h.claims, []string{"fine"}) {
		t.Fatalf("worker result = %v, %q", h.runErr, h.claims)
	}
	if len(said) != 1 || !strings.Contains(said[0], "T1") || strings.Contains(said[0], req.Repository) {
		t.Errorf("activity = %q", said)
	}
	if left, err := os.ReadDir(outside); err != nil || len(left) != 0 {
		t.Errorf("written through a link: %v, %v", left, err)
	}
	if _, _, err := LastAttempt(req); err == nil {
		t.Error("a linked folder was read")
	}
}

// Without a project state folder, or for a session that is no task, nothing is
// saved and nothing is created.
func TestOnlyTasksOfAProjectAreRecorded(t *testing.T) {
	req := attemptRequest(t.TempDir())
	req.Worktree = t.TempDir()
	runAttempt(t, t.Context(), attemptWorker("codex", "echo x"), req)
	if entries, err := os.ReadDir(req.Repository); err != nil || len(entries) != 0 {
		t.Fatalf("created %v (%v)", entries, err)
	}
	req = attemptRequest(attemptRepository(t))
	req.Worktree = req.Repository // the record would lie where the worker writes
	runAttempt(t, t.Context(), attemptWorker("codex", "echo x"), req)
	if dirs := attemptDirs(t, req.Repository); len(dirs) != 0 {
		t.Fatalf("recorded inside the worktree: %v", dirs)
	}
}

// A project that already has state from an earlier version keeps every byte of
// it, has nothing to recover, and still opens after a recorded worker.
func TestExistingProjectStateIsKept(t *testing.T) {
	req := attemptRequest(attemptRepository(t))
	files := map[string]string{
		"state.db": "synthetic database", "session.json": `{"mode":"manual"}`, "launches/a.json": `{"key":"k"}`,
		"evidence/task-relay-latest.txt": "relay", "worktrees/T1/real.txt": "work",
	}
	for name, content := range files {
		path := statepath.Path(req.Repository, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if last, ok, err := LastAttempt(req); ok || err != nil {
		t.Fatalf("recovered %+v, %v from a project without attempts", last, err)
	}
	runAttempt(t, t.Context(), attemptWorker("codex", "echo x"), req)
	now := map[string]string{}
	state := statepath.Path(req.Repository)
	if err := filepath.WalkDir(state, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == filepath.Join(state, attemptsDir) {
			return filepath.SkipDir
		}
		if entry.IsDir() {
			return nil
		}
		name, _ := filepath.Rel(state, path)
		content, err := os.ReadFile(path)
		now[name] = string(content)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(now, files) {
		t.Errorf("existing state changed: %v", now)
	}
	if err := statepath.Validate(req.Repository); err != nil {
		t.Errorf("the project no longer opens: %v", err)
	}
	lastAttempt(t, req)
}

// When the disk failed, the end of the output is taken from the stored result.
func TestRecordedStreamWithoutItsEnd(t *testing.T) {
	code := 0
	record := workerlog.Record{State: workerlog.Finished, ExitCode: &code, Final: []byte(`{"type":"result","result":"saved"}`),
		Stdout: workerlog.Output{Head: []byte("{\"type\":\"system\"}\n{\"type\":\"res"), Written: 500, Stopped: true}}
	last := recoverAttempt(Request{}, "claude", record)
	if last.Reply != "saved" || !last.Ended || len(last.Limits) != 1 {
		t.Fatalf("recovered = %+v", last)
	}
	record.State, record.ExitCode, record.Final = workerlog.Torn, nil, nil
	record.Stdout = workerlog.Output{Head: record.Stdout.Head, Written: int64(len(record.Stdout.Head)), Cut: true}
	if last = recoverAttempt(Request{}, "claude", record); last.Reply != "" || last.Ended || last.ExitCode != nil {
		t.Fatalf("torn output recovered as %+v", last)
	}
}

// The saved output of a finished worker gives the same figures as the live one.
func TestRecoveredAttemptKeepsItsUsage(t *testing.T) {
	for provider, name := range map[string]string{"claude": "synthetic_claude_multicall.jsonl", "agy": "synthetic_agy_multistep.jsonl"} {
		stream := string(fixture(t, name))
		file := streamFile(t, stream)
		worker := attemptWorker(provider, "")
		worker.Args = func(Request) []string { return []string{"-c", `cat "$0"`, file} }
		req := attemptRequest(attemptRepository(t))
		runAttempt(t, t.Context(), worker, req)
		want := readUsage(provider, stream, maxStream)
		if got := lastAttempt(t, req).Usage; want.ModelMs == nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: usage = %+v, want %+v", provider, got, want)
		}
	}
}
