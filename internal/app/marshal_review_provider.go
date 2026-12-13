package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

type primaryReviewProviderKey struct{}

func (s *MarshalService) reviewWithProvider(ctx context.Context, preferOther, role string, task marshal.Task, handin marshal.HandIn, control marshal.Control) (marshal.Review, string, error) {
	return s.runtime.crossReviewFailover(ctx, s, preferOther, task, handin, func(provider string) (marshal.Review, error) {
		cli := s.knowledgeRoleCLI(provider, s.Repository)
		var modelID string
		cli.beforeReviewLaunch = func(ctx context.Context) error {
			settings, err := s.reviewSettings(ctx)
			if err != nil {
				return err
			}
			pin := settings.EffectiveReviewProvider()
			if !settings.ProviderEnabled(provider) || pin != "any" && pin != provider || !s.runtime.reviewProviderHasRoom(provider, modelID) {
				return fmt.Errorf("%w: %s is no longer available for this review", model.ErrUnavailable, provider)
			}
			return nil
		}
		if err := cli.beforeReviewLaunch(ctx); err != nil {
			return marshal.Review{}, err
		}
		if provider == "opencode" || provider == "agy" {
			id, err := s.offeredReviewModel(ctx, cli)
			if err != nil {
				return marshal.Review{}, err
			}
			modelID = id
			cli.TurnModel = func(context.Context, string) string { return id }
		}
		review, err := cli.Review(ctx, task, handin, control)
		review.Reviewer = role + ":" + provider
		review.SessionID, review.FreshSession = cli.ConversationID, true
		return review, err
	})
}

// offeredReviewModel pins an offered model so the same ID governs quota
// admission and launch. OpenCode reviews are limited to free Zen models.
func (s *MarshalService) offeredReviewModel(ctx context.Context, cli *MarshalCLI) (string, error) {
	catalog, err := s.workerCatalog(ctx, cli.Provider)
	if err != nil {
		return "", fmt.Errorf("%w: cannot list review models for %s: %v", model.ErrUnavailable, cli.Provider, err)
	}
	preferred := cli.turnModel(ctx)
	var first string
	var agyCandidates []string
	for _, entry := range catalog.Models {
		if cli.Provider == "opencode" {
			if !strings.HasPrefix(entry.ID, "opencode/") || !strings.HasSuffix(entry.ID, "-free") {
				continue
			}
		} else if !strings.HasPrefix(entry.ID, "gemini-") && !strings.HasPrefix(entry.ID, "claude-") {
			continue
		}
		if !s.runtime.reviewProviderHasRoom(cli.Provider, entry.ID) {
			continue
		}
		if entry.ID == preferred {
			return entry.ID, nil
		}
		if cli.Provider == "agy" {
			agyCandidates = append(agyCandidates, entry.ID)
		}
		if first == "" {
			first = entry.ID
		}
	}
	if first == "" {
		return "", fmt.Errorf("%w: %s offers no eligible review model with room", model.ErrUnavailable, cli.Provider)
	}
	if cli.Provider == "agy" && s.runtime != nil {
		selected, ok := s.runtime.agyQuotaModel(preferred, agyCandidates, time.Now())
		if !ok {
			return "", fmt.Errorf("%w: %w", model.ErrUnavailable, errAgyGroupLimit)
		}
		if slices.Contains(agyCandidates, selected) {
			return selected, nil
		}
	}
	return first, nil
}

func (s *MarshalService) isPrimaryReview(review marshal.Review) bool {
	return review.Reviewer == s.Reviewer || strings.HasPrefix(review.Reviewer, "marshal:")
}
