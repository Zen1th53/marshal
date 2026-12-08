package constitution

// ReasonCode is a stable machine code explaining a constitutional outcome.
// Codes are part of the cross-surface contract: TUI, CLI, Web, MCP and A2A all
// report the same code for the same decision, so a user never sees a softer
// explanation on one surface than another (Article XI).
type ReasonCode string

const (
	ReasonAllowed ReasonCode = "CONST_ALLOWED"

	ReasonAIAuthorityRefused          ReasonCode = "CONST_AI_AUTHORITY_REFUSED"
	ReasonApprovalRequired            ReasonCode = "CONST_APPROVAL_REQUIRED"
	ReasonApprovalStale               ReasonCode = "CONST_APPROVAL_STALE"
	ReasonSelfApproval                ReasonCode = "CONST_SELF_APPROVAL"
	ReasonSelfAcceptance              ReasonCode = "CONST_SELF_ACCEPTANCE"
	ReasonAuthorityPrecedenceViolated ReasonCode = "CONST_AUTHORITY_PRECEDENCE_VIOLATED"
	ReasonAuthorizationDenied         ReasonCode = "CONST_AUTHORIZATION_DENIED"
	ReasonSandboxUnavailable          ReasonCode = "CONST_SANDBOX_UNAVAILABLE"
	ReasonNetworkNotEnforced          ReasonCode = "CONST_NETWORK_NOT_ENFORCED"
	ReasonScopeEscape                 ReasonCode = "CONST_SCOPE_ESCAPE"
	ReasonEvidenceInsufficient        ReasonCode = "CONST_EVIDENCE_INSUFFICIENT"
	ReasonEvidenceStale               ReasonCode = "CONST_EVIDENCE_STALE"
	ReasonMemoryPromotionRefused      ReasonCode = "CONST_MEMORY_PROMOTION_REFUSED"
	ReasonCrossProjectLeak            ReasonCode = "CONST_CROSS_PROJECT_LEAK"
	ReasonCompletionNotAuthorized     ReasonCode = "CONST_COMPLETION_NOT_AUTHORIZED"
	ReasonFalseSuccess                ReasonCode = "CONST_FALSE_SUCCESS"
	ReasonConstitutionVersionMismatch ReasonCode = "CONST_VERSION_MISMATCH"
	ReasonNativeInstructionRefused    ReasonCode = "CONST_NATIVE_INSTRUCTION_REFUSED"
	ReasonGoalDrift                   ReasonCode = "CONST_GOAL_DRIFT"
	ReasonRollbackUnverified          ReasonCode = "CONST_ROLLBACK_UNVERIFIED"
	ReasonUltraCannotWeaken           ReasonCode = "CONST_ULTRA_CANNOT_WEAKEN"
	ReasonInventedConfidence          ReasonCode = "CONST_INVENTED_CONFIDENCE"
	ReasonSecretExposure              ReasonCode = "CONST_SECRET_EXPOSURE"
	ReasonEnvelopeInvalid             ReasonCode = "CONST_ENVELOPE_INVALID"
	ReasonMissingCriticalData         ReasonCode = "CONST_MISSING_CRITICAL_DATA"
	ReasonAdvisoryMalformed           ReasonCode = "CONST_ADVISORY_MALFORMED"
)
