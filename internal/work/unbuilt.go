package work

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/check"
	"github.com/Zen1th53/marshal/internal/work/connect"
	"github.com/Zen1th53/marshal/internal/work/deliver"
)

// Built says whether the user's branch still builds with some work, as a merge would leave it.
type Built struct {
	State  CheckState // passed only when all code of the change was compiled
	Why    string     // one sentence; empty when it builds
	Output string     // what the compiler printed when it does not
}

// buildable reports whether there is a command that compiles this project. The compiler of
// TypeScript is often installed in the user's own folder only.
func (k kept) buildable() bool {
	for _, folder := range []string{k.folder().In(k.Sub), filepath.Join(k.Top, filepath.FromSlash(k.Sub))} {
		if command, _ := check.Build(folder); command != "" {
			return true
		}
	}
	return false
}

// wouldBuild compiles the user's branch as it would be after an Accept of the work, with its
// connection when it has one. on is the commit of that branch. It is nil where nothing can be
// compiled, and where Git cannot combine the two, which Accept says itself.
func (h *Head) wouldBuild(ctx context.Context, k kept, id string) (b *Built, on string) {
	if !k.buildable() {
		return nil, ""
	}
	git := deliver.Git(h.workers.Git)
	into, err := deliver.Into(ctx, git, k.Top, k.Into)
	if err != nil {
		return nil, ""
	}
	if on, err = deliver.Tip(ctx, git, k.Top, into); err != nil {
		return nil, ""
	}
	after, with := k.Commit, "work"
	if k.Joined != "" {
		with = "connection"
	}
	if on != k.Base || k.Joined != "" {
		if after, err = deliver.Combine(ctx, git, putFiles, k.Top, into, k.Branch, k.Task.Title, on, k.Commit); err != nil {
			return nil, ""
		}
		if k.Joined != "" {
			if after, err = connect.Apply(ctx, connect.Git(git), k.Top, after, k.Joined, k.parentCard()); err != nil {
				return nil, ""
			}
		}
	}
	k.JoinBase = on
	b = &Built{}
	b.State, b.Why, b.Output = h.outcome(ctx, k, h.destination(ctx, k, id+"-main"), h.compile(ctx, k, id+"-work", after), after, with)
	return b, on
}

// unbuilt is the sentence of the card that this work, or its connection, would leave the user's
// branch not building. It is empty when that is not so or not known.
func (k kept) unbuilt() string {
	switch c := k.Connected; {
	case k.Joined != "" && c != nil:
		if c.Built == CheckFailed {
			return c.Why
		}
	case k.Builds != nil && k.Builds.State == CheckFailed:
		return k.Builds.Why
	}
	return ""
}

// compiledOn is the commit of the user's branch with which this version was compiled.
func (k kept) compiledOn() string {
	if k.Joined != "" {
		return cmp.Or(k.JoinBuiltOn, k.JoinBase)
	}
	return k.BuiltOn
}

// tellUnbuilt compiles work before its merge where the user's branch is not the one that it was
// compiled with. When that shows an error that the card did not say, the card says it now and
// nothing is merged: another Accept does it then. on is the commit it was compiled with, or empty.
// It holds no lock, because a compiler can take minutes.
func (h *Head) tellUnbuilt(ctx context.Context, run, decision string) (on string, err error) {
	k, err := h.ended(run)
	if err != nil || k.State != RunFinished && k.State != RunStopped || k.Commit == "" || decision != "" && k.decision() != decision {
		return "", nil // Accept says so itself
	}
	git := deliver.Git(h.workers.Git)
	if into, err := deliver.Into(ctx, git, k.Top, k.Into); err == nil {
		if tip, err := deliver.Tip(ctx, git, k.Top, into); err == nil && tip == k.compiledOn() {
			return tip, nil
		}
	}
	b, on := h.wouldBuild(ctx, k, newID())
	if ctx.Err() != nil {
		return "", errors.New("Nothing was merged, because Marshal could not finish the check whether your branch still builds. Choose Accept again.")
	}
	if b == nil || b.State != CheckFailed || b.Why == k.unbuilt() {
		return on, nil
	}
	err = h.updateRun(run, func(now *kept) error {
		if now.decision() != k.decision() {
			return staleDecision
		}
		if now.Joined != "" && now.Connected != nil {
			now.Connected.Built, now.Connected.Why, now.Connected.Output, now.Connected.Same = b.State, b.Why, b.Output, false
			now.JoinBuiltOn = on
		} else {
			now.Builds, now.BuiltOn = b, on
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return "", notYet("Nothing was merged yet. " + b.Why + " Send the work back, or choose Accept again to merge it as it is.")
}

// whyUnbuilt puts the sentence first, where no window cuts it off. A connection says itself how the
// project stands with it.
func (k kept) whyUnbuilt() string {
	if k.State != RunFinished && k.State != RunStopped || k.Newer != "" || k.Joined != "" {
		return k.Why
	}
	return strings.TrimSpace(k.unbuilt() + " " + k.Why)
}
