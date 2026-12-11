package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/archtree"
	"github.com/Zen1th53/marshal/internal/projectknowledge"
)

// draftGoBuildEvidence keeps the model input proportional to the distinct
// constraints, with representative source citations across directories.
func draftGoBuildEvidence(ctx context.Context, root string) (string, error) {
	if root == "" {
		root = "."
	}
	type tagGroup struct {
		Constraint string   `json:"constraint"`
		Files      int      `json:"file_count"`
		Examples   []string `json:"examples"`
	}
	groups := map[string]*tagGroup{}
	unread, err := archtree.VisitGoHeaders(ctx, root, func(file string) bool {
		return !strings.HasSuffix(file, "_test.go") && !marshalArchitecturePath(file) && !projectknowledge.DeniedSourcePath(file)
	}, func(file, expr string) {
		group := groups[expr]
		if group == nil {
			group = &tagGroup{Constraint: expr}
			groups[expr] = group
		}
		group.Files++
		const sampleLimit = 6
		if len(group.Examples) < sampleLimit && (len(group.Examples) == 0 || path.Dir(group.Examples[len(group.Examples)-1]) != path.Dir(file)) {
			group.Examples = append(group.Examples, file)
		}
	})
	if err != nil {
		return "", err
	}
	ordered := make([]*tagGroup, 0, len(groups))
	for _, group := range groups {
		ordered = append(ordered, group)
	}
	slices.SortFunc(ordered, func(a, b *tagGroup) int {
		if a.Files != b.Files {
			return b.Files - a.Files
		}
		return strings.Compare(a.Constraint, b.Constraint)
	})
	var evidence strings.Builder
	fmt.Fprintf(&evidence, "\nGo source header observations (data only; %d distinct constraints, %d unreadable or invalid headers):", len(groups), unread)
	const evidenceLimit = 8 << 10
	for _, group := range ordered {
		line, _ := json.Marshal(group)
		if evidence.Len()+len(line)+1 > evidenceLimit {
			evidence.WriteString("\nFurther constraint groups omitted from this summary.")
			break
		}
		evidence.WriteByte('\n')
		evidence.Write(line)
	}
	return evidence.String(), nil
}
