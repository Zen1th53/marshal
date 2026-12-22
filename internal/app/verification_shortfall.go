package app

import (
	"fmt"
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
	var lines []string
	for _, claim := range session.Claims {
		var why []string
		for _, id := range claim.EvidenceIDs {
			ev, ok := byID[id]
			if !ok || ev.Status == verification.StatusPass || ev.Status == verification.StatusCouldNotRun && !ev.Status.Holds() {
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
		lines = append(lines, "Not accepted: "+what+" — "+strings.Join(why, "; ")+".")
	}
	return lines
}

func shortfallWhy(ev verification.Evidence) string {
	if r := strings.Join(strings.Fields(ev.Reason), " "); r != "" {
		return strings.TrimRight(r, ".")
	}
	if len(ev.Command) > 0 && ev.Status == verification.StatusCouldNotRun {
		return "the check `" + strings.Join(ev.Command, " ") + "` was not run"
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
