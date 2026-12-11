// Package centreproc records launches made by a supervised control centre.
package centreproc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/google/uuid"
)

type instance struct {
	root, id string
}

type launch struct {
	PID   int
	Start string
	Dir   string
	Root  string
	ID    string
}

var ownerInstance atomic.Pointer[instance]

func Current(root string) (string, error) {
	path := statepath.Path(root, "runtime", "control-centre-instance")
	if err := checkRecordPath(root, path); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	parsed, err := uuid.Parse(id)
	if err != nil || id != parsed.String() {
		return "", errors.New("invalid control centre instance identifier")
	}
	return id, nil
}

func (i instance) dir() string {
	return statepath.Path(i.root, "runtime", "control-centre-launches", i.id)
}

// Begin binds the explicit Board child to its launcher-created instance.
// Only this process can subsequently record launches through Record.
func Begin(root, id string) (func(), error) {
	i, err := openInstance(root, id)
	if err != nil {
		return nil, err
	}
	receipt, err := i.capture(os.Getpid(), i.root)
	if err != nil {
		return nil, err
	}
	if err := i.write("owner", receipt); err != nil {
		return nil, err
	}
	ownerInstance.Store(&i)
	return func() { ownerInstance.CompareAndSwap(&i, nil) }, nil
}

func openInstance(root, id string) (instance, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return instance{}, err
	}
	current, err := Current(real)
	if err != nil {
		return instance{}, err
	}
	if current != id {
		return instance{}, errors.New("control centre instance changed")
	}
	return instance{root: real, id: id}, nil
}

func Recording() bool { return ownerInstance.Load() != nil }

// Record accepts a PID from an explicit launch site while that site still
// owns the child or can revalidate its tmux pane.
func Record(pid int, dir string, stillOwned func() bool) {
	i := ownerInstance.Load()
	if i == nil {
		return
	}
	receipt, err := i.capture(pid, dir)
	if err == nil && stillOwned != nil {
		if !stillOwned() {
			err = errors.New("launch ownership changed")
		} else if start, checkErr := startTime(pid); checkErr != nil || start != receipt.Start {
			err = errors.New("launch process identity changed")
		}
	}
	if err == nil {
		err = i.write(strconv.Itoa(pid), receipt)
	}
	if err != nil {
		log.Printf("control centre launch: skipped PID %d: %v", pid, err)
	}
}

func (i instance) capture(pid int, dir string) (launch, error) {
	if pid <= 1 || dir == "" {
		return launch{}, errors.New("missing launch PID or directory")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return launch{}, err
	}
	if !i.ownsDir(real) {
		return launch{}, errors.New("launch directory belongs outside this project")
	}
	start, err := startTime(pid)
	if err != nil || start == "" {
		return launch{}, fmt.Errorf("cannot establish PID %d start time: %v", pid, err)
	}
	return launch{PID: pid, Start: start, Dir: real, Root: i.root, ID: i.id}, nil
}

func (i instance) ownsDir(dir string) bool {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	if dir == i.root {
		return true
	}
	if !strings.HasPrefix(dir, i.root+string(filepath.Separator)) {
		return false
	}
	top, err := hostgit.Root(dir)
	if err != nil {
		return false
	}
	if top == i.root {
		return true
	}
	// Only Marshal's worktree locations can contain another checkout
	// belonging to this project. An owner-created linked checkout is separate.
	if !strings.HasPrefix(top, statepath.Path(i.root, "worktrees")+string(filepath.Separator)) &&
		!strings.HasPrefix(top, statepath.Path(i.root, "branches")+string(filepath.Separator)) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	common := func(dir string) (string, error) {
		cmd, err := hostgit.Command(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return "", err
		}
		out, err := cmd.Output()
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	}
	projectGit, err := common(i.root)
	launchGit, launchErr := common(top)
	return err == nil && launchErr == nil && projectGit == launchGit
}

func (i instance) write(name string, receipt launch) error {
	dir := i.dir()
	if err := statepath.CheckPath(i.root, dir); err != nil {
		return err
	}
	current, err := Current(i.root)
	if err != nil || current != i.id {
		return errors.New("control centre instance changed")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".launch-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(json.NewEncoder(f).Encode(receipt), f.Close()); err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	if name == "owner" {
		// A second process cannot replace the identity of a live Board.
		if err := os.Link(f.Name(), path); errors.Is(err, os.ErrExist) {
			old, readErr := i.read(name)
			if readErr == nil && old == receipt {
				return nil
			}
			return errors.New("control centre owner already recorded")
		} else {
			return err
		}
	}
	return os.Rename(f.Name(), path)
}

