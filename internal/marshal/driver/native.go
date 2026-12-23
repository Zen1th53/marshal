package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/opencodecli"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/worker"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

// Native runs a worker's own CLI headlessly in the task worktree, under the
// user's own subscription. Its stdin is never a terminal: a Marshal worker
// must not be able to stop and wait for a person, and several must run at
// once, which an interactive session that takes over the terminal cannot do.
type Native struct {
	// ResolveModel binds a task to the runtime's approved, verified selection
	// before argv or provider configuration is constructed.
	ResolveModel    func(context.Context, Request) (string, error)
	ConfigureLaunch func(context.Context, Request, []string, []string) ([]string, []string, func(), error)
	// Route, when set, may start another program that does the work of the
	// prepared command line. nil means the command line itself. What the program
	// prints is read as the CLI's own output.
	Route func(ctx context.Context, req Request, binary string, args, env []string) (*Route, error)
	// Provider names the worker family recorded on the hand-in.
	Provider string
	// Binary is the CLI to run.
	Binary string
	// Args builds the headless command line for one request.
	Args func(Request) []string
	// Parse reads the worker-reported actions from the CLI's JSON stream.
	// What it returns is advisory and never acceptance evidence.
	Parse func(stream []byte) []marshal.CommandRecord
	// CheckTimeout bounds each re-run acceptance check.
	CheckTimeout time.Duration
}

// Route is the program that runs a worker in place of its CLI.
type Route struct {
	Binary string
	Args   []string
	// Line gets each line that the program prints.
	Line func(line []byte)
	// Done is called once, when the program has ended or was not started. code
	// is -1 without an exit code of its own, also when Marshal stopped it.
	Done func(code int)
}

func (Native) Mode() marshal.WorkerMode { return marshal.Native }

// Codex runs `codex exec --json` confined to the worktree.
func Codex(binary string) Native {
	return Native{Provider: "codex", Binary: orDefault(binary, "codex"), Parse: parseCodex, Args: func(r Request) []string {
		args := append([]string{"exec", "--json", "-C", r.Worktree, "--sandbox", "workspace-write"}, codexWorkerArgs()...)
		if r.Model != "" {
			args = append(args, "--model", r.Model)
		}
		return append(args, r.Brief)
	}}
}

// Claude runs Claude Code in print mode with a stream-json transcript. Edits
// are accepted without prompting. In the default edition the task's checks
// and ordinary build and test commands are allowed; other commands that
// would need a person's permission are refused by the CLI and reported in
// its result as permission denials.
func Claude(binary string) Native {
	return Native{Provider: "claude", Binary: orDefault(binary, "claude"), Parse: parseClaude, Args: func(r Request) []string {
		args := append([]string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "acceptEdits", "--strict-mcp-config"}, claudeWorkerArgs(r)...)
		if r.Model != "" {
			args = append(args, "--model", r.Model)
		}
		prompt := r.Brief + "\n\n" + claudeWorkerNote
		if r.Manual && claudeManualShellNote != "" {
			prompt += "\n\n" + claudeManualShellNote
		}
		return append(args, prompt)
	}}
}

// Agy runs the Antigravity CLI in print mode with a stream-json transcript.
// agy has one limit per model group, so the model matters to admission: the
// request's Model is the model MARSHAL checked the limit of (the approved
// route's, a per-task choice, or the Gemini model of the group it read) and
// it is passed as --model. Only a request with no model at all leaves the
// choice to the CLI's own configuration.
func Agy(binary string) Native {
	return Native{Provider: "agy", Binary: orDefault(binary, "agy"), Parse: parseAgy, Args: func(r Request) []string {
		prompt := r.Brief + "\n\n" + agyWorkerNote
		if r.Manual && marshal.ManualSafeguardsOptional {
			prompt += "\n\nDo not launch background subagents or delegate work to subagents. Finish the task yourself in one turn. If you are blocked, report the blocker in your final reply."
			prompt += "\n\nAllowed shell command families are the exact task checks, the worker test command, ordinary build, test, and formatting tools, read-only Git commands, and directory navigation and file inspection commands (cd, diff, grep, ls, cat, head, tail, wc, and pwd)."
			prompt += " Use your own file and search tools (view_file, list_dir, find_by_name, and grep_search) instead of rg, find, sed, or awk."
			prompt += " If a shell command is denied, continue with your file tools and finish the task."
		}
		args := []string{"-p", prompt, "--output-format", "stream-json"}
		if !(r.Manual && marshal.ManualSafeguardsOptional) {
			// accept-edits denies any command the CLI must run outside its
			// own sandbox, even one an allow rule names (a test helper
			// outside the worktree, for example). A Manual worker gets
			// read and write rules for its worktree instead, so the
			// default mode edits files and honours the allow rules.
			args = append(args, "--mode", "accept-edits")
		}
		args = append(args, agyWorkerArgs(r)...)
		if r.Model != "" {
			args = append(args, "--model", r.Model)
		}
		return args
	}}
}

