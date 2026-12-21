//go:build unix

package processgroup

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

const parentLifelineArg = "__marshal_parent_lifeline"

func init() {
	if len(os.Args) >= 4 && os.Args[1] == parentLifelineArg {
		os.Exit(superviseParent(os.Args[2], os.Args[3:]))
	}
}

// WrapParent makes an operator child follow its caller's lifetime, including
// SIGKILL. A pipe held by the caller closes on exit. In foreground mode the
// child stays in the terminal's foreground group. In group mode it has its
// own group so helpers stop with the provider.
func WrapParent(cmd *exec.Cmd, group bool) (func(), error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if len(cmd.ExtraFiles) != 0 {
		return nil, fmt.Errorf("parent lifeline requires no inherited extra files")
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Args = append([]string{executable, parentLifelineArg, strconv.FormatBool(group), cmd.Path}, cmd.Args[1:]...)
	cmd.Path = executable
	cmd.ExtraFiles = []*os.File{reader}
	if group {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	}
	if cmd.Cancel != nil {
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	}
	return func() {
		_ = writer.Close()
		_ = reader.Close()
	}, nil
}

func superviseParent(mode string, argv []string) int {
	group, err := strconv.ParseBool(mode)
	if err != nil {
		return 125
	}
	return superviseGroup(argv, &syscall.SysProcAttr{Setpgid: group}, watchLifeline(3))
}

// watchLifeline returns a channel that closes when the process holding the
// other end of the inherited pipe has exited or closed it.
func watchLifeline(fd int) <-chan struct{} {
	lost := make(chan struct{})
	syscall.CloseOnExec(fd)
	lifeline := os.NewFile(uintptr(fd), "parent lifeline")
	go func() {
		_, _ = io.Copy(io.Discard, lifeline)
		_ = lifeline.Close()
		close(lost)
	}()
	return lost
}

// superviseGroup runs argv until it exits, the owner is lost or a termination
// signal arrives. With its own group (attr.Setpgid) the whole group ends.
func superviseGroup(argv []string, attr *syscall.SysProcAttr, lost <-chan struct{}) int {
	group := attr.Setpgid
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT)
	defer signal.Stop(signals)

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = attr
	select {
	case <-lost:
		return 125
	default:
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 125
	}
	pid := cmd.Process.Pid
	target := pid
	if group {
		target = -pid
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-lost:
		finishParentChild(target, done)
	case <-signals:
		finishParentChild(target, done)
	}
	if group {
		// A provider can exit while its stdio MCP child is still serving.
		_ = syscall.Kill(target, syscall.SIGKILL)
	}
	if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return cmd.ProcessState.ExitCode()
}

func finishParentChild(target int, done <-chan struct{}) {
	_ = syscall.Kill(target, syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		_ = syscall.Kill(target, syscall.SIGKILL)
		<-done
	}
}
