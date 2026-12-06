//go:build governed

package startup

const (
	ultraNotEntitledRemedy = "ULTRA needs a valid entitlement. Standard mode is unaffected."
	ultraExpiredRemedy     = "The ULTRA entitlement has expired. Renew it to use ULTRA again."
	ultraReadySummary      = "ULTRA is available."
)

// marshalStepsEvidence is whether the Marshal's step log counts as evidence
// that the Marshal's provider ran a model (see marshalChatAnswered).
const marshalStepsEvidence = false
