//go:build !governed

package startup

// The default build relies on provider sandboxes and runs workers on the host
// without a Marshal network broker. Both checks only say how work runs. They are
// never Required and never remove a capability. Startup must not refuse
// to open over a tool this build does not use.
const (
	hostSandboxSummary = "Workers run on this computer using their provider's sandbox settings."
	hostNetworkSummary = "Workers use your normal network connection. Marshal does not limit where they connect."
)

// probeIsolation reports how work runs in this build. The environment's
// isolation flags are not consulted: nothing here depends on bubblewrap.
func probeIsolation(Environment) []Check {
	return []Check{
		{ID: "env.sandbox", Dimension: DimensionEnvironment, Status: StatusOptional, Required: false, Reason: ReasonOK, Summary: hostSandboxSummary},
		{ID: "env.network", Dimension: DimensionEnvironment, Status: StatusOptional, Required: false, Reason: ReasonOK, Summary: hostNetworkSummary},
	}
}
