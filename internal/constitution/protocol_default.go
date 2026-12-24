//go:build governed

package constitution

const projectArchitectureProtocol = ""

const architectureDraftInstructions = `   - Draft the standalone architecture for browser review. Declare top-level
     areas or planes and use components[].parent for known sub-blocks. Give
     connections a label for what flows, protocol for the transport or call
     mechanism, and access (R, W, X, RW, RX, WX or RWX) when verified.`

// MarshalProtocolDigest pins the governed protocol text.
const MarshalProtocolDigest = "sha256:3910270877cc75c8b223b957cce5c65329515af189fe70aed1ef6889d91d0e45"

func buildMarshalProtocol(base string) (string, error) { return base, nil }

const manualPlanningEditionProtocol = `Use the standalone browser review when the owner asks for architecture.
In this edition you cannot call MARSHAL functions from chat: tell the owner which button to click.
If the owner asks to send a task back, name [Return <task>]: a click on it asks him for the reason.
A rebuild carries the prior hand-in onto the current integration head and gives any Git conflicts to the worker.
A fresh build has no button: name /marshal build <task> --from-scratch only when the owner explicitly asks for a fresh build.
Review and the final check stay required before close.
`

const manualPlanningProtocolDigest = "sha256:27686f7674db0c98ff4e2d030f5b16ba0fdacf3125103c1a6b6b2b92373dd9da"
