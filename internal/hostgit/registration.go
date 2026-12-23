package hostgit

import (
	"context"
	"strings"
	"time"
)

const (
	registrationTries = 20
	registrationPause = 10 * time.Millisecond
)

// AwaitRegistrations runs a git worktree command again while it fails because
// another worktree is being added to the repository at that moment. Git writes a
// registration file by file, and a command that lists the worktrees meanwhile
// ends with "failed to read .git/worktrees/<name>/commondir", or the same with
// another file of the registration. run must be safe to repeat.
func AwaitRegistrations(ctx context.Context, run func() error) error {
	for try := 1; ; try++ {
		err := run()
		if err == nil || try == registrationTries || !registrationUnread(err.Error()) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(registrationPause):
		}
	}
}

func registrationUnread(message string) bool {
	_, file, found := strings.Cut(message, "failed to read ")
	return found && strings.Contains(file, "/worktrees/")
}
