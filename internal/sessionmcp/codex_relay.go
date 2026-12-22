package sessionmcp

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/isolatedhome"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// StartCodexRelay keeps a trusted Marshal MCP command outside the planner's
// read-only filesystem rules. The service has fixed argv and still starts in
// the worker credential boundary. Only the matching Codex launch gains
// access to its socket, and a new stdio session can connect on each turn.
func StartCodexRelay(binary string, args, env []string) (string, func(), error) {
	noop := func() {}
	// macOS Unix-domain addresses are limited to 103 bytes.
	parent, err := isolatedhome.Prepare("/private/tmp")
	if err != nil {
		return "", noop, err
	}
	dir, err := os.MkdirTemp(parent, "marshal-codex-mcp-")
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
		var children sync.WaitGroup
		defer children.Wait()
		active := make(chan struct{}, 4)
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			select {
			case active <- struct{}{}:
				children.Go(func() {
					defer func() { <-active }()
					serveCodexRelay(ctx, conn, binary, args, env)
				})
			default:
				_ = conn.Close()
			}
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

func serveCodexRelay(ctx context.Context, conn *net.UnixConn, binary string, args, env []string) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout = codexRelayOutput{conn}
	cmd.WaitDelay = time.Second
	input, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	defer input.Close()
	cleanup, err := workerlaunch.Start(cmd)
	if err != nil {
		return
	}
	defer cleanup()
	// Own the input copier so Wait can observe an exited server even while
	// Codex is still waiting for a reply with its write side open.
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		defer input.Close()
		_, _ = io.Copy(input, conn)
	}()
	_ = cmd.Wait()
	_ = conn.Close()
	<-copied
}

type codexRelayOutput struct{ conn *net.UnixConn }

func (out codexRelayOutput) Write(p []byte) (int, error) {
	if err := out.conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return 0, err
	}
	return out.conn.Write(p)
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
