// Package openacp runs an OpenCode worker over the Agent Client Protocol: one
// `opencode acp` process, one session and one task. It is a second way to run
// what driver.OpenCode runs with `opencode run`, and it hands in the same
// record.
//
// This package has no conversation for an owner and cannot be registered as a
// chat; it takes nothing but a task that is assigned to OpenCode. The session
// that an owner opens is acp.NewOpenCode.
package openacp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/opencodecli"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/worker"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

const (
	provider   = "opencode"
	kindSignIn = "provider.auth" // OpenCode's own name for it

	// maxOutput bounds the recorded output of a worker, as for every worker.
	maxOutput = 64 << 10
	// maxDenials bounds the refused requests in a hand-in.
	maxDenials = 100
	// maxContinues bounds how often a worker that stopped at a refused
	// request is told to go on without it.
	maxContinues = 10
)

// openWait bounds the time until a session is open. No message has reached a
// model by then. It is a variable for tests.
var openWait = 2 * time.Minute

// Driver runs tasks on OpenCode workers. It implements driver.Driver and
// driver.SupervisedLauncher. Its fields are set before the first Launch.
type Driver struct {
	// Binary is the OpenCode CLI; empty means "opencode".
	Binary string
	// Version is Marshal's version, which OpenCode is told.
	Version string
	// ResolveModel and ConfigureLaunch are those of driver.Native.
	ResolveModel    func(context.Context, driver.Request) (string, error)
	ConfigureLaunch func(context.Context, driver.Request, []string, []string) ([]string, []string, func(), error)

	mu   sync.Mutex
	runs map[weak.Pointer[driver.Handle]]*run
}

var (
	_ driver.Driver             = (*Driver)(nil)
	_ driver.SupervisedLauncher = (*Driver)(nil)
)

// run is one launched worker. The fields below the blank line belong to its
// goroutine until the handle is done.
type run struct {
	req     driver.Request
	version string
	launch  chattransport.Session
	wire    *wire
	ctx     context.Context
	cancel  context.CancelFunc
	cleanup func()
	manual  bool

	command   string
	session   string
	record    transcript
	reply     string
	denials   []string
	refused   []string // requests refused since the last message to the worker
	observed  []marshal.CommandRecord
	helpers   int   // sub-agents that work now
	unstopped error // the process may still be writing to the worktree
	startedAt time.Time
}

func (*Driver) Mode() marshal.WorkerMode { return marshal.Native }

func (d *Driver) prepare(ctx context.Context, req driver.Request) (driver.Request, error) {
	refuse := func(why string) (driver.Request, error) {
		return req, fmt.Errorf("%w: %s", driver.ErrInvalidRequest, why)
	}
	switch id := req.Task.PlanTaskID; {
	case strings.TrimSpace(id) == "":
		return refuse("OpenCode is worker only and needs a task")
	case marshal.WorkerProviderID(req.Task.Worker) != provider:
		return refuse(fmt.Sprintf("task %s is assigned to %q, not to OpenCode", id, req.Task.Worker))
	case strings.TrimSpace(req.Task.BaseCommit) == "":
		return refuse("task " + id + " has no base commit")
	case !filepath.IsAbs(req.Worktree):
		return refuse("task " + id + " has no absolute worktree")
	case strings.TrimSpace(req.Brief) == "":
		return refuse("task " + id + " has no brief")
	}
	if d.ResolveModel != nil {
		selected, err := d.ResolveModel(ctx, req)
		if err != nil {
			return req, err
		}
		if strings.TrimSpace(selected) == "" {
			return refuse("OpenCode has no selected verified model")
		}
		req.Model = selected
	}
	return req, nil
}

// Launch starts OpenCode in the task's worktree and returns once its process
// runs. Opening the session and the work itself go on by themselves.
func (d *Driver) Launch(ctx context.Context, req driver.Request) (*driver.Handle, error) {
	h, r, err := d.start(ctx, req, "")
	if err != nil {
		return nil, err
	}
	go r.finish(h)
	return h, nil
}

