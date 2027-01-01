//go:build !windows

package attached

import (
	"os"
	"path/filepath"
)

func temporaryFile(folder string) (*os.File, error) {
	return os.OpenFile(filepath.Join(folder, made), os.O_CREATE|os.O_RDWR, 0o600)
}
