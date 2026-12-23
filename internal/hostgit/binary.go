//go:build !darwin

package hostgit

import "os"

// gitBinary is the system's Git, never one that PATH names.
func gitBinary() string {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		return "/bin/git"
	}
	return "/usr/bin/git"
}
