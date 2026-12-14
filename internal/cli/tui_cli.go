package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/tui"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// tui validates the project before launching the control center.
func (c *command) tui(ctx context.Context, args []string) error {
	return c.controlCenter(ctx, args)
}

// runWorkspace launches the full interactive workspace for a ready project.
func (c *command) runWorkspace(ctx context.Context, runtime *app.Runtime, args []string, homeRestart ...*centreproc.HomeRestart) error {
	var homes *centreproc.HomeRestart
	if len(homeRestart) > 0 {
		homes = homeRestart[0]
	}
	options := parseWorkspaceArgs(args)
	var host *app.ExecutionHost
	var remote *api.Client
	owner := runtime.IsLifecycleOwner()
	if options.executionHost && owner {
		var err error
		host, err = app.NewExecutionHost(runtime)
		if err != nil {
			return err
		}
		defer host.Shutdown(context.Background())
	}
	workspace := tui.NewWorkspace(runtime.Store(), runtime.ProjectID(), options.sessionID)
	if !owner {
		layout, err := project.Discover(runtime.ProjectRoot())
		if err != nil {
			return err
		}
		client, err := api.NewOperatorClient(layout.RuntimeDir)
		if err != nil {
			return err
		}
		if c.offerControlCentreHomes(ctx, client) == homeHandshakeUnavailable {
			fmt.Fprintln(c.stderr, legacyHostHomeChoice)
			workspace.RecordActivity(legacyHostHomeChoice)
		}
		workspace.UseHostProviderHomes(client.OperatorProviderHomes, client.DecideProviderHomes)
		workspace.UseHostBoard(client.OperatorBoardLink, client.OperatorBoardFailure)
		workspace.WatchHostBoardLink(client.OperatorBoardLinkReused)
		defer client.HTTP().CloseIdleConnections()
		probe, cancel := context.WithTimeout(ctx, time.Second)
		version, _ := client.OperatorVersion(probe)
		cancel()
		if version.Version != api.OperatorBoardOnlyVersion {
			remote = client
		}
	}
	if owner {
		// Quotas and authentication follow the same runtime in both in-process
		// modes. Detached terminals get their observations from serve.
		workspace.SetPollingService(runtime.StartPollingService(ctx))
		workspace.UseLocalProviderHomes(homes)
	}
	workspace.SetTheme(options.theme, options.animation)
	workspace.SetWorkspaceNotice(c.workspaceNotice)
	if c.workspaceNotice != "" {
		workspace.RecordActivity(c.workspaceNotice)
	}
	// The terminal line about a repository Marshal just started is covered by
	// the TUI at once; its first Activity line says it again.
	if started := cmp.Or(options.startedRepository, c.startedRepository); started != "" {
		workspace.RecordActivity(started)
		workspace.OpenBoardAfterSetup()
	}
	if options.nativeCodex != nil {
		workspace.StartWithNativeCodex(options.nativeCodex)
	}
	if options.nativeClaude != nil {
		workspace.StartWithNativeClaude(options.nativeClaude)
	}
	if options.nativeOpenCode != nil {
		workspace.StartWithNativeOpenCode(options.nativeOpenCode)
	}
	if options.nativeAntigravity != nil {
		workspace.StartWithNativeAntigravity(options.nativeAntigravity)
	}

	// Control submits every mutation through this runtime. Without it the
	// Control screens render but every action refuses, which is the truthful
	// behaviour for a workspace that cannot reach a canonical authority.
	//
	// The opened runtime has already admitted this project and resolved its
	// canonical root. Re-running Git discovery here can fail transiently after
	// the runtime opened, leaving the workspace without any control authority.
	// The identity still comes from the binding on disk, never from a guess.
	if binding, found := projectid.LoadBinding(
		filepath.Join(runtime.ProjectRoot(), projectid.StateDirName)); found &&
		binding.ID == runtime.AdmittedProjectIdentity() {
		workspace.AttachRuntime(runtime, binding.ID)
	} else {
		// Without a binding the execution service cannot be addressed, so
		// Control refuses rather than acting on a guessed identity.
		workspace.AttachRuntime(nil, "")
	}

	if host != nil {
		workspace.AttachExecutionHost(host)
	} else if remote != nil {
		workspace.AttachExecutionClient(remote)
	}

	tmuxRoot := c.canonicalRoot(ctx)
	workspace.InitTmux(tmuxRoot)

	if owner {
		serveCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := serveWorkspaceBoard(serveCtx, runtime, workspace, homes); err != nil && serveCtx.Err() == nil {
				workspace.RecordActivity("Could not make the Web Board available to the marshal board command.")
			}
		}()
		defer func() {
			cancel()
			<-done
		}()
	}
	return workspace.Run(ctx, c.stdin, c.stdout)
}

