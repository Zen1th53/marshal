//go:build !darwin

package driver

import "runtime"

func dependencyCloneArgs(_, _ string) []string {
	if runtime.GOOS == "linux" {
		return []string{"-R", "--reflink=always"}
	}
	return nil
}
