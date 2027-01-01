//go:build !windows

package marshal

import (
	"bytes"
	"os"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"unsafe"
)

func exclusive(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX) }

// lookThrough makes the standard input and output a terminal until the end of the test.
func lookThrough(t *testing.T) *glass {
	t.Helper()
	keys, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("there is no terminal to be had here: ", err)
	}
	control := func(what uintptr, with unsafe.Pointer) {
		raw, err := keys.SyscallConn()
		if err == nil {
			_ = raw.Control(func(fd uintptr) {
				if _, _, bad := syscall.Syscall(syscall.SYS_IOCTL, fd, what, uintptr(with)); bad != 0 {
					err = bad
				}
			})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	size, name := struct{ rows, cols, x, y uint16 }{40, 120, 0, 0}, ""
	switch runtime.GOOS {
	case "darwin":
		var path [128]byte
		control(0x20007454, nil) // grant
		control(0x20007452, nil) // unlock
		control(0x40807453, unsafe.Pointer(&path))
		name = string(path[:bytes.IndexByte(path[:], 0)])
	case "linux":
		var locked, number int32
		control(0x40045431, unsafe.Pointer(&locked))
		control(0x80045430, unsafe.Pointer(&number))
		name = "/dev/pts/" + strconv.Itoa(int(number))
	default:
		t.Skip("not known how a terminal is made here")
	}
	screen, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	control(map[string]uintptr{"darwin": 0x80087467, "linux": 0x5414}[runtime.GOOS], unsafe.Pointer(&size))
	in, out := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = screen, screen
	g, over := &glass{t: t, keys: keys, rows: map[int]string{}}, make(chan struct{})
	go func() {
		defer close(over)
		g.read()
	}()
	t.Cleanup(func() {
		os.Stdin, os.Stdout = in, out
		screen.Close()
		keys.Close()
		<-over
	})
	return g
}
