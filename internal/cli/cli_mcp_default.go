//go:build governed

package cli

import (
	"context"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/mcp"
)

func newStdioMCPServer(ctx context.Context, runtime *app.Runtime, role, task string) (*mcp.Server, error) {
	return mcp.NewScopedServerContext(ctx, runtime, role, task), nil
}

func stdioWorkerLeaseRequired() bool { return true }
