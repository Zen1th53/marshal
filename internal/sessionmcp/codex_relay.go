package sessionmcp

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// StartCodexRelay keeps a trusted Marshal MCP command outside the planner's
// read-only filesystem rules. The service has fixed argv and still starts in
// the worker credential boundary. Only the matching Codex launch gains
// access to its socket, and a new stdio session can connect on each turn.
func StartCodexRelay(binary string, args, env []string) (string, func(), error) {
	noop := func() {}
	// macOS Unix-domain addresses are limited to 103 bytes.
	dir, err := os.MkdirTemp("/private/tmp", "marshal-codex-mcp-")
	if err != nil {
		return "", noop, err
	}
	path := filepath.Join(dir, "mcp.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", noop, fmt.Errorf("listen for Codex MCP: %w", err)
	}
	revoke, err := workerlaunch.RegisterCodexMCPSocket(path)
	if err != nil {
		_ = listener.Close()
		_ = os.RemoveAll(dir)
		return "", noop, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Env = append(os.Environ(), env...)
			cmd.Stdin, cmd.Stdout = conn, conn
			cmd.WaitDelay = time.Second
			_ = workerlaunch.Run(cmd)
			stop()
			_ = conn.Close()
		}
	}()
	return path, sync.OnceFunc(func() {
		revoke()
		cancel()
		_ = listener.Close()
		<-done
		_ = os.RemoveAll(dir)
	}), nil
}

// CodexMCPRelayEnv carries only the session's existing Marshal MCP scope
// into the trusted stdio service.
func CodexMCPRelayEnv(env []string) []string {
	var out []string
	for _, item := range env {
		name, _, _ := strings.Cut(item, "=")
		if name == "MARSHAL_MCP_TOKEN" || name == "MARSHAL_PROPOSAL_MCP_CONFIG" {
			out = append(out, item)
		}
	}
	return out
}
