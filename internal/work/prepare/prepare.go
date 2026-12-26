package prepare

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// Offer is a button and what it does.
type Offer struct {
	Button string
	Does   string
	fresh  bool // there is no repository yet
}

// Look says what can be done for a folder, or nil when no click helps: it is
// ready, or something else is wrong with it.
func Look(ctx context.Context, git Git, folder string) *Offer {
	if holdsHome(folder) {
		return nil // a commit of everything there would have the user's keys in it
	}
	inside, says, code := git(ctx, folder, "rev-parse", "--is-inside-work-tree")
	if code != 0 {
		// Git says it like this only when it found no repository at all, not when
		// one is broken or belongs to somebody else.
		if !strings.Contains(says, "not a git repository (or any") {
			return nil
		}
		return &Offer{
			Button: "Prepare: make a Git repository and commit everything",
			Does:   fmt.Sprintf("Makes a Git repository in %s and puts every file there into its first commit, except those a .gitignore file leaves out. Nothing leaves this computer.", folder),
			fresh:  true,
		}
	}
	if strings.TrimSpace(inside) != "true" {
		return nil
	}
	// A repository with commits on other branches is not a new one.
	if commits, _, code := git(ctx, folder, "rev-list", "--max-count=1", "--all"); code != 0 || strings.TrimSpace(commits) != "" {
		return nil
	}
	if _, _, code := git(ctx, folder, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); code == 0 {
		return nil
	}
	return &Offer{
		Button: "Prepare: make a first commit of everything",
		Does:   fmt.Sprintf("Puts every file in %s into the first commit of its Git repository, except those a .gitignore file leaves out. Nothing leaves this computer.", folder),
	}
}

// Do does what Look offers. After an error nothing was committed, and it can be
// done again. The text of an error is a sentence for the user.
// If supplied, saveIdentity sets the author in the repository before the first commit.
func Do(ctx context.Context, git Git, folder string, saveIdentity func() error) error {
	offer := Look(ctx, git, folder)
	if offer == nil {
		return errors.New("Marshal cannot prepare this folder for workers.")
	}
	run := func(args ...string) (string, error) {
		out, says, code := git(ctx, folder, args...)
		switch {
		case code == 0:
			return out, nil
		case ctx.Err() != nil:
			return "", errors.New("This was stopped before the first commit was made.")
		}
		return "", errors.New("The first commit could not be made: " + reason(says))
	}
	if offer.fresh {
		if _, err := run("init", "--quiet"); err != nil {
			return err
		}
	}
	if _, err := run("add", "--all", "--", "."); err != nil {
		return err
	}
	// Of a repository inside this one Git keeps only a pointer, so a worker would
	// find an empty folder in its place.
	staged, err := run("ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	var inner []string
	for _, entry := range strings.Split(staged, "\x00") {
		if about, path, ok := strings.Cut(entry, "\t"); ok && strings.HasPrefix(about, "160000 ") {
			inner = append(inner, path)
		}
	}
	if len(inner) > 0 {
		return fmt.Errorf("Nothing was committed, because this folder has other Git repositories in it, which workers would not see: %s. Open one of them as the project instead.", strings.Join(inner, ", "))
	}
	if saveIdentity != nil {
		if err := saveIdentity(); err != nil {
			return err
		}
	}
	_, err = run("commit", "--quiet", "--allow-empty", "--no-verify", "--no-gpg-sign", "-m", "First commit")
	return err
}

// holdsHome reports whether a folder is the user's home or has it inside.
func holdsHome(folder string) bool {
	this, err := os.Stat(folder)
	if err != nil {
		return true
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Dir(folder) == folder
	}
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	for {
		if at, err := os.Stat(home); err == nil && os.SameFile(this, at) {
			return true
		}
		up := filepath.Dir(home)
		if up == home {
			return false
		}
		home = up
	}
}

// reason is the line in which git says why.
func reason(says string) string {
	lines := strings.Split(strings.TrimSpace(says), "\n")
	for _, line := range lines {
		for _, mark := range []string{"fatal: ", "error: "} {
			if text, ok := strings.CutPrefix(line, mark); ok {
				return text
			}
		}
	}
	return lines[len(lines)-1]
}
