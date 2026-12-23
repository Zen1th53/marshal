package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// sessionOperationSamples has one valid command for each operation.
func sessionOperationSamples(t *testing.T, project string) []control.SessionCommand {
	t.Helper()
	ops := []control.SessionOperation{
		control.ReadJournal{}, control.ListQueue{}, control.EditQueued{Message: "m", Revision: 1, Text: "text"},
		control.MoveQueued{First: "a", Second: "b", FirstRevision: 1, SecondRevision: 1}, control.LabelSession{Pinned: new(bool)},
		control.RemoveQueued{Message: "m", Revision: 1}, control.SendQueuedNow{Message: "m", Revision: 1},
		control.ContinueQueue{Held: []control.Ref{"m"}}, control.MessageArrived{Message: "m"}, control.SendMessageAgain{Message: "m", NewID: "n"}, control.ReadFacts{},
		control.ChooseModel{Model: "a"}, control.ChooseLevel{Level: "high"}, control.ChooseMode{Mode: "plan"},
		control.RunProviderCommand{Command: "compact"}, control.StopTurn{Turn: "t"}, control.AddToTurn{Turn: "t", Message: "m", Text: "text"},
		control.FindFiles{Query: "a"}, control.PutAttachment{FileName: "a.png", MediaType: "image/png", Data: []byte("x")},
		control.ListSessions{}, control.NewSession{}, control.ResumeSession{}, control.CopySession{}, control.EndSession{}, control.RewindSession{Turn: "t"},
		control.ReadWorkerOutput{Worker: "w", Attempt: "1"}, control.ReadOutput{Record: 7}, control.OwnerCommand{Client: "c", Command: "run"},
		control.AnswerCodexCard{Card: "c", Candidate: "b", Choice: control.CodexCardWait},
		control.BeginSignIn{Client: "c", Provider: "claude"}, control.EndSignIn{Client: "c", Handover: "h"},
		control.ClientJoined{Client: "c", Kind: control.ClientTerminal}, control.ClientLeft{Client: "c"},
		control.ListPermissions{}, control.AnswerPermission{ID: "p"}, control.NoteOrder{Said: time.Now(), Text: "merge order-1"},
	}
	seen := map[string]bool{}
	var commands []control.SessionCommand
	for _, op := range ops {
		seen[op.Name()] = true
		commands = append(commands, control.SessionCommand{RequestID: "request-" + strings.ReplaceAll(op.Name(), "/", "-"), ProjectID: project, Session: "chat", Operation: op})
	}
	for _, name := range control.SessionOperationNames() {
		if !seen[name] {
			t.Fatalf("no sample for %s", name)
		}
	}
	return commands
}

// setSessionHandlers replaces the table for one test.
func setSessionHandlers(t *testing.T, handlers map[string]sessionOperationHandler) {
	t.Helper()
	swap := func(to map[string]sessionOperationHandler) map[string]sessionOperationHandler {
		sessionOperationHandlers.Lock()
		defer sessionOperationHandlers.Unlock()
		old := sessionOperationHandlers.byName
		sessionOperationHandlers.byName = to
		return old
	}
	old := swap(handlers)
	t.Cleanup(func() { swap(old) })
}

func sessionOperationHost(t *testing.T) (*ExecutionHost, context.Context) {
	t.Helper()
	r := runtimeForPlan(t)
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Shutdown(context.Background()) })
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return h, local.Context(t.Context())
}

// fillReply sets every field of a reply: strings to text, everything that can
// be unknown to something known.
func fillReply(v reflect.Value, text string) {
	switch v.Kind() {
	case reflect.String:
		switch v.Type() {
		case sessionRefType:
			v.SetString("ref-1")
		case sessionPathType:
			v.SetString("internal/a.go")
		default:
			v.SetString(text)
		}
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillReply(v.Elem(), text)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillReply(v.Index(0), text)
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			v.Set(reflect.ValueOf(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)))
			return
		}
		for i := range v.NumField() {
			fillReply(v.Field(i), text)
		}
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint8, reflect.Uint64:
		v.SetUint(7)
	}
}

