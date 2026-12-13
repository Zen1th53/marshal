package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

type primaryReviewProviderKey struct{}

func (s *MarshalService) reviewWithProvider(ctx context.Context, preferOther, role string, task marshal.Task, handin marshal.HandIn, control marshal.Control) (marshal.Review, string, error) {
	label := "primary reviewer"
	if role == "cross-review" {
		label = "independent reviewer"
	}
	selectModel := func(ctx context.Context, settings marshal.Settings, provider string) (string, error) {
		cli := s.knowledgeRoleCLI(provider, s.Repository)
		return s.selectRoleModel(ctx, settings, label, provider, cli.ownerTurnModel(ctx), "", nil)
	}
	return s.runtime.routeHandInReview(ctx, s, preferOther, label, task, handin, selectModel, func(provider, modelID string) (marshal.Review, error) {
		cli := s.knowledgeRoleCLI(provider, s.Repository)
		cli.roleModel = modelID
		s.warnRoleModel(label, provider, cli.ownerTurnModel(ctx))
		cli.beforeReviewLaunch = func(ctx context.Context) error {
			settings, err := s.reviewSettings(ctx)
			if err != nil {
				return err
			}
			pin := settings.EffectiveReviewProvider()
			if pin != "any" && pin != provider {
				return fmt.Errorf("%w: %s is no longer available for this review", model.ErrUnavailable, provider)
			}
			if blocked := s.runtime.reviewAdmission(settings, provider, modelID); blocked != nil {
				return blocked
			}
			return nil
		}
		if err := cli.beforeReviewLaunch(ctx); err != nil {
			return marshal.Review{}, err
		}
		review, err := cli.Review(ctx, task, handin, control)
		review.Reviewer = role + ":" + provider
		review.SessionID, review.FreshSession = cli.ConversationID, true
		if requestedReview(ctx) {
			var disabled *ProviderDisabledError
			switch {
			case errors.As(err, &disabled):
				err = reviewUnavailable(provider, "switched off in project settings", time.Time{}, err)
			case errors.Is(err, errAgyGroupLimit):
				blocked := s.runtime.reviewRoomError(provider, modelID)
				if blocked.wait.ResetAt.IsZero() {
					now := time.Now()
					if delay, known := parseCooldownFound(providerLimitText(err.Error()), now); known {
						blocked.wait.ResetAt = now.Add(delay)
					}
				}
				blocked.cause, err = err, blocked
			}
		}
		return review, err
	})
}

func (s *MarshalService) isPrimaryReview(review marshal.Review) bool {
	return review.Reviewer == s.Reviewer || strings.HasPrefix(review.Reviewer, "marshal:")
}
