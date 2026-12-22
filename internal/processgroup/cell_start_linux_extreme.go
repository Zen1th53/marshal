//go:build !governed && linux

package processgroup

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const heldSupervisorArg = "__marshal_held_cell_group"

func init() {
	if len(os.Args) > 3 && os.Args[1] == heldSupervisorArg {
		fd, err := strconv.Atoi(os.Args[2])
		if err != nil || fd < 3 {
			os.Exit(125)
		}
		syscall.CloseOnExec(fd)
		gate := os.NewFile(uintptr(fd), "private-cell-release")
		var token [1]byte
		_, err = io.ReadFull(gate, token[:])
		if err != nil || token[0] != 1 {
			os.Exit(125)
		}
		// After the release the same pipe is the lifeline.
		os.Exit(superviseOwned(os.Args[3:], watchLifelineFile(gate), workerGrace))
	}
}

// WrapHeld starts only the private supervisor; its sandbox child cannot start
// until release succeeds. Closing without release is a refusal. The caller
// must stop and join the supervisor when its identity callback fails.
//
// After release the pipe stays open as the worker's lifeline: the supervisor
// stops the complete descendant tree, escaped process groups included, when
// this process is gone. Keep cleanup and call it once the command has been
// waited for; calling or losing it earlier stops the worker.
func WrapHeld(cmd *exec.Cmd) (release func() error, cleanup func(), err error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	read, write, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	fd := 3 + len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(cmd.ExtraFiles, read)
	noteWrapped(cmd)
	cmd.Args = append([]string{executable, heldSupervisorArg, strconv.Itoa(fd), cmd.Path}, cmd.Args[1:]...)
	cmd.Path = executable
	// No parent-death signal, as in WrapOwned: it follows the starting thread.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = time.Second
	if cmd.Cancel != nil {
		cmd.Cancel = func() error { return Stop(cmd) }
	}
	var mu sync.Mutex
	released, closed := false, false
	cleanup = func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed {
			closed = true
			_ = read.Close()
			_ = write.Close()
			noteEnded(cmd)
		}
	}
	release = func() error {
		mu.Lock()
		defer mu.Unlock()
		if released || closed {
			return fmt.Errorf("private cell release already closed")
		}
		released = true
		_, err := write.Write([]byte{1})
		_ = read.Close()
		return err
	}
	return release, cleanup, nil
}
