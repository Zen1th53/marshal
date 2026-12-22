//go:build governed

package doctor

import "github.com/Zen1th53/marshal/internal/startup"

// probeMacIsolation says why this edition refuses to open on a Mac. The start
// sends the owner here for the reason.
func probeMacIsolation(goos string, add func(Result)) {
	if goos == "darwin" {
		add(failure("isolation", "platform check", startup.MacIsolationLimit))
	}
}
