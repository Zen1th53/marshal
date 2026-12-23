//go:build governed

package startup

import "runtime"

// MacIsolationLimit is why this edition runs no work on a Mac, and what does.
const MacIsolationLimit = "This edition cannot run work on a Mac, because the sandbox it needs for its workers (bubblewrap) exists only on Linux; the default edition of Marshal works on this Mac."

// sandboxRemedy is what to do about the missing isolation. On a Mac there is
// nothing to install.
func sandboxRemedy(goos string) string {
	if goos == "darwin" {
		return MacIsolationLimit
	}
	return Describe(ReasonSandboxUnavailable).Remedy
}

const networkReadySummary = "Outbound access is limited to approved destinations."

// probeIsolation reports sandbox and network enforcement.
//
// Both are reported from what the runtime actually determined, never inferred
// from the presence of a binary. Neither is ever downgraded to "good enough":
// when isolation is unavailable, execution is blocked rather than allowed to
// proceed unprotected, which is the behaviour Process 00 requires.
func probeIsolation(env Environment) []Check {
	if env.Darwin {
		return darwinIsolation(env.SeatbeltAvailable)
	}
	var checks []Check

	if env.SandboxEnforced {
		checks = append(checks, Check{
			ID: "env.sandbox", Dimension: DimensionEnvironment, Status: StatusReady,
			Required: true, Reason: ReasonOK,
			Summary: "Work runs in an isolated sandbox.",
		})
	} else {
		checks = append(checks, Check{
			ID: "env.sandbox", Dimension: DimensionEnvironment, Status: StatusMissing,
			Required: true, Reason: ReasonSandboxUnavailable,
			Summary:      "Sandbox isolation is not available.",
			Impact:       "Work is blocked rather than run without isolation.",
			Remedy:       sandboxRemedy(runtime.GOOS),
			Capabilities: []Capability{CapProjectExecution, CapProviderExecution},
		})
	}

	if env.NetworkEnforced {
		checks = append(checks, Check{
			ID: "env.network", Dimension: DimensionEnvironment, Status: StatusReady,
			Required: false, Reason: ReasonOK,
			Summary: networkReadySummary,
		})
	} else {
		// Unenforced egress removes network and provider capability but does
		// not block local work, so it is not marked Required. Reporting it as
		// LIMITED would overstate it: enforcement is absent, not partial.
		checks = append(checks, Check{
			ID: "env.network", Dimension: DimensionEnvironment, Status: StatusMissing,
			Required: false, Reason: ReasonNetworkUnenforced,
			Summary:      "Outbound access cannot be restricted to approved destinations.",
			Impact:       "Features that reach the network are unavailable. Local work continues.",
			Remedy:       Describe(ReasonNetworkUnenforced).Remedy,
			Capabilities: []Capability{CapNetworkEgress, CapProviderExecution},
		})
	}
	return checks
}

// Seatbelt protects planner and review launches. It supplies neither the
// worker sandbox nor the destination policy required for governed tasks.
func darwinIsolation(seatbelt bool) []Check {
	planning := Check{
		ID: "env.seatbelt", Dimension: DimensionEnvironment, Required: true,
		Status: StatusReady, Reason: ReasonOK,
		Summary: "The macOS sandbox probe succeeded for planning and review.",
	}
	if !seatbelt {
		planning.Status = StatusMissing
		planning.Reason = ReasonSandboxUnavailable
		planning.Summary = "The macOS sandbox could not start."
		planning.Impact = "Planning and review are blocked."
		planning.Remedy = "Start Marshal from a regular terminal outside any other sandbox."
	}
	return []Check{
		planning,
		{
			ID: "env.sandbox", Dimension: DimensionEnvironment, Status: StatusMissing,
			Required: true, Reason: ReasonSandboxUnavailable,
			Summary:      "Governed worker isolation requires Linux.",
			Impact:       "Worker tasks are blocked on macOS.",
			Remedy:       "Run governed worker tasks on Linux with bubblewrap.",
			Capabilities: []Capability{CapProjectExecution, CapProviderExecution},
		},
		{
			ID: "env.network", Dimension: DimensionEnvironment, Status: StatusMissing,
			Reason:       ReasonNetworkUnenforced,
			Summary:      "Marshal cannot restrict outbound access to approved destinations on macOS.",
			Impact:       "Planning and review tools can share the provider's network access.",
			Capabilities: []Capability{CapNetworkEgress},
		},
	}
}
