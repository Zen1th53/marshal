package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/sandbox"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// controlCenter validates the project before creating a tmux session or opening
// the execution runtime. Setup and doctor remain available for diagnostics.
func (c *command) controlCenter(ctx context.Context, args []string) error {
	confirmed := false
	if len(args) > 0 && args[0] == workspaceConfirmedArg {
		confirmed, args = true, args[1:]
	}
	if len(args) > 0 && args[0] == workspaceNoticeArg {
		c.workspaceNotice, args = nonGitWorkspaceNote, args[1:]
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

	// A dedicated folder without a repository of its own gets one, and then
	// Marshal is set up in it, as `marshal init` would: the person asked to
	// work here, and a repository Marshal just started has nothing else in it
	// to wait for.
	started, err := c.prepareProjectRepository(ctx)
	if err != nil {
		return err
	}
	if started.Started {
		_, committed, err := initializeProjectWithOptions(ctx, c.root, app.BootstrapOptions{DeferKnowledgeIndex: true})
		c.reportStartedRepository(started, committed)
		if err != nil {
			return err
		}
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
		return err
	}
	canonicalRoot := layout.Root

	assessment := startup.Assess(ctx, startup.NewSystemProber(), c.startupEnvironment())
	if identity, ok := assessment.Check("project.identity"); ok {
		switch identity.Reason {
		case startup.ReasonProjectIdentityBad:
			return fmt.Errorf("%s %s", identity.Summary, identity.Remedy)
		case startup.ReasonProjectMoved:
			if !c.tuiChild {
				fmt.Fprintf(c.stderr, "%s %s\n", identity.Summary, identity.Impact)
			}
		}
	}

	// A genuine core failure is the only case where nothing can be shown. Even
	// then the user gets the reason and a remedy rather than a raw error.
	if !assessment.ControlCenterOpens() {
		landing := startup.BuildLanding(assessment)
		fmt.Fprint(c.stderr, landing.Render())
		return bugreport.Reportable(bugreport.KindStartFailed, "start.core_failure", errCoreFailure)
	}

	// Provider setup must not hide the control center needed to fix it.
	if !assessment.ExecutionPermitted() && !onlyReadinessBlocks(assessment) {
		fmt.Fprint(c.stderr, startup.BuildLanding(assessment).Render())
		return bugreport.Reportable(bugreport.KindStartFailed, "start.blocked", fmt.Errorf("MARSHAL project %q cannot start; run `marshal doctor` for details", canonicalRoot))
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
			args = append([]string{workspaceNoticeArg}, args...)
		}
		if confirmed {
			args = append([]string{workspaceConfirmedArg}, args...)
		}
		return c.launchOrAttachTmux(ctx, canonicalRoot, args)
	}

	// The workspace runs in this process from here on: it is long-lived, so
	// its fatal errors also go to the shared crash file.
	stopCrashCapture := c.captureCrashes("tui", canonicalRoot)
	defer stopCrashCapture()
	runtime, err := openWorkspaceRuntime(ctx, canonicalRoot, args)
	if err != nil {
		if errors.Is(err, app.ErrProjectIdentity) {
			return err
		}
		return bugreport.Reportable(bugreport.KindStartFailed, "start.runtime_open", fmt.Errorf("open MARSHAL project %q: %w; run `marshal doctor` for details", canonicalRoot, err))
	}
	defer runtime.Close()
	werr := c.runWorkspace(ctx, runtime, args)
	// Close before a session relaunch execs over this process.
	runtime.Close()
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
	// The launcher's opt-outs (MARSHAL_CLOUD_ENDPOINT, MARSHAL_NO_UPDATE_CHECK)
	// go to the child explicitly: a tmux server already running would start
	// it with the server's environment and drop them.
	env := tmux.LauncherEnv()
	if _, set := os.LookupEnv(cloud.EnvEndpoint); !set {
		// Clear any value inherited from an earlier tmux launcher.
		env = append(env, cloud.EnvEndpoint+"=")
	}

	if !tmux.HasSession(ctx, sessionName) {
		// An older control centre for this project may still run on another
		// tmux server (another TMUX_TMPDIR or temporary directory). A new
		// session beside it could not own the project, and opened only a
		// bare chat with no Board: replace it, or attach to it.
		if attached, err := c.olderControlCentreElsewhere(ctx, root, sessionName); attached {
			return err
		}
		cmd, err = c.prepareTUIChild(ctx, root, cmd)
		if err != nil {
			return err
		}
		if err := tmux.NewOperatorSession(ctx, sessionName, root, statepath.Name, env, cmd); err != nil {
			return tuiChildResult(root, fmt.Errorf("start tmux session: %w", err))
		}
		recordControlCentreBinary(root, exe)
	} else {
		// Session already exists: verify Marshal window is alive, repair/respawn if exited.
		// The window is named exactly ("=name"): a bare name also matches
		// a prefix, so after /quit it found a leftover provider window
		// (marshal-codex-…), respawned that and then could not select the
		// control centre at all.
		if exists, _ := tmux.WindowExists(ctx, sessionName, statepath.Name); !exists {
			cmd, err = c.prepareTUIChild(ctx, root, cmd)
			if err == nil {
				err = tmux.NewOperatorWindowWithEnv(ctx, sessionName, statepath.Name, root, env, cmd)
			}
			if err != nil {
				return tuiChildResult(root, err)
			}
			recordControlCentreBinary(root, exe)
		} else if dead, _ := tmux.IsPaneDead(ctx, controlCentreTarget(sessionName)); dead {
			cmd, err = c.prepareTUIChild(ctx, root, cmd)
			if err == nil {
				err = tmux.RespawnOperatorWindowIn(ctx, controlCentreTarget(sessionName), root, env, cmd)
			}
			if err != nil {
				return tuiChildResult(root, err)
			}
			recordControlCentreBinary(root, exe)
		} else if controlCentreOutdated(root, exe) {
			// The control centre keeps running after the terminal closes, so
			// an updated Marshal was never loaded: relaunching re-attached
			// to the old one.
			if c.isInteractiveTerminal() && c.confirmRestartUpdated() {
				if cmd, err = c.prepareTUIChild(ctx, root, cmd); err == nil {
					err = tmux.RespawnOperatorWindowIn(ctx, controlCentreTarget(sessionName), root, env, cmd)
				}
				if err != nil {
					return tuiChildResult(root, err)
				}
				recordControlCentreBinary(root, exe)
			} else {
				fmt.Fprintln(c.stderr, controlCentreOutdatedNotice)
			}
		}
	}
	// Re-attachment may find an agent selected from the previous visit.
	// Always enter through the control centre; chat and workers keep running.
	if err := tmux.SelectWindow(ctx, controlCentreTarget(sessionName)); err != nil {
		return tuiChildResult(root, fmt.Errorf("select control centre: %w", err))
	}
	attachErr := tmux.AttachSessionContext(ctx, sessionName, c.stdin, c.stdout, c.stderr)
	c.noteStillRunning(ctx, sessionName, attachErr)
	return tuiChildResult(root, attachErr)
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

// noteStillRunning tells the operator, after the attach returned, that the
// control centre goes on running without this terminal. A quit ends the
// control centre's window, so it says nothing then.
func (c *command) noteStillRunning(ctx context.Context, sessionName string, attachErr error) {
	if attachErr != nil || !tmux.HasSession(ctx, sessionName) {
		return
	}
	if dead, err := tmux.IsPaneDead(ctx, controlCentreTarget(sessionName)); err != nil || dead {
		return
	}
	exe, _ := os.Executable()
	fmt.Fprintln(c.stdout, stillRunningNotice(returnCommand(os.Args[0], exe, exec.LookPath)))
}

// controlCentreTarget is the control centre window of sessionName, matched
// by its exact name.
func controlCentreTarget(sessionName string) string {
	return sessionName + ":=" + statepath.Name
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
	if !sandbox.HostExecutionPreferred() {
		env.SandboxEnforced = app.SandboxEnforcementAvailable()
		env.NetworkEnforced = app.EgressEnforcementAvailable()
	}
	return env
}

// errCoreFailure signals that MARSHAL itself cannot run here. It is distinct
// from an ordinary command failure so the exit code can reflect that the
// control center never opened.
var errCoreFailure = fmt.Errorf("marshal cannot start in this directory")

func onlyReadinessBlocks(a startup.Assessment) bool {
	blocking := a.Blocking()
	return len(blocking) == 1 && blocking[0].ID == "execution.readiness"
}
