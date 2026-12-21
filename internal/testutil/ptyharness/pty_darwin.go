//go:build darwin

package ptyharness

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// openPTY opens a pseudo-terminal. The master stays a blocking descriptor
// outside the runtime poller; the harness waits for output with select(2).
func openPTY() (master int, slave *os.File, err error) {
	master, err = unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, nil, err
	}
	defer func() {
		if err != nil {
			_ = unix.Close(master)
		}
	}()
	if err = unix.IoctlSetInt(master, unix.TIOCPTYGRANT, 0); err != nil {
		return -1, nil, err
	}
	if err = unix.IoctlSetInt(master, unix.TIOCPTYUNLK, 0); err != nil {
		return -1, nil, err
	}
	// The kernel writes the slave's NUL-terminated path into 128 bytes.
	var name [128]byte
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(master), unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))); errno != 0 {
		err = errno
		return -1, nil, err
	}
	slave, err = os.OpenFile(unix.ByteSliceToString(name[:]), os.O_RDWR|unix.O_NOCTTY, 0)
	return master, slave, err
}