func checkRecordPath(root, path string) error {
	if err := statepath.CheckPath(root, path); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return errors.New("control centre record is not a regular file")
	}
	return err
}

func (i instance) read(name string) (launch, error) {
	var receipt launch
	path := filepath.Join(i.dir(), name)
	if err := checkRecordPath(i.root, path); err != nil {
		return receipt, err
	}
	f, err := os.Open(path)
	if err != nil {
		return receipt, err
	}
	defer f.Close()
	err = json.NewDecoder(io.LimitReader(f, 16<<10)).Decode(&receipt)
	if err != nil || receipt.Root != i.root || receipt.ID != i.id ||
		receipt.PID <= 1 || receipt.Start == "" || !filepath.IsAbs(receipt.Dir) {
		return launch{}, errors.New("invalid or foreign launch record")
	}
	return receipt, nil
}

// Reap acts only on recorded launches of an instance whose Board is gone.
func Reap(ctx context.Context, root string, report io.Writer) error {
	id, err := Current(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		fmt.Fprintf(report, "Control centre recovery skipped: %v\n", err)
		return nil
	}
	i, err := openInstance(root, id)
	if err != nil {
		return err
	}
	owner, err := i.read("owner")
	if err != nil || owner.Dir != i.root {
		fmt.Fprintln(report, "Control centre recovery skipped: earlier Board has no verified launch record")
		return nil
	}
	// A replaced tmux session may still be finishing its Board teardown.
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = waitForExit(waitCtx, owner)
	cancel()
	if err != nil {
		fmt.Fprintf(report, "Control centre recovery skipped: earlier Board PID %d has no verified exit: %v\n", owner.PID, err)
		return fmt.Errorf("earlier Marshal control centre exit unverified: %w", err)
	}
	entries, err := os.ReadDir(i.dir())
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if name == "owner" || strings.HasPrefix(name, ".launch-") {
			continue
		}
		receipt, err := i.read(name)
		switch {
		case err != nil || name != strconv.Itoa(receipt.PID) || receipt.PID == owner.PID:
			err = errors.New("ambiguous launch record")
		case !i.ownsDir(receipt.Dir):
			err = errors.New("recorded launch belongs outside this project")
		default:
			err = stopLaunch(ctx, receipt, i.ownsDir)
		}
		if err != nil {
			// A launch that has already exited needs no recovery and
			// nothing to tell the user.
			if start, serr := startTime(receipt.PID); serr == nil && start != receipt.Start {
				continue
			}
			fmt.Fprintf(report, "Control centre recovery skipped launch %s: %v\n", name, err)
		} else {
			fmt.Fprintf(report, "Control centre recovery reaped PID %d (launched in %s)\n", receipt.PID, receipt.Dir)
		}
	}
	return nil
}

func verifyLaunch(ctx context.Context, receipt launch, ownsDir func(string) bool) error {
	cwd, err := workingDir(ctx, receipt.PID)
	if err != nil {
		return fmt.Errorf("working directory unavailable: %w", err)
	}
	if !ownsDir(cwd) {
		return errors.New("working directory belongs outside this project")
	}
	current, err := workingDir(ctx, receipt.PID)
	if err != nil || current != cwd {
		return errors.New("working directory changed during verification")
	}
	start, err := startTime(receipt.PID)
	if err != nil {
		return err
	}
	if start != receipt.Start {
		return errors.New("process exited or its PID was reused")
	}
	return nil
}

// Wait for the exact process to exit before reporting it reaped. This also
// gives a recorded worker supervisor time to settle its own children.
func stopLaunch(ctx context.Context, receipt launch, ownsDir func(string) bool) error {
	if err := signalLaunch(ctx, receipt, ownsDir); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := waitForExit(ctx, receipt); err != nil {
		return fmt.Errorf("process exit unverified after signalling: %w", err)
	}
	return nil
}

func waitForExit(ctx context.Context, receipt launch) error {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		start, err := startTime(receipt.PID)
		if err != nil {
			return err
		}
		if start != receipt.Start {
			return nil
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
