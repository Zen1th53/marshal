//go:build !unix

package browser

import "time"

// Without the ownership checks of launcher_unix.go the Board opens as a tab.
func writeLauncher(string) (string, error) { return "", errNoLauncher }

func launcherReady() bool { return false }

func removeLaunchers(func(page string, age time.Duration) bool) {}
