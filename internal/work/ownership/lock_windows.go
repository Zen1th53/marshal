package ownership

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Key the lock by directory identity, including when opened through an alias.
func directoryLock(dir *os.File) (*os.File, error) {
	var id windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(dir.Fd()), &id); err != nil {
		return nil, err
	}
	name := fmt.Sprintf("marshal-%08x-%08x%08x.lock", id.VolumeSerialNumber, id.FileIndexHigh, id.FileIndexLow)
	return os.OpenFile(filepath.Join(os.TempDir(), name), os.O_CREATE|os.O_RDWR, 0600)
}

func Lock(project string) (func(), error) {
	dir, err := os.Open(project)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, err := directoryLock(dir)
	if err != nil {
		return nil, err
	}
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{OffsetHigh: 1}); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
