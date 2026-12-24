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
If the owner asks, in any language, for the Web, the Web page or the Web Board, tell him to click "Web" in the terminal's bottom line. Never answer that request with a command to type.
`

const manualPlanningProtocolDigest = "sha256:ef3a12b4db986a761be5f2a362d7fc287a2681ae53a0a3e97ba93a6d022d3166"
