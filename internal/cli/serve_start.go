package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/project"
)

// ensureServe attaches to a ready host or starts one outside the terminal's
// process group. The kernel owner lock in serve remains the lifecycle authority;
// this separate lock only serializes simultaneous client startup attempts.
func ensureServe(ctx context.Context, root string) error {
	layout, err := project.Discover(root)
	if err != nil {
		return err
	}
	client, err := api.NewOperatorClient(layout.RuntimeDir)
	if err != nil {
		return err
	}
	defer client.HTTP().CloseIdleConnections()
	ready := func() error {
		probe, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		version, err := client.OperatorVersion(probe)
		if err == nil && version.Version == api.OperatorBoardOnlyVersion {
			return fmt.Errorf("the project's TUI owns its lifecycle. Use `marshal board` for a fresh Web Board link")
		}
		if err == nil && (version.Version != "v1" || version.ProjectID == "") {
			return fmt.Errorf("incompatible serve endpoint")
		}
		return err
	}
	if err := ready(); err == nil {
		return nil
	} else if !errors.Is(err, api.ErrRuntimeNotRunning) {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(layout.RuntimeDir, "serve-start.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	deadline, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return err
		}
		select {
		case <-deadline.Done():
			return deadline.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if err := ready(); err == nil {
		return nil
	} else if !errors.Is(err, api.ErrRuntimeNotRunning) {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logPath := filepath.Join(layout.RuntimeDir, "serve.log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	// This is a trusted operator host, not a worker. It needs the operator
	// credential and must outlive both this context and its terminal client.
	child := exec.Command(exe, "serve")
	child.Dir = layout.Root
	// The separately owned serve host survives a terminal instance.
	child.Env = slices.DeleteFunc(os.Environ(), func(e string) bool {
		return strings.HasPrefix(e, centreInstanceEnv+"=")
	})
	child.Stdout, child.Stderr = log, log
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := child.Start(); err != nil {
		return fmt.Errorf("start serve: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- child.Wait() }()
	for {
		if err := ready(); err == nil {
			return nil
		} else if !errors.Is(err, api.ErrRuntimeNotRunning) {
			return err
		}
		select {
		case err := <-exited:
			// Another independently started host may have won the owner lock.
			if ready() == nil {
				return nil
			}
			return fmt.Errorf("serve exited before becoming ready: %v; see %s", err, logPath)
		case <-deadline.Done():
			return fmt.Errorf("wait for serve: %w; see %s", deadline.Err(), logPath)
		case <-time.After(25 * time.Millisecond):
		}
	}
}
