//go:build !windows

package project

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// stateDir is a folder of its own beside what earlier versions keep for this
// user, so that they do not meet:
//
//	macOS   ~/Library/Application Support/Marshal/tree
//	others  $XDG_STATE_HOME/marshal/tree or ~/.local/state/marshal/tree
func stateDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", errors.New("this user has no home folder, so Marshal has no place to save")
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Marshal", "tree"), nil
	}
	if dir := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "marshal", "tree"), nil
	}
	return filepath.Join(home, ".local", "state", "marshal", "tree"), nil
}
