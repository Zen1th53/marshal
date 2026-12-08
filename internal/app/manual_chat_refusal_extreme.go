//go:build !governed

package app

// manualChatProposalRefusal names the Manual way to act in the default
// edition, under the permissions of the provider's own CLI.
const manualChatProposalRefusal = `In Manual mode, carry out the owner's plain order yourself if the tools it requires are available and permitted. If a required tool is unavailable or denied, tell the owner which tool was blocked and why, if known. Send marshal_proposal_submit {"action":"order",...} only when the owner explicitly asks for a worker, and send {"action":"stage","stage":"..."} only for a MARSHAL function the owner names.`
