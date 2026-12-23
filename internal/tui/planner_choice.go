package tui

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/doctor"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/usage"
)

// A single installed planner can skip the question only with positive evidence.
func needsPlannerChoice(cands []pickerCand) bool {
	return len(cands) > 1 || len(cands) == 1 && !cands[0].out && !cands[0].disabled && (!cands[0].confirmed || !cands[0].canPlan())
}

// readyPlanners is every engine that can be the Marshal now, in plannerRank.
func readyPlanners(cands []pickerCand) []string {
	var ready []string
	for _, c := range cands {
		if c.canPlan() {
			ready = append(ready, c.provider)
		}
	}
	return plannerRank(ready)
}

// plannerQuestion is the choice of the Marshal while it is the owner's. over is
// the saved engine that cannot work now, "" at the first choice, and why says so.
type plannerQuestion struct {
	asked     bool
	over, why string
}

// askPlanner leaves the choice of the Marshal to the owner. Until it is made,
// nothing is chosen for them and the saved engine stays saved.
func (w *Workspace) askPlanner(q plannerQuestion) {
	w.v2m.mu.Lock()
	w.v2m.question = q
	w.v2m.mu.Unlock()
}

// leavePlannerToOwner keeps a saved engine that cannot run from blocking the
// start while another one is installed: the launch then asks who goes on.
func leavePlannerToOwner(report doctor.Report, root string) {
	saved := project.SavedPlanner(root)
	if saved == "" || !slices.ContainsFunc(app.MarshalPickOrder(), func(p string) bool {
		_, err := project.FindBinary(p)
		return p != saved && err == nil
	}) {
		return
	}
	for i, r := range report.Results {
		if r.Name == "execution.readiness" && r.Verdict == doctor.Fail && strings.HasPrefix(r.Detail, "Your planner ") {
			report.Results[i].Verdict = doctor.Degraded
		}
	}
}

// plannerAsked is the open question who the Marshal is. Another saved engine
// answers it.
func (w *Workspace) plannerAsked() plannerQuestion {
	w.v2m.mu.Lock()
	q := w.v2m.question
	w.v2m.mu.Unlock()
	if q.asked && project.SavedPlanner(w.providerRoot()) != q.over {
		return plannerQuestion{}
	}
	return q
}

// sayPlanner tells the owner which engine Marshal took by itself: in Activity,
// and in this window at its next paint.
func (w *Workspace) sayPlanner(chosen string, cands []pickerCand) {
	text := plannerSentence(chosen, cands)
	w.RecordActivity(text)
	w.mu.Lock()
	w.plannerToSay, w.plannerSaid = text, ""
	w.mu.Unlock()
	w.requestRepaint()
}

// showPlannerSaid puts sayPlanner's sentence on the screen. It runs where the
// window paints, because only there it is known whether an answer is open: the
// check that made the engine ready may just have answered, and the sentence goes
// below that answer. An answer that was closed stays closed.
func (w *Workspace) showPlannerSaid() {
	w.mu.RLock()
	text, link := w.plannerToSay, isWebLinkReply(w.answer)
	w.mu.RUnlock()
	if text == "" {
		return
	}
	open := w.boardAnswerText() != ""
	w.mu.Lock()
	defer w.mu.Unlock()
	w.plannerToSay = ""
	if link {
		// The link is copied from this very answer; Activity has the sentence.
		return
	}
	w.outputSeq.Add(1)
	w.plannerSaid, w.plannerSaidAt = text, time.Now()
	if open {
		text = w.answer + "\n" + text
	} else {
		w.answerIsError = false
	}
	w.answer = text
	w.state.LastOutput, w.state.LastOutputIsError = text, w.answerIsError
}

// plannerSaidFor is how long an arriving command answer keeps the sentence of
// sayPlanner: the same check can answer a moment after its engine was taken.
const plannerSaidFor = 5 * time.Second

// keepPlannerSaidLocked adds the sentence said a moment ago to the answer of a
// command. A command that names the Marshal itself has the last word.
func (w *Workspace) keepPlannerSaidLocked(cmd, answer string) string {
	said := w.plannerSaid
	w.plannerSaid = ""
	if said == "" || time.Since(w.plannerSaidAt) > plannerSaidFor || strings.HasPrefix(cmd, "/marshal") || leavesByItself(answer) {
		return answer
	}
	if answer == "" {
		return said
	}
	return answer + "\n" + said
}

