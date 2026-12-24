package bring

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// Branch is one that can be brought in.
type Branch struct {
	Name  string
	Title string // of its last commit
	At    time.Time
	Ahead int // how many commits it has that the open branch has not
}

// List are the branches with work that is not in the open branch yet, the newest
// first. leave says which ones to leave out.
func List(ctx context.Context, git Git, top, open string, leave func(name string) bool) ([]Branch, error) {
	out, _, code := git(ctx, top, "for-each-ref", "--no-merged=HEAD", "--sort=-committerdate", "--count=200",
		"--format=%(refname:lstrip=2)%09%(committerdate:unix)%09%(subject)", "refs/heads")
	if code != 0 {
		return nil, errors.New("Git could not list the branches.")
	}
	list := []Branch{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 || parts[0] == open || leave(parts[0]) {
			continue
		}
		seconds, _ := strconv.ParseInt(parts[1], 10, 64)
		b := Branch{Name: parts[0], Title: parts[2], At: time.Unix(seconds, 0)}
		if n, _, code := git(ctx, top, "rev-list", "--count", "HEAD..refs/heads/"+b.Name); code == 0 {
			b.Ahead, _ = strconv.Atoi(strings.TrimSpace(n))
		}
		if list = append(list, b); len(list) == 50 {
			break
		}
	}
	return list, nil
}

// From is the commit at which a branch went off from the open one.
func From(ctx context.Context, git Git, top, branch string) (string, error) {
	out, _, code := git(ctx, top, "merge-base", "HEAD", "refs/heads/"+branch)
	if code != 0 {
		return "", errors.New("This branch has nothing in common with your branch, so it cannot be brought in.")
	}
	return strings.TrimSpace(out), nil
}
