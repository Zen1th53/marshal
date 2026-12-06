//go:build governed

package constitution

const projectArchitectureProtocol = ""

const architectureDraftInstructions = `   - Draft the standalone architecture for browser review. Declare top-level
     areas or planes and use components[].parent for known sub-blocks. Give
     connections a label for what flows, protocol for the transport or call
     mechanism, and access (R, W, X, RW, RX, WX or RWX) when verified.`

// MarshalProtocolDigest pins the governed protocol text.
const MarshalProtocolDigest = "sha256:11631f47eb15a89a068990b4d5e35c4d1fdce42af096561cb8a71bca44fe4375"

func buildMarshalProtocol(base string) (string, error) { return base, nil }

const manualPlanningEditionProtocol = `Use the standalone browser review when the owner asks for architecture.
In this edition you cannot call MARSHAL functions from chat: tell the owner which of those commands to type on the Board.
Review and the final check stay required before close.
`

const manualPlanningProtocolDigest = "sha256:4f6d5f377f9bb4cc1e3df1074533f167c764e7aaa4334bc7b0b7fb9fdf988771"
