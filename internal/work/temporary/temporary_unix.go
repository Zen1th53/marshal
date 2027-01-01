//go:build !windows

package temporary

import (
	"os"
	"path/filepath"
)

func temporaryFile(folder string) (*os.File, error) {
	return os.OpenFile(filepath.Join(folder, made), os.O_CREATE|os.O_RDWR, 0o600)
}

func removeFolder(folder string, release func()) { os.RemoveAll(folder); release() }
