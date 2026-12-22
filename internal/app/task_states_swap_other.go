//go:build !linux

package app

import "os"

// replaceTaskStates puts the file name in the place of path in one step.
func replaceTaskStates(name, path string) error { return os.Rename(name, path) }