// LaunchHeld starts OpenCode behind a startup barrier: it does nothing until
// the returned Release, and a closed barrier makes it exit unstarted.
func (d *Driver) LaunchHeld(ctx context.Context, req driver.Request, key string) (*driver.HeldStart, error) {
	h, r, err := d.start(ctx, req, key)
	if err != nil {
		return nil, err
	}
	abort := func() error {
		r.wire.session.Abort()
		r.cancel()
		r.cleanup()
		return nil
	}
	identity, err := r.wire.session.Identity()
	if err != nil {
		_ = abort()
		return nil, err
	}
	return &driver.HeldStart{
		Process: identity, SessionID: key, Abort: abort,
		Release: func() (*driver.Handle, error) {
			if err := r.wire.session.Release(); err != nil {
				return nil, err
			}
			go r.finish(h)
			return h, nil
		},
	}, nil
}

// start starts the process. A key holds it behind the startup barrier. The run
// itself must not refer to its handle: see remember.
func (d *Driver) start(ctx context.Context, req driver.Request, key string) (*driver.Handle, *run, error) {
	req, err := d.prepare(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	args, env, cleanup := []string{"acp"}, workerEnvironment(), func() {}
	if d.ConfigureLaunch != nil {
		var undo func()
		if args, env, undo, err = d.ConfigureLaunch(ctx, req, args, env); err != nil {
			return nil, nil, err
		}
		if undo != nil {
			cleanup = undo
		}
	}
	// The configuration of this launch, whoever wrote it, allows no command
	// that needs root.
	if env, err = opencodecli.DenyRootCommandsEnv(env); err != nil {
		cleanup()
		return nil, nil, err
	}
	env, removeState, err := opencodecli.WorkerEnvironment(env)
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("prepare OpenCode worker state: %w", err)
	}
	binary := d.Binary
	if strings.TrimSpace(binary) == "" {
		binary = provider
	}

	ctx, cancel := context.WithCancel(ctx)
	r := &run{
		req: req, version: d.Version, launch: chattransport.Session{Binary: binary, Dir: req.Worktree, Args: args, Env: env},
		ctx: ctx, cancel: cancel, manual: req.Manual && marshal.ManualSafeguardsOptional,
		cleanup: func() { removeState(); cleanup() },
	}
	r.command = provider + " (headless worker)"
	if !r.manual {
		r.command = binary + " " + strings.Join(args, " ")
	}
	session, err := driver.StartWorkerSession(ctx, provider, binary, args, env, req, key)
	if err != nil {
		cancel()
		r.cleanup()
		return nil, nil, err
	}
	r.startedAt = time.Now()
	r.wire = &wire{session: session}
	r.record.save = session.Record
	h := driver.NewHandle(req)
	h.SetCancel(cancel)
	d.remember(h, r)
	return h, r, nil
}

// finish does the work of a started process and hands in its outcome.
func (r *run) finish(h *driver.Handle) {
	defer h.Complete()
	defer r.cancel()
	defer r.cleanup()
	session := acp.New(acp.Options{
		Name: "OpenCode", Version: r.version, Choices: acp.OpenCodeChoices(r.req.Model), Helpers: acp.OpenCodeHelpers(),
	}, chattransport.DriverOptions{Runner: r.wire})
	record, err := r.work(r.ctx, session, r.launch)
	r.observe(time.Since(r.startedAt))
	var interruption model.WorkerInterruption
	stopped := r.ctx.Err() != nil || r.unstopped != nil || errors.As(err, &interruption)
	err = errors.Join(err, r.wire.session.Finish(record.ExitCode, stopped))
	h.SetObserved(record)
	h.SetRunErr(err)
}

// work runs the task to its end and stops the process.
func (r *run) work(ctx context.Context, session *acp.Session, launch chattransport.Session) (marshal.CommandRecord, error) {
	slept := worker.HostSleepTime()
	err := r.converse(ctx, session, launch)
	// Read before Close, which stops the process itself.
	exit, ended := r.wire.exited()
	closeErr := session.Close()

	code := 0
	var failed *opencodecli.StreamError
	switch {
	case err == nil:
	case ctx.Err() != nil:
		code, err = -1, ctx.Err()
	case ended && worker.ProcessInterruption(exit.ProcessState, slept) != 0:
		code, err = exit.ExitCode(), errors.Join(worker.ProcessInterruption(exit.ProcessState, slept), err)
	case errors.As(err, &failed):
		// The provider answered with a failure, with which
		// `opencode run` ends as a failed command.
		code = 1
	default:
		code = -1
		if ended && exit.ExitCode() != 0 {
			code = exit.ExitCode()
		}
	}
	if closeErr != nil {
		r.unstopped = closeErr
		code, err = -1, errors.Join(err, closeErr)
	}
	output := r.record.String()
	if failed != nil {
		output = failed.Error()
	} else if err != nil {
		output += "\n" + redaction.Private(err.Error())
	}
	return marshal.CommandRecord{Command: r.command, ExitCode: code, Output: r.mask(output)}, err
}

