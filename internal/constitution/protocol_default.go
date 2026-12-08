//go:build governed

package constitution

const projectArchitectureProtocol = ""

const architectureDraftInstructions = `   - Draft the standalone architecture for browser review. Declare top-level
     areas or planes and use components[].parent for known sub-blocks. Give
     connections a label for what flows, protocol for the transport or call
     mechanism, and access (R, W, X, RW, RX, WX or RWX) when verified.`

// MarshalProtocolDigest pins the governed protocol text.
const MarshalProtocolDigest = "sha256:b90b5d19368eaaed2897b7e09e7cab2d70f45140aa38bb750e3854086adbcae4"

func buildMarshalProtocol(base string) (string, error) { return base, nil }

const manualPlanningEditionProtocol = `Use the standalone browser review when the owner asks for architecture.
In this edition you cannot call MARSHAL functions from chat: tell the owner which of those commands to type on the Board.
Review and the final check stay required before close.
`

const manualPlanningProtocolDigest = "sha256:4d3d233d00782c0b2507d342266bc40a809014476502cab3bf7180b972c9c008"
