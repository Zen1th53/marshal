package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/sandbox"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// controlCenter validates the project before creating a tmux session or opening
// the execution runtime. Setup and doctor remain available for diagnostics.
func (c *command) controlCenter(ctx context.Context, args []string) error {
	return boardStartupError(c.startControlCenter(ctx, args), nestedSandboxDenied)
}

// The child status can lose the launcher's diagnostic. Probe only on a
// failed startup and never run a provider or change worker confinement.
func nestedSandboxDenied() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").CombinedOutput()
	return err != nil && strings.Contains(string(out), "sandbox_apply: Operation not permitted")
}

func boardStartupError(err error, nestedDenied func() bool) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	denied := strings.Contains(msg, "operation not permitted") &&
		(strings.Contains(msg, "sandbox_apply") || strings.Contains(msg, "sandbox_init") ||
			strings.Contains(msg, "sandbox-exec") || strings.Contains(msg, "tmux"))
	generic := errors.Is(err, errCoreFailure) || strings.Contains(msg, "stopped unexpectedly") ||
		strings.Contains(msg, "start tmux session") || strings.Contains(msg, "cannot start; run `marshal doctor`")
	if denied || (generic && nestedDenied()) {
		return fmt.Errorf("Board startup was denied. An outer sandbox can block tmux or prevent macOS from starting a nested sandbox. If running inside a worker, start Marshal from a regular terminal outside that sandbox. %w", err)
	}
	return err
}

