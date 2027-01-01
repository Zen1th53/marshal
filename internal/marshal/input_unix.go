//go:build !windows

package marshal

import "os"

func watchInput(in *os.File) bool {
	info, err := in.Stat()
	return err == nil && info.Mode()&os.ModeNamedPipe != 0
}