// OpenCode runs `opencode run`. It is also the route to local Ollama models,
// selected with a model of the form "ollama/<tag>"; MARSHAL has no separate
// Ollama execution adapter.
func OpenCode(binary string) Native {
	bin := orDefault(binary, "opencode")
	return Native{Provider: "opencode", Binary: bin, Parse: parseNone, Args: func(r Request) []string {
		args := []string{"run", "--format", "json", "--dir", r.Worktree}
		if r.Model != "" {
			args = append(args, "-m", r.Model)
		}
		return openCodeRunArgs(bin, append(args, r.Brief))
	}}
}

// openCodeRunContract is replaceable in tests; it observes the installed CLI.
var openCodeRunContract = func(binary string) (opencodecli.Contract, bool) {
	path, err := exec.LookPath(binary)
	if err != nil {
		return opencodecli.Contract{}, false
	}
	c, err := opencodecli.ProbeContract(context.Background(), path)
	return c, err == nil
}

// openCodeRunArgs keeps the 1.x argv when the CLI cannot be observed. A 2.x
// CLI rejects --dir (the process already runs in the worktree) and needs
// --standalone, or it joins a shared background server that ignores this
// launch's configuration.
func openCodeRunArgs(binary string, args []string) []string {
	c, ok := openCodeRunContract(binary)
	if !ok {
		return args
	}
	return c.RunArgs(args)
}

