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
// action. Reading the card never starts a model call.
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
		label := marshalDisplayName(name) + " · " + state
		labels = append(labels, label)
		offered = append(offered, name)
		d.Choices = append(d.Choices, vm.Choice{ID: console.PlannerChoice, Value: name, Key: strconv.Itoa(len(offered)), Label: label})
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

func (w *Workspace) checkPlanner(ctx context.Context, provider string) (string, error) {
	why := w.marshalStartWhy.Load()
	if why == nil || !strings.Contains(*why, app.NoStrongModel+"planner") || project.SavedPlanner(w.providerRoot()) != provider {
		return "", errors.New("The engine changed. Check the current choice.")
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
	_, err := src.VerifyHarness(ctx, provider, "")
	if err != nil {
		return "", err
	}
	w.marshalStartWhy.CompareAndSwap(why, nil)
	return marshalDisplayName(provider) + " is ready. Press Enter to send your message.", nil
}
