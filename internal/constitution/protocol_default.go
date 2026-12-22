//go:build governed

package constitution

const projectArchitectureProtocol = ""

const architectureDraftInstructions = `   - Draft the standalone architecture for browser review. Declare top-level
     areas or planes and use components[].parent for known sub-blocks. Give
     connections a label for what flows, protocol for the transport or call
     mechanism, and access (R, W, X, RW, RX, WX or RWX) when verified.`

// MarshalProtocolDigest pins the governed protocol text.
const MarshalProtocolDigest = "sha256:4c297cac6a031961f25bc815b6da187b456eb2dfa607381813c04582bac5ae65"

func buildMarshalProtocol(base string) (string, error) { return base, nil }

const manualPlanningEditionProtocol = `Use the standalone browser review when the owner asks for architecture.
In this edition you cannot call MARSHAL functions from chat: tell the owner which of those commands to type on the Board.
If the owner asks to send a task back, tell them to type /marshal return <task> <reason> on the Board.
A rebuild carries the prior hand-in onto the current integration head and gives any Git conflicts to the worker.
Give /marshal build <task> --from-scratch only when the owner explicitly asks for a fresh build.
Review and the final check stay required before close.
`

const manualPlanningProtocolDigest = "sha256:3aa2611ece3e304def95028ba625a0537a060aa8a142d6f4ca642a6b79286e31"
