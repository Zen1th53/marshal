package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/tui"
)

// hostEndingWait is how long a terminal waits for a host that is ending. One
// that still works then, perhaps because it waits for the owner's answer, is
// used as it is.
var hostEndingWait = 10 * time.Second

// ensureServe attaches to a ready host or starts one for this program.
func ensureServe(ctx context.Context, root string) error {
	_, err := attachHost(ctx, root, currentHostRequest())
	return err
}

// attachHost attaches to a ready host or starts one outside the terminal's
// process group. The kernel owner lock in serve remains the lifecycle authority;
// a separate lock only serializes simultaneous client startup attempts. A
// running host is never stopped or replaced, whatever its version.
func attachHost(ctx context.Context, root string, request hostRequest) (hostAttachment, error) {
	layout, err := project.Discover(root)
	if err != nil {
		return hostAttachment{}, err
	}
	client, err := api.NewOperatorClient(layout.RuntimeDir)
	if err != nil {
		return hostAttachment{}, err
	}
	defer func() { client.HTTP().CloseIdleConnections() }()
	found, err := findHost(ctx, client, layout, request)
	if !errors.Is(err, api.ErrRuntimeNotRunning) && !found.Ending {
		return found, err
	}
	ends := found.Ending
	deadline, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	unlock, err := lockHostStart(deadline, layout)
	if err != nil {
		return hostAttachment{}, err
	}
	defer unlock()

	logPath := filepath.Join(layout.RuntimeDir, "serve.log")
	var child int
	var exited <-chan error
	var exitErr error
	held, again := false, false
	ending := time.Now().Add(hostEndingWait)
	for {
		found, err := findHost(deadline, client, layout, request)
		if ends && err != nil && deadline.Err() == nil {
			err = api.ErrRuntimeNotRunning // it ended while it answered
		}
		ends = found.Ending
		wait := err == nil && found.Ending && time.Now().Before(ending)
		if !errors.Is(err, api.ErrRuntimeNotRunning) && !wait {
			found.Started = err == nil && child != 0 && found.PID == child
			return found, err
		}
		if err := deadline.Err(); err != nil {
			if held {
				return hostAttachment{}, fmt.Errorf("%w (%w). It was left running. Close it, or wait until it answers, then try again", errHostSilent, err)
			}
			return hostAttachment{}, fmt.Errorf("wait for serve: %w; see %s", err, logPath)
		}
		pause := 25 * time.Millisecond
		if wait {
			pause = 100 * time.Millisecond
		} else if exited == nil {
			// The kernel lock says whether another process owns the project,
			// even one that does not answer yet. It is not asked while our own
			// host is starting: the question itself holds the lock for a moment.
			held = app.ProjectHeldElsewhere(layout.Root)
			switch {
			case held:
				pause = 250 * time.Millisecond
			case child != 0 && (exitErr != nil || again):
				return hostAttachment{}, fmt.Errorf("serve exited before becoming ready: %v; see %s", exitErr, logPath)
			default:
				// A host that ended without an error left the project to
				// another one. When that one is gone too, one more is started.
				again = child != 0
				child, exited, err = startHost(layout, request, logPath)
				if err != nil {
					return hostAttachment{}, err
				}
			}
		}
		select {
		case exitErr = <-exited:
			// Another independently started host may have won the owner lock.
			exited = nil
		case <-deadline.Done():
		case <-time.After(pause):
		}
	}
}

// lockHostStart lets one client at a time look for a host and start it. The
// kernel releases the lock when that client ends, however it ends.
func lockHostStart(ctx context.Context, layout project.Layout) (func(), error) {
	lock, err := os.OpenFile(filepath.Join(layout.RuntimeDir, "serve-start.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
				_ = lock.Close()
			}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			_ = lock.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = lock.Close()
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// startHost starts the same program as the project's host. The channel
// receives the result when that process ends.
func startHost(layout project.Layout, request hostRequest, logPath string) (int, <-chan error, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, nil, err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return 0, nil, err
	}
	defer log.Close()
	// This is a trusted operator host, not a worker. It needs the operator
	// credential and must outlive both this context and its terminal client.
	child := exec.Command(exe, "serve")
	child.Dir = layout.Root
	child.Env = hostEnvironment(os.Environ(), layout.Root, request.Homes)
	if request.NewConversation {
		child.Env = append(child.Env, tui.NewConversationEnv+"=1")
	}
	child.Stdout, child.Stderr = log, log
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := child.Start(); err != nil {
		return 0, nil, fmt.Errorf("start serve: %w", err)
	}
	// Without the record the host's version is unknown to later terminals,
	// which is no reason to give up the host.
	if process, err := processgroup.Identify(child); err == nil && process.PID != 0 {
		if err := recordHostProgram(layout, hostProgram{Version: request.Version, Schema: request.Schema, Process: process, Settings: readHostSettings()}); err != nil {
			fmt.Fprintf(log, "The host's version was not recorded: %v\n", err)
		}
	}
	exited := make(chan error, 1)
	go func() { exited <- child.Wait() }()
	return child.Process.Pid, exited, nil
}