func (c *command) startControlCenter(ctx context.Context, args []string) error {
	confirmed := false
	if len(args) > 0 && args[0] == workspaceConfirmedArg {
		confirmed, args = true, args[1:]
	}
	if len(args) > 0 {
		if notice, ok := strings.CutPrefix(args[0], workspaceNoticeArg+"="); ok {
			c.workspaceNotice, args = notice, args[1:]
		}
	}
	proceed, confirmed, err := c.checkWorkspaceFolder(ctx, confirmed)
	if err != nil || !proceed {
		return err
	}

	if _, err := tmux.FindBinary(); err != nil {
		if err != tmux.ErrTmuxMissing {
			return bugreport.Reportable(bugreport.KindStartFailed, "start.tmux_unusable", err)
		}
		hint := tmux.DetectInstallCommand()
		fmt.Fprintf(c.stderr, "tmux is required to run the MARSHAL TUI.\nInstall tmux with:\n  %s\n", hint)
		return bugreport.Reportable(bugreport.KindStartFailed, "start.tmux_missing", fmt.Errorf("tmux is required to run the MARSHAL TUI; install with: %s", hint))
	}

	layout, err := app.ValidateProject(ctx, c.root)
	if app.ProjectNotSetUp(err) {
		// An existing Git project Marshal was never set up in is set up on
		// opening, as `marshal init` would, once the owner has seen what it
		// commits and where: the branch is theirs, and work they have not
		// committed stays outside what workers see. Declining writes
		// nothing. The line naming what was committed is printed here and
		// carried to the TUI's Activity, as a started repository's is.
		ok, consentErr := c.consentToSetup(ctx)
		if consentErr != nil {
			return consentErr
		}
		if !ok {
			return nil
		}
		_, committed, setupErr := initializeProjectWithOptions(ctx, c.root, app.BootstrapOptions{DeferKnowledgeIndex: true})
		if setupErr != nil {
			return setupErr
		}
		c.startedRepository = setUpProjectLine(committed)
		fmt.Fprintln(c.stderr, c.startedRepository)
		layout, err = app.ValidateProject(ctx, c.root)
	}
	if err != nil {
		// A repository Marshal cannot open yet (no first commit, say) still
		// gets a Board, with the reason as its notice.
		if !c.tuiChild && c.isInteractiveTerminal() && !errors.Is(err, context.Canceled) {
			return c.showFolderBoard(ctx, err.Error())
		}
		return err
	}
	canonicalRoot := layout.Root

	// The control centre may have needed setup consent. Start telemetry only
	// after that question has been resolved.
	ctx, stopTelemetry := c.startTelemetry(ctx, []string{"tui"})
	c.stopTelemetry = sync.OnceFunc(stopTelemetry)
	defer c.stopTelemetry()

	assessment := startup.Assess(ctx, startup.NewSystemProber(), c.startupEnvironment())
	if identity, ok := assessment.Check("project.identity"); ok {
		switch identity.Reason {
		case startup.ReasonProjectIdentityBad:
			return fmt.Errorf("%s %s", identity.Summary, identity.Remedy)
		case startup.ReasonProjectMoved:
			if c.tuiChild || !c.isInteractiveTerminal() {
				return fmt.Errorf("%s %s", identity.Summary, identity.Remedy)
			}
			reader := bufio.NewReader(c.stdin)
			if app.StateTrackedInGit(ctx, canonicalRoot) {
				// The state came with the repository, so it may not be yours:
				// adopting it would take over a foreign database of runs,
				// accepted architecture and plans.
				fmt.Fprintf(c.stderr, "This project's saved Marshal state is part of the repository itself (it is tracked in git), so it came with a clone and may not be yours. %s\nUse that state here anyway? [y/N] ", identity.Summary)
				line, readErr := reader.ReadString('\n')
				answer := strings.ToLower(strings.TrimSpace(line))
				if readErr != nil && line == "" || answer != "y" && answer != "yes" {
					fmt.Fprint(c.stderr, "Start fresh instead? The repository's state is kept aside under a backup name. [Y/n] ")
					line, readErr = reader.ReadString('\n')
					answer = strings.ToLower(strings.TrimSpace(line))
					if readErr != nil && line == "" || answer != "" && answer != "y" && answer != "yes" {
						return nil
					}
					aside, asideErr := app.SetStateAside(canonicalRoot)
					if asideErr != nil {
						return asideErr
					}
					fmt.Fprintf(c.stderr, "The repository's state was moved to %s.\n", aside)
					if _, _, setupErr := initializeProjectWithOptions(ctx, c.root, app.BootstrapOptions{DeferKnowledgeIndex: true}); setupErr != nil {
						return setupErr
					}
					if layout, err = app.ValidateProject(ctx, c.root); err != nil {
						return err
					}
					canonicalRoot = layout.Root
					assessment = startup.Assess(ctx, startup.NewSystemProber(), c.startupEnvironment())
					break
				}
			} else {
				fmt.Fprintf(c.stderr, "%s Use its existing work here? [Y/n] ", identity.Summary)
				line, readErr := reader.ReadString('\n')
				answer := strings.ToLower(strings.TrimSpace(line))
				if (readErr != nil && line == "") || (answer != "" && answer != "y" && answer != "yes") {
					return nil
				}
			}
			if err := c.adoptMovedProject(ctx, canonicalRoot, app.AdoptProject); err != nil {
				return err
			}
			assessment = startup.Assess(ctx, startup.NewSystemProber(), c.startupEnvironment())
		}
	}

	// A genuine core failure is the only case where nothing can be shown. Even
	// then the user gets the reason and a remedy rather than a raw error.
	if !assessment.ControlCenterOpens() {
		landing := startup.BuildLanding(assessment)
		fmt.Fprint(c.stderr, landing.Render())
		return bugreport.Reportable(bugreport.KindStartFailed, "start.core_failure", errCoreFailure)
	}

	// Opening for provider setup or confined planning does not grant
	// permission to execute worker tasks.
	if !assessment.ExecutionPermitted() && !canOpenWithExecutionBlocked(assessment) {
		fmt.Fprint(c.stderr, startup.BuildLanding(assessment).Render())
		return fmt.Errorf("MARSHAL project %q cannot start; run `marshal doctor` for details", canonicalRoot)
	}

	// Decision 1: The MARSHAL TUI ALWAYS runs inside tmux.
	// If MARSHAL is not started inside tmux, it creates (or re-attaches to) a dedicated
	// per-project tmux session and runs itself inside it. If it is already inside tmux,
	// it uses the current session (never nest tmux). An unrelated tmux the
	// operator started marshal from is left instead: MARSHAL's own server is
	// used and its session attached nested in that pane.
	if !directPTYTest {
		tmux.LeaveForeignTmux(ctx, canonicalRoot)
	}
	if !directPTYTest && !tmux.IsInsideTmux() && (c.isInteractiveTerminal() || os.Getenv("MARSHAL_TEST_FORCE_TMUX_LAUNCH") == "1") {
		// A missing coding tool does not block the control center from opening,
		// but nothing can run until one is installed, so say it up front rather
		// than at the first failed run. Printed on this outer launch only, so it
		// does not land on the terminal the in-tmux TUI child then takes over.
		if h, ok := assessment.Check("env.harness"); ok && h.Status == startup.StatusMissing {
			fmt.Fprintf(c.stderr, "Warning: %s\n  %s\n  Run `marshal doctor` for details.\n", h.Impact, h.Remedy)
		}
		if c.workspaceNotice != "" {
			args = append([]string{workspaceNoticeArg + "=" + c.workspaceNotice}, args...)
		}
		if confirmed {
			args = append([]string{workspaceConfirmedArg}, args...)
		}
		return c.launchOrAttachTmux(ctx, canonicalRoot, args)
	}

	// The workspace runs in this process from here on: it is long-lived, so
	// its fatal errors also go to the shared crash file.
	if instance := os.Getenv(centreInstanceEnv); c.tuiChild && instance != "" {
		stopRecording, err := centreproc.Begin(canonicalRoot, instance)
		if err != nil {
			fmt.Fprintf(c.stderr, "Control centre launch recording skipped: %v\n", err)
		} else {
			defer stopRecording()
		}
	}
	stopCrashCapture := c.captureCrashes("tui", canonicalRoot)
	defer stopCrashCapture()
	homes := centreproc.NewHomeRestart(canonicalRoot)
	runtime, err := openWorkspaceRuntime(ctx, canonicalRoot, args)
	if err != nil {
		if errors.Is(err, app.ErrProjectIdentity) {
			return err
		}
		return bugreport.Reportable(bugreport.KindStartFailed, "start.runtime_open", fmt.Errorf("open MARSHAL project %q: %w; run `marshal doctor` for details", canonicalRoot, err))
	}
	c.tuiOpened = true
	defer runtime.Close()
	run, cancel := watchControlCentreRestart(ctx, homes)
	defer cancel()
	werr := c.runWorkspace(run, runtime, args, homes)
	// Close before a session or provider-home relaunch execs over this process.
	closeErr := runtime.Close()
	if ctx.Err() != nil {
		return nil
	}
	if target := homes.RequestedRestart(); target != nil {
		// Approval cancels the workspace. A cleanup warning must not turn
		// that intentional shutdown into a failed child exit.
		if werr != nil && !errors.Is(werr, context.Canceled) {
			return werr
		}
		if closeErr != nil {
			fmt.Fprintln(c.stdout, "Marshal could not finish closing the runtime. Start Marshal again to apply the provider homes.")
			return nil
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		options := parseWorkspaceArgs(args)
		argv := relaunchArgs(exe, args, options.sessionID, c.tuiChild)
		if options.executionHost {
			argv = append(argv, "--execution-host")
		}
		return c.restartWithProviderHomes(exe, argv, target)
	}
	return werr
}

// openWorkspaceRuntime keeps detached clients from acquiring lifecycle ownership
// even if the host exits between its readiness probe and opening the runtime.
func openWorkspaceRuntime(ctx context.Context, root string, args []string) (*app.Runtime, error) {
	options := parseWorkspaceArgs(args)
	if options.serveHost {
		if err := ensureServe(ctx, root); err != nil {
			return nil, err
		}
	}
	return app.OpenWithOptions(ctx, root, app.Options{
		DeferKnowledgeIndex: true,
		ClientOnly:          options.serveHost || app.ProjectHeldElsewhere(root),
	})
}

// tuiChildArgv is the in-tmux control centre's command line. A repository
// this launch just started is carried to the child, ahead of any native
// provider arguments, so its first Activity line repeats what the terminal
// printed before the TUI covered it.
func tuiChildArgv(exe, startedRepository string, args []string) []string {
	cmd := []string{exe, "tui", telemetryChildFlag}
	if startedRepository != "" {
		cmd = append(cmd, startedRepositoryFlag+"="+startedRepository)
	}
	return append(cmd, args...)
}

// childLaunchSettings are the settings named in the launching shell's
// environment that the control centre must see. The child runs on Marshal's
// own tmux server, whose environment is the one the server started with, so
// a variable set for this launch (MARSHAL_OPENCODE_MODEL=… marshal) would
// otherwise never reach it.
var childLaunchSettings = []string{"MARSHAL_OPENCODE_MODEL"}

// withLaunchSettings prefixes argv with `env NAME=value` for each launch
// setting the launching environment sets; argv is unchanged when none is set.
func withLaunchSettings(argv []string, getenv func(string) string) []string {
	var set []string
	for _, name := range childLaunchSettings {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			set = append(set, name+"="+v)
		}
	}
	if len(set) == 0 {
		return argv
	}
	return append(append([]string{"env"}, set...), argv...)
}

