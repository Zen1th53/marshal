package tui

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// Both Consoles offer the same installed planners and the same recovery
// action. Reading the card starts nothing by itself, except for the only engine
// that just became ready: it is then taken with the same look as at the start.
func (w *Workspace) plannerCard(now time.Time) (vm.Decision, bool) {
	in := w.v2MarshalInput(now)
	if !in.Probed {
		return vm.Decision{}, false
	}
	question := w.plannerAsked()
	if name := in.marshalProvider(); name != "" && question.over == "" {
		why := w.marshalStartWhy.Load()
		if !in.Chat.Live && why != nil && strings.Contains(*why, app.NoStrongModel+"planner") && providerspec.CanBeMarshal(name) {
			label := strings.TrimSuffix(marshalDisplayName(name), " Code")
			return vm.Decision{
				Kind:     console.PlannerCard,
				Revision: console.PlannerCard + ":" + waitingIdentity("check", name, *why),
				Title:    "Check " + label + " before sending",
				Summary:  "Marshal needs a working model. This check makes one model call. Then press Enter to send your message.",
				Choices:  []vm.Choice{{ID: console.PlannerChoice, Value: "check:" + name, Key: "1", Label: "Check " + label + " now"}}}, true
		}
		return vm.Decision{}, false
	}
	if r := in.readiness(); !question.asked && (!r.SetupPending || r.ProgramMissing) {
		return vm.Decision{}, false
	}
	d := vm.Decision{Kind: console.PlannerCard, Title: "Which engine is your Marshal?",
		Summary: "It talks with you, plans and gives out the work. You can change it later."}
	if in.PlannerWait != "" {
		d.Summary = in.PlannerWait + " Or choose one here."
	}
	if question.why != "" {
		d.Summary = question.why + " " + d.Summary
	}
	var offered, labels []string
	only := "" // the state of the engine offered last
	for _, name := range v2ProviderOrder {
		if !providerspec.CanBeMarshal(name) || !in.provider(name).Installed {
			continue
		}
		state := in.marshalSide(name).State
		switch state {
		case "ready", "not signed in":
		case "limit":
			state = "at limit"
		default:
			state = "not checked"
		}
		if !in.Probe.Settings.ProviderEnabled(name) {
			state = "switched off"
		}
		only = state
		label := marshalDisplayName(name) + " · " + state
		labels = append(labels, label)
		offered = append(offered, name)
		d.Choices = append(d.Choices, vm.Choice{ID: console.PlannerChoice, Value: name, Key: strconv.Itoa(len(offered)), Label: label})
	}
	if question.over == "" && len(offered) == 1 {
		name := offered[0]
		switch {
		case only == "ready" && w.takeOnlyPlanner(name, question.asked):
			return vm.Decision{}, false
		case only == "not signed in" || only == "at limit" || only == "switched off":
			w.forgetOnlyPlanner()
		}
		// Nothing shows that the only engine works. One press chooses it and
		// finds out.
		if only == "not checked" && !app.AgyCannotPlan(name) {
			label := "Check " + strings.TrimSuffix(marshalDisplayName(name), " Code") + " and go on"
			d.Summary = marshalDisplayName(name) + " was never checked. The check makes one model call."
			if in.PlannerWait != "" {
				d.Summary = in.PlannerWait + " " + d.Summary
			}
			d.Choices[0].Value, d.Choices[0].Label, labels[0] = "check:"+name, label, label
		}
	}
	if question.over != "" {
		d.Summary = question.why + " Choose who goes on."
		if slices.Contains(offered, question.over) {
			d.Summary += " " + marshalDisplayName(question.over) + " stays your Marshal if you choose it."
		}
	}
	d.Revision = console.PlannerCard + ":" + waitingIdentity(append(labels, question.why)...)
	return d, len(offered) > 0
}

func (w *Workspace) choosePlanner(value string) {
	provider, check := strings.CutPrefix(value, "check:")
	if !slices.Contains(v2ProviderOrder, provider) || !providerspec.CanBeMarshal(provider) {
		return
	}
	if check {
		w.runCommandFunc(w.workers.context(), "/provider check "+provider, func(ctx context.Context) (string, error) {
			return w.checkPlanner(ctx, provider)
		})
		return
	}
	if w.plannerAsked().over != "" {
		w.runCommand(w.workers.context(), "/marshal model "+provider)
		return
	}
	w.runCommandFunc(w.workers.context(), "/provider use "+provider, func(context.Context) (string, error) {
		return w.selectFirstPlanner(provider)
	})
}

