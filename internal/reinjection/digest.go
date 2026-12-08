package reinjection

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/model"
)

// ComputeConstraintsDigest calculates a deterministic canonical SHA-256 digest
// over all active constraints and do-not-do rules.
func ComputeConstraintsDigest(constraints []model.Constraint, doNotDo []string) string {
	// 1. Sort constraints by ID for deterministic ordering
	sorted := make([]model.Constraint, len(constraints))
	copy(sorted, constraints)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].ID < sorted[j].ID
	})

	h := sha256.New()

	for _, c := range sorted {
		normID := strings.TrimSpace(c.ID)
		normScope := strings.ToLower(strings.TrimSpace(c.Scope))
		normStmt := strings.TrimSpace(c.Text)
		normSource := strings.TrimSpace(c.Source)
		isHardStr := "false"
		if c.IsHard {
			isHardStr = "true"
		}

		line := fmt.Sprintf("constraint:%s|%s|%s|%s|%s\n", normID, normScope, normStmt, normSource, isHardStr)
		h.Write([]byte(line))
	}

	// 2. Sort and hash do-not-do rules
	sortedDND := make([]string, len(doNotDo))
	copy(sortedDND, doNotDo)
	sort.Strings(sortedDND)

	for _, rule := range sortedDND {
		normRule := strings.TrimSpace(rule)
		line := fmt.Sprintf("do_not_do:%s\n", normRule)
		h.Write([]byte(line))
	}

	return fmt.Sprintf("sha256:%s", hex.EncodeToString(h.Sum(nil)))
}
