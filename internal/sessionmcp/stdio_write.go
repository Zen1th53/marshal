package sessionmcp

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// WriteStdio bounds pipe backpressure for an MCP server or relay.
func WriteStdio(ctx context.Context, out io.Writer, frame []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if file, ok := out.(*os.File); ok {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if info.Mode()&(os.ModeNamedPipe|os.ModeSocket) != 0 {
			return writeStdioDescriptor(ctx, file, frame)
		}
	}
	n, err := out.Write(frame)
	if err == nil && n != len(frame) {
		return io.ErrShortWrite
	}
	return err
}

// Inherited stdio and macOS FIFOs need not be registered with Go's poller.
// Use nonblocking writes so a peer that stops reading cannot hold the server.
func writeStdioDescriptor(ctx context.Context, file *os.File, frame []byte) error {
	raw, err := file.SyscallConn()
	if err != nil {
		return err
	}
	var writeErr error
	err = raw.Control(func(fd uintptr) {
		flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
		if err != nil {
			writeErr = err
			return
		}
		if flags&unix.O_NONBLOCK == 0 {
			if writeErr = unix.SetNonblock(int(fd), true); writeErr != nil {
				return
			}
			defer unix.SetNonblock(int(fd), false)
		}
		deadline, _ := ctx.Deadline()
		poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
		for len(frame) > 0 {
			if writeErr = ctx.Err(); writeErr != nil {
				return
			}
			wait := min(time.Until(deadline), 100*time.Millisecond)
			if wait <= 0 {
				writeErr = context.DeadlineExceeded
				return
			}
			ready, err := unix.Poll(poll, int((wait+time.Millisecond-1)/time.Millisecond))
			if err == unix.EINTR || (err == nil && ready == 0) {
				continue
			}
			if err != nil {
				writeErr = err
				return
			}
			if poll[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
				writeErr = io.ErrClosedPipe
				return
			}
			n, err := unix.Write(int(fd), frame)
			if err == unix.EINTR || err == unix.EAGAIN {
				continue
			}
			if err != nil {
				writeErr = err
				return
			}
			if n == 0 {
				writeErr = io.ErrNoProgress
				return
			}
			frame = frame[n:]
		}
	})
	if err != nil {
		return err
	}
	if writeErr != nil {
		return fmt.Errorf("write MCP response: %w", writeErr)
	}
	return nil
}
