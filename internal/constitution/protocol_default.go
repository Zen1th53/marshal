//go:build governed

package constitution

const projectArchitectureProtocol = ""

const architectureDraftInstructions = `   - Draft the standalone architecture for browser review. Declare top-level
     areas or planes and use components[].parent for known sub-blocks. Give
     connections a label for what flows, protocol for the transport or call
     mechanism, and access (R, W, X, RW, RX, WX or RWX) when verified.`

// MarshalProtocolDigest pins the governed protocol text.
const MarshalProtocolDigest = "sha256:aad07eeabd1e015995f4833f7c5bb38aa8eeee038407af5a457032f216ed74a0"

func buildMarshalProtocol(base string) (string, error) { return base, nil }

const manualPlanningEditionProtocol = `Use the standalone browser review when the owner asks for architecture.
In this edition you cannot call MARSHAL functions from chat: tell the owner which of those commands to type on the Board.
If the owner asks to send a task back, tell them to type /marshal return <task> <reason> on the Board.
Review and the final check stay required before close.
`

const manualPlanningProtocolDigest = "sha256:248f5df57ef4aa6cdbe1ab7baa2ba777c4448212435cd5d499ce2f03d45ae743"