func orDefault(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// Launch starts the CLI in the worktree with no terminal attached.
func (n Native) Launch(ctx context.Context, req Request) (*Handle, error) {
	req, err := n.prepare(ctx, req)
	if err != nil {
		return nil, err
	}
	return n.launch(ctx, req, cleanWorkerEnv(workerenv.Host(os.Environ())))
}

// LaunchHeld starts the CLI behind a startup barrier: the worker does nothing
// until the returned Release, and a closed barrier makes it exit unstarted.
func (n Native) LaunchHeld(ctx context.Context, req Request, key string) (*HeldStart, error) {
	req, err := n.prepare(ctx, req)
	if err != nil {
		return nil, err
	}
	_, held, err := n.start(ctx, req, cleanWorkerEnv(workerenv.Host(os.Environ())), key)
	return held, err
}

func (n Native) prepare(ctx context.Context, req Request) (Request, error) {
	if err := req.validate(); err != nil {
		return req, err
	}
	if n.Args == nil || n.Parse == nil {
		return req, fmt.Errorf("%w: %s driver is incomplete", ErrInvalidRequest, n.Provider)
	}
	if n.ResolveModel != nil {
		selected, err := n.ResolveModel(ctx, req)
		if err != nil {
			return req, err
		}
		if strings.TrimSpace(selected) == "" {
			return req, fmt.Errorf("%w: %s has no selected verified model", ErrInvalidRequest, n.Provider)
		}
		req.Model = selected
	}
	return req, nil
}

// LaunchSession runs an interactive native session with the same supervisor as
// task workers. The caller supplies settings; the driver owns execution.
func LaunchSession(ctx context.Context, provider, binary, root string, args, env []string) (*Handle, error) {
	n := Native{Provider: provider, Binary: binary, Args: func(Request) []string { return args }, Parse: parseNone}
	return n.launch(workerterminal.WithInteractive(ctx), Request{Worktree: root}, append(workerenv.Host(os.Environ()), env...))
}

func (n Native) launch(ctx context.Context, req Request, env []string) (*Handle, error) {
	h, _, err := n.start(ctx, req, env, "")
	return h, err
}

// start launches the CLI. A non-empty heldKey holds it behind the startup
// barrier and registers the key in its environment for rediscovery.
func (n Native) start(ctx context.Context, req Request, env []string, heldKey string) (*Handle, *HeldStart, error) {
	held := heldKey != ""
	env = workerenv.PinWorkerEnv(ctx, n.Provider, env)
	argv := n.Args(req)
	cleanup := func() {}
	if n.ConfigureLaunch != nil {
		var err error
		argv, env, cleanup, err = n.ConfigureLaunch(ctx, req, argv, env)
		if err != nil {
			return nil, nil, err
		}
		if cleanup == nil {
			cleanup = func() {}
		}
	}
	if n.Provider == "claude" {
		env = append(env, workerenv.NoClaudeServices)
	}
	finishTestRules := func() error { return nil }
	if n.Provider == "codex" && req.WorkerTestCommand != "" {
		workerEnv, removeRules, err := codexWorkerTestEnvironment(req, env)
		if err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("prepare Codex worker test permission: %w", err)
		}
		env = workerEnv
		finishTestRules = removeRules
	}
	if n.Provider == "opencode" {
		var err error
		if env, err = opencodecli.DenyRootCommandsEnv(env); err != nil {
			_ = finishTestRules()
			cleanup()
			return nil, nil, err
		}
	}
	openCodeWorker := n.Provider == "opencode" && req.Task.PlanTaskID != ""
	if openCodeWorker {
		var removeState func()
		var err error
		env, removeState, err = opencodecli.WorkerEnvironment(env)
		if err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("prepare OpenCode worker state: %w", err)
		}
		closeLaunch := cleanup
		cleanup = func() { removeState(); closeLaunch() }
	}
	if held {
		// Registered after launch configuration, which may rebuild env.
		env = append(env, LaunchKeyEnv+"="+heldKey)
	}
	startEffort := nativeStartEffort(n.Provider, req, argv)
	started := false
	defer func() {
		if !started {
			_ = finishTestRules()
			cleanup()
		}
	}()
	binary, args := n.Binary, argv
	routed := func(int) {}
	var routedLine func([]byte)
	if n.Route != nil {
		route, err := n.Route(ctx, req, binary, argv, env)
		if err != nil {
			return nil, nil, err
		}
		if route != nil {
			binary, args, routed, routedLine = route.Binary, route.Args, route.Done, route.Line
		}
	}
	defer func() {
		if !started {
			routed(-1)
		}
	}()
	runCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(runCtx, binary, args...)
	cmd.Dir = req.Worktree
	cmd.Env = env
	closeScratch, err := workerlaunch.Prepare(cmd)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	defer func() {
		if !started {
			closeScratch()
		}
	}()
	// A nil Stdin reads from the null device: never a terminal.
	cmd.Stdin = nil
	stdout := newStreamBuffer(maxStream)
	stdout.observeLine = routedLine
	manual := req.Manual && marshal.ManualSafeguardsOptional
	manualAgy := n.Provider == "agy" && manual
	var denials denialList
	var agyCalls agyUsage
	privateDiagnostic := func(string) bool { return false }
	if n.Provider == "agy" {
		home, _ := os.UserHomeDir()
		privateDiagnostic = func(text string) bool {
			return strings.Contains(text, "denied_actions") || strings.Contains(text, "permission check failed") ||
				strings.Contains(text, "auto-denied") || strings.Contains(text, "denied permission") ||
				strings.Contains(text, "permission denied") || agyPermissionHint.MatchString(text) ||
				agyPrivateIdentifier.MatchString(text) ||
				home != "" && home != "/" && strings.Contains(text, home) ||
				req.Worktree != "" && req.Worktree != "/" && strings.Contains(text, req.Worktree)
		}
		stdout.observeLine = func(line []byte) {
			eachJSON(line, func(event map[string]any) {
				denials.agyEvent(event)
				agyCalls.event(event)
			})
		}
	}
	stderr := &capBuffer{limit: maxOutput}
	attempt := recordAttempt(n.Provider, req)
	defer func() {
		if !started {
			attempt.discard()
		}
	}()
	cmd.Stdout, cmd.Stderr = attempt.tee(stdout, stderr)
	// closeGate also closes the worker's lifeline: on every path it runs only
	// when the worker has ended or must not go on.
	release, closeGate := func() error { return nil }, func() {}
	if held {
		release, closeGate, err = wrapHeld(cmd)
	} else {
		closeGate, err = processgroup.WrapOwned(cmd)
	}
	if err != nil {
		cancel()
		return nil, nil, err
	}
	setProcessGroup(cmd)
	if manual {
		runCtx = workerterminal.WithOutputFilter(runCtx, redaction.Private)
	}
	closeTerminal, err := workerterminal.Attach(runCtx, cmd)
	if err != nil {
		closeGate()
		cancel()
		return nil, nil, err
	}
	sleepAtStart := worker.HostSleepTime()
	if err := processgroup.Start(cmd); err != nil {
		closeGate()
		closeTerminal()
		cancel()
		return nil, nil, fmt.Errorf("start %s: %w", n.Provider, err)
	}
	startedAt := time.Now()
	centreproc.Record(cmd.Process.Pid, cmd.Dir, nil)
	if err := workerterminal.Started(runCtx, cmd); err != nil {
		_ = processgroup.Stop(cmd)
		_ = cmd.Wait()
		closeGate()
		closeTerminal()
		cancel()
		return nil, nil, err
	}
	h := &Handle{req: req, cancel: cancel, done: make(chan struct{})}
	command := n.Provider + " (headless worker)"
	if !manual {
		command = n.Binary + " " + strings.Join(argv, " ")
	}
	started = true
	var released atomic.Bool
	released.Store(!held)
	go func() {
		defer close(h.done)
		defer cleanup()
		defer closeScratch()
		err := cmd.Wait()
		took := time.Since(startedAt)
		closeGate()
		if runCtx.Err() == nil {
			if cause := worker.ProcessInterruption(cmd.ProcessState, sleepAtStart); cause != 0 {
				err = errors.Join(cause, err)
			}
		}
		if errors.Is(err, exec.ErrWaitDelay) && cmd.Cancel != nil {
			_ = cmd.Cancel()
		}
		code := 0
		if err != nil {
			code = -1
			if cmd.ProcessState != nil {
				code = cmd.ProcessState.ExitCode()
			}
		}
		if runCtx.Err() != nil {
			routed(-1)
		} else {
			routed(code)
		}
		// Stored first: whatever Marshal does next with the result can be cut
		// off by a crash, and the worker's work must not be lost with it.
		var stopped model.WorkerInterruption
		switch {
		case !released.Load():
			attempt.discard()
		case runCtx.Err() != nil || errors.As(err, &stopped) || cmd.ProcessState == nil:
			attempt.close()
		default:
			attempt.finish(code)
		}
		err = errors.Join(err, workerterminal.Completed(runCtx, code))
		closeTerminal()
		cancel()
		h.testRulesErr = finishTestRules()
		if h.testRulesErr != nil {
			err = errors.Join(err, h.testRulesErr)
		}
		stdoutText := stdout.String()
		stderrText := stderr.String()
		rawStderrText := stderrText
		observedStdout := stdoutText
		if manual {
			// Masked before h.observed is set: Outcome never shows raw output.
			observedStdout = redaction.Private(worktreeRelative(req, stdoutText))
			stderrText = redaction.Private(worktreeRelative(req, stderrText))
		}
		var streamErr *opencodecli.StreamError
		parse := n.Parse
		if openCodeWorker {
			parse = func(stream []byte) []marshal.CommandRecord {
				eachJSON(stream, func(event map[string]any) {
					if streamErr == nil {
						streamErr = opencodecli.ParseErrorEvent(event)
					}
				})
				return n.Parse(stream)
			}
		}
		// One record holds both: a second one would make the effort ambiguous.
		usage := nativeUsage(n.Provider, stdout, &agyCalls)
		if req.Task.PlanTaskID != "" {
			usage.DurationMs = took.Milliseconds()
		}
		if startEffort != "" || req.Task.PlanTaskID != "" {
			observation := execution.ProviderObservation{Provider: n.Provider, StartEffort: startEffort, RunID: req.RunID, TaskID: req.Task.PlanTaskID, TimingBasis: "unknown", Usage: usage}
			if err := execution.ValidateProviderObservation(&observation); err == nil {
				raw, _ := json.Marshal(observation)
				h.runtimeObserved = append(h.runtimeObserved, marshal.CommandRecord{Command: execution.NativeWorkerObservationCommand, Output: string(raw) + execution.ProviderObservationRecordSuffix})
			}
		}
		h.reported, h.limits = stdout.result(parse)
		switch n.Provider {
		case "claude":
			stream := stdoutText
			if record, inHead, ok := stdout.terminal(); ok && !inHead {
				stream += "\n" + string(record)
			}
			if manual {
				stream = worktreeRelative(req, stream)
			}
			h.denials = claudePermissionDenials([]byte(stream), manual, req.WorkerTestCommand)
		case "agy":
			stdout.flushLine()
			denials.agyHints(rawStderrText)
			h.denials = denials
		}
		if req.Task.PlanTaskID != "" {
			if reply := stdout.finalReply(n.Provider); reply != "" {
				if manual {
					reply = redaction.Private(reply)
				}
				h.claims = []string{redaction.RedactAll(reply)}
			}
		}
		output := bound(observedStdout) + stderrText
		if manualAgy || n.Provider == "agy" && len(h.denials) > 0 {
			output = bound(agyDiagnosticOutput(observedStdout, privateDiagnostic)) + agyDiagnosticOutput(stderrText, privateDiagnostic)
		} else if n.Provider == "claude" && len(h.denials) > 0 {
			output = bound(agyDiagnosticOutput(observedStdout, func(line string) bool {
				return strings.Contains(line, "permission_denials")
			})) + redaction.Private(stderrText)
		}
		if streamErr != nil {
			output = streamErr.Error()
			err = errors.Join(err, streamErr)
		}
		// The detectors read the CLI's output as it was written; only what is
		// stored and shown is masked.
		h.rawOutput = bound(stdoutText) + rawStderrText
		if manualAgy || streamErr != nil {
			h.rawOutput = output
		}
		if n.Provider == "claude" && code != 0 {
			// Only the CLI's own final result event counts: never assistant
			// text or tool output.
			if text := claudeSignInResult([]byte(stdoutText)); text != "" {
				h.signInErr = errors.New(redaction.Private(text))
				err = errors.Join(err, h.signInErr)
			}
		}
		h.observed = marshal.CommandRecord{Command: command, ExitCode: code, Output: output}
		h.runErr = err
		if stderr.dropped > 0 {
			kept, extra := trimIncompleteTrailingUTF8(stderr.Bytes())
			h.limits = append(h.limits, model.Limit{
				Kind:        "driver_output",
				Subject:     "worker stderr",
				ActualBytes: int64(stderr.buf.Len()) + stderr.dropped,
				CapBytes:    maxOutput,
				Limited:     true,
				KeptBytes:   int64(len(kept)),
				Action:      fmt.Sprintf("Worker stderr dropped %d bytes; inspect the worker log or rerun the command in the worktree for full output.", stderr.dropped+extra),
			})
		}
		if len(stdoutText) > maxOutput && stdout.head.dropped == 0 {
			kept := trimValidUTF8Prefix(stdoutText, maxOutput)
			h.limits = append(h.limits, model.Limit{
				Kind:        "driver_output",
				Subject:     "worker stdout",
				ActualBytes: int64(len(stdoutText)),
				CapBytes:    maxOutput,
				Limited:     true,
				KeptBytes:   int64(len(kept)),
				Action:      fmt.Sprintf("Worker stdout kept %d of %d bytes (%d dropped); inspect the worker log or rerun the command in the worktree for full output.", len(kept), len(stdoutText), len(stdoutText)-len(kept)),
			})
		}
	}()
	if !held {
		return h, nil, nil
	}
	start := &HeldStart{
		SessionID: heldKey,
		Release: func() (*Handle, error) {
			released.Store(true)
			if err := release(); err != nil {
				released.Store(false)
				return nil, err
			}
			return h, nil
		},
		// A closed barrier makes the held supervisor exit without starting the
		// worker; reaping it in Wait proves the exit.
		Abort: func() error {
			closeGate()
			select {
			case <-h.done:
			case <-time.After(5 * time.Second):
				_ = processgroup.Kill(cmd)
				<-h.done
			}
			return nil
		},
	}
	identity, err := heldIdentity(cmd)
	if err != nil {
		_ = start.Abort()
		return nil, nil, err
	}
	start.Process = identity
	return h, start, nil
}

