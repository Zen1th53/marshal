//go:build !governed

package app

// manualChatProposalRefusal names the Manual way to act in the default
// edition: the chat carries out plain orders itself, as the provider's own
// CLI would, and uses a worker or a MARSHAL function only when the owner
// asks for one.
const manualChatProposalRefusal = `in Manual mode carry out the owner's plain orders yourself with your own tools, as the provider's own CLI would; only when he asks for a worker send marshal_proposal_submit {"action":"order",...}, and only for a MARSHAL function he names send {"action":"stage","stage":"..."}`
