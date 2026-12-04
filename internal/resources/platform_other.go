//go:build !darwin

package resources

import "os"

func readPlatformCPU() (string, string, error) {
	return "", "", os.ErrNotExist
}

func readPlatformMemory() (Memory, error) {
	return Memory{}, os.ErrNotExist
}