// nativeStartEffort checks the final configured argv at the positions where
// Marshal inserts the effort flag, before any provider prompt arguments.
func nativeStartEffort(provider string, req Request, args []string) string {
	choice := req.Task.WorkerChoiceFor(provider)
	if choice == nil || choice.Effort == "" || req.Task.PlanTaskID == "" {
		return ""
	}
	if choice.EffortArg == "" {
		return choice.ModelStartEffort(req.Model)
	}
	switch provider {
	case "claude":
		if len(args) >= 2 && args[0] == "--effort" && args[1] == choice.EffortArg {
			return choice.EffortArg
		}
	case "codex":
		if len(args) >= 3 && args[0] == "exec" && args[1] == "-c" && args[2] == `model_reasoning_effort="`+choice.EffortArg+`"` {
			return choice.EffortArg
		}
	}
	return ""
}

// Bind only actual shell invocations before Manual masking hides the git path.
func bindWorkerChecks(req Request, reported []marshal.CommandRecord) {
	if len(req.CheckScripts) == 0 {
		return
	}
	for j, r := range reported {
		line := r.Command
		if raw, ok := strings.CutPrefix(line, "Bash "); ok {
			var input struct{ Command string }
			if json.Unmarshal([]byte(raw), &input) != nil {
				continue
			}
			line = input.Command
		} else if shell, arg, ok := strings.Cut(line, " -lc "); ok && slices.Contains([]string{"sh", "bash", "zsh"}, filepath.Base(shell)) {
			line = strings.Trim(arg, "'\"")
		} else {
			line = strings.TrimPrefix(strings.TrimPrefix(line, "tool "), "run_command ")
		}
		for i, cmd := range req.CheckScripts {
			if cmd != "" && line == cmd && i < len(req.Task.Checks) {
				reported[j].WorkerCheck = redaction.Private(strings.TrimSpace(req.Task.Checks[i].Command))
				break
			}
		}
	}
}