func (c *command) launchOrAttachTmux(ctx context.Context, root string, args []string) error {
	if err := statepath.Validate(root); err != nil {
		return err
	}
	sessionName := tmux.SessionName(root)
	exe, err := os.Executable()
	if err != nil {
		exe = "marshal"
	}
	cmd := withLaunchSettings(tuiChildArgv(exe, c.startedRepository, args), os.Getenv)
	// The launcher's opt-outs (MARSHAL_CLOUD_ENDPOINT, MARSHAL_NO_UPDATE_CHECK,
	// MARSHAL_WEB_OPEN) and MARSHAL_ROLE_TURN_TIMEOUT
	// go to the child explicitly: a tmux server already running would start
	// it with the server's environment and drop them.
	env := tmux.LauncherEnv()

	return c.superviseControlCentre(ctx, root, sessionName, exe, env, cmd)
}

// stillRunningLead opens the line printed when this terminal leaves a Marshal
// that goes on running: a detach, or a quit question answered with detach.
const stillRunningLead = "Marshal keeps running"

// stillRunningNotice is that line: it names the command that returns, as
// returnCommand finds it, and where to run it (the session belongs to this
// project's folder).
func stillRunningNotice(command string) string {
	return stillRunningLead + " — run `" + command + "` in this folder to return."
}

