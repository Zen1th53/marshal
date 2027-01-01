package marshal

import (
	"os"
	"syscall"
	"unsafe"
)

// The root uses only the standard library. Lock the same byte beyond
// the data as the branches that use x/sys/windows.
var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

func exclusive(f *os.File) error {
	const exclusiveLock = 2
	offset := syscall.Overlapped{OffsetHigh: 1}
	ok, _, err := lockFileEx.Call(f.Fd(), exclusiveLock, 0, 1, 0, uintptr(unsafe.Pointer(&offset)))
	if ok == 0 {
		return err
	}
	return nil
}

func lockFile(name string) (func(), error) {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = exclusive(f); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
