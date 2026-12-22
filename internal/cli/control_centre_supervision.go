package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/tui"
)

// The Board's pane runs a shell to save Marshal's stderr and exit status.
// A live pane (or a live chat beside it) is insufficient evidence of a Board.
type controlCentreSession struct {
	server, id, instance string
	shell                int
}

type centreCommand func(context.Context, ...string) ([]byte, error)

const centrePoll = time.Second

var centreStatus = inspectControlCentre

func inspectControlCentre(ctx context.Context, run centreCommand, name string) (controlCentreSession, error) {
	const format = "#{pid} #{session_id} #{@marshal_owned} #{pane_dead} #{pane_pid} #{window_name} #{m:*--marshal-internal-telemetry-child*,#{pane_start_command}} #{@marshal_instance}"
	out, err := run(ctx, "list-panes", "-s", "-t", tmux.ExactSession(name), "-F", format)
	if err != nil {
		return controlCentreSession{}, err
	}
	var centre controlCentreSession
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 7 || fields[2] != "1" {
			continue
		}
		centre.server, centre.id = fields[0], fields[1]
		if len(fields) == 8 {
			centre.instance = fields[7]
		}
		// The Board launcher has the internal child flag. Other panes
		// can stay alive or become selected after the Board has died.
		if fields[3] == "0" && fields[5] == statepath.Name && fields[6] == "1" {
			centre.shell, _ = strconv.Atoi(fields[4])
		}
	}
	return centre, nil
}

var centreChildAlive = liveControlCentreChild

func liveControlCentreChild(ctx context.Context, shell int) (bool, error) {
	pid, err := controlCentreChildPID(ctx, shell)
	return pid > 0, err
}

// controlCentreChildPID is the PID of the live control centre process under
// the pane shell, or 0 when there is none.
func controlCentreChildPID(ctx context.Context, shell int) (int, error) {
	if shell <= 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-xww", "-o", "pid=,ppid=,stat=,command=").Output()
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 6 && fields[1] == strconv.Itoa(shell) && !strings.HasPrefix(fields[2], "Z") &&
			controlCentreArgv(fields[3:]) {
			pid, _ := strconv.Atoi(fields[0])
			return pid, nil
		}
	}
	return 0, nil
}

// Seams for the stop-and-wait below; replaced in tests.
var (
	centreChildPID = controlCentreChildPID
	// centrePIDRunning reports whether pid is still a live (not zombie) process.
	centrePIDRunning = func(pid int) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/bin/ps", "-p", strconv.Itoa(pid), "-o", "stat=").Output()
		if err != nil {
			// ps also fails for a PID that does not exist; only ESRCH proves it is gone.
			return syscall.Kill(pid, 0) != syscall.ESRCH
		}
		stat := strings.TrimSpace(string(out))
		return stat != "" && !strings.HasPrefix(stat, "Z")
	}
	centreSignal = syscall.Kill
)

const (
	// centreStopWait is how long the old control centre gets to end after its
	// pane is closed; its own orderly shutdown is bounded at 15 seconds.
	centreStopWait = 20 * time.Second
	// centreTermWait is the extra time after SIGTERM before giving up.
	centreTermWait = 10 * time.Second
)

