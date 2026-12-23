package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
	"github.com/google/uuid"
)

// The owner's terminal is lent to another program for a while, above all to a
// provider's own sign-in program. Meanwhile Marshal reads no key and draws
// nothing, and its work goes on. What the program shows and what is typed into
// it are neither read nor kept.

// terminalLoan makes the reader of keys stand aside while the terminal is lent:
// two readers would each get a part of what is typed.
type terminalLoan struct {
	mu      sync.Mutex
	back    chan struct{} // closed when the terminal is back; nil when not lent
	cancel  context.CancelFunc
	stopped chan struct{} // closed when the read under way has ended
}

// read waits until the terminal is here and starts one read. turn ends when the
// terminal is lent; release must be called when the read is over.
func (l *terminalLoan) read(ctx context.Context) (turn context.Context, release func(), err error) {
	for {
		l.mu.Lock()
		back := l.back
		if back == nil {
			turn, cancel := context.WithCancel(ctx)
			stopped := make(chan struct{})
			l.cancel, l.stopped = cancel, stopped
			l.mu.Unlock()
			return turn, func() {
				l.mu.Lock()
				l.cancel, l.stopped = nil, nil
				l.mu.Unlock()
				cancel()
				close(stopped)
			}, nil
		}
		l.mu.Unlock()
		select {
		case <-back:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
}

// lend returns when nobody reads the terminal any more, or false when it is
// lent already.
func (l *terminalLoan) lend() (giveBack func(), ok bool) {
	l.mu.Lock()
	if l.back != nil {
		l.mu.Unlock()
		return nil, false
	}
	back := make(chan struct{})
	l.back = back
	cancel, stopped := l.cancel, l.stopped
	l.mu.Unlock()
	if cancel != nil {
		cancel()
		<-stopped
	}
	return sync.OnceFunc(func() {
		l.mu.Lock()
		l.back = nil
		l.mu.Unlock()
		close(back)
	}), true
}

// mute drops everything Marshal writes until the returned function is called.
func (w *terminalWriter) mute() func() {
	w.mu.Lock()
	w.lent = true
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		w.lent = false
		w.mu.Unlock()
	}
}

var (
	errTerminalNeeded = errors.New("this needs an interactive terminal")
	errTerminalLent   = errors.New("another program already has this terminal")
)

// terminalUndo switches off what a program that was killed may have left on.
const terminalUndo = "\x1b[?1006l\x1b[?1003l\x1b[?1002l\x1b[?1000l\x1b[?2004l\x1b[?1049l\x1b[0m\x1b[?25h"

// programStopGrace is how long the program has to end when Marshal ends.
const programStopGrace = 2 * time.Second

// RunTerminalProgram runs argv with the terminal itself as its input and output
// and waits for it. The terminal must be in its ordinary mode. finished is
// false when the program was killed or stopped; err says why it did not start or
// that it ended with an error.
//
// The program is the terminal's foreground group of its own, so Ctrl+C in it
// ends the program and not Marshal, whose main program ends on that signal.
func RunTerminalProgram(ctx context.Context, argv, env []string, dir string) (finished bool, err error) {
	if len(argv) == 0 {
		return false, model.ErrInvalid
	}
	tty := int(os.Stdin.Fd())
	own, err := unix.IoctlGetInt(tty, unix.TIOCGPGRP)
	if err != nil || own != unix.Getpgrp() {
		return false, errTerminalNeeded
	}
	state, err := term.GetState(tty)
	if err != nil {
		return false, errTerminalNeeded
	}
	binary, err := project.FindBinary(argv[0])
	if err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	cmd := exec.Command(binary, argv[1:]...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Foreground: true, Ctty: tty}

	defer func() {
		inForeground(tty, own)
		_ = term.Restore(tty, state)
		if !finished {
			_, _ = io.WriteString(os.Stdout, terminalUndo)
		}
	}()
	// The new program takes the terminal from the background, which would stop
	// it if it did not start with this signal ignored.
	signal.Ignore(syscall.SIGTTOU)
	cleanup, err := workerlaunch.Start(cmd)
	signal.Reset(syscall.SIGTTOU)
	if err != nil {
		return false, err
	}
	defer cleanup()

	pid := cmd.Process.Pid
	ended := make(chan syscall.WaitStatus, 1)
	go func() {
		var status syscall.WaitStatus
		for {
			_, err := syscall.Wait4(pid, &status, syscall.WUNTRACED, nil)
			switch {
			case err == syscall.EINTR:
			case err == nil && status.Stopped():
				// There is no shell to bring a suspended program back.
				inForeground(tty, pid)
				time.Sleep(50 * time.Millisecond)
				_ = syscall.Kill(-pid, syscall.SIGCONT)
			default:
				_ = cmd.Process.Release()
				ended <- status
				return
			}
		}
	}()
	defer resumeStopped(tty, pid)()
	var status syscall.WaitStatus
	select {
	case status = <-ended:
	case <-ctx.Done():
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		select {
		case <-ended:
		case <-time.After(programStopGrace):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			<-ended
		}
		return false, ctx.Err()
	}
	if status.Signaled() {
		return false, fmt.Errorf("%s was stopped", argv[0])
	}
	if code := status.ExitStatus(); code != 0 {
		return true, fmt.Errorf("%s ended with exit code %d", argv[0], code)
	}
	return true, nil
}

// inForeground gives the terminal to a process group, also from the background.
func inForeground(tty, group int) {
	signal.Ignore(syscall.SIGTTOU)
	_ = unix.IoctlSetPointerInt(tty, unix.TIOCSPGRP, group)
	signal.Reset(syscall.SIGTTOU)
}

// runInThisTerminal leaves the Board, runs argv in its place and comes back.
// intro is one line above the program. It waits, so it must not be called on
// the screen's own loop.
func (w *Workspace) runInThisTerminal(ctx context.Context, argv, env []string, dir, intro string) (finished bool, err error) {
	if w.uiEvents == nil || w.terminal == nil || !w.terminal.IsTerminal() {
		return false, errTerminalNeeded
	}
	screen, ok := w.terminal.out.(*terminalWriter)
	if !ok {
		return false, errTerminalNeeded
	}
	// The screen may close while this waits: whichever side comes first
	// decides whether it is left.
	var mu sync.Mutex
	abandoned := false
	var resume, giveBack, unmute func()
	left := make(chan error, 1)
	leave := func() {
		mu.Lock()
		defer mu.Unlock()
		if abandoned {
			return
		}
		back, ok := w.terminal.loan.lend()
		if !ok {
			left <- errTerminalLent
			return
		}
		giveBack = back
		resume = w.SuspendTerminal()
		unmute = screen.mute()
		left <- nil
	}
	if !w.postUI(ctx, leave) {
		return false, ctx.Err()
	}
	select {
	case err = <-left:
	case <-ctx.Done():
		mu.Lock()
		abandoned = true
		mu.Unlock()
		select {
		case err = <-left:
		default:
			return false, ctx.Err()
		}
	}
	if err != nil {
		return false, err
	}
	defer func() {
		// Back on the loop, which owns the screen. If it has ended, only the
		// terminal is given back.
		done := make(chan struct{})
		if w.postUI(w.workers.context(), func() { defer close(done); defer giveBack(); unmute(); resume() }) {
			select {
			case <-done:
			case <-w.workers.context().Done():
			}
		}
		unmute()
		giveBack()
	}()
	// The terminal does not listen for these while it is lent. The program ends
	// first, and then the workspace in its ordinary way.
	ending := make(chan os.Signal, 1)
	signal.Notify(ending, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(ending)
	run, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		select {
		case <-ending:
			w.terminal.endNow()
			stop()
		case <-run.Done():
		}
	}()
	if intro != "" {
		fmt.Fprintf(os.Stdout, "\r\nMARSHAL · %s\r\n\r\n", intro)
	}
	return RunTerminalProgram(run, argv, env, dir)
}

// signInClients names this window to the host.
var signInClients sync.Map // *Workspace to control.Ref

func (w *Workspace) signInClient() control.Ref {
	id, _ := signInClients.LoadOrStore(w, control.Ref(uuid.NewString()))
	return id.(control.Ref)
}

// signInHere runs the provider's own sign-in program in this terminal and then
// looks again whether the provider is signed in. Nothing is sent again by
// itself. The returned words are for the owner. It waits for the program, so it
// must not be called on the screen's own loop.
func (w *Workspace) signInHere(ctx context.Context, provider string) (string, error) {
	answer, err := w.signInProgramHere(ctx, providerspec.Canonical(provider))
	if err = inItsOwnWords(ctx, err); err != nil && ctx.Err() == nil {
		err = plainSentence(err.Error(), errors.Join(err, errOnlyHere))
	}
	return answer, err
}

// errOnlyHere marks a failure that concerns only the terminal it happened in,
// such as a sign-in refused because another terminal has it open.
var errOnlyHere = errors.New("it concerns this terminal only")

// inItsOwnWords marks an error whose text was written for the owner, so that it
// is shown and not only logged.
func inItsOwnWords(ctx context.Context, err error) error {
	if err == nil || ctx.Err() != nil {
		return err
	}
	if _, already := err.(*plainSentenceError); already {
		return err
	}
	text := err.Error()
	for _, kind := range []error{model.ErrConflict, model.ErrUnavailable, model.ErrNotFound, model.ErrInvalid} {
		text = strings.TrimPrefix(text, kind.Error()+": ")
	}
	return plainSentence(text, err)
}

func (w *Workspace) signInProgramHere(ctx context.Context, provider string) (string, error) {
	env, err := w.signInEnv(ctx, provider)
	if err != nil {
		return "", err
	}
	argv := app.SignInProgram(provider)
	if len(argv) == 0 {
		return "", fmt.Errorf("Marshal knows no sign-in program for %s; %s", provider, signInHint(provider))
	}
	if _, err := project.FindBinary(argv[0]); err != nil {
		return "", err
	}
	hosted := w.journalClient() != nil
	client, handover := w.signInClient(), control.Ref("")
	var named *control.SignInHandover
	if hosted {
		reply, err := w.conversationOperation(ctx, "", uuid.NewString(), control.BeginSignIn{Client: client, Provider: control.Ref(provider)})
		if err != nil {
			return "", err
		}
		if reply.SignIn == nil {
			return "", errors.New("Marshal's host did not name the sign-in program")
		}
		named, handover = reply.SignIn, reply.SignIn.ID
	}
	endOnHost := func(ran bool) {
		// Also when the window closes now: the host must not keep waiting.
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if _, err := w.conversationOperation(end, "", uuid.NewString(), control.EndSignIn{Client: client, Handover: handover, Finished: ran}); err != nil {
			w.RecordActivity("Marshal's host could not check " + provider + "'s sign-in now; it is checked when " + provider + " is used next.")
		}
	}
	if hosted && !sameProgram(argv, *named) {
		endOnHost(false)
		return "", fmt.Errorf("Marshal's host is another version and names another sign-in program; %s", signInHint(provider))
	}
	w.RecordActivity("Opened " + provider + "'s own sign-in in this terminal.")
	finished, runErr := w.runInThisTerminal(ctx, argv, env, w.providerRoot(), signInIntro(provider, argv))
	if finished && len(argv) == 1 {
		// A program that also does other things: how it ended says nothing.
		runErr = nil
	}
	ran := finished && runErr == nil
	if hosted {
		endOnHost(ran)
	} else if ran {
		w.runtime.SignInRan(provider)
	} else {
		w.runtime.RecheckProviderSignIn(provider)
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if errors.Is(runErr, errTerminalNeeded) || errors.Is(runErr, errTerminalLent) {
		return "", runErr
	}
	return w.signInChecked(ctx, provider, env, ran, runErr)
}

// sameProgram accepts only the program of this Marshal's own table: a host of
// another version does not decide what runs in the owner's terminal.
func sameProgram(argv []string, h control.SignInHandover) bool {
	return slices.EqualFunc(argv, append([]control.Ref{h.Program}, h.Arguments...), func(a string, b control.Ref) bool { return a == string(b) })
}

// signInIntro tells what is on the screen and how it ends.
func signInIntro(provider string, argv []string) string {
	line := provider + "'s own program: " + strings.Join(argv, " ") + " · the Board comes back when it ends · Ctrl+C leaves it"
	if len(argv) == 1 {
		line = provider + "'s own program: sign in there, then leave it to come back to the Board"
	}
	return line
}

// signInDesktop is what a sign-in program needs beside a worker's environment to
// open the provider's page in the owner's browser, or to know that it cannot.
var signInDesktop = []string{
	"BROWSER", "DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS",
	"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY", "WSL_DISTRO_NAME", "WSL_INTEROP",
}

// SignInEnvironment is the environment of a provider's sign-in program.
func SignInEnvironment() []string {
	env := workerenv.Host(os.Environ())
	if !workerenv.HostFiltered {
		return env
	}
	for _, key := range signInDesktop {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// signInEnv is the environment of the sign-in program. It must use the same
// provider folders as the Marshal that works with the account.
func (w *Workspace) signInEnv(ctx context.Context, provider string) ([]string, error) {
	if w.attachedWindow() {
		for _, change := range w.providerHomeState().Changes {
			if change.Name != "CODEX_HOME" {
				return nil, fmt.Errorf("this terminal uses another %s than the running Marshal, so the sign-in would be for another account; sign in from the terminal that started it", change.Name)
			}
		}
	}
	env := SignInEnvironment()
	if provider != "codex" {
		return env, nil
	}
	home, err := w.plannerCodexHome(ctx, provider, w.providerRoot())
	if err != nil {
		return nil, fmt.Errorf("Marshal's host did not say which Codex account it uses: %w", err)
	}
	return plannerCodexEnv(env, home), nil
}

// signInChecked looks again and says what is known. The program's end alone is
// no proof of a sign-in.
func (w *Workspace) signInChecked(ctx context.Context, provider string, env []string, ran bool, runErr error) (string, error) {
	ClearAuthPreflightObservations()
	checkErr := error(nil)
	if ran || provider == "codex" {
		checkErr = w.preflightProviderAuth(ctx, provider, "", env)
	}
	w.v2m.mu.Lock()
	w.v2m.at = time.Time{}
	w.v2m.mu.Unlock()
	w.requestRepaint()
	if checkErr != nil {
		return "", checkErr
	}
	return signInResult(provider, runErr)
}

// signInResult says what the last look at provider's sign-in found.
func signInResult(provider string, runErr error) (string, error) {
	seen, _ := GetAuthPreflightObservation(provider, 0)
	switch {
	case seen.Status == "SIGNED_IN":
		return provider + " is signed in.", nil
	case runErr != nil:
		return "", fmt.Errorf("%s's sign-in did not finish: %w", provider, runErr)
	}
	return provider + "'s sign-in program ended. Marshal cannot ask " + provider + " whether it is signed in now; it shows when " + provider + " is used next. A message that was refused is not sent again by itself.", nil
}

// CheckSignIn looks whether provider is signed in, after its sign-in program
// ran outside the Board with runErr as its end.
func CheckSignIn(ctx context.Context, provider string, env []string, runErr error) (string, error) {
	ClearAuthPreflightObservations()
	if err := defaultAuthPreflight(ctx, provider, "", env); err != nil {
		return "", err
	}
	return signInResult(provider, runErr)
}