// converse opens the session, sends the brief and follows the work until
// OpenCode has finished it.
func (r *run) converse(ctx context.Context, session *acp.Session, launch chattransport.Session) error {
	opening, stop := context.WithTimeout(ctx, openWait)
	err := session.Start(opening, launch)
	late := opening.Err() != nil && ctx.Err() == nil
	stop()
	switch {
	case err == nil:
	case r.wire.failure() != nil:
		return r.wire.failure()
	case late:
		return failure(map[string]any{"message": fmt.Sprintf("OpenCode opened no session within %s", openWait)})
	default:
		return failure(map[string]any{"message": err.Error()})
	}
	text := r.req.Brief
	for n := 1; ; n++ {
		turn := fmt.Sprintf("%s-%d", r.req.Task.PlanTaskID, n)
		r.refused = nil
		if err := session.Send(ctx, chattransport.Turn{ID: turn, Text: text}, chattransport.Delivery{}); err != nil {
			// The end of the process says more than a broken pipe.
			if exit := r.follow(ctx, session, false); exit != nil {
				return exit
			}
			return err
		}
		err := r.follow(ctx, session, false)
		if err != nil && !errors.Is(err, errStopped) {
			return err
		}
		// Sub-agents and commands in the background work on after the turn, and
		// their ends make OpenCode go on by itself. Nothing in the protocol says
		// when that is over, but the turn of one more message has an end.
		helped, shells := r.helpers > 0, r.wire.newShells()
		switch {
		case err != nil && (len(r.refused) == 0 || n > maxContinues):
			return failure(map[string]any{"message": "OpenCode stopped the task before it was finished"})
		case err == nil && !helped && (!shells || n > maxContinues):
			return nil
		case err == nil && n > maxContinues:
			return failure(map[string]any{"message": "OpenCode did not finish: its sub-agents still work"})
		}
		if err := r.follow(ctx, session, true); err != nil {
			return err
		}
		var next []string
		if helped {
			next = append(next, "Your sub-agents have ended. Check their work.")
		}
		if shells {
			next = append(next, "You left commands in the background, and this run ends with your final reply. Wait for those that the task needs, and stop the others.")
		}
		if len(r.refused) > 0 {
			// OpenCode ends a turn at a refused request, and the protocol has no
			// field for the reason. So the worker gets it as a message.
			next = append(next, "Nobody can answer permission requests in this run, so Marshal refused: "+strings.Join(r.refused, "; ")+
				". Do not ask for this again. Continue the task without it, and say in your final reply what you could not do.")
		}
		text = strings.Join(append(next, "Do what is left of the task, and end with your final reply."), " ")
	}
}

// errStopped is a turn that OpenCode ended as cancelled.
var errStopped = errors.New("the turn was stopped")

