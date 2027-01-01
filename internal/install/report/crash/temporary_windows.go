package crash

import (
	"crypto/rand"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Publish the file by rename while its lock is still held.
func temporaryFile(dir string) (*os.File, error) {
	name := filepath.Join(dir, "crash-"+rand.Text()+".new")
	return openTrace(name, windows.CREATE_NEW)
}

func openClaim(name string) (*os.File, error) { return openTrace(name, windows.OPEN_EXISTING) }
func openTrace(name string, creation uint32) (*os.File, error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, creation, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), name), nil
}
