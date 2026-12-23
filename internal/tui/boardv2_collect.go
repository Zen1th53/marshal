package tui

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// boardV2 builds one frame of the Board v2 view model from the workspace.
// The flow and decision collectors share the captured run and inbox.
func (w *Workspace) boardV2() vm.Board {
	var b vm.Board
	w.mu.RLock()
	settings, sessionLabel := w.boardSettings, w.state.SessionMode
	w.mu.RUnlock()
	in := w.flowInputs()
	plannerError := w.collectV2Flow(&b, in)
	b.Top.WorkMode, b.Top.ChooseWorkMode = settings.workMode, settings.chooseWorkMode
	b.Top.ProviderHomeNotice = providerHomeNotice(w.providerHomeState())
	w.collectV2Marshal(&b)
	b.Accounts = vm.Accounts(b.Limits, b.Now)
	w.collectV2Chat(&b)
	w.collectV2CardsFrom(&b, in)
	w.collectV2System(&b)
	w.collectV2MarshalSays(&b)
	w.settleReply(&b, in)
	b.Ready.SessionLabel = firstNonEmpty(strings.ToUpper(settings.workMode), sessionLabel)
	readiness, probed := w.executionReadiness()
	w.applyReadinessOnce(&b, readiness, probed)
	if plannerError != "" {
		if line, ownerAction := planningContextLine(plannerError); line != "" {
			if ownerAction {
				b.Marshal.Doing = "waiting for project context"
				b.Chat.Stage, b.Chat.Error = "project context review", line
			} else {
				b.Marshal.Doing = "re-reading project context"
				b.Chat.Stage, b.Chat.Error = "reading project context", ""
			}
		} else {
			b.Marshal.Doing = plannerBlockedText
			b.Chat.Stage, b.Chat.Error = "provider error", plannerError
		}
	}
	if b.Chat.Stage == "failed" && (b.NowLine.FromYouOK || b.NowLine.FromYou == "") {
		b.NowLine.FromYou = "Retry Marshal chat with Enter · " + b.Chat.Error
		b.NowLine.FromYouOK = false
	}
	b.Web = w.webState()
	orders, results := w.boardOwnerSequences()
	b.CommandWaits = append(orders, w.boardCommandWaits()...)
	if len(results) > 0 {
		b.Activity = append(b.Activity, results...)
		slices.SortStableFunc(b.Activity, func(a, b vm.Event) int {
			return b.Last.Compare(a.Last)
		})
	}
	return b
}
