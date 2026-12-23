package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Not every file system can swap two files. The plain rename then replaces the
// file. The kernel is told to refuse the swap for one thread, because no such
// file system can be mounted here.
func TestTaskStatesFileIsReplacedWithoutTheSwap(t *testing.T) {
	dir := t.TempDir()
	path, next := filepath.Join(dir, "states"), filepath.Join(dir, "next")
	for file, content := range map[string]string{path: "first", next: "second"} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var refused, swapped, err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread() // never unlocked: the thread ends with its filter
		if refused = refuseSwaps(); refused != nil {
			return
		}
		swapped = unix.Renameat2(unix.AT_FDCWD, next, unix.AT_FDCWD, path, unix.RENAME_EXCHANGE)
		err = replaceTaskStates(next, path)
	}()
	<-done
	if refused != nil {
		t.Skipf("this kernel takes no filter: %v", refused)
	}
	if !errors.Is(swapped, unix.EINVAL) || err != nil {
		t.Fatalf("the swap gave %v, the replacement %v", swapped, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "second" {
		t.Errorf("the file has %q, %v", got, err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("%d files are left", len(left))
	}
}

// refuseSwaps makes renameat2 fail in this thread as it does on a file system
// that has no swap.
func refuseSwaps() error {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS}, // the number of the call
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 1, K: unix.SYS_RENAMEAT2},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EINVAL)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if _, _, errno := unix.RawSyscall(unix.SYS_PRCTL, unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program))); errno != 0 {
		return errno
	}
	return nil
}
