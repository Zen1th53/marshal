package router

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
)

type Router struct {
	mu       sync.RWMutex
	profiles []ModelProfile
}

func NewRouterWithProfiles(profiles []ModelProfile) *Router {
	p := make([]ModelProfile, len(profiles))
	copy(p, profiles)
	return &Router{
		profiles: p,
	}
}

type scoredProfile struct {
	profile ModelProfile
	score   float64
	reasons []string
}

func (r *Router) RankAdvanced(ctx context.Context, req RouteRequest) ([]RouteDecision, error) {
	r.mu.RLock()
	profiles := r.profiles
	r.mu.RUnlock()

	if len(profiles) == 0 {
		return nil, ErrNoProvider
	}

	disabledMap := make(map[string]bool)
	for _, d := range req.DisabledProviders {
		disabledMap[strings.ToLower(strings.TrimSpace(d))] = true
	}

	var hasContextMatch bool
	var hasCapabilityMatch bool
	var eligible []scoredProfile

	for _, p := range profiles {
		if !p.Available {
			continue
		}
		if disabledMap[strings.ToLower(p.Provider)] {
			continue
		}
		if req.PinProvider != "" && !strings.EqualFold(req.PinProvider, p.Provider) {
			continue
		}
		if req.PinModel != "" && !strings.EqualFold(req.PinModel, p.Model) {
			continue
		}
		if p.MaxContext < req.MinContext {
			continue
		}
		hasContextMatch = true

		if !hasAllCapabilities(p.Capabilities, req.RequiredCapabilities) {
			continue
		}
		hasCapabilityMatch = true

		score, reasons := scoreProfile(p, req)
		eligible = append(eligible, scoredProfile{
			profile: p,
			score:   score,
			reasons: reasons,
		})
	}

	if len(eligible) == 0 {
		if req.PinProvider != "" && disabledMap[strings.ToLower(req.PinProvider)] {
			return nil, ErrProviderDisabled
		}
		if !hasContextMatch && req.MinContext > 0 {
			return nil, ErrContextTooSmall
		}
		if !hasCapabilityMatch && len(req.RequiredCapabilities) > 0 {
			return nil, ErrCapabilityMismatch
		}
		return nil, ErrNoProvider
	}

	// Deterministic sorting: highest score first; tie-breakers: Provider asc, Model asc
	sort.Slice(eligible, func(i, j int) bool {
		if math.Abs(eligible[i].score-eligible[j].score) > 1e-6 {
			return eligible[i].score > eligible[j].score
		}
		if eligible[i].profile.Provider != eligible[j].profile.Provider {
			return eligible[i].profile.Provider < eligible[j].profile.Provider
		}
		return eligible[i].profile.Model < eligible[j].profile.Model
	})

	ranked := make([]RouteDecision, 0, len(eligible))
	for _, item := range eligible {
		ranked = append(ranked, RouteDecision{Provider: item.profile.Provider, Model: item.profile.Model, Score: math.Round(item.score*1000) / 1000, Reasons: item.reasons})
	}
	return ranked, nil
}

func hasAllCapabilities(candidateCaps, requiredCaps []string) bool {
	if len(requiredCaps) == 0 {
		return true
	}
	capMap := make(map[string]bool, len(candidateCaps))
	for _, cap := range candidateCaps {
		capMap[strings.ToLower(strings.TrimSpace(cap))] = true
	}
	for _, req := range requiredCaps {
		if !capMap[strings.ToLower(strings.TrimSpace(req))] {
			return false
		}
	}
	return true
}

func scoreProfile(p ModelProfile, req RouteRequest) (float64, []string) {
	// 1. Context headroom factor (weight: 0.30)
	headroom := 1.0
	if req.MinContext > 0 && p.MaxContext > 0 {
		headroom = float64(p.MaxContext-req.MinContext) / float64(p.MaxContext)
		if headroom < 0 {
			headroom = 0
		}
	}
	headroomFactor := headroom * 0.30

	// 2. Latency class factor (weight: 0.30)
	latencyFactor := 0.15
	switch strings.ToUpper(p.LatencyClass) {
	case "FAST":
		latencyFactor = 0.30
	case "LOW":
		latencyFactor = 0.25
	case "MEDIUM":
		latencyFactor = 0.15
	case "HIGH":
		latencyFactor = 0.05
	}

	// 3. Cost class factor (weight: 0.25)
	costFactor := 0.10
	switch strings.ToUpper(p.CostClass) {
	case "FREE":
		costFactor = 0.25
	case "LOW":
		costFactor = 0.20
	case "MEDIUM":
		costFactor = 0.15
	case "HIGH":
		costFactor = 0.05
	}

	// 4. Locality preference bonus (weight: 0.15)
	localityFactor := 0.0
	if req.PreferLocal && p.LocalOnly {
		localityFactor = 0.15
	} else if !req.PreferLocal && !p.LocalOnly {
		localityFactor = 0.10
	} else if p.LocalOnly {
		localityFactor = 0.05
	}

	totalScore := headroomFactor + latencyFactor + costFactor + localityFactor

	reasons := []string{
		fmt.Sprintf("context_headroom=%.2f (contrib=%.3f)", headroom, headroomFactor),
		fmt.Sprintf("latency=%s (contrib=%.3f)", p.LatencyClass, latencyFactor),
		fmt.Sprintf("cost=%s (contrib=%.3f)", p.CostClass, costFactor),
		fmt.Sprintf("locality_bonus=%.3f", localityFactor),
	}

	return totalScore, reasons
}
