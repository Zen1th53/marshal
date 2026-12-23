package tui

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// A refused Marshal draft used to be reported only as a fixed line in
// Activity and the inbox file: the Marshal sat idle without the reason and
// the Board said "STARTING" and "nothing" from the owner indefinitely. The
// refusal now carries a runtime-written reason, wakes the Marshal through
// the runtime notice path, and stays on the Board until a draft is imported;
// past draftFixBound it becomes something the owner is asked to look at.

// draftFixBound is how long the Marshal has to publish a corrected draft
// before the Board asks the owner to step in.
var draftFixBound = 10 * time.Minute

// draftRejectState is the last refused draft not yet followed by an
// imported one.
type draftRejectState struct {
	mu   sync.Mutex
	mark draftRejectMark
}

// draftRejectMark is one refusal: when, on which watched run, at which
// stage and with which runtime-written reason.
type draftRejectMark struct {
	since                time.Time
	runID, stage, reason string
}

func (w *Workspace) markDraftRejected(runID, stage, reason string, now time.Time) {
	d := &w.draftReject
	d.mu.Lock()
	d.mark = draftRejectMark{since: now, runID: runID, stage: stage, reason: reason}
	d.mu.Unlock()
	w.requestRepaint()
}

// clearDraftRejected ends the refusal once a draft was imported or the
// owner discarded the handoff.
func (w *Workspace) clearDraftRejected() {
	d := &w.draftReject
	d.mu.Lock()
	had := !d.mark.since.IsZero()
	d.mark = draftRejectMark{}
	d.mu.Unlock()
	if had {
		w.requestRepaint()
	}
}

func (w *Workspace) draftRejectedNow() *draftRejectMark {
	if w.followsHost() {
		return w.attached.now().Faults.refusal()
	}
	d := &w.draftReject
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.mark.since.IsZero() {
		return nil
	}
	mark := d.mark
	return &mark
}

// overdue reports whether the Marshal has had longer than draftFixBound.
func (m *draftRejectMark) overdue(now time.Time) bool {
	return m != nil && now.Sub(m.since) > draftFixBound
}

// draftRejectNotice is what the Marshal chat is told. reason is only ever
// app.DraftRejectionReason's field path and rule; for the other stages it is
// empty and the notice points at the inbox note, which carries the redacted
// runtime reason. No draft text is repeated.
//
// The watcher took both handoff parts before judging them (the draft is
// kept as plan-draft.json.consumed, the pack moved under the run), so the
// corrected handoff is both again, then the marker.
func draftRejectNotice(reason string) string {
	text := marshalNotePrefix + "The runtime refused your plan draft"
	if reason != "" {
		text += ". Reason: " + reason + "."
	} else {
		text += "; read the reason in " + marshalInboxFile + "."
	}
	return text + " Fix what it names. The runtime took the draft and its plan pack, so write the whole plan pack again in " + app.MarshalPackRelativePath + "/ and the corrected " + marshalDraftRelativePath + ", read both back, then publish " + marshalDraftRelativePath + ".ready: the watcher imports it. The owner sees that you are fixing the plan."
}

// tellMarshalDraftRejected wakes the Marshal with the refusal through the
// runtime notice path (tellMarshalUnless, marshal_plan_stall.go), unless it has
// corrected the draft by the time it could read this.
func (w *Workspace) tellMarshalDraftRejected(text string) {
	w.tellMarshalUnless(text, w.untilNextDraft())
}

const draftRefusalPrefix = "Marshal can't offer plan approval"

// draftContextReadActivity is the owner's line while the planner reads the
// project context its resumed draft lacks.
const draftContextReadActivity = "Marshal is re-reading the project context before it offers plan approval."

// planningContextLine handles runtime context refusals that reach the Board
// through either a planning panel or the provider terminal.
func planningContextLine(reason string) (line string, ownerAction bool) {
	switch {
	case draftContextReread(reason),
		strings.Contains(reason, "this draft has no current project context read"):
		return draftContextReadActivity, false
	case !strings.Contains(reason, projectcontext.ErrReviewPending.Error()):
		return "", false
	}
	if _, detail, ok := strings.Cut(reason, projectcontext.RequiredMemoryDetail); ok {
		if id, _, ok := strings.Cut(detail, " "); ok && strings.HasPrefix(id, "MEM-") {
			if strings.Contains(detail, "is not confirmed by the owner") {
				return "Confirm " + id + " in the Web Board's Memory tab, then run /marshal plan on the Board.", true
			}
			return "The architecture's memory list needs updating for " + id + ". Run /marshal plan on the Board to refresh it.", true
		}
	}
	return architectureReviewNext, true
}

// draftNeedsContextRead reports whether a draft was refused only because
// the planner has not read the current project context for it.
func draftNeedsContextRead(err error) bool {
	if err == nil {
		return false
	}
	line, ownerAction := planningContextLine(err.Error())
	return errors.Is(err, projectcontext.ErrChanged) || line != "" && !ownerAction
}

// draftContextReread reports whether a draft refusal only means the project
// context changed (an Accept applied it, for one) and the planner re-reads
// it and resubmits by itself.
func draftContextReread(reason string) bool {
	return strings.Contains(reason, "REQUIRED_CONTEXT_CHANGED")
}

func draftRefusalActivity(reason string) string {
	if line, _ := planningContextLine(reason); line != "" {
		return line
	}
	switch {
	case strings.Contains(reason, "opencode reported no current model"):
		return draftRefusalPrefix + " because OpenCode has no worker model configured."
	}
	reason = strings.TrimSpace(reason)
	for _, prefix := range []string{"invalid input: ", "unavailable: ", "REQUIRED_CONTEXT_REVIEW_PENDING: "} {
		reason = strings.TrimPrefix(reason, prefix)
	}
	if reason == "" {
		return draftRefusalPrefix + ". The runtime couldn't verify the draft's planning evidence."
	}
	return draftRefusalPrefix + ". Reason: " + strings.TrimSuffix(reason, ".") + "."
}
