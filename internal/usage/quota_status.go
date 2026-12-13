package usage

// CheckingLimits is shown while an account's first read is pending.
const CheckingLimits = "checking…"

// LimitsNotReported describes a provider with no applicable limit reading.
const LimitsNotReported = "limits not reported"

// UnknownLabel is a short, safe description for an account with no figures.
// It uses reason codes and never displays a raw provider response.
func (q Quota) UnknownLabel() string {
	switch q.Reason {
	case CheckingLimits:
		return CheckingLimits
	case ReasonNotSignedIn:
		switch q.Provider {
		case "claude":
			return "sign in to Claude"
		default:
			return "sign in to " + q.Provider
		}
	case ReasonQuotaCredentials:
		return "credentials unreadable"
	case ReasonGoKeyRejected:
		return "check Go login"
	case ReasonDisabled:
		return "agy limits disabled"
	case ReasonReset:
		return "awaiting new limits"
	case ReasonStale:
		return "limits out of date"
	case ReasonQuotaDenied:
		return "usage access denied"
	case NotExposed:
		if q.Provider == "claude" {
			return "no Claude subscription limits"
		}
		if q.Provider == "opencode" {
			return LimitsNotReported
		}
	case "", ReasonNoFile, ReasonNotReported:
		if q.Err != "" {
			return "limit read failed"
		}
		if q.Provider == "opencode" {
			return LimitsNotReported
		}
		return "no limits reported"
	default:
		return "limit read failed"
	}
	return "no limits exposed"
}