// leavesByItself reports a short confirmation that the bottom line drops again.
func leavesByItself(answer string) bool {
	return strings.HasPrefix(answer, "Work mode set to ") || strings.HasPrefix(answer, "Work mode is set to ")
}

// plannerSentence says who the Marshal is, why, and how to choose another one.
func plannerSentence(chosen string, cands []pickerCand) string {
	name := marshalDisplayName(chosen)
	var others, ids []string
	for _, c := range cands {
		if c.provider != chosen && providerspec.CanBeMarshal(c.provider) {
			others, ids = append(others, marshalDisplayName(c.provider)+" "+c.notReady()), append(ids, c.provider)
		}
	}
	if len(others) == 0 {
		return name + " is your Marshal: no other engine here can be. /marshal model <name> changes it later."
	}
	return name + " is your Marshal, the only engine ready now: " + strings.Join(others, ", ") + ". /marshal model " + strings.Join(ids, "|") + " changes it."
}

// plannerWhyNot says why engine cannot be the Marshal now.
func plannerWhyNot(engine string, cands []pickerCand) string {
	why := "is not installed"
	if i := slices.IndexFunc(cands, func(c pickerCand) bool { return c.provider == engine }); i >= 0 {
		why = cands[i].notReady()
	}
	return marshalDisplayName(engine) + " " + why + "."
}

// notReady is why the engine cannot be the Marshal now, after its name.
func (c pickerCand) notReady() string {
	why := c.failed + " " + c.readiness
	switch {
	case c.disabled:
		return "is switched off in Settings"
	case c.out || strings.Contains(why, "limit"):
		return "is at its limit"
	case c.signInUnknown():
		return "has not shown yet that it is signed in"
	case strings.Contains(why, "not signed in"), strings.Contains(why, "sign in"):
		return "is not signed in"
	}
	return "did not pass its check"
}

// signInUnknown reports that nothing has shown yet whether the engine is signed
// in. That is no failure.
func (c pickerCand) signInUnknown() bool {
	return strings.Contains(c.failed+" "+c.readiness, "sign-in could not be confirmed")
}

// onlyUnknown reports that nothing but an unknown sign-in keeps the engine from
// being the Marshal.
func onlyUnknown(cands []pickerCand, engine string) bool {
	i := slices.IndexFunc(cands, func(c pickerCand) bool { return c.provider == engine })
	return i >= 0 && !cands[i].disabled && !cands[i].out && cands[i].signInUnknown()
}

// plannerReadingWait is how long the first choice waits for the first limit
// readings. They are what shows that Claude Code or Antigravity is signed in.
const plannerReadingWait = 5 * time.Second

// awaitPlannerReadings keeps the first choice from being decided by which
// engine answers first. It waits only while several engines are installed, none
// is chosen and somebody reads the limits.
func (w *Workspace) awaitPlannerReadings(ctx context.Context) {
	if w.hostCodexAccount == nil && w.polling == nil || os.Getenv("MARSHAL_NO_USAGE_PROBES") != "" || project.SavedPlanner(w.providerRoot()) != "" {
		return
	}
	waitFor := installedPlanners(func(name string) bool { _, err := v2ProbeParts.lookPath(name); return err == nil })
	if len(waitFor) < 2 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, plannerReadingWait)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		quotas, _ := w.usageQuotas()
		pending := slices.ContainsFunc(waitFor, func(name string) bool {
			// Codex answers for itself whether it is signed in.
			return name != "codex" && !slices.ContainsFunc(quotas, func(q usage.Quota) bool {
				return q.Provider == name && q.Reason != usage.CheckingLimits
			})
		})
		if !pending {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// showEngine looks at PATH again when the engine chosen just now was not there
// at the last regular look, so it is not called missing until the next one.
func (w *Workspace) showEngine(name string) {
	if name == "" {
		return
	}
	s := &w.v2m
	s.mu.Lock()
	missing := !s.at.IsZero() && !s.probe.Installed[name]
	s.mu.Unlock()
	if missing {
		w.findEngines()
	}
}
