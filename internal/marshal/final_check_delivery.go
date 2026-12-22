package marshal

// FinalCheckOverride records a delivery the owner ordered although the final
// check of the run had not passed.
type FinalCheckOverride struct {
	// Refused is true when the check ran and did not accept the result, and
	// false when it stopped before a verdict.
	Refused bool
	// Commit is the commit the check refused; empty when it gave no verdict.
	Commit string   `json:",omitempty"`
	Reason string   `json:",omitempty"`
	Points []string `json:",omitempty"`
}

// Words say how the check ended, to follow "the final check".
func (o FinalCheckOverride) Words() string {
	if o.Refused {
		return "did not accept the result"
	}
	return "did not finish"
}

// FinalCheckOverride is what a delivery of r now would override: nil unless r
// is a standalone Manual run paused by its final check. In such a run the
// check is the owner's choice, so its outcome is advice and never holds the
// delivery back. Any other pause, such as the owner's own stop of the run,
// returns nil.
func (r Run) FinalCheckOverride() *FinalCheckOverride {
	p := r.Pause
	if !r.StandaloneManual() || r.State != AwaitingUser || p == nil || p.ResumeState != Verifying || r.Operation != nil || r.CommandFence != "" {
		return nil
	}
	switch p.Code {
	case CodeVerificationFailed:
		return &FinalCheckOverride{Refused: true, Commit: p.RefusedHead, Reason: p.DisplayReason(), Points: p.RefusedPoints}
	case CodeVerificationStopped, CodeVerificationTimeout, CodeLimitExceeded:
		return &FinalCheckOverride{Reason: p.DisplayReason()}
	}
	return nil
}

// FinalCheckDeliverNext tells the owner of a standalone Manual run how to
// deliver past its final check.
const FinalCheckDeliverNext = "Or say “deliver the run” (/marshal close) to deliver it as it is; the record will say that the final check did not pass."
