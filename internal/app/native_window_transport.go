package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

// TrustedTerminalRelayBinary resolves the host presentation tool independently
// of provider PATH. Project executables must never become trusted relay code.
func TrustedTerminalRelayBinary() (string, error) {
	for _, path := range []string{"/usr/bin/socat", "/bin/socat", "/opt/homebrew/bin/socat", "/usr/local/bin/socat"} {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		info, err := os.Stat(resolved)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0022 == 0 && info.Mode().Perm()&0111 != 0 {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("trusted terminal relay unavailable")
}

// HostNativeWindow publishes a trusted presentation relay, never a provider.
// The provider is separately supervised and confined before its terminal opens.
func HostNativeWindow(ctx context.Context, session, name, root, socket string, origin NativeLaunchOrigin, argv []string) (string, error) {
	if argv == nil {
		relay, err := TrustedTerminalRelayBinary()
		if err != nil {
			return "", err
		}
		argv = []string{relay, "STDIO,raw,echo=0", "UNIX-CONNECT:" + socket}
	}
	var target string
	if err := tmux.NewOperatorWindow(ctx, session, name, root, argv, &target); err != nil {
		return "", err
	}
	if err := tmux.SetWindowOption(ctx, target, "remain-on-exit", "on"); err != nil {
		_ = tmux.KillPane(context.Background(), target)
		return "", err
	}
	if err := tmux.SetPaneReadOnly(ctx, target, origin.ReadOnly(false)); err != nil {
		_ = tmux.KillPane(context.Background(), target)
		return "", err
	}
	return target, nil
}

type NativeWindowRequest struct {
	Root, Session, ID, Name, Provider, Binary string
	Args, Env                                 []string
	Origin                                    NativeLaunchOrigin
	// Command is the already confined argv for a tmux chat. Worker sessions
	// use Binary, Args and Env through the native driver's supervisor.
	Command []string
}

type NativeWindow struct {
	Pane       string
	Handle     *driver.Handle
	Supervisor processgroup.Reference
}

// LaunchNativeWindow owns interactive worker supervision. It does not select,
// join or paint panes; those operations belong to the attached terminal.
func (n *NativeTransport) LaunchNativeWindow(ctx context.Context, request NativeWindowRequest) (NativeWindow, error) {
	if err := ctx.Err(); err != nil {
		return NativeWindow{}, err
	}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return NativeWindow{}, os.ErrClosed
	}
	n.launches.Add(1)
	n.mu.Unlock()
	defer n.launches.Done()
	var result NativeWindow
	if request.Command != nil {
		pane, err := tmux.NewChatWindow(ctx, request.Session, request.Name, request.Root, request.Env, request.Command)
		if err != nil {
			return result, err
		}
		result.Pane = pane
		panes, err := tmux.ListPanes(ctx, request.Session)
		if err != nil {
			_ = tmux.KillPane(context.Background(), result.Pane)
			return result, err
		}
		n.mu.Lock()
		for _, pane := range panes {
			if pane.PaneID == result.Pane {
				n.paneProcesses[pane.PaneID] = pane.PID
				break
			}
		}
		n.mu.Unlock()
		return result, nil
	}
	if err := ResetNativeAgentOutcome(request.Root, request.ID); err != nil {
		return result, err
	}
	host := func(ctx context.Context, socket string) error {
		pane, err := HostNativeWindow(ctx, request.Session, request.Name, request.Root, socket, request.Origin, nil)
		result.Pane = pane
		return err
	}
	launchCtx := workerterminal.WithLifecycle(workerterminal.WithCompletion(workerterminal.WithHost(n.ctx, host), NativeAgentCompletion(request.Root, request.ID)), func(ref processgroup.Reference) error { result.Supervisor = ref; return nil })
	launchCtx = workerterminal.WithSize(launchCtx, func(ctx context.Context) (uint16, uint16, error) {
		out, err := tmux.RunCommand(ctx, "display-message", "-p", "-t", result.Pane, "#{pane_height} #{pane_width}")
		if err != nil {
			return 0, 0, err
		}
		var rows, cols uint16
		_, err = fmt.Sscan(strings.TrimSpace(string(out)), &rows, &cols)
		return rows, cols, err
	})
	handle, err := driver.LaunchSession(launchCtx, request.Provider, request.Binary, request.Root, request.Args, request.Env)
	if err != nil {
		return result, err
	}
	result.Handle = handle
	n.mu.Lock()
	n.windows[handle] = struct{}{}
	n.observers.Add(1)
	n.mu.Unlock()
	go func() {
		defer n.observers.Done()
		<-handle.Done()
		n.runtime.workerQuotaFinished(request.Provider)
		n.mu.Lock()
		delete(n.windows, handle)
		n.mu.Unlock()
	}()
	return result, nil
}

// OwnsNativeWindow retains this host's launch proof across terminal attachment.
// The caller also checks the durable project/session and pane identity.
func (n *NativeTransport) OwnsNativeWindow(pane string, pid int) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return !n.closed && pid > 0 && n.paneProcesses[pane] == pid
}

// RespawnNativeWindow replaces a conversation only on an explicit resume path.
func (n *NativeTransport) RespawnNativeWindow(ctx context.Context, session, pane, root string, env, command []string) error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return os.ErrClosed
	}
	n.launches.Add(1)
	n.mu.Unlock()
	defer n.launches.Done()
	if err := tmux.RespawnChatPaneIn(ctx, pane, root, env, command); err != nil {
		return err
	}
	panes, err := tmux.ListPanes(ctx, session)
	if err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, current := range panes {
		if current.PaneID == pane {
			n.paneProcesses[pane] = current.PID
			break
		}
	}
	return nil
}