// follow reads the stream until the running turn has ended or, between turns,
// until no sub-agent works any more.
func (r *run) follow(ctx context.Context, session *acp.Session, between bool) error {
	for !between || r.helpers > 0 {
		var o chattransport.Observation
		var open bool
		select {
		case <-ctx.Done():
			return ctx.Err()
		case o, open = <-session.Events():
		}
		if !open {
			return errors.New("OpenCode ended without a result")
		}
		if o.Ask != nil {
			r.refuse(ctx, session, *o.Ask)
			continue
		}
		e := *o.Event
		switch e.Kind {
		case chattransport.EventSession:
			r.session = e.SessionID
		case chattransport.EventText:
			kind := "text"
			if o.Parent == "" {
				r.reply = strings.TrimSpace(e.Text)
			} else {
				kind = "subagent_text" // it is not the worker's reply
			}
			r.record.event(kind, map[string]any{"sessionID": r.session, "part": map[string]string{"type": "text", "text": e.Text}})
		case chattransport.EventToolUse:
			r.tool(e, "running", e.ToolInput)
		case chattransport.EventToolResult:
			status := "completed"
			if e.IsError {
				status = "error"
			}
			r.tool(e, status, e.Text)
		case chattransport.EventFacts:
			r.helpers = 0
			for _, h := range o.Facts.Helpers {
				if h.State == chattransport.HelperRunning {
					r.helpers++
				}
			}
		case chattransport.EventExit:
			return errors.New(e.Text)
		case chattransport.EventResult:
			switch {
			case !e.IsError:
				return nil
			case r.wire.failure() != nil:
				return r.wire.failure()
			case e.Text == "interrupted":
				return errStopped
			}
			return failure(map[string]any{"message": e.Text})
		}
	}
	return nil
}

func (r *run) tool(e chattransport.Event, status, title string) {
	r.record.event("tool_use", map[string]any{"sessionID": r.session, "part": map[string]any{
		"type": "tool", "id": e.ToolID, "tool": e.ToolName, "state": map[string]string{"status": status, "title": title},
	}})
}

var privateArgument = regexp.MustCompile(`(?:^|\s)(?:--user|-u|--header|-H)(?:=|\s)|://[^/\s]+@`)

// refuse answers a permission request with no, as today's worker command does:
// nobody sits at a worker. What the owner's OpenCode configuration allows is
// never asked. A driver must not add a permission of its own.
func (r *run) refuse(ctx context.Context, session *acp.Session, ask chattransport.PermissionAsk) {
	tool, detail := ask.ToolName, ask.Summary
	if tool == "bash" || tool == "shell" {
		tool = "Bash"
		if privateArgument.MatchString(detail) {
			detail = marshal.DisplayDeniedCommand(detail, "")
		}
	}
	entry := redaction.Private(tool)
	if detail != "" {
		entry += ": " + redaction.Private(r.relative(detail))
	}
	if !slices.Contains(r.refused, entry) && len(r.refused) < maxDenials {
		r.refused = append(r.refused, entry)
	}
	if !slices.Contains(r.denials, entry) && len(r.denials) < maxDenials {
		r.denials = append(r.denials, entry)
	}
	// Not waited for: OpenCode may be busy writing before it reads again. An
	// answer that cannot be written means that the process is ending.
	go func() { _ = session.Decide(ctx, ask, chattransport.Decision{}) }()
}

// observe records the effort that the chosen model started with and how long the
// process ran, as today's worker command does.
func (r *run) observe(took time.Duration) {
	effort := ""
	if choice := r.req.Task.WorkerChoiceFor(provider); choice != nil && choice.EffortArg == "" {
		effort = choice.ModelStartEffort(r.req.Model)
	}
	o := execution.ProviderObservation{
		Provider: provider, StartEffort: effort, RunID: r.req.RunID, TaskID: r.req.Task.PlanTaskID, TimingBasis: "unknown",
		Usage: execution.ProviderUsage{DurationMs: took.Milliseconds()},
	}
	if execution.ValidateProviderObservation(&o) == nil {
		raw, _ := json.Marshal(o)
		r.observed = append(r.observed, marshal.CommandRecord{Command: execution.NativeWorkerObservationCommand, Output: string(raw) + execution.ProviderObservationRecordSuffix})
	}
}

