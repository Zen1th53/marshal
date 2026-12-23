package tui

import "time"

// Four things that stop the work are only in the memory of the Board that
// has the work: a plan draft that was refused and not yet corrected, a Marshal
// chat that could not start, a chat that failed, and an expired sign-in. They are states, not cards,
// so the host's view carries them by name and an attached window reads them
// there.
type hostedFaults struct {
	Refused *hostedRefusal `json:",omitempty"`
	// MCP is why the Marshal's own connection last failed; Launch says that the
	// chat did not start because of it.
	MCP    string `json:",omitempty"`
	Launch bool   `json:",omitempty"`
	Chat   string `json:",omitempty"`
	SignIn string `json:",omitempty"`
}

// hostedRefusal is draftRejectMark on its way to an attached window.
type hostedRefusal struct {
	Since         time.Time
	RunID, Reason string `json:",omitempty"`
	Stage         string `json:",omitempty"`
}

func (w *Workspace) faultsToCarry() hostedFaults {
	var f hostedFaults
	if r := w.draftRejectedNow(); r != nil {
		f.Refused = &hostedRefusal{Since: r.since, RunID: r.runID, Stage: r.stage, Reason: w.redactedLabel(r.reason)}
	}
	if fault := w.mcpFaultNow(); fault != nil {
		f.MCP, f.Launch = w.redactedLabel(fault.text), fault.launch
	}
	w.chatBinding.mu.Lock()
	failure := w.chatBinding.failure
	w.chatBinding.mu.Unlock()
	f.Chat = w.redactedLabel(failure)
	f.SignIn = w.redactedLabel(w.signInExpiredNow())
	return f
}

func (f hostedFaults) refusal() *draftRejectMark {
	if f.Refused == nil {
		return nil
	}
	return &draftRejectMark{since: f.Refused.Since, runID: f.Refused.RunID, stage: f.Refused.Stage, reason: f.Refused.Reason}
}

func (f hostedFaults) mcpFault() *mcpFault {
	if f.MCP == "" {
		return nil
	}
	return &mcpFault{text: f.MCP, launch: f.Launch}
}