// returnCommand is the command that brings a terminal back to the running
// Marshal: the program this launch is. arg0 is how it was started and exe its
// file. A bare name is repeated only when the shell's PATH leads to this same
// file; a Marshal started by its path while another `marshal` is installed
// (a build under test, say) is named by its full path, since the bare name
// would open the other one.
func returnCommand(arg0, exe string, lookPath func(string) (string, error)) string {
	name := filepath.Base(strings.TrimSpace(arg0))
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "marshal"
	}
	if exe == "" {
		return name
	}
	if found, err := lookPath(name); err == nil && sameProgram(found, exe) {
		return name
	}
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}
	if strings.ContainsAny(exe, " \t'\"") {
		return "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'"
	}
	return exe
}

// sameProgram reports whether two paths are the same file, through links.
func sameProgram(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

func (c *command) canonicalRoot(ctx context.Context) string {
	if root, err := c.projectRoot(ctx); err == nil && root != "" {
		if r, err := filepath.EvalSymlinks(root); err == nil {
			return r
		}
		return root
	}
	if r, err := filepath.EvalSymlinks(c.root); err == nil {
		return r
	}
	return c.root
}

func (c *command) isInteractiveTerminal() bool {
	fIn, okIn := c.stdin.(*os.File)
	fOut, okOut := c.stdout.(*os.File)
	if !okIn || !okOut || fIn == nil || fOut == nil {
		return false
	}
	termType := strings.TrimSpace(os.Getenv("TERM"))
	if termType == "" || termType == "dumb" {
		return false
	}
	return term.IsTerminal(int(fIn.Fd())) && term.IsTerminal(int(fOut.Fd()))
}

// startupEnvironment gathers the facts assessment needs that it cannot observe
// for itself.
//
// Sandbox and network enforcement come from what the runtime actually
// determines. The Marshal build runs workers on the host and never uses
// bubblewrap, so it does not probe for it: probing would start bwrap on
// every launch for an answer startup ignores in this build.
func (c *command) startupEnvironment() startup.Environment {
	env := startup.Environment{
		WorkingDir: c.root,
		// The build-specific authorization supplies readiness evidence;
		// Community keeps its conservative startup default.
	}
	verdict := startup.ObserveReadiness(context.Background(), startup.NewSystemProber(), c.canonicalRoot(context.Background()), marshal.ReviewPolicy{}, false)
	env.Readiness = &verdict
	if sandbox.HostExecutionPreferred() {
		return env
	}
	if runtime.GOOS == "darwin" {
		env.Darwin = true
		env.SeatbeltAvailable = app.SeatbeltAvailable()
	} else {
		env.SandboxEnforced = app.SandboxEnforcementAvailable()
		env.NetworkEnforced = app.EgressEnforcementAvailable()
	}
	return env
}

// errCoreFailure signals that MARSHAL itself cannot run here. It is distinct
// from an ordinary command failure so the exit code can reflect that the
// control center never opened.
var errCoreFailure = fmt.Errorf("marshal cannot start in this directory")

func canOpenWithExecutionBlocked(a startup.Assessment) bool {
	seatbelt, ok := a.Check("env.seatbelt")
	blocking := a.Blocking()
	for _, check := range blocking {
		switch check.ID {
		case "execution.readiness":
			continue
		case "env.sandbox":
			if !ok || seatbelt.Status != startup.StatusReady ||
				check.Status != startup.StatusMissing || check.Reason != startup.ReasonSandboxUnavailable {
				return false
			}
		default:
			return false
		}
	}
	return len(blocking) > 0
}

// adoptSlowAfter is how long adopting a moved project may stay silent before
// one line says it is still working.
var adoptSlowAfter = 2 * time.Second

// adoptMovedProject takes over a project's state at its new location, once
// the owner has confirmed the move. It prints one line when this takes longer
// than adoptSlowAfter, so a long step is never a blank screen, and it names a
// window still running at the old location as the reason it cannot proceed
// (that window holds the project's lifecycle lock, which moves with the
// folder).
func (c *command) adoptMovedProject(ctx context.Context, root string, adopt func(context.Context, string) error) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-done:
		case <-ctx.Done():
		case <-time.After(adoptSlowAfter):
			fmt.Fprintln(c.stderr, "Moving this project's work here; still working...")
		}
	}()
	err := adopt(ctx, root)
	if errors.Is(err, app.ErrRuntimeOwned) {
		return fmt.Errorf("Marshal is still open for this project at its old location (the folder was moved while it ran). Close that window, then open this folder again")
	}
	return err
}