func filledReply(text string) control.SessionReply {
	var reply control.SessionReply
	fillReply(reflect.ValueOf(&reply).Elem(), text)
	return reply
}

func TestSessionOperationWithoutHandlerLeavesRequestFree(t *testing.T) {
	h, owner := sessionOperationHost(t)
	setSessionHandlers(t, map[string]sessionOperationHandler{})
	commands := sessionOperationSamples(t, h.runtime.ProjectIdentity())
	for _, c := range commands {
		reply, err := h.SessionOperation(owner, c)
		if !errors.Is(err, model.ErrUnavailable) || !strings.Contains(err.Error(), c.Operation.Name()+" is not available yet") || !reflect.DeepEqual(reply, control.SessionReply{}) {
			t.Errorf("%s: %+v %v", c.Operation.Name(), reply, err)
		}
	}
	// Once the operation exists, the same request goes through.
	var calls atomic.Int32
	handlers := map[string]sessionOperationHandler{}
	for _, name := range control.SessionOperationNames() {
		handlers[name] = func(context.Context, *ExecutionHost, control.SessionCommand) (control.SessionReply, error) {
			calls.Add(1)
			return filledReply("text"), nil
		}
	}
	setSessionHandlers(t, handlers)
	for _, c := range commands {
		if reply, err := h.SessionOperation(owner, c); err != nil || reply.State != control.Completed || reply.RequestID != c.RequestID {
			t.Errorf("%s: %+v %v", c.Operation.Name(), reply, err)
		}
	}
	if int(calls.Load()) != len(commands) {
		t.Fatalf("%d calls for %d commands", calls.Load(), len(commands))
	}
}

func TestSessionOperationSameRequestHasOneEffect(t *testing.T) {
	h, owner := sessionOperationHost(t)
	for _, c := range sessionOperationSamples(t, h.runtime.ProjectIdentity()) {
		t.Run(c.Operation.Name(), func(t *testing.T) {
			calls := 0
			setSessionHandlers(t, map[string]sessionOperationHandler{c.Operation.Name(): func(context.Context, *ExecutionHost, control.SessionCommand) (control.SessionReply, error) {
				calls++
				return filledReply(fmt.Sprintf("call %d", calls)), nil
			}})
			first, err := h.SessionOperation(owner, c)
			if err != nil {
				t.Fatal(err)
			}
			second, err := h.SessionOperation(owner, c)
			if err != nil {
				t.Fatal(err)
			}
			if c.Repeatable() {
				// A repeated read shows the present state, not an old one.
				if calls != 2 || reflect.DeepEqual(first, second) {
					t.Fatalf("%d calls, same reply %t", calls, reflect.DeepEqual(first, second))
				}
				return
			}
			if calls != 1 || !reflect.DeepEqual(first, second) {
				t.Fatalf("%d calls\n%+v\n%+v", calls, first, second)
			}
			other := c
			other.Session = "another-chat"
			if _, err := h.SessionOperation(owner, other); !errors.Is(err, model.ErrConflict) || calls != 1 {
				t.Fatalf("the same request for something else: %d calls, %v", calls, err)
			}
			if _, err := h.SessionOperation(t.Context(), c); !errors.Is(err, model.ErrPolicyDenied) {
				t.Fatalf("a stranger read the result: %v", err)
			}
			receipt, err := h.Receipt(owner, c.RequestID)
			if err != nil || receipt.State != control.Completed {
				t.Fatalf("%+v %v", receipt, err)
			}
			if data, _ := json.Marshal(receipt); strings.Contains(string(data), "call 1") {
				t.Fatalf("the receipt shows the result: %s", data)
			}
		})
	}
}

