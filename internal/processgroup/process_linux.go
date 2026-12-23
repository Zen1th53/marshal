//go:build linux

// Package processgroup owns the lifetime of a worker's descendant processes.
package processgroup

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const supervisorArg = "__marshal_process_group"

// stopGrace bounds how long the supervisor waits for its child group to exit
// gracefully after forwarding SIGTERM before it escalates to SIGKILL. It must
// stay well below any caller's grace period so a supervisor that is still
// reaping descendants is not force-killed first.
const stopGrace = 20 * time.Millisecond

func init() {
	if len(os.Args) > 2 && os.Args[1] == supervisorArg {
		os.Exit(supervise(os.Args[2:]))
	}
}

// Wrap inserts a private subreaper outside the worker/sandbox. Unlike killing
// a group alone, this also owns descendants that call setsid or double-fork.
func Wrap(cmd *exec.Cmd) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cmd.Args = append([]string{executable, supervisorArg, cmd.Path}, cmd.Args[1:]...)
	cmd.Path = executable
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = time.Second
	if cmd.Cancel != nil {
		cmd.Cancel = func() error { return Stop(cmd) }
	}
	return nil
}

// Stop asks the supervisor to terminate its child group and reap descendants
// before exiting. The supervisor forwards SIGTERM and then SIGKILL to its
// group (see supervise).
func Stop(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Signal(syscall.SIGTERM)
}

// Kill force-terminates the supervisor and its process group. It is the
// last-resort escalation after Stop and a grace period: a hung supervisor
// must not block the caller's Wait forever.
func Kill(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	return cmd.Process.Kill()
}

// workerGrace is the stopGrace of a worker started through WrapOwned.
const workerGrace = stopGrace

func supervise(argv []string) int { return superviseUntil(argv, nil, stopGrace) }

// superviseOwned is the same subreaper, which also ends when its owner does.
func superviseOwned(argv []string, lost <-chan struct{}, grace time.Duration) int {
	return superviseUntil(argv, lost, grace)
}

func superviseUntil(argv []string, lost <-chan struct{}, grace time.Duration) int {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 125
	}
	// Room for more than one: a resize must not push out a termination.
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGWINCH)
	if lost != nil {
		// Dying of either of these would leave the worker's tools behind.
		signal.Notify(signals, syscall.SIGHUP, syscall.SIGQUIT)
	}
	defer signal.Stop(signals)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	// An interactive child must remain in the controlling terminal's foreground
	// group. A separate group would suspend provider input with SIGTTIN.
	foreground, terminalErr := unix.IoctlGetInt(int(os.Stdin.Fd()), unix.TIOCGPGRP)
	interactive := terminalErr == nil && foreground == syscall.Getpgrp()
	if interactive {
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	}
	select {
	case <-lost:
		return 125
	default:
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 125
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
wait:
	for {
		select {
		case <-done:
			break wait
		case <-lost:
		case sig := <-signals:
			if sig == syscall.SIGWINCH {
				if !interactive {
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGWINCH)
				}
				continue
			}
		}
		// Forward termination to the child group: SIGTERM first so a
		// well-behaved provider can exit cleanly, then SIGKILL after a
		// short grace so a stuck provider cannot keep the supervisor (and
		// the caller's Wait) alive. An interactive child shares the
		// foreground group, so signal its leader directly.
		if interactive {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		} else {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		select {
		case <-done:
		case <-time.After(grace):
			if interactive {
				_ = cmd.Process.Kill()
			} else {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				_ = cmd.Process.Kill()
			}
			<-done
		}
		break wait
	}
	// The leader is reaped. Any surviving children, including escaped groups,
	// are now ours. Killing each adopted child makes its children ours in turn.
	for {
		if err := killChildren(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 125
		}
		var status syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &status, syscall.WNOHANG, nil)
		if err == syscall.ECHILD {
			break
		}
		if err != nil && err != syscall.EINTR {
			fmt.Fprintln(os.Stderr, err)
			return 125
		}
		if pid == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	code := cmd.ProcessState.ExitCode()
	if code < 0 {
		if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal())
		}
		return 125
	}
	return code
}

func killChildren() error {
	// Go can fork on any runtime thread; inspect every thread's child list.
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return err
	}
	for _, task := range tasks {
		data, err := os.ReadFile(filepath.Join("/proc/self/task", task.Name(), "children"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, field := range strings.Fields(string(data)) {
			pid, err := strconv.Atoi(field)
			if err != nil {
				return err
			}
			if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
				return err
			}
		}
	}
	return nil
}
