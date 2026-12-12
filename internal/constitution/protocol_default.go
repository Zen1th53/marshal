//go:build governed

package constitution

const projectArchitectureProtocol = ""

const architectureDraftInstructions = `   - Draft the standalone architecture for browser review. Declare top-level
     areas or planes and use components[].parent for known sub-blocks. Give
     connections a label for what flows, protocol for the transport or call
     mechanism, and access (R, W, X, RW, RX, WX or RWX) when verified.`

// MarshalProtocolDigest pins the governed protocol text.
const MarshalProtocolDigest = "sha256:b4bbbb0171bb149107c69437f11990924c8546f0ba65aef907b0ecd0069cfb56"

func buildMarshalProtocol(base string) (string, error) { return base, nil }

const manualPlanningEditionProtocol = `Use the standalone browser review when the owner asks for architecture.
In this edition you cannot call MARSHAL functions from chat: tell the owner which of those commands to type on the Board.
If the owner asks to send a task back, tell them to type /marshal return <task> <reason> on the Board.
A rebuild carries the prior hand-in onto the current integration head and gives any Git conflicts to the worker.
Give /marshal build <task> --from-scratch only when the owner explicitly asks for a fresh build.
Review and the final check stay required before close.
`

const manualPlanningProtocolDigest = "sha256:7569516678b231e8fd59051ab249d1f71800cdb062eb5c6e6649b03c05f2fde4"