// Wait assembles the hand-in once the CLI exits. An OpenCode stream failure
// returns both the assembled hand-in and the stream error.
func (n Native) Wait(ctx context.Context, h *Handle) (marshal.HandIn, error) {
	if err := wait(ctx, h); err != nil {
		return marshal.HandIn{}, err
	}
	var interruption model.WorkerInterruption
	if errors.As(h.runErr, &interruption) {
		return marshal.HandIn{}, h.runErr
	}
	// The worker finished in time: recording its result and re-running the
	// checks are Marshal's own work and are not cut by the attempt deadline.
	ctx = DetachDeadline(ctx)
	id := identity{worker: h.req.Task.Worker, provider: n.Provider, model: h.req.Model, mode: marshal.Native}
	out, err := assemble(ctx, h.req, id, append([]marshal.CommandRecord{h.observed}, h.runtimeObserved...), h.reported, n.CheckTimeout)
	if err == nil {
		out.Claims = h.claims
		out.PermissionDenials = h.denials
		out.Limits = append(out.Limits, h.limits...)
		bindWorkerChecks(h.req, out.WorkerReported)
		maskManualHandIn(h.req, &out)
	}
	var streamErr *opencodecli.StreamError
	if errors.As(h.runErr, &streamErr) {
		err = errors.Join(err, h.runErr)
	}
	if h.signInErr != nil {
		// The CLI's own final error result: it said it is not signed in.
		err = errors.Join(err, h.signInErr)
	}
	if h.testRulesErr != nil {
		err = errors.Join(err, h.testRulesErr)
	}
	return out, err
}

