package app

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// autoLockedProjectText is the one notice of a project that was in Auto.
const autoLockedProjectText = "Auto is locked in this version and comes back soon, so this project is now in Manual. Its conversation, tasks, results and branches are kept."

// autoRunLocked refuses to go on with a stored Auto run while Auto is locked.
// A run that is not stored has nothing to refuse yet.
func (s *MarshalService) autoRunLocked(ctx context.Context, runID string) error {
	if s == nil || !marshal.AutoLocked() {
		return nil
	}
	run, _, err := s.readRun(ctx, runID)
	if errors.Is(err, model.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return run.AutoRunLocked()
}

// lockAutoProject puts a project that was in Auto into Manual when it opens.
// Unfinished Auto runs end where they stand: nothing is delivered, merged or
// deleted, and the record of each names the branches and folders with its
// work. A run that cannot end yet, because its worker still works, stays as it
// is and ends at a later start; until then nothing continues it.
func (s *MarshalService) lockAutoProject(ctx context.Context) error {
	if !marshal.AutoLocked() {
		return nil
	}
	runs, err := s.Store.MarshalRuns(ctx, s.ProjectID)
	if err != nil {
		return err
	}
	var said []string
	for _, id := range slices.Sorted(maps.Keys(runs)) {
		run := runs[id].Value
		if run.State == marshal.Closed || run.AutoRunLocked() == nil {
			continue
		}
		if line := s.endLockedAutoRun(ctx, id, run); line != "" {
			said = append(said, line)
		}
	}
	moved, err := s.Store.MoveAutoProjectToManual(ctx, s.ProjectID)
	if err != nil {
		return err
	}
	if moved {
		said = append([]string{autoLockedProjectText}, said...)
	}
	if len(said) == 0 {
		return nil
	}
	return s.Store.RecordAutoLockNotice(ctx, s.ProjectID, strings.Join(said, " "), s.clock())
}

// endLockedAutoRun ends one unfinished Auto run and says where its work is. It
// is "" when there is nothing new to say.
func (s *MarshalService) endLockedAutoRun(ctx context.Context, id string, run marshal.Run) string {
	if run.State == marshal.Drafting && !run.AmendmentPendingResume {
		// A draft that was set aside before is refused here.
		if s.DiscardDraft(ctx, id) != nil {
			return ""
		}
		return "Its plan was not approved yet and is set aside."
	}
	if slices.ContainsFunc(run.Slots, func(slot marshal.WorkerSlot) bool { return slot.State != marshal.SlotReleased }) {
		return ""
	}
	closed, err := s.closeUndelivered(ctx, id, undeliveredCause{autoLocked: true})
	if err != nil {
		return ""
	}
	return "Its unfinished run was stopped and nothing was delivered. " + closed.Work.Sentences()
}

// TakeAutoLockNotice is the notice of a project that was moved out of Auto,
// once for each reader and "" afterwards.
func (r *Runtime) TakeAutoLockNotice(ctx context.Context, reader string) string {
	if r == nil || r.store == nil {
		return ""
	}
	id, text, err := r.store.AutoLockNotice(ctx, r.ProjectID())
	if err != nil || id == "" {
		return ""
	}
	first, err := r.store.AdmitNotice(ctx, reader, id, "", time.Now())
	if err != nil || !first {
		return ""
	}
	return text
}

// autoLockPage is the reader that stands for the pages of the Web Board.
const autoLockPage = "web"

// WaitingAutoLockNotice is that notice while no page has shown it. Reading it
// does not take it.
func (r *Runtime) WaitingAutoLockNotice(ctx context.Context) (id, text string) {
	if r == nil || r.store == nil {
		return "", ""
	}
	id, text, err := r.store.AutoLockNotice(ctx, r.ProjectID())
	if err != nil || id == "" {
		return "", ""
	}
	if shown, err := r.store.NoticeAdmitted(ctx, autoLockPage, id); err != nil || shown {
		return "", ""
	}
	return id, text
}

// AutoLockNoticeShown notes that a page showed the notice.
func (r *Runtime) AutoLockNoticeShown(ctx context.Context, id string) error {
	_, err := r.store.AdmitNotice(ctx, autoLockPage, id, "", time.Now())
	return err
}
