//go:build !governed

package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// preexistingPrefix opens the reason of an assessment the final check counts
// as a pre-existing finding: a rule the source breaks only in lines this run
// did not change.
const preexistingPrefix = "Pre-existing, not changed by this run: "

// architectureRunChangedLines are the line ranges, in the reviewed head, that
// the run changed since its base commit: what "introduced by the run" means
// for the final check, as undeclared uses are judged for architecture drift.
func architectureRunChangedLines(ctx context.Context, workspace, base, head string) (map[string][][2]int, error) {
	out, err := gitMarshalStdout(ctx, workspace, "diff", "-U0", "--no-color", "--no-ext-diff", "--no-renames", base, head, "--")
	if err != nil {
		return nil, err
	}
	return parseChangedLines(out), nil
}

// parseChangedLines reads the new-side line ranges of a -U0 unified diff.
func parseChangedLines(diff string) map[string][][2]int {
	changed := map[string][][2]int{}
	file := ""
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++ "):
			file = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")
			if file == "/dev/null" {
				file = ""
			}
		case strings.HasPrefix(line, "@@ ") && file != "":
			fields := strings.Fields(line)
			if len(fields) < 3 || !strings.HasPrefix(fields[2], "+") {
				continue
			}
			startText, countText, hasCount := strings.Cut(strings.TrimPrefix(fields[2], "+"), ",")
			start, err := strconv.Atoi(startText)
			if err != nil {
				continue
			}
			count := 1
			if hasCount {
				if count, err = strconv.Atoi(countText); err != nil {
					continue
				}
			}
			if count == 0 {
				// A pure deletion touches the line it follows.
				changed[file] = append(changed[file], [2]int{start, start + 1})
				continue
			}
			changed[file] = append(changed[file], [2]int{start, start + count - 1})
		}
	}
	return changed
}

// markPreexistingAssessments turns a FAIL of a project rule (an invariant, a
// prohibited change or a required memory record) into a pre-existing finding
// when every source line it cites lies outside what the run changed: the
// final check judges the goal's change, and old code the run never touched
// does not block delivery. Such a finding stays visible: its reason says so
// and it is returned for the owner. An assessment that cites no source line,
// or any changed line, is left as the checker gave it.
func markPreexistingAssessments(assessments []requiredArchitectureAssessment, changed map[string][][2]int) []requiredArchitectureAssessment {
	var found []requiredArchitectureAssessment
	for i, a := range assessments {
		if a.Status != "FAIL" {
			continue
		}
		kind, _, _ := strings.Cut(a.ObligationID, ":")
		if kind != "invariant" && kind != "prohibited" && kind != "memory" {
			continue
		}
		cited, touched := false, false
		for _, ref := range a.EvidenceRefs {
			cite, ok := archconform.ParseCite(ref)
			if !ok || cite.Start == 0 {
				continue
			}
			cited = true
			end := cite.End
			if end < cite.Start {
				end = cite.Start
			}
			for _, r := range changed[cite.Path] {
				if cite.Start <= r[1] && r[0] <= end {
					touched = true
				}
			}
		}
		if !cited || touched {
			continue
		}
		assessments[i].Status = "PASS"
		reason := preexistingPrefix + a.Reason
		for len(reason) > 2000 {
			_, size := utf8.DecodeLastRuneInString(reason)
			reason = reason[:len(reason)-size]
		}
		assessments[i].Reason = reason
		found = append(found, a)
	}
	return found
}

// reportPreexistingFindings tells the owner, in the Activity, which project
// rules old code breaks that this run did not touch, and records them as an
// event.
func (r *Runtime) reportPreexistingFindings(ctx context.Context, c projectcontext.Contract, found []requiredArchitectureAssessment) {
	if r == nil || len(found) == 0 {
		return
	}
	lines := make([]string, 0, len(found))
	for _, a := range found {
		lines = append(lines, architectureObligationText(c, a.ObligationID)+": "+strings.TrimSpace(a.Reason))
	}
	if r.store != nil {
		now := time.Now().UTC()
		_ = r.store.AppendEvent(ctx, nil, model.Event{ID: fmt.Sprintf("architecture-preexisting-finding-%d", now.UnixNano()), Type: "ARCHITECTURE_PREEXISTING_FINDING", ProjectID: r.ProjectID(), Timestamp: now, Data: map[string]any{"findings": lines}})
	}
	if service := r.Marshal(); service != nil && service.RecordActivity != nil {
		service.RecordActivity("Found in code this run did not change (not blocking delivery): " + strings.Join(lines, "; "))
	}
}

// canonicalArchitectureAssessments keeps the checker's assessments of the
// canonical obligations, first one per obligation, and drops assessments of
// anything else. A missing obligation stays missing, so an incomplete
// verdict is still refused.
func canonicalArchitectureAssessments(assessments []requiredArchitectureAssessment, obligations []string) []requiredArchitectureAssessment {
	want := make(map[string]bool, len(obligations))
	for _, id := range obligations {
		want[id] = true
	}
	seen := map[string]bool{}
	out := make([]requiredArchitectureAssessment, 0, len(assessments))
	for _, a := range assessments {
		if !want[a.ObligationID] || seen[a.ObligationID] {
			continue
		}
		seen[a.ObligationID] = true
		out = append(out, a)
	}
	return out
}
