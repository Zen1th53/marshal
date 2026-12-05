//go:build governed

package constitution

const projectArchitectureProtocol = ""

const architectureDraftInstructions = `   - Draft the standalone architecture for browser review. Declare top-level
     areas or planes and use components[].parent for known sub-blocks. Give
     connections a label for what flows, protocol for the transport or call
     mechanism, and access (R, W, X, RW, RX, WX or RWX) when verified.`

// MarshalProtocolDigest pins the governed protocol text.
const MarshalProtocolDigest = "sha256:0ba0e9ee2605dc74993bb04cb29423f25e6c9f392dd2f0ea5f8b3fa6415d6132"

func buildMarshalProtocol(base string) (string, error) { return base, nil }

const manualPlanningEditionProtocol = `Use the standalone browser review when the owner asks for architecture.
In this edition you cannot call MARSHAL functions from chat: tell the owner which command to type.
Review and the final check stay required before close.
`

const manualPlanningProtocolDigest = "sha256:f8b309dc0e5c90db5494a395f81e92127a3db203648f7a527855d2ca790c3aa8"
