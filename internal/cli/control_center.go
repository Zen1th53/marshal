package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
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
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/sandbox"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// controlCenter validates the project before it finds or starts the project's
// background Marshal and opens the Board. Setup and doctor remain available for
// diagnostics.
func (c *command) controlCenter(ctx context.Context, args []string) error {
	return boardStartupError(c.startControlCenter(ctx, args), nestedSandboxDenied)
}

// The background Marshal's own words are in its log. Probe only on a failed
// startup and never run a provider or change worker confinement.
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
			strings.Contains(msg, "sandbox-exec") || strings.Contains(msg, "serve"))
	generic := errors.Is(err, errCoreFailure) || strings.Contains(msg, "serve exited before") ||
		strings.Contains(msg, "cannot start; run `marshal doctor`")
	if denied || (generic && nestedDenied()) {
		return fmt.Errorf("Board startup was denied. An outer sandbox can block Marshal's background process or prevent macOS from starting a nested sandbox. If running inside a worker, start Marshal from a regular terminal outside that sandbox. %w", err)
	}
	return err
}

func (c *command) startControlCenter(ctx context.Context, args []string) error {
	proceed, err := c.checkWorkspaceFolder(ctx)
	if err != nil || !proceed {
		return err
	}
	root, proceed, err := c.setUpProject(ctx)
	if err != nil || !proceed {
		return err
	}

	// The control centre may have needed setup consent. Start telemetry only
	// after that question has been resolved.
	ctx, stopTelemetry := c.startTelemetry(ctx, []string{"tui"})
	c.stopTelemetry = sync.OnceFunc(stopTelemetry)
	defer c.stopTelemetry()

	assessment, proceed, err := c.settleProjectIdentity(ctx, root)
	if err != nil || !proceed {
		return err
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
		return fmt.Errorf("MARSHAL project %q cannot start; run `marshal doctor` for details", root)
	}

	// A missing coding tool does not block the control center from opening,
	// but nothing can run until one is installed, so say it up front rather
	// than at the first failed run.
	if h, ok := assessment.Check("env.harness"); ok && h.Status == startup.StatusMissing && c.isInteractiveTerminal() {
		fmt.Fprint(c.stderr, wrapForTerminal(c.stderr, fmt.Sprintf("Warning: %s\n  %s\n  Run `marshal doctor` for details.\n", h.Impact, h.Remedy)))
	}

	// The work lives in the project's background Marshal. This terminal only
	// shows it, so closing the terminal stops nothing.
	if !directPTYTest {
		if proceed, err := c.joinProjectHost(ctx, root); err != nil || !proceed {
			return err
		}
		leaveEnclosingTmux()
	}
	return c.openBoardWindow(ctx, root, args)
}

// setUpProject returns the canonical root of a project that is set up. A Git
// project Marshal was never set up in is set up on opening, as `marshal init`
// would, once the owner has seen what it commits and where: the branch is
// theirs, and work they have not committed stays outside what workers see.
// Declining writes nothing.
func (c *command) setUpProject(ctx context.Context) (root string, proceed bool, err error) {
	layout, err := app.ValidateProject(ctx, c.root)
	if app.ProjectNotSetUp(err) {
		ok, consentErr := c.consentToSetup(ctx)
		if consentErr != nil || !ok {
			return "", false, consentErr
		}
		err = c.oneStartAtATime(ctx, c.canonicalRoot(ctx), func() error {
			// Another terminal may have set it up while this one asked.
			if layout, err = app.ValidateProject(ctx, c.root); !app.ProjectNotSetUp(err) {
				return err
			}
			_, committed, err := initializeProjectWithOptions(ctx, c.root, app.BootstrapOptions{DeferKnowledgeIndex: true})
			if err != nil {
				return err
			}
			// Printed here and repeated as the Board's first Activity line, as
			// a started repository's is.
			c.startedRepository = setUpProjectLine(committed)
			fmt.Fprintln(c.stderr, wrapForTerminal(c.stderr, c.startedRepository))
			return nil
		})
		if err != nil {
			return "", false, err
		}
		layout, err = app.ValidateProject(ctx, c.root)
	}
	if err != nil {
		// A repository Marshal cannot open yet (no first commit, say) still
		// gets a Board, with the reason as its notice.
		if c.isInteractiveTerminal() && !errors.Is(err, context.Canceled) {
			return "", false, c.showFolderBoard(ctx, err.Error())
		}
		return "", false, err
	}
	return layout.Root, true, nil
}

// oneStartAtATime runs change while no other terminal sets up, moves or starts
// this project's Marshal. It must not be held while the host is looked for.
func (c *command) oneStartAtATime(ctx context.Context, root string, change func() error) error {
	layout, err := project.Discover(root)
	if err != nil {
		return err
	}
	if err := statepath.CheckPath(layout.Root, layout.RuntimeDir); err != nil {
		return err
	}
	if err := os.MkdirAll(layout.RuntimeDir, 0o700); err != nil {
		return err
	}
	unlock, err := lockHostStart(ctx, layout)
	if err != nil {
		return err
	}
	defer unlock()
	return change()
}

