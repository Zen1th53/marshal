package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

var ErrOwnerDeliveryRequired = errors.New("Auto delivery requires the owner's Deliver card after the final check")

var errOwnerDeliveryChanged = errors.New("the run changed while delivery was waiting")

func OwnerDeliveryRequired(run marshal.Run) bool {
	return (isExtremeBuild || run.OwnerDeliveryException != "") && run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto
}

type pendingOwnerDelivery struct {
	request permission.Request
	ready   chan struct{}
	mu      sync.Mutex
	actor   string
}

func (s *MarshalService) deliveryQueue() *sync.Map {
	if s.runtime != nil {
		return &s.runtime.ownerDeliveries
	}
	return s.ownerDeliveries
}

func (s *MarshalService) beginOwnerDelivery(ctx context.Context, runID string, run marshal.Run, revision int64, branch, before, head string) (*pendingOwnerDelivery, error) {
	if s.deliveryQueue() == nil {
		return nil, ErrOwnerDeliveryRequired
	}
	stats, err := gitMarshal(ctx, s.Repository, "diff", "--shortstat", "--no-ext-diff", "--no-textconv", before, head, "--")
	if err != nil {
		return nil, err
	}
	stats = strings.TrimSpace(stats)
	if stats == "" {
		stats = "no file changes"
	}

	reviewed := "yes"
	crossReview := run.EffectiveReviewPolicy().CrossReview != marshal.CrossReviewOff
	var titles, leftOut []string
	for _, task := range run.Tasks {
		if task.State != marshal.Merged {
			continue
		}
		if task.OwnerWork != nil && task.OwnerWork.LeftOut != "" {
			leftOut = append(leftOut, task.OwnerWork.LeftOut)
		}
		title := strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				return ' '
			}
			return r
		}, task.Title)), " ")
		if title == "" {
			title = task.PlanTaskID
		}
		if chars := []rune(title); len(chars) > 75 {
			title = string(chars[:75]) + "…"
		}
		titles = append(titles, title)
		review, err := s.Store.GetMarshalReview(ctx, runID, task.PlanTaskID, MarshalReviewAttempt(task))
		if err != nil || review.Value.Verdict != marshal.VerdictAccept || review.Value.Reviewer == "" ||
			(crossReview &&
				(review.Value.Independent == nil || review.Value.Independent.Verdict != marshal.VerdictAccept)) {
			reviewed = "no"
		}
	}
	if len(titles) == 0 {
		reviewed = "no"
	}
	changes := "What changed · " + stats
	if len(titles) > 0 {
		changes += " · " + titles[0]
		if len(titles) > 1 {
			changes += fmt.Sprintf(" and %d more tasks", len(titles)-1)
		}
	}
	for _, files := range leftOut {
		changes += " · " + files
	}
	id, err := model.NewID("deliver-")
	if err != nil {
		return nil, err
	}
	final, integrated := "Final check passed", "Integrated checks passed."
	if run.FinalCheckSkipped {
		final = finalChecksNotRunText(run)
		integrated = final
	}
	req := permission.Request{
		OwnerConfirmation: true,
		Kind:              permission.OwnerDeliveryKind, Object: branch, Who: "MARSHAL", RunID: runID,
		Scope: changes, Reason: "Reviewed · " + reviewed + "  •  " + final,
		ApprovalBinding: fmt.Sprintf("%s %s %s %d %s", run.ApprovalScopeDigest, before, head, revision, id),
		Detail:          before,
	}
	if ownerExceptionForHead(run, head) {
		req.Reason = "Deliver anyway · The final check refused this result after two fixes. " + integrated
		if run.FinalFixStopped() {
			req.Reason = "Deliver anyway · The fix reached its rework limit. Deliver the refused result without the unfinished fix. " + integrated
		}
	}
	pending := &pendingOwnerDelivery{request: req, ready: make(chan struct{})}
	if _, exists := s.deliveryQueue().LoadOrStore(runID, pending); exists {
		return nil, model.ErrConflict
	}
	return pending, nil
}

func (s *MarshalService) waitOwnerDelivery(ctx context.Context, pending *pendingOwnerDelivery, revision int64) (string, error) {
	runID := pending.request.RunID
	for {
		if _, err := s.waitRunChange(ctx, runID, pending.ready); err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		current, rev, err := s.load(ctx, runID)
		if err != nil {
			return "", err
		}
		if rev != revision {
			return "", errOwnerDeliveryChanged
		}
		if s.pauseHolds(runID, current) {
			return "", errors.New("delivery stopped because the owner paused the run")
		}
		select {
		case <-pending.ready:
			return pending.actor, nil
		default:
		}
	}
}

func (p *pendingOwnerDelivery) confirmed() bool {
	select {
	case <-p.ready:
		return true
	default:
		return false
	}
}

// OwnerDeliveryStatus returns the verified request and whether the owner has
// confirmed it. The request remains visible here while the close is in progress.
func (r *Runtime) OwnerDeliveryStatus(runID string) (permission.Request, bool) {
	if value, ok := r.ownerDeliveries.Load(runID); ok {
		pending := value.(*pendingOwnerDelivery)
		return pending.request, pending.confirmed()
	}
	return permission.Request{}, false
}

// PendingOwnerDeliveries projects the live verified requests into the owner inbox.
func (r *Runtime) PendingOwnerDeliveries() []permission.Request {
	var requests []permission.Request
	r.ownerDeliveries.Range(func(_, value any) bool {
		pending := value.(*pendingOwnerDelivery)
		if !pending.confirmed() {
			requests = append(requests, pending.request)
		}
		return true
	})
	return requests
}

// ConfirmOwnerDelivery accepts one decision on the exact card from local
// owner control. The verification operation keeps custody of the Git effect.
func (r *Runtime) ConfirmOwnerDelivery(ctx context.Context, req permission.Request, source string) error {
	p, ok := auth.LocalFromContext(ctx)
	if !ok || ctx.Value(localControlKey{}) != r || p.ProjectID() != r.ProjectIdentity() {
		return authz.ErrDenied
	}
	value, ok := r.ownerDeliveries.Load(req.RunID)
	if !ok {
		return model.ErrNotFound
	}
	pending := value.(*pendingOwnerDelivery)
	pending.mu.Lock()
	defer pending.mu.Unlock()
	if pending.actor != "" || pending.request != req {
		return model.ErrConflict
	}
	if err := r.CommandPermission(ctx, req, true, source); err != nil {
		return err
	}
	pending.actor = p.ID()
	close(pending.ready)
	return nil
}
