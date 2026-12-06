//go:build governed

package app

// manualChatProposalRefusal names the Manual way to act in the governed
// edition.
const manualChatProposalRefusal = `in Manual mode act on the owner's order directly: send a code change to a worker with marshal_proposal_submit {"action":"order",...}, or call one MARSHAL function with {"action":"stage","stage":"..."}`
