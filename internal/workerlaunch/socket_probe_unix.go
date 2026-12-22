//go:build unix

package workerlaunch

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/isolatedhome"
)

const socketProbeArg = "__marshal_worker_socket_probe"
const socketProbeResult = "worker-socket-excluded\n"
const allowedSocketProbeArg = "__marshal_worker_allowed_socket_probe"
const allowedSocketProbeResult = "worker-socket-reachable\n"

func init() {
	if len(os.Args) != 3 || (os.Args[1] != socketProbeArg && os.Args[1] != allowedSocketProbeArg) {
		return
	}
	connection, err := net.DialTimeout("unix", os.Args[2], time.Second)
	if os.Args[1] == allowedSocketProbeArg {
		if err != nil {
			fmt.Fprintln(os.Stderr, "worker cannot reach allowlisted socket:", err)
			os.Exit(125)
		}
		connection.Close()
		fmt.Print(allowedSocketProbeResult)
		os.Exit(0)
	}
	if err == nil {
		connection.Close()
		fmt.Fprintln(os.Stderr, "worker reached non-allowlisted socket")
		os.Exit(125)
	}
	// Resource exhaustion, deadlines, and a dead listener are not evidence of
	// confinement. Only policy refusal or a hidden pathname can attest it.
	if !errors.Is(err, syscall.EACCES) && !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.ENOENT) {
		fmt.Fprintln(os.Stderr, "worker socket probe inconclusive:", err)
		os.Exit(125)
	}
	fmt.Print(socketProbeResult)
	os.Exit(0)
}

// probeSocketExclusion tests an actual listening broker outside the credential
// and known tmux directories. A successful sandbox launch alone is insufficient.
func probeSocketExclusion(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// Validate grants first so a dead endpoint reports the positive control failure.
	for _, socket := range allowedWorkerSockets() {
		if err := probeAllowedSocket(ctx, socket); err != nil {
			return err
		}
	}
	if err := probeAbstractSocketExclusion(ctx); err != nil {
		return fmt.Errorf("worker abstract socket exclusion: %w", err)
	}
	// Check an unrelated location and each granted directory. A directory-wide
	// exception must not pass merely because the unrelated broker was denied.
	roots := []string{}
	if runtime.GOOS == "linux" {
		credential, err := CredentialPath()
		if err != nil {
			return err
		}
		// Credential readability does not prove that a transport in the same
		// directory is hidden. Exercise a live endpoint in each masked directory,
		// including tmux locations reserved before a host server starts.
		credDir := filepath.Dir(credential)
		if len(filepath.Join(credDir, ".worker-probe-0000000000")) <= maxOperatorSocketPath {
			roots = append(roots, credDir)
		}
		if operatorSocketNeedsFallback(credDir) {
			fallbackDir, err := ensureOperatorSocketFallbackDir()
			if err != nil {
				return err
			}
			roots = append(roots, fallbackDir)
		}
		for _, directory := range tmuxSocketDirectories() {
			// Launch masks only existing tmux directories; a server started later
			// is covered by the supervisor allowlist, proven by the unrelated probe.
			// tmux refuses a socket directory owned by another user, so only an
			// owned directory can hold a host server this worker might reach.
			info, err := os.Stat(directory)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			if stat, ok := info.Sys().(*syscall.Stat_t); ok && info.IsDir() && int(stat.Uid) == os.Getuid() {
				roots = append(roots, directory)
			}
		}
	}
	roots = append(roots, "")
	seen := map[string]bool{}
	for _, root := range roots {
		seen[root] = true
	}
	for _, socket := range allowedWorkerSockets() {
		root := filepath.Dir(socket)
		if !seen[root] {
			seen[root] = true
			roots = append(roots, root)
		}
	}
	for _, root := range roots {
		if err := probeSocketDirectory(ctx, root); err != nil {
			return err
		}
	}
	return nil
}

// Positive controls prevent an unusable deny-everything profile from being
// mistaken for a working API/MCP allowlist. No protocol request is sent.
func probeAllowedSocket(ctx context.Context, socket string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, executable, allowedSocketProbeArg, socket)
	output, err := CombinedOutput(cmd)
	if err != nil {
		return fmt.Errorf("worker socket allowlist control: %w: %s", err, output)
	}
	if string(output) != allowedSocketProbeResult {
		return fmt.Errorf("worker socket allowlist control did not attest connectivity")
	}
	return nil
}

func probeSocketDirectory(ctx context.Context, root string) error {
	// Place neighboring probes directly beside grants, rather than in a child
	// directory, to detect exceptions matching just the socket's parent.
	directory := root
	if root == "" {
		tempBase := ""
		if len(filepath.Join(os.TempDir(), "worker-probe-0000000000", "broker.sock")) > maxOperatorSocketPath {
			base, err := isolatedhome.Prepare("/tmp")
			if err != nil {
				return err
			}
			tempBase = base
		}
		directory, err := os.MkdirTemp(tempBase, "worker-probe-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(directory)
		return probeSocketPath(ctx, filepath.Join(directory, "broker.sock"))
	}
	file, err := os.CreateTemp(directory, ".worker-probe-*")
	if err != nil {
		return err
	}
	socket := file.Name()
	defer os.Remove(socket)
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Remove(socket); err != nil {
		return err
	}
	return probeSocketPath(ctx, socket)
}

func probeSocketPath(ctx context.Context, socket string) error {
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	control, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return fmt.Errorf("host socket control: %w", err)
	}
	control.Close()
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, executable, socketProbeArg, socket)
	output, err := CombinedOutput(cmd)
	if err != nil {
		return fmt.Errorf("worker socket exclusion probe: %w: %s", err, output)
	}
	if string(output) != socketProbeResult {
		return fmt.Errorf("worker socket exclusion probe did not attest refusal")
	}
	// ENOENT is evidence only while the host endpoint still exists. A listener
	// removed during launch must not turn a failed connection into proof.
	control, err = net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return fmt.Errorf("host socket post-control: %w", err)
	}
	control.Close()
	return nil
}