func serveWorkspaceBoard(ctx context.Context, runtime *app.Runtime, workspace *tui.Workspace, homes *centreproc.HomeRestart) error {
	layout, err := project.Discover(runtime.ProjectRoot())
	if err != nil {
		return err
	}
	credential, err := workerlaunch.EnsureOperator(ctx)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	socket, err := workerlaunch.OperatorSocket(layout.RuntimeDir)
	if err != nil {
		return err
	}
	return api.NewBoardOperatorServer(runtime, credential).
		WithProviderHomes(layout.RuntimeDir, homes).
		WithBoardLinks(workspace.OperatorBoardLink, workspace.OperatorBoardLinkReused).
		WithBoardFailure(workspace.OperatorBoardFailure).
		Serve(ctx, socket)
}

type workspaceOptions struct {
	serveHost      bool
	executionHost  bool
	sessionID      string
	theme          tui.ThemeMode
	animation      bool
	nativeCodex    []string
	nativeClaude   []string
	nativeOpenCode []string
	// nativeAntigravity carries agy's arguments when MARSHAL was launched as
	// `marshal agy`.
	nativeAntigravity []string
	// startedRepository is the launcher's "Started a new Git repository …"
	// line, shown again as the first Activity line.
	startedRepository string
}

// startedRepositoryFlag carries the launcher's started-repository line to the
// in-tmux control centre. It is internal: a relaunch drops it.
const startedRepositoryFlag = "--marshal-internal-started-repository"

func parseWorkspaceArgs(args []string) workspaceOptions {
	options := workspaceOptions{
		sessionID: "default-session",
		theme:     tui.ThemeMode(settingscatalog.UserPreference("display-theme")),
		animation: settingscatalog.UserPreference("display-animation") != "off",
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--legacy-in-tui":
			options.serveHost = false
		case arg == "--serve-host":
			options.serveHost = true
		case arg == "--execution-host":
			options.executionHost = true
		case arg == "--claude":
			options.nativeClaude = append([]string{}, args[i+1:]...)
			return options
		case arg == "--codex":
			options.nativeCodex = append([]string{}, args[i+1:]...)
			return options
		case arg == "--opencode":
			options.nativeOpenCode = append([]string{}, args[i+1:]...)
			return options
		case arg == "--antigravity":
			options.nativeAntigravity = append([]string{}, args[i+1:]...)
			return options
		case strings.HasPrefix(arg, startedRepositoryFlag+"="):
			options.startedRepository = strings.TrimPrefix(arg, startedRepositoryFlag+"=")
		case arg == "--no-animation":
			options.animation = false
		case arg == "--no-color":
			options.theme = tui.ThemeNoColor
		case strings.HasPrefix(arg, "--theme="):
			options.theme = tui.ThemeMode(strings.TrimPrefix(arg, "--theme="))
		case arg == "--theme" && i+1 < len(args):
			options.theme = tui.ThemeMode(args[i+1])
			i++
		case !strings.HasPrefix(arg, "-") && options.sessionID == "default-session":
			options.sessionID = arg
		}
	}
	// A reduced-motion environment turns animation off, the way --no-animation
	// does; plain `marshal` relaunches with no args, so this is the only reach
	// the setting has from the normal launch.
	if v := os.Getenv("MARSHAL_REDUCED_MOTION"); v != "" && v != "0" {
		options.animation = false
	}
	return options
}

// relaunchExec replaces this process with argv; tests replace it.
var relaunchExec = syscall.Exec

// relaunchSession finishes a workspace that returned tui.SessionRelaunch:
// the workspace and its runtime have closed, so this process replaces itself
// with `marshal tui SESSION-ID` on the same terminal. Inside tmux the pane
// and its window stay as they were (the Marshal chat left the dock on exit
// and the new workspace docks it again); the new workspace binds every
// authority to the chosen session from its start.
// Any other result passes through.
func (c *command) relaunchSession(err error, tuiArgs []string) error {
	var r *tui.SessionRelaunch
	if !errors.As(err, &r) {
		return err
	}
	if c.stopTelemetry != nil {
		c.stopTelemetry()
	}
	exe, xerr := os.Executable()
	if xerr == nil {
		xerr = relaunchExec(exe, relaunchArgs(exe, tuiArgs, r.SessionID, tmux.IsInsideTmux()), os.Environ())
	}
	return fmt.Errorf("open session %s: %w; run `marshal tui %s`", r.SessionID, xerr, r.SessionID)
}

// relaunchArgs is the command line of the relaunched workspace: the display
// options of this one, none of its native-launch arguments (they belonged to
// the session left), and the session to open. Inside tmux the launcher has
// already reported this start, so the child flag keeps it from reporting a
// second one.
func relaunchArgs(exe string, tuiArgs []string, session string, insideTmux bool) []string {
	argv := []string{exe, "tui"}
	if insideTmux {
		argv = append(argv, telemetryChildFlag)
	}
	for i := 0; i < len(tuiArgs); i++ {
		a := tuiArgs[i]
		switch {
		case a == "--no-animation", a == "--no-color", strings.HasPrefix(a, "--theme="):
			argv = append(argv, a)
		case a == "--theme" && i+1 < len(tuiArgs):
			argv = append(argv, a, tuiArgs[i+1])
			i++
		case a == "--claude", a == "--codex", a == "--opencode", a == "--antigravity":
			i = len(tuiArgs)
		}
	}
	return append(argv, session)
}
