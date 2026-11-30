package workerlaunch

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const abstractSocketProbeArg = "__marshal_worker_abstract_socket_probe"

func init() {
	if len(os.Args) != 4 || os.Args[1] != abstractSocketProbeArg {
		return
	}
	connection, err := net.DialTimeout("unix", os.Args[2], time.Second)
	if err == nil {
		connection.Close()
		fmt.Fprintln(os.Stderr, "worker reached host abstract socket")
		os.Exit(125)
	}
	// Workers share the host network, so a live host abstract listener is
	// reachable unless the socket supervisor refuses the connect. Only that
	// refusal is proof; a timeout or a refused connection is not.
	if !errors.Is(err, syscall.EACCES) && !errors.Is(err, syscall.EPERM) {
		fmt.Fprintln(os.Stderr, "abstract socket probe inconclusive:", err)
		os.Exit(125)
	}
	fmt.Print(socketProbeResult)
	os.Exit(0)
}

func probeAbstractSocketExclusion(ctx context.Context) error {
	namespace, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		return err
	}
	address := fmt.Sprintf("@worker-probe-%d-%d", os.Getpid(), time.Now().UnixNano())
	listener, err := net.Listen("unix", address)
	if err != nil {
		return err
	}
	defer listener.Close()
	control := func() error {
		connection, err := net.DialTimeout("unix", address, time.Second)
		if err == nil {
			connection.Close()
		}
		return err
	}
	if err := control(); err != nil {
		return fmt.Errorf("host abstract socket control: %w", err)
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	output, err := CombinedOutput(exec.CommandContext(ctx, executable, abstractSocketProbeArg, address, namespace))
	if err != nil {
		return fmt.Errorf("abstract socket exclusion probe: %w: %s", err, output)
	}
	if string(output) != socketProbeResult {
		return fmt.Errorf("abstract socket exclusion probe did not attest refusal")
	}
	if err := control(); err != nil {
		return fmt.Errorf("host abstract socket post-control: %w", err)
	}
	return nil
}
