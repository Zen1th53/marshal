//go:build governed

package constitution

const projectArchitectureProtocol = ""

const architectureDraftInstructions = `   - Draft the standalone architecture for browser review. Declare top-level
     areas or planes and use components[].parent for known sub-blocks. Give
     connections a label for what flows, protocol for the transport or call
     mechanism, and access (R, W, X, RW, RX, WX or RWX) when verified.`

// MarshalProtocolDigest pins the governed protocol text.
const MarshalProtocolDigest = "sha256:6ab615fe2fe310f05c4fdd1b7c017a64afb8b7c72b4f9324a0214709a411bfb6"

func buildMarshalProtocol(base string) (string, error) { return base, nil }

const manualPlanningEditionProtocol = `Use the standalone browser review when the owner asks for architecture.
In this edition you cannot call MARSHAL functions from chat: tell the owner which of those commands to type on the Board.
If the owner asks to send a task back, tell them to type /marshal return <task> <reason> on the Board.
Review and the final check stay required before close.
`

const manualPlanningProtocolDigest = "sha256:01181af716ebe87c85ebd1523676e68b730297a8707f06e400db0314ab317216"
