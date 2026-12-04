//go:build governed

package constitution

const projectArchitectureProtocol = ""

const architectureDraftInstructions = `   - Draft the standalone architecture for browser review. Declare top-level
     areas or planes and use components[].parent for known sub-blocks. Give
     connections a label for what flows, protocol for the transport or call
     mechanism, and access (R, W, X, RW, RX, WX or RWX) when verified.`

// MarshalProtocolDigest pins the governed protocol text.
const MarshalProtocolDigest = "sha256:56145d72a0ca7bbf5dade1940cc1b484b1b6d7f80b064c3fc586719afbb819d6"

func buildMarshalProtocol(base string) (string, error) { return base, nil }

const manualPlanningEditionProtocol = `Use the standalone browser review when the owner asks for architecture.
`

const manualPlanningProtocolDigest = "sha256:cadc53bf42ac83f3e638c39ec95adfac01120469a78d5765d35419a8b0f568ac"
