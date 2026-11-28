//go:build unix

package workerlaunch

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const socketProbeArg = "__marshal_worker_socket_probe"
const socketProbeResult = "worker-socket-excluded\n"

func init() {
	if len(os.Args) != 3 || os.Args[1] != socketProbeArg {
		return
	}
	connection, err := net.DialTimeout("unix", os.Args[2], time.Second)
	if err == nil {
		connection.Close()
		fmt.Fprintln(os.Stderr, "worker reached non-allowlisted socket")
		os.Exit(125)
	}
	fmt.Print(socketProbeResult)
	os.Exit(0)
}

// probeSocketExclusion tests an actual listening broker outside the credential
// and known tmux directories. A successful sandbox launch alone is insufficient.
func probeSocketExclusion(ctx context.Context) error {
	directory, err := os.MkdirTemp("", "worker-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	socket := filepath.Join(directory, "broker.sock")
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
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, socketProbeArg, socket)
	output, err := CombinedOutput(cmd)
	if err != nil {
		return fmt.Errorf("worker socket exclusion probe: %w: %s", err, output)
	}
	if string(output) != socketProbeResult {
		return fmt.Errorf("worker socket exclusion probe did not attest refusal")
	}
	return nil
}
