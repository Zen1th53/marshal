package tui

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// plannerCard asks which installed engine is the Marshal's, while none is
// chosen. It has no card when nothing installed can be the Marshal, or all that
// can are signed out: then the notice says what to install or how to sign in. It reads what Marshal already knows and starts
// no check.
func (w *Workspace) plannerCard(now time.Time) (vm.Decision, bool) {
	in := w.v2MarshalInput(now)
	if !in.Probed {
		return vm.Decision{}, false
	}
	question := w.plannerAsked()
	if r := in.readiness(); question.over == "" && (!r.SetupPending || r.ProgramMissing || r.SignInNeeded) {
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
	var offered []string
	for _, name := range v2ProviderOrder {
		if !providerspec.CanBeMarshal(name) || !in.provider(name).Installed {
			continue
		}
		offered = append(offered, name)
		d.Choices = append(d.Choices, vm.Choice{ID: console.PlannerChoice, Value: name, Key: strconv.Itoa(len(offered)), Label: marshalDisplayName(name)})
	}
	if question.over != "" {
		d.Summary = question.why + " Choose who goes on."
		if slices.Contains(offered, question.over) {
			d.Summary += " " + marshalDisplayName(question.over) + " stays your Marshal if you choose it."
		}
	}
	d.Revision = console.PlannerCard + ":" + waitingIdentity(append(offered, question.why)...)
	return d, len(offered) > 0
}

// choosePlanner saves the owner's choice the way /provider use does.
func (w *Workspace) choosePlanner(provider string) {
	if !slices.Contains(v2ProviderOrder, provider) || !providerspec.CanBeMarshal(provider) {
		return
	}
	if w.plannerAsked().over != "" {
		// A Marshal is saved: this changes it, or keeps it.
		w.runCommand(w.workers.context(), "/marshal model "+provider)
		return
	}
	w.runCommandFunc(w.workers.context(), "/provider use "+provider, func(ctx context.Context) (string, error) {
		reply, err := NewCommandHandler(w).handleProviderUse(ctx, []string{provider})
		if err == nil && strings.HasPrefix(reply, "Default provider: ") && !strings.Contains(reply, "\n") {
			reply = marshalDisplayName(provider) + " is your Marshal. /marshal chat opens the conversation."
		}
		return reply, err
	})
}