// Wait assembles the hand-in once the worker has ended. After a failure that
// OpenCode reported it returns both the hand-in and the failure.
func (d *Driver) Wait(ctx context.Context, h *driver.Handle) (marshal.HandIn, error) {
	r := d.find(h)
	if r == nil {
		return marshal.HandIn{}, fmt.Errorf("%w: this worker was not started here", driver.ErrInvalidRequest)
	}
	select {
	case <-h.Done():
		if err := ctx.Err(); err != nil {
			return marshal.HandIn{}, err
		}
	case <-ctx.Done():
		r.cancel()
		<-h.Done()
		return marshal.HandIn{}, ctx.Err()
	}
	record, runErr, _ := h.Outcome()
	var interruption model.WorkerInterruption
	if r.unstopped != nil || errors.As(runErr, &interruption) {
		return marshal.HandIn{}, runErr
	}
	// The worker has finished: its deadline does not cut Marshal's own work.
	out, err := driver.RecordKeptNativeWork(driver.DetachDeadline(ctx), r.req)
	if err == nil {
		out.RuntimeObserved = slices.Concat([]marshal.CommandRecord{record}, r.observed, out.RuntimeObserved)
		if r.reply != "" {
			out.Claims = []string{redaction.RedactAll(r.mask(r.reply))}
		}
		out.PermissionDenials = slices.Clone(r.denials)
		if kept, total := len(r.record.kept), r.record.total; total > kept {
			out.Limits = append(out.Limits, model.Limit{
				Kind: "driver_output", Subject: "worker stdout", ActualBytes: int64(total), CapBytes: maxOutput, Limited: true, KeptBytes: int64(kept),
				Action: fmt.Sprintf("Worker stdout kept %d of %d bytes (%d dropped); the hand-in is judged on git and the re-run checks.", kept, total, total-kept),
			})
		}
	}
	var failed *opencodecli.StreamError
	if errors.As(runErr, &failed) {
		err = errors.Join(err, runErr)
	}
	return out, err
}

// Cancel stops the worker. The worktree is not touched.
func (d *Driver) Cancel(h *driver.Handle) error {
	r := d.find(h)
	if r == nil {
		return fmt.Errorf("%w: this worker was not started here", driver.ErrInvalidRequest)
	}
	r.cancel()
	<-h.Done()
	return r.unstopped
}

// remember keeps the run for as long as somebody holds its handle.
func (d *Driver) remember(h *driver.Handle, r *run) {
	key := weak.Make(h)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.runs == nil {
		d.runs = map[weak.Pointer[driver.Handle]]*run{}
	}
	d.runs[key] = r
	runtime.AddCleanup(h, func(key weak.Pointer[driver.Handle]) {
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(d.runs, key)
	}, key)
}

func (d *Driver) find(h *driver.Handle) *run {
	if h == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.runs[weak.Make(h)]
}

// relative shows the worker's checkout as ".".
func (r *run) relative(text string) string {
	if r.req.Worktree == string(filepath.Separator) {
		return text
	}
	return strings.ReplaceAll(text, r.req.Worktree, ".")
}

// mask hides private data in the worker's own text in Manual, like the other
// workers' records.
func (r *run) mask(text string) string {
	if !r.manual {
		return text
	}
	return redaction.Private(r.relative(text))
}

// failure is a failure in the form that today's worker command reports, which
// removes secrets and recognizes sign-in and limit errors.
func failure(detail map[string]any) *opencodecli.StreamError {
	return opencodecli.ParseErrorEvent(map[string]any{"type": "error", "error": detail})
}

// transcript is the record of what the worker did, in the event form of
// `opencode run --format json`. Only whole events are kept.
type transcript struct {
	kept  []byte
	total int
	save  func([]byte) // gets every event, for the saved output of the worker
}

func (t *transcript) event(kind string, fields map[string]any) {
	fields["type"] = kind
	line, err := json.Marshal(fields)
	if err != nil {
		return
	}
	line = append(line, '\n')
	if t.save != nil {
		t.save(line)
	}
	full := t.total > len(t.kept)
	t.total += len(line)
	if !full && t.total <= maxOutput {
		t.kept = append(t.kept, line...)
	}
}

func (t *transcript) String() string {
	if t.total == len(t.kept) {
		return string(t.kept)
	}
	return string(t.kept) + fmt.Sprintf("[truncated: %d of %d bytes kept, %d bytes dropped]", len(t.kept), t.total, t.total-len(t.kept))
}

// workerEnvironment is Marshal's environment without what belongs to the
// owner's own sessions.
func workerEnvironment() []string {
	return slices.DeleteFunc(workerenv.Host(os.Environ()), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return slices.Contains([]string{"OPENCODE_CONFIG_CONTENT", "MARSHAL_SHARED_CHANNEL", "MARSHAL_LIVE_PEERS", "MARSHAL_CHANNEL_STREAM", "MARSHAL_INBOX"}, key)
	})
}
