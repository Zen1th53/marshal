package messages

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

var errFailed = errors.New("The messages of this worker's commits could not be checked for lines that name a tool.")

// Rewrite cleans the messages of the commits that a branch has and that none of others,
// which are commits or full names of branches, has. Those that change are made anew, with
// the same files, authors and times, and so are the ones that follow them; then the branch
// steps to the new ones. Nothing else moves, and a folder in which the branch is open stays
// as it is. The same commits always give the same new ones. A commit whose message has
// nothing else gets the title. feed gives a git that reads the text.
func Rewrite(ctx context.Context, git Git, feed func(text string) Git, top, branch, title string, others []string) error {
	ref := "refs/heads/" + branch
	tip, there := commit(ctx, git, top, ref)
	if !there {
		return errFailed
	}
	// What is fetched from elsewhere is not this worker's, unless it is his own branch.
	list := []string{"log", "--topo-order", "--reverse", "-z", "--no-show-signature", "--no-notes", "--no-color", "--format=%H%n%P%n%B", tip, "--not"}
	limited := false
	for _, one := range others {
		if id, there := commit(ctx, git, top, one); there {
			list, limited = append(list, id), true
		}
	}
	if !limited {
		return errFailed // else the whole history would be written anew
	}
	out, _, code := git(ctx, top, append(list, "--exclude=*/"+branch, "--remotes", "--")...)
	if code != 0 {
		return errFailed
	}
	anew := map[string]string{}
	for _, entry := range strings.Split(out, "\x00") {
		id, rest, _ := strings.Cut(entry, "\n")
		parents, message, more := strings.Cut(rest, "\n")
		if !more {
			continue
		}
		if Clean(message) == message && !slices.ContainsFunc(strings.Fields(parents), func(p string) bool { return anew[p] != "" }) {
			continue
		}
		raw, _, code := git(ctx, top, "cat-file", "commit", id)
		if code != 0 {
			return errFailed
		}
		made, _, code := feed(written(raw, title, anew))(ctx, top, "hash-object", "-t", "commit", "-w", "--stdin")
		if code != 0 {
			return errFailed
		}
		anew[id] = strings.TrimSpace(made)
	}
	if anew[tip] == "" {
		return nil
	}
	if _, _, code := git(ctx, top, "update-ref", "-m", "messages", ref, anew[tip], tip); code != 0 {
		if now, _ := commit(ctx, git, top, ref); now != anew[tip] { // else somebody else did the same just now
			return errFailed
		}
	}
	return nil
}

func commit(ctx context.Context, git Git, top, name string) (id string, there bool) {
	if name == "" {
		return "", false
	}
	out, _, code := git(ctx, top, "rev-parse", "--verify", "--quiet", name+"^{commit}")
	return strings.TrimSpace(out), code == 0
}

// written is a commit as git keeps it, with a clean message and its new parents. Its
// signature goes, because it was for the old one.
func written(raw, title string, anew map[string]string) string {
	head, message, _ := strings.Cut(raw, "\n\n")
	var lines []string
	signature := false
	for _, line := range strings.Split(head, "\n") {
		if strings.HasPrefix(line, " ") && signature {
			continue
		}
		if signature = strings.HasPrefix(line, "gpgsig"); signature {
			continue
		}
		if id, is := strings.CutPrefix(line, "parent "); is && anew[id] != "" {
			line = "parent " + anew[id]
		}
		lines = append(lines, line)
	}
	if clean := Clean(message); clean != "" || message == "" {
		message = clean
	} else {
		message = title + "\n"
	}
	return strings.Join(lines, "\n") + "\n\n" + message
}
