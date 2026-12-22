package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"runtime"
	"strings"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/browser"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
)

// Variables so tests never start a browser and need no display.
var (
	boardOpenBrowser = browser.OpenApp
	boardLinkNote    = browser.LinkNote
	boardCanOpen     = func() bool {
		if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CLIENT") != "" {
			return false
		}
		return runtime.GOOS != "linux" || os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	}
)

// board prints a fresh one-use link. With --open it opens the Board instead,
// and prints the link only when nothing could be opened. What the owner should
// know about the link goes to stderr, so the output stays the link alone.
func (c command) board(ctx context.Context, args []string) error {
	open := false
	if len(args) > 0 {
		set := flag.NewFlagSet("board", flag.ContinueOnError)
		set.SetOutput(io.Discard)
		set.BoolVar(&open, "open", false, "open the Board in its own window or a browser tab")
		if err := set.Parse(args); err != nil || set.NArg() != 0 {
			return fmt.Errorf("%w: usage: marshal board [--open]", model.ErrInvalid)
		}
	}
	layout, err := project.Discover(c.root)
	if err != nil {
		return err
	}
	client, err := api.NewOperatorClient(layout.RuntimeDir)
	if err != nil {
		return err
	}
	defer client.HTTP().CloseIdleConnections()
	link, err := client.OperatorBoardLink(ctx)
	if errors.Is(err, api.ErrRuntimeNotRunning) {
		return fmt.Errorf("%w: open the project’s TUI or start `marshal serve` before opening the Board", model.ErrUnavailable)
	}
	if err != nil {
		return err
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil {
		return errors.New("invalid Web Board address")
	}
	if open {
		reason := "There is no display here."
		if boardCanOpen() {
			err := boardOpenBrowser(ctx, link)
			if err == nil {
				return c.print(struct{ Opened bool }{true}, "Web Board: opening in your browser.")
			}
			reason = "Your browser could not be opened."
			if errors.Is(err, browser.ErrKeptClosed) {
				reason = "Automatic browser opening is disabled."
			}
		}
		fmt.Fprintln(c.stderr, reason+" Open this one-use link yourself:")
	} else if boardCanOpen() {
		if note := boardLinkNote(ctx, link); note != "" {
			fmt.Fprintln(c.stderr, note)
		}
	}
	return c.print(struct{ URL string }{link}, link)
}

// operatorMutation never opens a local runtime or falls back to a database
// write. A missing host and a host refusing authority are distinct failures.
func (c command) operatorMutation(ctx context.Context, operation string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: %s requires an ID", model.ErrInvalid, operation)
	}
	set := flag.NewFlagSet(operation, flag.ContinueOnError)
	set.SetOutput(c.stderr)
	revision := set.Int64("revision", 0, "expected revision (defaults to current)")
	runID := set.String("run", "", "run containing the task")
	requestID := set.String("request-id", "", "stable request identity for reply recovery")
	if err := set.Parse(args[1:]); err != nil {
		return fmt.Errorf("%w: %v", model.ErrInvalid, err)
	}
	if set.NArg() != 0 || *revision < 0 {
		return fmt.Errorf("%w: unexpected arguments or revision", model.ErrInvalid)
	}
	if operation == "task/retry" && (*runID == "" || *revision == 0) {
		return fmt.Errorf("%w: task retry requires --run RUN-ID and --revision N", model.ErrInvalid)
	}
	layout, err := project.Discover(c.root)
	if err != nil {
		return err
	}
	client, err := api.NewOperatorClient(layout.RuntimeDir)
	if err != nil {
		return err
	}
	if operation != "task/retry" {
		*runID = args[0]
	}
	snapshot, err := client.OperatorSnapshot(ctx, *runID)
	if err != nil {
		if errors.Is(err, api.ErrRuntimeNotRunning) {
			return fmt.Errorf("%w: operator host is not running; start `marshal serve` before %s", model.ErrUnavailable, strings.ReplaceAll(operation, "/", " "))
		}
		return err
	}
	if len(snapshot.Runs) != 1 {
		return fmt.Errorf("%w: run %s", model.ErrNotFound, *runID)
	}
	run := snapshot.Runs[0]
	target := "run:" + run.ID
	if operation == "task/retry" {
		target = ""
		for _, task := range run.Tasks {
			if task.ID == args[0] || task.CanonicalID == args[0] {
				if target != "" {
					return fmt.Errorf("%w: ambiguous task %s", model.ErrConflict, args[0])
				}
				target = task.CanonicalID
				if target == "" {
					return fmt.Errorf("%w: task has no canonical identity", model.ErrInvalid)
				}
			}
		}
		if target == "" {
			return fmt.Errorf("%w: task %s in run %s", model.ErrNotFound, args[0], run.ID)
		}
	}
	if *requestID == "" {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return err
		}
		*requestID = fmt.Sprintf("%x", id)
	}
	// An explicit request ID is reusable verbatim after a lost response. Callers
	// should retain the original revision as well as the identity when retrying.
	expected := *revision
	if expected == 0 {
		expected = run.Revision
	}
	receipt, err := client.OperatorSubmit(ctx, api.OperatorCommand{RequestID: *requestID, IdempotencyKey: *requestID, SessionID: run.SessionID, TargetID: target, ExpectedRevision: expected, Operation: operation})
	if err != nil {
		return fmt.Errorf("operator request %s: %w", *requestID, err)
	}
	return c.print(receipt, "submitted "+*requestID)
}
