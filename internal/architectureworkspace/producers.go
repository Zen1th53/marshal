package architectureworkspace

import (
	"sort"
	"strings"
	"time"
)

func compactAnchors(in []string) []string {
	out := []string{}
	for _, id := range in {
		if len(out) == 0 || out[len(out)-1] != id {
			out = append(out, id)
		}
	}
	return out
}

// WithProvenance binds each observation to a replayable producer delivery.
func WithProvenance(findings []Finding, p Provenance) []Finding {
	for i := range findings {
		findings[i].Provenance = []Provenance{p}
		findings[i].EvidenceAt = p.ObservedAt
	}
	return findings
}

// DesignReview retains free-form critique as advisory text on an explicit scope.
// It does not interpret prose as a passing verdict or executable evidence.
func DesignReview(text string, p Provenance) []Finding {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return WithProvenance([]Finding{{Kind: "design-review", Source: "design-review", Title: strings.TrimSpace(text), Anchors: []string{"area:"}, Severity: "warning", Status: "open"}}, p)
}

// MergeObservation preserves owner work for replayed deliveries. A newly observed
// failure reopens a closed finding; absence from a partial run never closes one.
func MergeObservation(old, next Finding) Finding {
	if len(next.Provenance) == 0 {
		next.Status = old.Status
		if old.Status == "fixed" || old.Status == "verified" {
			next.Evidence = old.Evidence
			next.EvidenceAt = old.EvidenceAt
			next.EvidenceRevision = old.EvidenceRevision
		}
		next.Provenance = old.Provenance
		return next
	}
	seen := map[string]bool{}
	merged := append([]Provenance(nil), old.Provenance...)
	fresh := false
	for _, p := range old.Provenance {
		seen[p.Delivery] = true
	}
	for _, p := range next.Provenance {
		if !seen[p.Delivery] {
			seen[p.Delivery] = true
			merged = append(merged, p)
			// Late deliveries cannot undo more recent closure evidence.
			at, err := time.Parse(time.RFC3339Nano, p.ObservedAt)
			closedAt, closedErr := time.Parse(time.RFC3339Nano, old.EvidenceAt)
			if p.ObservedAt == "" || closedErr != nil || (err == nil && at.After(closedAt)) {
				fresh = true
			}
		}
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Delivery < merged[j].Delivery })
	if !fresh {
		old.Provenance = merged
		return old
	}
	next.Provenance = merged
	next.Status = old.Status
	if old.Status == "fixed" || old.Status == "verified" {
		next.Status = "open"
	}
	return next
}

// RefreshFindings resolves historical aliases and exposes uncertainty separately
// from the owner's lifecycle disposition. Missing anchors remain visible at root.
func (r *Records) RefreshFindings() {
	for id, f := range r.Findings {
		f.Stale = false
		f.StaleReason = ""
		for i, anchor := range f.Anchors {
			e, ok := r.Resolve(anchor)
			if !ok || e.Tombstone {
				f.Stale = true
				f.StaleReason = "Anchor removed or unresolved"
				continue
			}
			f.Anchors[i] = e.ID
			stale := f.EvidenceRevision == 0 || f.EvidenceRevision < e.ChangedRevision
			if f.EvidenceAt != "" {
				evidence, err := time.Parse(time.RFC3339Nano, f.EvidenceAt)
				changed, changeErr := time.Parse(time.RFC3339Nano, e.ChangedAt)
				stale = err != nil || changeErr != nil || evidence.Before(changed)
			}
			if stale && f.StaleReason == "" {
				f.Stale = true
				f.StaleReason = "Evidence predates the anchor's last change or has unknown freshness"
			}
		}
		r.Findings[id] = f
	}
}
