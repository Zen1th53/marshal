package marshal

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/model"
)

// HandInClaimsBytes caps the JSON-encoded final claims of a new hand-in.
// Tool records captured by the driver have their own stream and output caps.
const HandInClaimsBytes = 16 << 10

const HandInClaimsLimitKind = "hand_in_claims"

func HandInClaimsInstruction() string {
	return fmt.Sprintf("Keep the final hand-in claims within %d bytes as JSON (16 KiB). Trim the report before hand-in if it is too long. Keep the required evidence and pasted render rows.", HandInClaimsBytes)
}

// RefuseOversizedClaims clears the rejected text before the attempt is stored.
// The limit record and return reason tell the worker how to resubmit.
func (h *HandIn) RefuseOversizedClaims() error {
	raw, _ := json.Marshal(h.Claims)
	if len(raw) <= HandInClaimsBytes {
		return nil
	}
	reason := fmt.Sprintf("The hand-in claims use %d bytes as JSON. %s", len(raw), HandInClaimsInstruction())
	h.Claims = nil
	h.Limits = append(h.Limits, model.Limit{
		Kind: HandInClaimsLimitKind, Subject: "Hand-in claims", ActualBytes: int64(len(raw)),
		CapBytes: HandInClaimsBytes, Limited: true, Action: reason,
	})
	return errors.New(reason)
}