// settleProjectIdentity assesses the project and asks the owner about one that
// was moved or came with a clone.
func (c *command) settleProjectIdentity(ctx context.Context, root string) (assessment startup.Assessment, proceed bool, err error) {
	assess := func() startup.Assessment {
		return startup.Assess(ctx, startup.NewSystemProber(), c.startupEnvironment())
	}
	assessment = assess()
	identity, ok := assessment.Check("project.identity")
	if !ok {
		return assessment, true, nil
	}
	switch identity.Reason {
	case startup.ReasonProjectIdentityBad:
		return assessment, false, fmt.Errorf("%s %s", identity.Summary, identity.Remedy)
	case startup.ReasonProjectMoved:
	default:
		return assessment, true, nil
	}
	if !c.isInteractiveTerminal() {
		return assessment, false, fmt.Errorf("%s %s", identity.Summary, identity.Remedy)
	}
	reader := bufio.NewReader(c.stdin)
	ask := func(question string, enter bool) bool {
		fmt.Fprint(c.stderr, question)
		line, readErr := reader.ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		if answer == "" {
			return enter && (readErr == nil || line != "")
		}
		return answer == "y" || answer == "yes"
	}
	aside := false
	if app.StateTrackedInGit(ctx, root) {
		// The state came with the repository, so it may not be yours:
		// adopting it would take over a foreign database of runs,
		// accepted architecture and plans.
		if !ask(fmt.Sprintf("This project's saved Marshal state is part of the repository itself (it is tracked in git), so it came with a clone and may not be yours. %s\nUse that state here anyway? [y/N] ", identity.Summary), false) {
			if !ask("Start fresh instead? The repository's state is kept aside under a backup name. [Y/n] ", true) {
				return assessment, false, nil
			}
			aside = true
		}
	} else if !ask(identity.Summary+" Use its existing work here? [Y/n] ", true) {
		return assessment, false, nil
	}
	err = c.oneStartAtATime(ctx, root, func() error {
		// Another terminal may have answered the same question first.
		if identity, _ := assess().Check("project.identity"); identity.Reason != startup.ReasonProjectMoved {
			return nil
		}
		if !aside {
			return c.adoptMovedProject(ctx, root, app.AdoptProject)
		}
		backup, err := app.SetStateAside(root)
		if err != nil {
			return err
		}
		fmt.Fprintf(c.stderr, "The repository's state was moved to %s.\n", backup)
		if _, _, err := initializeProjectWithOptions(ctx, c.root, app.BootstrapOptions{DeferKnowledgeIndex: true}); err != nil {
			return err
		}
		_, err = app.ValidateProject(ctx, c.root)
		return err
	})
	if err != nil {
		return assessment, false, err
	}
	return assess(), true, nil
}

// openBoardWindow shows the Board in this terminal until the owner leaves it.
func (c *command) openBoardWindow(ctx context.Context, root string, args []string) error {
	ctx, release := endWithTerminal(ctx)
	defer release()
	defer c.captureCrashes("tui", root)()
	// Nothing but the Board may write to this terminal while it is open.
	previous := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(previous)

	runtime, err := openWindowRuntime(ctx, root)
	if err != nil {
		if errors.Is(err, app.ErrProjectIdentity) {
			return err
		}
		return bugreport.Reportable(bugreport.KindStartFailed, "start.runtime_open", fmt.Errorf("open MARSHAL project %q: %w; run `marshal doctor` for details", root, err))
	}
	defer runtime.Close()
	err = c.runWorkspace(ctx, runtime, args)
	// Close before a session relaunch replaces this process.
	slow := time.AfterFunc(2*time.Second, func() {
		fmt.Fprintln(c.stderr, "Marshal is closing: it waits for a check or a copy of the project to end, at most half a minute.")
	})
	_ = runtime.Close()
	slow.Stop()
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// openWindowRuntime opens the project for a window. A window never takes the
// project over, even when the host ends between its answer and this moment.
func openWindowRuntime(ctx context.Context, root string) (*app.Runtime, error) {
	return app.OpenWithOptions(ctx, root, app.Options{
		DeferKnowledgeIndex: true,
		ClientOnly:          !directPTYTest || app.ProjectHeldElsewhere(root),
	})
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
// Marshal that still runs for the old location as the reason it cannot proceed
// (it holds the project's lifecycle lock, which moves with the folder).
func (c *command) adoptMovedProject(ctx context.Context, root string, adopt func(context.Context, string) error) error {
	done, said := make(chan struct{}), make(chan struct{})
	// Whoever writes next does not write into the middle of this line.
	defer func() { close(done); <-said }()
	go func() {
		defer close(said)
		select {
		case <-done:
		case <-ctx.Done():
		case <-time.After(adoptSlowAfter):
			fmt.Fprintln(c.stderr, "Moving this project's work here; still working...")
		}
	}()
	err := adopt(ctx, root)
	if errors.Is(err, app.ErrRuntimeOwned) {
		return fmt.Errorf("Marshal still runs for this project at its old location (the folder was moved while it ran). Close its windows there. When its work is done and nobody uses it, it ends by itself after about five minutes; then open this folder again")
	}
	return err
}
