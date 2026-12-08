package optimization

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

func digest(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

// Governance is the set of hard boundaries optimization operates inside.
// These come from policy, never from learning, and Process 08 cannot edit them.
type Governance struct {
	// MaxCanaryExposure caps how much traffic one canary may take.
	MaxCanaryExposure float64
}

// ValidateCandidate rejects a malformed candidate before governance sees it.
func ValidateCandidate(c Candidate) error {
	if strings.TrimSpace(c.ID) == "" {
		return fmt.Errorf("%w: candidate id", ErrInvalid)
	}
	if strings.TrimSpace(c.Hypothesis) == "" {
		return fmt.Errorf("%w: candidate hypothesis", ErrInvalid)
	}
	if strings.TrimSpace(c.Provenance) == "" {
		return fmt.Errorf("%w: candidate provenance", ErrInvalid)
	}
	if !ValidDimension(c.Dimension) {
		return fmt.Errorf("%w: candidate dimension", ErrInvalid)
	}
	return nil
}

// VerifyPromotion reports whether a promotion record still matches its digest,
// so a decision altered after the fact is detectable.
func (r PromotionRecord) Verify() error {
	want := r.Digest
	if want == "" {
		return fmt.Errorf("%w: missing digest", ErrInvalid)
	}
	r.Digest = ""
	got, err := digest(r)
	if err != nil {
		return err
	}
	if got != want {
		return ErrTampered
	}
	return nil
}

// NewCycle builds a digested optimization cycle bound to one exact Process 07
// state.
func NewCycle(c Cycle, now time.Time) (Cycle, error) {
	if strings.TrimSpace(c.ID) == "" {
		return Cycle{}, fmt.Errorf("%w: cycle id", ErrInvalid)
	}
	if !c.Binding.Valid() {
		return Cycle{}, fmt.Errorf("%w: Process 07 entry binding", ErrInvalid)
	}
	if strings.TrimSpace(c.Provenance) == "" {
		return Cycle{}, fmt.Errorf("%w: cycle provenance", ErrInvalid)
	}
	if len(c.Objectives) == 0 {
		return Cycle{}, fmt.Errorf("%w: cycle declares no objectives", ErrInvalid)
	}
	for _, cand := range c.Candidates {
		if err := ValidateCandidate(cand); err != nil {
			return Cycle{}, err
		}
	}
	c.CreatedAt = now
	c.UpdatedAt = now
	if c.Version <= 0 {
		c.Version = 1
	}
	sort.Strings(c.ExperimentRefs)
	sort.Strings(c.BlockedOptimization)
	c.Digest = ""
	d, err := digest(c)
	if err != nil {
		return Cycle{}, err
	}
	c.Digest = d
	return c, nil
}

// Verify reports whether a stored cycle still matches its digest.
func (c Cycle) Verify() error {
	want := c.Digest
	if want == "" {
		return fmt.Errorf("%w: missing digest", ErrInvalid)
	}
	c.Digest = ""
	got, err := digest(c)
	if err != nil {
		return err
	}
	if got != want {
		return ErrTampered
	}
	return nil
}