func TestSessionOperationTwoTerminalsAtOnce(t *testing.T) {
	h, owner := sessionOperationHost(t)
	started, finish := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	setSessionHandlers(t, map[string]sessionOperationHandler{"turn/stop": func(context.Context, *ExecutionHost, control.SessionCommand) (control.SessionReply, error) {
		calls.Add(1)
		close(started)
		<-finish
		return control.SessionReply{}, nil
	}})
	c := control.SessionCommand{RequestID: "stop", ProjectID: h.runtime.ProjectIdentity(), Session: "chat", Operation: control.StopTurn{Turn: "t"}}
	done := make(chan error, 1)
	go func() {
		_, err := h.SessionOperation(owner, c)
		done <- err
	}()
	<-started
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if reply, err := h.SessionOperation(owner, c); err != nil || reply.State != control.Accepted {
				t.Errorf("while it runs: %+v %v", reply, err)
			}
		})
	}
	wg.Wait()

	// The host does not go away under a running operation, and takes no more.
	stopped := make(chan error, 1)
	go func() { stopped <- h.Shutdown(context.Background()) }()
	next := c
	for i := 0; ; i++ {
		next.RequestID = fmt.Sprintf("late-%d", i)
		next.Operation = control.StopTurn{Turn: "late"}
		h.mu.Lock()
		closed := h.closed
		h.mu.Unlock()
		if closed {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := h.SessionOperation(owner, next); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("accepted while stopping: %v", err)
	}
	select {
	case <-stopped:
		t.Fatal("the host stopped under a running operation")
	default:
	}
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("%d effects", calls.Load())
	}
}