// RecordKeptNativeWork assembles a hand-in for an exited worker whose checkout
// is still available. The caller verifies the recorded checkout identity.
func RecordKeptNativeWork(ctx context.Context, req Request) (marshal.HandIn, error) {
	id := identity{worker: req.Task.Worker, provider: marshal.WorkerProviderID(req.Task.Worker), model: req.Model, mode: marshal.Native}
	out, err := assemble(ctx, req, id, nil, nil, 0)
	if err == nil {
		maskManualHandIn(req, &out)
	}
	return out, err
}

// worktreeRelative shows the worker's checkout as "." in text. It runs before
// masking: the home rule would otherwise turn the path into "~/...".
func worktreeRelative(req Request, text string) string {
	if !filepath.IsAbs(req.Worktree) || req.Worktree == string(filepath.Separator) {
		return text
	}
	return strings.ReplaceAll(text, req.Worktree, ".")
}

// maskManualHandIn masks the worker's own text in a Manual hand-in. Diff,
// FilesTouched and the Command of observed runs and check results are Marshal's
// own evidence (compared with the approved checks) and stay as they are.
func maskManualHandIn(req Request, out *marshal.HandIn) {
	if !req.Manual || !marshal.ManualSafeguardsOptional {
		return
	}
	mask := func(text string) string { return redaction.Private(worktreeRelative(req, text)) }
	out.RuntimeObserved = slices.Clone(out.RuntimeObserved)
	for i := range out.RuntimeObserved {
		out.RuntimeObserved[i].Output = mask(out.RuntimeObserved[i].Output)
	}
	out.WorkerReported = slices.Clone(out.WorkerReported)
	for i := range out.WorkerReported {
		r := &out.WorkerReported[i]
		r.Command, r.Output = maskReportedCommand(req, r.Command), mask(r.Output)
	}
	out.Claims = slices.Clone(out.Claims)
	for i := range out.Claims {
		out.Claims[i] = mask(out.Claims[i])
	}
	out.PermissionDenials = slices.Clone(out.PermissionDenials)
	for i := range out.PermissionDenials {
		out.PermissionDenials[i] = mask(out.PermissionDenials[i])
	}
}

