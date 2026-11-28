//go:build unix

package workerlaunch

import (
	"fmt"
	"os"
	"syscall"
)

func validateCredential(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return fmt.Errorf("operator credential boundary: unsafe credential file")
	}
	return nil
}

func validateDirectory(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || !info.IsDir() || info.Mode().Perm() != 0700 {
		return fmt.Errorf("unsafe operator credential directory")
	}
	return nil
}