func waitCentrePIDGone(ctx context.Context, pid int, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for centrePIDRunning(pid) {
		if time.Now().After(deadline) || ctx.Err() != nil {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true
}

// stopControlCentre stops the running control centre the way "stop
// everything" does (its pane is closed, so it shuts down in order), then waits
// until that process has really exited. If it does not, it is asked to end
// with SIGTERM. An error says plainly that it is still running.
func (s controlCentreSession) stopAndWait(ctx context.Context, run centreCommand, name string) error {
	pid, err := centreChildPID(ctx, s.shell)
	if err != nil || pid <= 0 {
		return fmt.Errorf("Could not stop the old control centre: its process could not be identified. It is still running; nothing was restarted.")
	}
	killErr := s.kill(ctx, run)
	if !waitCentrePIDGone(ctx, pid, centreStopWait) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = centreSignal(pid, syscall.SIGTERM)
		if !waitCentrePIDGone(ctx, pid, centreTermWait) {
			return fmt.Errorf("Could not stop the old control centre (process %d is still running). Stop it, then run marshal again; nothing was restarted.", pid)
		}
	}
	// The session must be gone too, or a new start would attach to it.
	if tmux.HasSession(ctx, name) {
		if current, _ := centreStatus(ctx, run, name); s.same(current) {
			_, _ = run(ctx, "kill-session", "-t", s.id)
		}
		if tmux.HasSession(ctx, name) {
			if killErr == nil {
				killErr = fmt.Errorf("its tmux session remains")
			}
			return fmt.Errorf("Could not stop the old control centre: %w. Nothing was restarted.", killErr)
		}
	}
	return nil
}

func controlCentreArgv(argv []string) bool {
	// ps prints argv without quoting a path that contains spaces. A pane
	// shell's script/argv also mentions the flag, so exclude the shell.
	if len(argv) < 3 || argv[0] == "/bin/sh" {
		return false
	}
	for i := 1; i+1 < len(argv); i++ {
		if argv[i] == "tui" && argv[i+1] == telemetryChildFlag {
			return true
		}
	}
	return false
}

func (s controlCentreSession) same(other controlCentreSession) bool {
	return s.id != "" && s.id == other.id && s.server == other.server && s.instance == other.instance
}

func (s controlCentreSession) kill(ctx context.Context, run centreCommand) error {
	// Evaluate on the server before mutating it. A replacement server can
	// allocate the same numeric session ID.
	condition := fmt.Sprintf("#{&&:#{==:#{pid},%s},#{==:#{@marshal_instance},%s}}", s.server, s.instance)
	_, err := run(ctx, "if-shell", "-F", "-t", s.id, condition, "kill-session -t "+s.id)
	return err
}

func (c *command) superviseControlCentre(ctx context.Context, root, name, exe string, env, argv []string) error {
	runtime := statepath.Path(root, "runtime")
	if err := os.MkdirAll(runtime, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(statepath.Path(root, "runtime", "control-centre-start.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EAGAIN {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	run := centreCommand(tmux.RunCommand)
	var centre controlCentreSession
	if tmux.HasSession(ctx, name) {
		var err error
		centre, err = centreStatus(ctx, run, name)
		if err != nil {
			return fmt.Errorf("inspect Marshal session: %w", err)
		}
		if centre.id == "" {
			return fmt.Errorf("cannot verify this is Marshal's session")
		}
		alive, err := centreChildAlive(ctx, centre.shell)
		if err != nil {
			return fmt.Errorf("check Marshal process: %w", err)
		}
		restart, outdated := false, false
		if alive {
			outdated = controlCentreOutdated(root, exe)
			switch c.offerRunningControlCentreHomes(ctx, root, centre.instance != "") {
			case homeHandshakeUnavailable:
				restart = c.confirmRestartForUnknownHomes()
			default:
				restart = outdated && c.isInteractiveTerminal() && c.confirmRestartUpdated()
			}
		}
		if restart {
			// Stop the old version as "stop everything" does and wait until
			// it has exited; the new one must never attach to it.
			if err := centre.stopAndWait(ctx, run, name); err != nil {
				return err
			}
			centre = controlCentreSession{}
		} else if !alive {
			if err := centre.kill(ctx, run); err != nil {
				// A normal pane exit may already have removed the session.
				if tmux.HasSession(ctx, name) {
					return err
				}
			}
			centre = controlCentreSession{}
		} else if outdated {
			fmt.Fprintln(c.stderr, controlCentreOutdatedNotice)
		}
	} else if socket := olderControlCentreFind(ctx, name, olderControlCentreSockets()); socket != "" {
		return c.attachOrReplaceOlderCentre(ctx, root, name, socket, lock, func() error {
			// The selected older server is gone; resume startup with the
			// same project lock.
			return c.startControlCentre(ctx, root, name, exe, env, argv, lock)
		})
	}
	if centre.id == "" {
		return c.startControlCentre(ctx, root, name, exe, env, argv, lock)
	}
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return c.attachControlCentre(ctx, root, name, run, centre, tmux.AttachSessionContext)
}

func (c *command) startControlCentre(ctx context.Context, root, name, exe string, env, argv []string, lock *os.File) error {
	run := centreCommand(tmux.RunCommand)
	if err := reapCentreInstance(ctx, root, c.stderr); err != nil {
		return fmt.Errorf("clean up the earlier Marshal instance: %w", err)
	}
	id, err := newCentreInstance(root)
	if err != nil {
		return err
	}
	env = append(env, centreInstanceEnv+"="+id)
	cmd, err := c.prepareTUIChild(ctx, root, argv)
	if err != nil {
		return err
	}
	if err := tmux.NewOperatorSession(ctx, name, root, statepath.Name, env, cmd); err != nil {
		if result, found := tuiChildInstanceResult(root, id, nil); found {
			return c.controlCentreExit(root, id, result, true)
		}
		return fmt.Errorf("start tmux session: %w", err)
	}
	attached := false
	defer func() {
		if !attached {
			c.stopCentreOnTerminalSignal(ctx, run, name, controlCentreSession{instance: id})
		}
	}()
	if _, err := run(ctx, "set-option", "-q", "-t", tmux.ExactSession(name)+":", "@marshal_instance", id); err != nil {
		if result, found := tuiChildInstanceResult(root, id, nil); found {
			return c.controlCentreExit(root, id, result, true)
		}
		return err
	}
	recordControlCentreBinary(root, exe)
	// new-session returns before the shell has exec'd its child. Wait
	// briefly for that handshake or for its exit status.
	deadline := time.Now().Add(2 * time.Second)
	var centre controlCentreSession
	for {
		centre, err = centreStatus(ctx, run, name)
		if err == nil && centre.id != "" {
			if alive, _ := centreChildAlive(ctx, centre.shell); alive {
				break
			}
		}
		if result, found := tuiChildInstanceResult(root, id, nil); found {
			centre.cleanUp(ctx, run, name)
			return c.controlCentreExit(root, id, result, true)
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			centre.cleanUp(ctx, run, name)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return c.controlCentreExit(root, id, nil, false)
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	attached = true
	return c.attachControlCentre(ctx, root, name, run, centre, tmux.AttachSessionContext)
}

func (c *command) stopCentreOnTerminalSignal(ctx context.Context, run centreCommand, name string, centre controlCentreSession) {
	if !errors.Is(context.Cause(ctx), errTerminalShutdown) || centre.instance == "" {
		return
	}
	check, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	current, err := centreStatus(check, run, name)
	if err != nil || current.instance != centre.instance || (centre.id != "" && !centre.same(current)) {
		return
	}
	// The pane shell leads the private group containing the actual TUI.
	// Leave the pane open while the TUI stops its chat and the shell writes status.
	if err := processgroup.StopGroup(current.shell, 3*time.Second); err != nil {
		fmt.Fprintln(c.stderr, "Stop Marshal terminal:", err)
	}
}

func (c *command) attachControlCentre(ctx context.Context, root, name string, run centreCommand, centre controlCentreSession,
	attach func(context.Context, string, io.Reader, io.Writer, io.Writer) error) error {
	defer c.stopCentreOnTerminalSignal(ctx, run, name, centre)
	if _, err := run(ctx, "select-window", "-t", tmux.SessionWindow(centre.id, statepath.Name)); err != nil {
		if alive, _ := centreChildAlive(ctx, centre.shell); alive {
			return err
		}
		centre.cleanUp(ctx, run, name)
		result, found := tuiChildInstanceResult(root, centre.instance, nil)
		return c.controlCentreExit(root, centre.instance, result, found)
	}
	attachCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan bool, 1)
	go func() {
		// Resolve the pane shell's child once. Signal zero only defers the
		// expensive identity check. Always recheck before cleanup, and
		// periodically even for an apparently live PID (reuse or zombie).
		pid, _ := controlCentreChildPID(attachCtx, centre.shell)
		checked := time.Now()
		ticker := time.NewTicker(centrePoll)
		defer ticker.Stop()
		for {
			select {
			case <-attachCtx.Done():
				done <- false
				return
			case <-ticker.C:
				if pid > 0 && time.Since(checked) < time.Minute && syscall.Kill(pid, 0) == nil {
					continue
				}
				alive, err := centreChildAlive(attachCtx, centre.shell)
				if alive {
					pid, _ = controlCentreChildPID(attachCtx, centre.shell)
					checked = time.Now()
				}
				if err != nil || alive {
					continue
				}
				centre.cleanUp(ctx, run, name)
				done <- true
				// Let tmux restore the screen during its usual detach.
				select {
				case <-attachCtx.Done():
				case <-time.After(500 * time.Millisecond):
					cancel()
				}
				return
			}
		}
	}()

	var terminal *term.State
	input, ok := c.stdin.(*os.File)
	if ok {
		terminal, _ = term.GetState(int(input.Fd()))
	}
	// tmux draws on the tty from stdin and sends its final status to stdout.
	// Marshal reports the control centre's exit using the recorded child status.
	var attachOutput bytes.Buffer
	err := attach(attachCtx, centre.id, c.stdin, &attachOutput, c.stderr)
	cancel()
	died := <-done
	if terminal != nil {
		_ = term.Restore(int(input.Fd()), terminal)
	}
	// tmux's own "[exited]" and "[detached (from session …)]" lines are
	// dropped: Marshal's closing line below says what really happened.
	if text := tmuxClientNoteFree(attachOutput.String()); text != "" {
		_, _ = io.WriteString(c.stdout, text)
	}
	// Attach can return first when the last pane exits. A quit ends the
	// child a moment after the client leaves, so give it that moment before
	// calling this a detach.
	if !died && ctx.Err() == nil {
		for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
			if alive, checkErr := centreChildAlive(ctx, centre.shell); checkErr != nil || !alive {
				break
			}
			if _, found := tuiChildInstanceResult(root, centre.instance, nil); found {
				break
			}
		}
		alive, checkErr := centreChildAlive(ctx, centre.shell)
		if _, found := tuiChildInstanceResult(root, centre.instance, nil); found {
			alive = false
		}
		died = checkErr == nil && !alive
		if !died && err == nil && alive {
			exe, _ := os.Executable()
			fmt.Fprintln(c.stdout, stillRunningNotice(returnCommand(os.Args[0], exe, exec.LookPath)))
		}
	}
	if died {
		centre.cleanUp(ctx, run, name)
		result, found := tuiChildInstanceResult(root, centre.instance, nil)
		return c.controlCentreExit(root, centre.instance, result, found)
	}
	return err
}

// tmuxClientNoteFree removes the lines tmux prints when a client leaves:
// "[exited]" and "[detached (from session …)]".
func tmuxClientNoteFree(out string) string {
	var kept []string
	for _, line := range strings.SplitAfter(out, "\n") {
		t := strings.TrimSpace(line)
		if t == "[exited]" || (strings.HasPrefix(t, "[detached") && strings.HasSuffix(t, "]")) {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "")
}

func (s controlCentreSession) cleanUp(ctx context.Context, run centreCommand, name string) {
	if s.id == "" {
		return
	}
	check, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer stop()
	// The pane shell normally saves status immediately after wait.
	time.Sleep(100 * time.Millisecond)
	current, _ := centreStatus(check, run, name)
	if s.same(current) {
		_ = s.kill(check, run)
	}
}

func (c *command) controlCentreExit(root, instance string, result error, recorded bool) error {
	tui.RemoveEndedCodexRules(root)
	if failure, ok := bugreport.AsReportable(result); ok {
		failure.Err = fmt.Errorf("Marshal stopped unexpectedly (status %d). Your work is kept. Run marshal here to start again.", failure.ExitCode)
		c.supervisedCrash = true
		return failure
	}
	if result != nil {
		return result
	}
	if recorded && app.ProjectHeldElsewhere(root) {
		// Only this window ended. Another process still holds the project: the
		// Marshal host with its work.
		fmt.Fprintln(c.stderr, tui.LeftHostNote)
		return nil
	}
	if recorded {
		fmt.Fprintln(c.stderr, "Marshal stopped; nothing is left running. Your work is kept. Run marshal here to start again.")
		return nil
	}
	c.supervisedCrash = true
	failure := reportableTUIChild(1, nil, fmt.Errorf("Marshal stopped unexpectedly. Your work is kept. Run marshal here to start again."))
	failure.ProjectRoot = root
	failure.TUIInstance = instance
	failure.At = time.Now()
	failure.AutoReportBlocked = c.crashReportOptOut()
	return failure
}
