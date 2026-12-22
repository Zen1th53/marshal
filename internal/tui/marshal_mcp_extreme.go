//go:build !governed

package tui

import (
	"context"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/mcp"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/statepath"
	"path/filepath"
)

// ConfigureWorkerMCP exports per-session MCP launch configuration for workers with a read-only subset.
func ConfigureWorkerMCP(provider, root, taskID string, args, env []string) ([]string, []string, func(), error) {
	dir, err := newBriefingDir(root, "worker-"+provider)
	if err != nil {
		return nil, nil, nil, err
	}
	cleanup := func() {
		dir.remove()
	}
	newArgs, newEnv, _, err := configureMarshalMCP(provider, root, args, env, dir, "worker", taskID)
	if err != nil {
		cleanup()
		return nil, nil, nil, err
	}
	return newArgs, newEnv, cleanup, nil
}

func configureWorkerDriverExtreme(d driver.Driver, root string, agent *activeTmuxAgent) driver.Driver {
	nativeDrv, ok := d.(driver.Native)
	if !ok || nativeDrv.ConfigureLaunch != nil {
		return d
	}
	nativeDrv.ConfigureLaunch = func(_ context.Context, r driver.Request, args, env []string) ([]string, []string, func(), error) {
		taskID := agent.canonicalTaskID
		if taskID == "" {
			taskID = r.Task.PlanTaskID
		}
		return ConfigureWorkerMCP(r.Task.Worker, root, taskID, args, env)
	}
	return nativeDrv
}

// nativeMarshalAuthority is true in Extreme: the Marshal keeps the full local
// MCP authority.
const nativeMarshalAuthority = true

func configureHostedWorkerDriver(d driver.Driver, root string, identity func() app.NativeAgentRecord) driver.Driver {
	nativeDrv, ok := d.(driver.Native)
	if !ok || nativeDrv.ConfigureLaunch != nil {
		return d
	}
	nativeDrv.ConfigureLaunch = func(_ context.Context, r driver.Request, args, env []string) ([]string, []string, func(), error) {
		taskID := identity().CanonicalTaskID
		if taskID == "" {
			taskID = r.Task.PlanTaskID
		}
		return ConfigureWorkerMCP(r.Task.Worker, root, taskID, args, env)
	}
	return nativeDrv
}

// marshalOwnToolNames are Marshal's tools for the Marshal, which the host lets a
// provider use without a question. They come from the tool server itself.
func (w *Workspace) marshalOwnToolNames(root string) []string {
	if w.runtime == nil {
		return nil
	}
	server := mcp.NewExtremeServer(w.runtime, "marshal", "")
	if actual, err := filepath.EvalSymlinks(root); err == nil {
		server.ConfigureProposalMCP(proposalmcp.Config{Namespace: statepath.DirName, ProjectID: w.projectID, ProjectRoot: actual})
	}
	return server.ToolNames()
}
