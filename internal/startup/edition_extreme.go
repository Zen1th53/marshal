//go:build !governed

package startup

// marshalStepsEvidence is whether the Marshal's step log counts as evidence
// that the Marshal's provider ran a model (see marshalChatAnswered).
const marshalStepsEvidence = true