// maskReportedCommand masks a command the worker reported. An approved check
// is found in the raw text first, typed or JSON-encoded, and put back in the
// masked form marshal.HandInNote looks for; only the exact check stays raw, and
// a flag ending it still masks the value after it. A "Name {json}" record is masked
// as JSON, so a quoted value is masked whole.
func maskReportedCommand(req Request, command string) string {
	type swap struct{ token, form string }
	var swaps []swap
	for _, c := range req.Task.Checks {
		check := strings.TrimSpace(c.Command)
		if check == "" {
			continue
		}
		masked := redaction.Private(check)
		for _, f := range [][2]string{{check, masked}, {marshal.JSONInner(check), marshal.JSONInner(masked)}} {
			if strings.Contains(command, f[0]) {
				token := fmt.Sprintf("zqmchk%dq", len(swaps))
				// The check's last word stays in the text, so a sensitive
				// flag ending the check still masks the value after it.
				form, kept := f[1], ""
				if i := strings.LastIndexAny(f[0], " \t"); i >= 0 && strings.HasPrefix(f[0][i+1:], "-") && strings.HasSuffix(f[1], f[0][i:]) {
					kept = f[0][i:]
					form = strings.TrimSuffix(f[1], kept)
				}
				command = strings.ReplaceAll(command, f[0], token+kept)
				swaps = append(swaps, swap{token, form})
			}
		}
	}
	command = worktreeRelative(req, command)
	if i := strings.Index(command, " {"); i > 0 && json.Valid([]byte(command[i+1:])) {
		command = redaction.Private(command[:i]) + " " + redaction.Private(command[i+1:])
	} else {
		command = redaction.Private(command)
	}
	for _, s := range swaps {
		command = strings.ReplaceAll(command, s.token, s.form)
	}
	return command
}

// Cancel stops the CLI and its children. The worktree is not touched.
func (n Native) Cancel(h *Handle) error {
	h.cancel()
	<-h.done
	return h.testRulesErr
}

// eachJSON calls fn for every JSON object line in a stream. Lines that are
// not JSON are skipped: a stream is a claim, not a contract. Each line is
// parsed on its own, so one overlong or malformed record never hides the
// records after it.
// claudeSignInResult is the text of the stream's final result event when that
// event is the Claude CLI's own error saying it is not signed in, else "".
func claudeSignInResult(stream []byte) string {
	var last map[string]any
	note := func(event map[string]any) {
		if event["type"] == "result" {
			last = event
		}
	}
	// --output-format json may print one array of every event.
	var array []map[string]any
	if json.Unmarshal(bytes.TrimSpace(stream), &array) == nil {
		for _, event := range array {
			note(event)
		}
	} else {
		eachJSON(stream, note)
	}
	if last == nil {
		return ""
	}
	if isErr, _ := last["is_error"].(bool); !isErr {
		return ""
	}
	text, _ := last["result"].(string)
	text = strings.TrimSpace(text)
	lower := strings.ToLower(text)
	if len(text) > 512 {
		return ""
	}
	// The CLI's own sign-in sentence starts the result; prose that merely
	// mentions it does not count.
	for _, prefix := range []string{"not logged in", "invalid api key"} {
		if strings.HasPrefix(lower, prefix) {
			return text
		}
	}
	return ""
}

// ClaudeSignInResult is claudeSignInResult for callers outside the driver: the
// text of the Claude CLI's own final is_error result when it is a sign-in
// sentence, else "".
func ClaudeSignInResult(stream []byte) string { return claudeSignInResult(stream) }

func eachJSON(stream []byte, fn func(map[string]any)) {
	for len(stream) > 0 {
		line := stream
		if i := bytes.IndexByte(stream, '\n'); i >= 0 {
			line, stream = stream[:i], stream[i+1:]
		} else {
			stream = nil
		}
		var event map[string]any
		if json.Unmarshal(bytes.TrimSpace(line), &event) == nil {
			fn(event)
		}
	}
}

