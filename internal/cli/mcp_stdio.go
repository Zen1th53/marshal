package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/mcp"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/sessionmcp"
)

const stdioMCPStartupTimeout = 5 * time.Second

func (c command) openStdioMCPRuntime(ctx context.Context, root, role string) (*app.Runtime, error) {
	return app.OpenWithOptions(ctx, root, app.Options{
		ClientOnly:             role != "marshal",
		KnowledgeReadOnly:      role == "worker",
		DeferKnowledgeIndex:    true,
		DeferMemoryProjections: true,
		StatePermissionNotice:  c.stderr,
	})
}

func (c command) handleMCPServeStdio(ctx context.Context, args []string) (bool, error) {
	hasStdio := false
	for _, a := range args {
		if a == "--stdio" || a == "-stdio" {
			hasStdio = true
			break
		}
	}
	if !hasStdio {
		return false, nil
	}

	flags := flag.NewFlagSet("mcp serve", flag.ContinueOnError)
	flags.SetOutput(c.stderr)
	flags.Bool("stdio", false, "run MCP server over standard I/O")
	project := flags.String("project", "", "project root directory")
	role := flags.String("role", "marshal", "role authorization (marshal|worker)")
	task := flags.String("task", "", "task ID for worker role")
	lease := flags.String("lease", "", "immutable worker lease ID")
	ownerPID := flags.Int("owner-pid", 0, "process ID of the Marshal session that started this server")

	if err := flags.Parse(args); err != nil {
		return true, fmt.Errorf("%w: %v", model.ErrInvalid, err)
	}

	if flags.NArg() != 0 || (*role != "marshal" && *role != "worker") || (*role == "worker" && (*task == "" || (stdioWorkerLeaseRequired() && *lease == ""))) || (*role == "marshal" && *task != "") {
		return true, fmt.Errorf("%w: invalid MCP role/task scope", model.ErrInvalid)
	}
	root := *project
	if root == "" {
		root = c.root
	}

	// A provider can give its MCP child a separate process group. Bound its
	// lifetime even while startup, a request or a pipe read is still blocked.
	if *role == "marshal" && c.stdin == os.Stdin && c.stdout == os.Stdout {
		var stop func()
		ctx, stop = watchLifeline(ctx, nil, stdioParentWatch(*ownerPID, os.Getppid, processAlive), 100*time.Millisecond, 500*time.Millisecond, func() { os.Exit(1) })
		defer stop()
	}
	startupCtx, cancelStartup := context.WithTimeout(ctx, stdioMCPStartupTimeout)
	defer cancelStartup()
	runtime, err := c.openStdioMCPRuntime(startupCtx, root, *role)
	if err != nil {
		return true, err
	}
	defer runtime.Close()

	srv, err := newStdioMCPServer(startupCtx, runtime, *role, *task)
	if err != nil {
		return true, err
	}
	if *role == "marshal" {
		if err := bindStdioMarshalRun(startupCtx, runtime, srv); err != nil {
			return true, err
		}
	} else if *lease != "" {
		if err := srv.RequireWorkerLease(startupCtx, *lease); err != nil {
			return true, err
		}
	}
	if err := startupCtx.Err(); err != nil {
		return true, fmt.Errorf("start stdio MCP: %w", err)
	}
	cancelStartup()
	err = srv.ServeStdio(ctx, c.stdin, c.stdout)
	return true, err
}

// processAlive reports whether a process with this ID exists.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// stdioParentWatch is the value watchLifeline compares: the parent's ID, or
// -1 once the Marshal session that started the server (owner) is gone, so the
// server does not outlive that session while the provider CLI that spawned it
// keeps running. An owner that was already gone at start is a stale
// configuration of an earlier session and is ignored.
func stdioParentWatch(owner int, ppid func() int, alive func(int) bool) func() int {
	if owner <= 0 || !alive(owner) {
		return ppid
	}
	return func() int {
		if !alive(owner) {
			return -1
		}
		return ppid()
	}
}

func bindStdioMarshalRun(ctx context.Context, runtime *app.Runtime, srv *mcp.Server) error {
	project, err := runtime.Store().Project(ctx)
	if err != nil {
		return err
	}
	id, _, err := runtime.Store().LatestMarshalRun(ctx, project.ID)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return err
	}
	srv.SetBoundRunID(id)
	return nil
}

func (c command) handleMCPRelay(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("mcp relay", flag.ContinueOnError)
	flags.SetOutput(c.stderr)
	requests := flags.String("requests", "", "request FIFO")
	responses := flags.String("responses", "", "response FIFO")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *requests == "" || *responses == "" {
		return fmt.Errorf("%w: MCP relay endpoints required", model.ErrInvalid)
	}
	return sessionmcp.Relay(ctx, *requests, *responses, c.stdin, c.stdout)
}