func (w *Workspace) selectFirstPlanner(provider string) (string, error) {
	w.picker.selectionMu.Lock()
	defer w.picker.selectionMu.Unlock()
	root := w.providerRoot()
	if project.SavedPlanner(root) != "" {
		return "", errors.New("The engine has already been chosen.")
	}
	if err := w.savePlannerProvider(root, provider); err != nil {
		return "", err
	}
	return marshalDisplayName(provider) + " is your Marshal. Type your message and press Enter.", nil
}

// takeOnlyPlanner takes the only installed engine by itself once it is ready,
// with the same look as at the start, and reports whether the question about it
// stays off the screen meanwhile. It looks once each time the engine becomes
// ready: when the look does not take the engine, the question is the owner's.
func (w *Workspace) takeOnlyPlanner(name string, asked bool) bool {
	if project.SavedPlanner(w.providerRoot()) != "" {
		return false
	}
	w.launch.mu.Lock()
	// Both fields are zero where no check ever ran.
	phase, checking := w.launch.phase, w.launch.phase == launchChecking && !w.launch.started.IsZero()
	w.launch.mu.Unlock()
	// The check at the start makes this choice itself, and a start that is
	// blocked keeps what it shows. The host of a served Board runs no check.
	if !asked && checking {
		return true
	}
	if !asked && phase == launchBlocked {
		return false
	}
	s := &w.v2m
	s.mu.Lock()
	switch {
	case s.choosing:
		s.mu.Unlock()
		return true
	case s.onlyTried == name:
		s.mu.Unlock()
		return false
	}
	s.onlyTried, s.choosing, s.quietChoice = name, true, true
	s.mu.Unlock()
	w.startPlannerChoice()
	return true
}

// noteOnlyPlannerLooked records that the only engine was looked at and did not
// pass its check, so the same check does not run again from the card. A missing
// sign-in or a limit is no such answer: becoming ready is news then.
func (w *Workspace) noteOnlyPlannerLooked(cands []pickerCand) {
	if len(cands) != 1 || cands[0].readiness == "" || cands[0].notReady() != "did not pass its check" {
		return
	}
	w.v2m.mu.Lock()
	w.v2m.onlyTried = cands[0].provider
	w.v2m.mu.Unlock()
}

// forgetOnlyPlanner lets the only engine be taken again when it next is ready.
func (w *Workspace) forgetOnlyPlanner() {
	w.v2m.mu.Lock()
	w.v2m.onlyTried = ""
	w.v2m.mu.Unlock()
}

// checkPlanner checks the engine the card offers to check, with one model call.
// At the first choice the same press makes it the Marshal.
func (w *Workspace) checkPlanner(ctx context.Context, provider string) (string, error) {
	changed := errors.New("The engine changed. Check the current choice.")
	why := w.marshalStartWhy.Load()
	first := project.SavedPlanner(w.providerRoot()) == ""
	if first {
		card, ok := w.plannerCard(time.Now())
		if !ok || !slices.ContainsFunc(card.Choices, func(c vm.Choice) bool { return c.Value == "check:"+provider }) {
			return "", changed
		}
	} else if why == nil || !strings.Contains(*why, app.NoStrongModel+"planner") || project.SavedPlanner(w.providerRoot()) != provider {
		return "", changed
	}
	src := w.providerSrc()
	if src == nil {
		return "", errors.New("The provider check is unavailable.")
	}
	w.prov.mu.Lock()
	if w.prov.busy != "" || w.prov.routing != "" {
		w.prov.mu.Unlock()
		return "", errors.New("Another provider action is running. Try again when it finishes.")
	}
	w.prov.busy = provider
	w.prov.mu.Unlock()
	defer func() {
		w.prov.mu.Lock()
		w.prov.busy = ""
		w.prov.mu.Unlock()
		w.wakeProviders()
	}()
	if first {
		if _, err := w.selectFirstPlanner(provider); err != nil {
			return "", err
		}
	}
	_, err := src.VerifyHarness(ctx, provider, "")
	if err != nil {
		return "", err
	}
	w.marshalStartWhy.CompareAndSwap(why, nil)
	if first {
		return marshalDisplayName(provider) + " is your Marshal. Type your message and press Enter.", nil
	}
	return marshalDisplayName(provider) + " is ready. Press Enter to send your message.", nil
}
