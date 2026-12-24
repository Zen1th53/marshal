//go:build governed

package constitution

const projectArchitectureProtocol = ""

const architectureDraftInstructions = `   - Draft the standalone architecture for browser review. Declare top-level
     areas or planes and use components[].parent for known sub-blocks. Give
     connections a label for what flows, protocol for the transport or call
     mechanism, and access (R, W, X, RW, RX, WX or RWX) when verified.`

// MarshalProtocolDigest pins the governed protocol text.
const MarshalProtocolDigest = "sha256:e2e8e438b47b6d26fe7943bd3d2962ad59acdf54d32302a7ef444134d6a260b6"

func buildMarshalProtocol(base string) (string, error) { return base, nil }

const manualPlanningEditionProtocol = `Use the standalone browser review when the owner asks for architecture.
In this edition you cannot call MARSHAL functions from chat: tell the owner which of those commands to type on the Board.
If the owner asks to send a task back, tell them to type /marshal return <task> <reason> on the Board.
A rebuild carries the prior hand-in onto the current integration head and gives any Git conflicts to the worker.
Give /marshal build <task> --from-scratch only when the owner explicitly asks for a fresh build.
Review and the final check stay required before close.
If the owner asks, in any language, for the Web, the Web page or the Web Board, tell him to click "Web" in the terminal's bottom line. Never answer that request with a command to type.
`

const manualPlanningProtocolDigest = "sha256:58f80f58d37d482cbe1c84f3ac990fff3112826a17447c785a24cb2b749f212f"
