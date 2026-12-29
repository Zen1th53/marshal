package work

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/work/check"
	"github.com/Zen1th53/marshal/internal/work/connect"
)

// compiled is what the compilers said of a commit.
type compiled struct {
	code   int
	output string
	read   []string
}

func (c compiled) builds() bool { return c.code == 0 && len(c.read) > 0 }

// destination compiles the user's branch as it was before the work, once.
func (h *Head) destination(ctx context.Context, k kept, id string) func() compiled {
	return sync.OnceValue(func() compiled { return h.compile(ctx, k, id, k.JoinBase) })
}

// callers are those of the files that have to change with the connection: without its change the
// compiler finds an error in each, and the user's branch builds without the work. unsure says that
// no compiler could tell.
func (h *Head) callers(ctx context.Context, j *job, k kept, main func() compiled, path, tip, joined string, files []string) (needed []string, unsure bool, err error) {
	if !main().builds() {
		return nil, true, nil
	}
	inRepository := func(files []string) (all []string) {
		for _, file := range files {
			all = append(all, k.Sub+file)
		}
		return all
	}
	for left := files; len(left) > 0; { // a compiler can name some only when others are right
		without, err := connect.Without(ctx, connect.Git(h.workers.Git), path, tip, joined, inRepository(files), inRepository(left))
		if err != nil {
			return nil, false, err
		}
		c := h.compile(ctx, k, j.id+"-callers", without)
		if c.code != 0 && !check.Started(c.code, c.output) {
			return nil, true, nil
		}
		named := check.Named(c.output)
		more := slices.DeleteFunc(slices.Clone(left), func(file string) bool { return !slices.Contains(named, file) })
		if c.code == 0 || len(more) == 0 {
			// What the compilers do not read, they cannot say anything about.
			return needed, len(check.Unread(left, c.read)) > 0, nil
		}
		needed = append(needed, more...)
		left = slices.DeleteFunc(slices.Clone(left), func(file string) bool { return slices.Contains(more, file) })
	}
	return needed, false, nil
}

// leftBroken are the files that do not compile with the work alone, when a connection changed files
// that the worker had changed too. Another try would mostly do the same, but the worker can bring
// those files along.
func (h *Head) leftBroken(ctx context.Context, j *job, k kept, main func() compiled, tip string, files []string) []string {
	out, _, code := h.workers.Git(ctx, k.Top, "diff-tree", "-r", "-z", "--no-renames", "--name-only", k.JoinBase, tip)
	made := strings.Split(out, "\x00")
	if code != 0 || !slices.ContainsFunc(files, func(file string) bool { return slices.Contains(made, k.Sub+file) || slices.Contains(made, file) }) || !main().builds() {
		return nil
	}
	c := h.compile(ctx, k, j.id+"-work", tip)
	if c.code == 0 || !check.Started(c.code, c.output) {
		return nil
	}
	return check.Named(c.output)
}
