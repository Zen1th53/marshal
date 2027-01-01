//go:build !windows

package running

import "os"

func temporaryFile(dir string) (*os.File, error) { return os.CreateTemp(dir, ".new-*") }
