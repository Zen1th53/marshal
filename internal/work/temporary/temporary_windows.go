package temporary

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Publish the file by rename while its lock is still held.
func temporaryFile(dir string) (*os.File, error) {
	name := filepath.Join(dir, made)
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), name), nil
}

func removeFolder(folder string, release func()) { os.RemoveAll(folder); release(); os.Remove(folder) }