// parseCodex reads completed command executions from `codex exec --json`.
func parseCodex(stream []byte) []marshal.CommandRecord {
	var out []marshal.CommandRecord
	eachJSON(stream, func(event map[string]any) {
		if event["type"] != "item.completed" {
			return
		}
		item, _ := event["item"].(map[string]any)
		if item["type"] != "command_execution" {
			return
		}
		command, _ := item["command"].(string)
		output, _ := item["aggregated_output"].(string)
		code := -1
		if n, ok := item["exit_code"].(float64); ok {
			code = int(n)
		}
		out = append(out, marshal.CommandRecord{Command: command, ExitCode: code, Output: bound(output)})
	})
	return out
}

// parseClaude reads tool calls from Claude Code's stream-json transcript.
// The stream does not tie a result's exit status to the call, so the exit
// code is recorded as unknown (-1).
func parseClaude(stream []byte) []marshal.CommandRecord {
	var out []marshal.CommandRecord
	eachJSON(stream, func(event map[string]any) {
		if event["type"] != "assistant" {
			return
		}
		message, _ := event["message"].(map[string]any)
		content, _ := message["content"].([]any)
		for _, block := range content {
			part, _ := block.(map[string]any)
			if part["type"] != "tool_use" {
				continue
			}
			name, _ := part["name"].(string)
			input, _ := json.Marshal(part["input"])
			out = append(out, marshal.CommandRecord{Command: name + " " + string(input), ExitCode: -1})
		}
	})
	return out
}

var agyPrivateIdentifier = regexp.MustCompile(`(?i)/Users/|/home/|/root/|~/|\$(?:HOME|\{HOME\})/|[[:alnum:]_.%+-]+@[[:alnum:].-]+`)

// Permission records have their own sanitized hand-in field. Omit their
// raw JSON here, where identifiers can also appear as JSON escapes.
func agyDiagnosticOutput(output string, private func(string) bool) string {
	var cleaned strings.Builder
	for line := range strings.SplitAfterSeq(output, "\n") {
		denial := strings.Contains(line, "run_command") &&
			(strings.Contains(line, "auto-denied") || strings.Contains(line, "denied permission"))
		if denial || private(line) {
			cleaned.WriteString("[private diagnostic omitted]")
			if strings.HasSuffix(line, "\n") {
				cleaned.WriteByte('\n')
			}
		} else {
			cleaned.WriteString(line)
		}
	}
	return cleaned.String()
}

// parseAgy reads tool steps from the Antigravity CLI's stream-json
// transcript. Only user input and agent text are known step types; every
// other completed step is recorded as a reported action under its type.
func parseAgy(stream []byte) []marshal.CommandRecord {
	var out []marshal.CommandRecord
	eachJSON(stream, func(event map[string]any) {
		if event["event"] != "step_update" {
			return
		}
		step, _ := event["step_update"].(map[string]any)
		kind, _ := step["step_type"].(string)
		if kind == "" || kind == "user_input" || kind == "agent_response" || step["state"] != "DONE" {
			return
		}
		command := kind
		if detail, ok := step["command"].(string); ok && detail != "" {
			command += " " + detail
		} else if step["tool_name"] == "run_command" {
			info, _ := step["tool_info"].(map[string]any)
			params, _ := info["parameters"].(map[string]any)
			if line, _ := params["CommandLine"].(string); line != "" {
				command = line
			}
		}
		out = append(out, marshal.CommandRecord{Command: command, ExitCode: -1})
	})
	return out
}

// parseNone is used where no stream format has been captured to parse
// against. Reporting nothing is honest; guessing a format would not be.
func parseNone([]byte) []marshal.CommandRecord { return nil }

// cleanWorkerEnv removes environment variables that could inject peer history,
// shared channel context, or prior briefing configurations into a worker.
func cleanWorkerEnv(env []string) []string {
	var out []string
	for _, e := range env {
		key, _, _ := strings.Cut(e, "=")
		switch key {
		case "OPENCODE_CONFIG_CONTENT",
			"MARSHAL_SHARED_CHANNEL",
			"MARSHAL_LIVE_PEERS",
			"MARSHAL_CHANNEL_STREAM",
			"MARSHAL_INBOX":
			continue
		}
		out = append(out, e)
	}
	return out
}
