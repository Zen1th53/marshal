package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/verification"
)

// verificationFailedPause is the resumable stop for a final check that ran and
// did not pass. It says in plain words which goal criteria were not accepted
// and why, as the producers recorded it; the bare decision code goes to Detail.
func verificationFailedPause(session verification.Session, result verification.Decision) marshal.Pause {
	reason := marshal.VerificationNotAccepted
	lines := verificationShortfalls(session)
	if len(lines) > 0 {
		reason += " " + strings.Join(lines, " ")
	}
	return marshal.Pause{RefusedPoints: lines, Reason: reason, Resolutions: []string{marshal.VerificationNotAcceptedNext}, ResumeState: marshal.Verifying, Code: marshal.CodeVerificationFailed, Action: marshal.PauseResume, Detail: "verification failed: " + string(result)}
}

// A check-only verifier may record failed command IDs without claims.
// Resolve those IDs against the exact checks on the run.
func refusedIntegration(run marshal.Run, head string, session verification.Session, result verification.Decision) marshal.Pause {
	p := verificationFailedPause(session, result)
	p.RefusedHead = head
	if result != verification.VerificationFailed && result != verification.PartiallySatisfied {
		p.RefusedPoints = nil
		return p
	}
	if len(p.RefusedPoints) == 0 {
		for _, task := range run.Tasks {
			for i, check := range task.Checks {
				id := fmt.Sprintf("%s#%d", task.PlanTaskID, i)
				status := session.RequiredChecks[id]
				if status == verification.StatusFail || status == verification.StatusCouldNotRun && status.Holds() {
					why := "the check `" + check.Command + "` did not pass"
					if status == verification.StatusCouldNotRun {
						why = "the check was not run: " + strings.TrimSuffix(session.NotRunReasons[id], ".")
					}
					point := "Not accepted: " + strings.Join(check.Criteria, ", ") + " — " + why + "."
					p.RefusedPoints = append(p.RefusedPoints, point)
					p.Reason += " " + point
				}
			}
		}
	}
	return p
}

// verificationShortfalls lists each claim whose evidence did not pass, as
// "Not accepted: <criterion> — <reason>." in the session's claim order.
func verificationShortfalls(session verification.Session) []string {
	byID := make(map[string]verification.Evidence, len(session.Evidence))
	for _, ev := range session.Evidence {
		byID[ev.ID] = ev
	}
	scopes := make([]string, 0, len(session.Claims))
	for _, claim := range session.Claims {
		scopes = append(scopes, strings.TrimSpace(strings.Join(claim.SemanticScope, "; ")))
	}
	type point struct {
		what string
		why  []string
	}
	var points []point
	for _, claim := range session.Claims {
		var why []string
		for _, id := range claim.EvidenceIDs {
			ev, ok := byID[id]
			if !ok || ev.Status == verification.StatusPass || ev.Status == verification.StatusCouldNotRun && !ev.Status.Holds() || session.SkipAccepted(ev) {
				continue
			}
			why = append(why, shortfallWhy(ev))
		}
		if len(why) == 0 {
			continue
		}
		what := strings.TrimSpace(strings.Join(claim.SemanticScope, "; "))
		if what == "" {
			what = claim.CriterionID
		}
		what = refusedCriterion(what, scopes)
		i := slices.IndexFunc(points, func(p point) bool { return p.what == what })
		if i < 0 {
			i = len(points)
			points = append(points, point{what: what})
		}
		for _, reason := range why {
			if !slices.Contains(points[i].why, reason) {
				points[i].why = append(points[i].why, reason)
			}
		}
	}
	var lines []string
	for _, p := range points {
		lines = append(lines, "Not accepted: "+p.what+" — "+strings.Join(p.why, "; ")+".")
	}
	return lines
}

// refusedCriterion is the criterion behind what. A fix task's criterion is an
// earlier refused point with its reason; repeating that whole point would nest
// one refusal in the next each round.
func refusedCriterion(what string, scopes []string) string {
	const refused = "Not accepted: "
	text := what
	for strings.HasPrefix(text, refused) {
		text = strings.TrimPrefix(text, refused)
	}
	if text == what {
		return what
	}
	// The run's own criteria say where the criterion ends and the old reason
	// begins; the longest one wins.
	best := ""
	for _, scope := range scopes {
		if len(scope) > len(best) && strings.HasPrefix(text, scope+" — ") {
			best = scope
		}
	}
	if best != "" {
		return best
	}
	if rule, _, ok := strings.Cut(text, `" — `); ok && strings.HasPrefix(rule, `the architecture rule "`) {
		return rule + `"`
	}
	return text
}

func shortfallWhy(ev verification.Evidence) string {
	if r := strings.Join(strings.Fields(ev.Reason), " "); r != "" {
		return strings.TrimRight(r, ".")
	}
	if len(ev.Command) > 0 && ev.Status == verification.StatusCouldNotRun {
		return "the check `" + strings.Join(ev.Command, " ") + "` was not run"
	}
	if len(ev.Command) > 0 && ev.Status == verification.StatusSkipped {
		return "the check `" + strings.Join(ev.Command, " ") + "` was skipped, and its record does not match the checked version"
	}
	if len(ev.Command) > 0 {
		return "the check `" + strings.Join(ev.Command, " ") + "` did not pass"
	}
	switch ev.Status {
	case verification.StatusUnknown:
		return "the independent check could not confirm it"
	case verification.StatusFail:
		return "the independent check found it not met"
	}
	return "its evidence is " + strings.ToLower(string(ev.Status))
}