func TestSessionOperationOutlivesItsTerminal(t *testing.T) {
	h, owner := sessionOperationHost(t)
	started, finish := make(chan struct{}, 1), make(chan struct{})
	setSessionHandlers(t, map[string]sessionOperationHandler{
		"session/new": func(ctx context.Context, _ *ExecutionHost, _ control.SessionCommand) (control.SessionReply, error) {
			started <- struct{}{}
			<-finish
			return filledReply("done"), ctx.Err()
		},
		"session/list": func(ctx context.Context, _ *ExecutionHost, _ control.SessionCommand) (control.SessionReply, error) {
			started <- struct{}{}
			<-ctx.Done()
			return control.SessionReply{}, ctx.Err()
		},
	})
	project := h.runtime.ProjectIdentity()
	run := func(c control.SessionCommand) error {
		terminal, closeTerminal := context.WithCancel(owner)
		defer closeTerminal()
		done := make(chan error, 1)
		go func() {
			_, err := h.SessionOperation(terminal, c)
			done <- err
		}()
		<-started
		closeTerminal()
		if !c.Repeatable() {
			close(finish)
		}
		return <-done
	}
	c := control.SessionCommand{RequestID: "new", ProjectID: project, Operation: control.NewSession{}}
	if err := run(c); err != nil {
		t.Fatalf("the operation ended with its terminal: %v", err)
	}
	if reply, err := h.SessionOperation(owner, c); err != nil || reply.State != control.Completed || reply.Session == nil {
		t.Fatalf("asked from another terminal: %+v %v", reply, err)
	}
	if err := run(control.SessionCommand{ProjectID: project, Operation: control.ListSessions{}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("a read nobody waits for goes on: %v", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.nativeCancels) != 0 {
		t.Fatalf("%d finished operations are still listed", len(h.nativeCancels))
	}
}

func TestShutdownEndsARunningSessionOperation(t *testing.T) {
	h, owner := sessionOperationHost(t)
	started := make(chan struct{})
	setSessionHandlers(t, map[string]sessionOperationHandler{"turn/stop": func(ctx context.Context, _ *ExecutionHost, _ control.SessionCommand) (control.SessionReply, error) {
		close(started)
		<-ctx.Done()
		return control.SessionReply{}, ctx.Err()
	}})
	done := make(chan error, 1)
	go func() {
		_, err := h.SessionOperation(owner, control.SessionCommand{RequestID: "stop", ProjectID: h.runtime.ProjectIdentity(), Session: "chat", Operation: control.StopTurn{Turn: "t"}})
		done <- err
	}()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.Shutdown(ctx); err != nil {
		t.Fatalf("the host waits for a hanging operation: %v", err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestSessionOperationRefusals(t *testing.T) {
	h, owner := sessionOperationHost(t)
	calls := 0
	failure := errors.New("the provider went away")
	setSessionHandlers(t, map[string]sessionOperationHandler{
		"turn/stop": func(context.Context, *ExecutionHost, control.SessionCommand) (control.SessionReply, error) {
			calls++
			return filledReply("leftover"), failure
		},
		"session/new": func(context.Context, *ExecutionHost, control.SessionCommand) (control.SessionReply, error) {
			return control.SessionReply{}, nil
		},
		"session/copy": func(context.Context, *ExecutionHost, control.SessionCommand) (control.SessionReply, error) {
			panic("broken handler")
		},
	})
	project := h.runtime.ProjectIdentity()
	c := control.SessionCommand{RequestID: "stop", ProjectID: project, Session: "chat", Operation: control.StopTurn{Turn: "t"}}
	foreign, malformed := c, c
	foreign.ProjectID = "another-project"
	malformed.Operation = control.StopTurn{}
	if _, err := h.SessionOperation(owner, foreign); !errors.Is(err, model.ErrPolicyDenied) {
		t.Errorf("foreign project: %v", err)
	}
	if _, err := h.SessionOperation(t.Context(), c); !errors.Is(err, model.ErrPolicyDenied) {
		t.Errorf("no owner: %v", err)
	}
	if _, err := h.SessionOperation(owner, malformed); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("malformed: %v", err)
	}
	if calls != 0 {
		t.Fatal("a refused command had an effect")
	}
	for range 2 {
		reply, err := h.SessionOperation(owner, c)
		if err == nil || !strings.Contains(err.Error(), "the provider went away") || !reflect.DeepEqual(reply, control.SessionReply{}) {
			t.Fatalf("%+v %v", reply, err)
		}
	}
	if calls != 1 {
		t.Fatalf("a failed operation was tried %d times", calls)
	}
	if _, err := h.SessionOperation(owner, control.SessionCommand{RequestID: "new", ProjectID: project, Operation: control.NewSession{}}); err == nil {
		t.Error("a missing result was passed on")
	}
	crash := control.SessionCommand{RequestID: "copy", ProjectID: project, Session: "chat", Operation: control.CopySession{}}
	func() {
		defer func() { _ = recover() }()
		_, _ = h.SessionOperation(owner, crash)
	}()
	if reply, err := h.SessionOperation(owner, crash); err == nil || reply.State != 0 {
		t.Errorf("after a crash of the handler: %+v %v", reply, err)
	}
}

func TestSessionOperationShowsNoPathTokenOrAccount(t *testing.T) {
	h, owner := sessionOperationHost(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	token := "ghp_" + strings.Repeat("a1B2", 9)
	root := h.runtime.ProjectRoot()
	private := []string{home, root, token, "someone@example.com", "/home/someone"}
	text := fmt.Sprintf("see %s and %s, %s; %s by someone@example.com in /home/someone/.config/x", filepath.Join(home, "notes"), filepath.Join(root, "a.go"), root, token)
	check := func(name, got string) {
		t.Helper()
		for _, p := range private {
			if strings.Contains(got, p) {
				t.Errorf("%s shows %q: %s", name, p, got)
			}
		}
	}
	for _, c := range sessionOperationSamples(t, h.runtime.ProjectIdentity()) {
		var failure error
		setSessionHandlers(t, map[string]sessionOperationHandler{c.Operation.Name(): func(context.Context, *ExecutionHost, control.SessionCommand) (control.SessionReply, error) {
			return filledReply(text), failure
		}})
		reply, err := h.SessionOperation(owner, c)
		if err != nil {
			t.Fatalf("%s: %v", c.Operation.Name(), err)
		}
		data, err := json.Marshal(reply)
		if err != nil {
			t.Fatal(err)
		}
		check(c.Operation.Name(), string(data))
		failure = fmt.Errorf("%w: open /var/lib/other/state.db: %s", model.ErrConflict, text)
		c.RequestID += "-fails"
		_, err = h.SessionOperation(owner, c)
		if !errors.Is(err, model.ErrConflict) {
			t.Fatalf("%s lost the kind of the error: %v", c.Operation.Name(), err)
		}
		check(c.Operation.Name()+" error", err.Error())
		check(c.Operation.Name()+" error", fmt.Sprintf("%+v", errors.Unwrap(err)))
		if strings.Contains(err.Error(), "/var/lib") {
			t.Errorf("the error shows a path: %v", err)
		}
	}

	// A value the client gives back is never changed into another one.
	for name, spoil := range map[string]func(*control.SessionReply){
		"an address":    func(r *control.SessionReply) { r.Sessions.Sessions[0].Session = "someone@example.com" },
		"a path":        func(r *control.SessionReply) { r.Sessions.Sessions[0].Provider = control.Ref(home) },
		"another place": func(r *control.SessionReply) { r.Files.Files[0] = "../other/a.go" },
	} {
		setSessionHandlers(t, map[string]sessionOperationHandler{"session/list": func(context.Context, *ExecutionHost, control.SessionCommand) (control.SessionReply, error) {
			reply := filledReply("text")
			spoil(&reply)
			return reply, nil
		}})
		_, err := h.SessionOperation(owner, control.SessionCommand{ProjectID: h.runtime.ProjectIdentity(), Operation: control.ListSessions{}})
		if err == nil {
			t.Errorf("%s was sent as a reference", name)
			continue
		}
		check(name, err.Error())
	}
}

func TestSessionReplyKeepsUnknownAndOrdinaryText(t *testing.T) {
	h, owner := sessionOperationHost(t)
	at, known := time.Now().UTC(), "use /compact, see https://example.com/docs/a and 1/2 of internal/app/a.go"
	want := &control.SessionFacts{Provider: "claude", CLIVersion: "2.1.257", Plan: known, Account: "som…@example.com", Helpers: []control.SessionHelper{}, Turn: &control.TurnFacts{ID: "t", StartedAt: &at}}
	setSessionHandlers(t, map[string]sessionOperationHandler{"session/facts": func(context.Context, *ExecutionHost, control.SessionCommand) (control.SessionReply, error) {
		return control.SessionReply{Facts: want}, nil
	}})
	reply, err := h.SessionOperation(owner, control.SessionCommand{ProjectID: h.runtime.ProjectIdentity(), Session: "chat", Operation: control.ReadFacts{}})
	if err != nil || !reflect.DeepEqual(reply.Facts, want) {
		t.Fatalf("%v\n%+v\n%+v", err, reply.Facts, want)
	}
}

func TestSessionOperationHasOneHandler(t *testing.T) {
	setSessionHandlers(t, map[string]sessionOperationHandler{})
	handle := func(_ context.Context, _ *ExecutionHost, _ control.SessionCommand, op control.StopTurn) (control.SessionReply, error) {
		if op.Turn != "t" {
			t.Errorf("payload %+v", op)
		}
		return control.SessionReply{}, nil
	}
	registerSessionOperation(handle)
	h, owner := sessionOperationHost(t)
	if _, err := h.SessionOperation(owner, control.SessionCommand{RequestID: "r", ProjectID: h.runtime.ProjectIdentity(), Session: "chat", Operation: control.StopTurn{Turn: "t"}}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recover() == nil {
			t.Error("a second handler was accepted")
		}
	}()
	registerSessionOperation(handle)
}

// Every operation a window can ask for is carried out in this build.
func TestEverySessionOperationHasAHandler(t *testing.T) {
	for _, name := range control.SessionOperationNames() {
		if sessionOperationHandlerFor(name) == nil {
			t.Errorf("%s has no handler", name)
		}
	}
}
