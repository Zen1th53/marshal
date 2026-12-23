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
type manualReviewProviderKey struct{}

// WithManualReviewProvider carries the owner's choice for this review only.
func WithManualReviewProvider(ctx context.Context, provider string) context.Context {
	return context.WithValue(ctx, manualReviewProviderKey{}, provider)
}

func ManualReviewProvider(ctx context.Context) string {
	provider, _ := ctx.Value(manualReviewProviderKey{}).(string)
	return provider
}

func reviewProviderPin(ctx context.Context, settings marshal.Settings) string {
	if provider := ManualReviewProvider(ctx); provider != "" && requestedReview(ctx) {
		return provider
	}
	return settings.EffectiveReviewProvider()
}

func (s *MarshalService) reviewWithProvider(ctx context.Context, preferOther, role string, task marshal.Task, handin marshal.HandIn, control marshal.Control) (marshal.Review, string, error) {
	label := "primary reviewer"
	if role == "cross-review" {
		label = "independent reviewer"
	}
	selection := roleSelection{service: s, role: label}
	return s.runtime.routeHandInReview(ctx, s, preferOther, label, task, handin, &selection, func(provider, modelID string) (marshal.Review, error) {
		cli := s.knowledgeRoleCLI(provider, s.Repository)
		cli.roleModel = modelID
		s.warnRoleModel(label, provider, modelID)
		cli.beforeReviewLaunch = func(ctx context.Context) error {
			settings, err := s.reviewSettings(ctx)
			if err != nil {
				return err
			}
			pin := reviewProviderPin(ctx, settings)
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
		s.noteRoleStarted("The "+label+" of "+task.PlanTaskID, provider, modelID)
		review, err := cli.Review(ctx, task, handin, control)
		review.Reviewer = role + ":" + provider
		review.SessionID, review.FreshSession = cli.ConversationID, true
		review.Model = modelID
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
				blocked.limit = true
				blocked.cause, err = err, blocked
			}
		}
		return review, err
	})
}

func (s *MarshalService) isPrimaryReview(review marshal.Review) bool {
	return review.Reviewer == s.Reviewer || strings.HasPrefix(review.Reviewer, "marshal:")
}
