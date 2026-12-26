package work

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/ownership"
)

// TreeHead is one existing head returned by lookup. Head and Folder are
// canonical slash paths relative to the tree and project respectively.
// A dot names the root. Reference carries the complete pinned selection.
type TreeHead struct {
	Head, Folder      string
	Revision          int
	Digest, Reference string
}

// TreeChange compares two immutable snapshots in Repository. At delivery
// Base is the current target and Result is the proposed combined commit.
type TreeChange struct {
	Scope                         TreeHead
	Repository, Sub, Base, Result string
	Joining                       bool
	// BeforeJoin is the combined commit before shared edits. Check the
	// worker boundary up to this commit and approved edits after it.
	BeforeJoin string
}

var placeChanged = errors.New("This place changed. Choose it again.")

func (h *Head) resolve(ctx context.Context, t Task) (TreeHead, error) {
	if h.needs.Resolve == nil || h.needs.OpenWorker == nil || h.needs.CheckTree == nil {
		return TreeHead{}, errors.New("Marshal cannot start a checked worker in this project yet.")
	}
	b, err := h.needs.Resolve(ctx, t)
	if err != nil {
		return TreeHead{}, err
	}
	if !ownership.Valid(b.Head) || !ownership.Valid(b.Folder) || b.Revision < 1 || b.Digest == "" || b.Reference == "" ||
		t.Head != "" && b.Head != t.Head || t.Reference != "" && b.Reference != t.Reference {
		return TreeHead{}, placeChanged
	}
	return b, nil
}

func (b TreeHead) instruction() string {
	return fmt.Sprintf("Your branch starts at %s. Read its card at revision %d (%s). Change only its folder and what lies below it. Fix existing behavior where it lives. Grow a new feature under the closest fitting father. Give each new folder a card and register it with its father. Import only your direct children within the project. If another branch has code you need, copy and adapt it here. Never point back to that branch or create a shared helper. Send any connection outside your head to the joiner. Run the tree check and report what you could not verify.\nYour folder is %s. Report each needed parent card, entry point, manifest or lockfile change on a separate line beginning with Join: followed by the file and change.", b.Head, b.Revision, b.Digest, b.Folder)
}

func joins(report string) []string {
	var requests []string
	for line := range strings.SplitSeq(report, "\n") {
		if request, ok := strings.CutPrefix(strings.TrimSpace(line), "Join:"); ok && strings.TrimSpace(request) != "" {
			requests = append(requests, strings.TrimSpace(request))
		}
	}
	return requests
}

func (h *Head) projectLock() (func(), error) {
	unlock, err := ownership.Lock(h.needs.Folder)
	if err != nil {
		return nil, errors.New("Marshal could not reserve the project for this work.")
	}
	return unlock, nil
}

// The run list is the reservation book. A waiting run has no reservation.
// Read it under the project lock so a second Marshal sees each admission.
// reservation returns the owner to save, or an empty string to wait.
func (h *Head) reservation(k kept) (string, error) {
	all, err := h.everyRun()
	if err != nil {
		return "", err
	}
	// A replacement continues the same reservation. Earlier versions can
	// still be pending, but no two workers can use it at once.
	if k.Owner == "" {
		k.Owner = k.ID
	}
	if k.From != "" && k.State == Running {
		for _, r := range all {
			if r.ID == k.From && r.Owner != "" && r.State != RunAccepted && r.Scope == k.Scope {
				k.Owner = r.Owner
				break
			}
		}
	}
	for _, r := range all {
		if r.Owner == "" || r.ID == k.ID || r.State == RunAccepted || r.State == RunDeclined {
			continue
		}
		if r.State != Running && (r.Branch == "" || r.Empty || r.Owner == k.Owner) {
			continue
		}
		if ownership.Overlap(k.Scope.Folder, r.Scope.Folder) {
			return "", nil
		}
	}
	return k.Owner, nil
}

func (h *Head) checkedTree(ctx context.Context, k kept, base, result string, joining bool) (string, error) {
	c := TreeChange{Scope: k.Scope, Repository: k.Top, Sub: k.Sub, Base: base, Result: result, Joining: joining}
	if joining && len(k.Join) != 0 {
		if h.needs.JoinTree == nil {
			return "", errors.New("This work still needs a connection outside its branch.")
		}
		joined, err := h.needs.JoinTree(ctx, c, k.Join)
		if err != nil {
			return "", err
		}
		c.BeforeJoin, c.Result = result, joined
	}
	if h.needs.CheckTree == nil || base == "" || c.Result == "" {
		return "", errors.New("Marshal could not check the changes against the project tree.")
	}
	if err := h.needs.CheckTree(ctx, c); err != nil {
		return "", err
	}
	return c.Result, nil
}
