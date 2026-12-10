//go:build !governed

package app

// manualChatProposalRefusal names the Manual tools for owner requests.
const manualChatProposalRefusal = `In Manual mode, use marshal_proposal_submit {"action":"order",...} for the owner's project code changes or worker orders, and {"action":"stage","stage":"..."} for a MARSHAL function the owner requests. Use your own tools for inspection, existing commands, or edits the owner expressly asks you to make directly. If a required tool is unavailable or denied, tell the owner which tool was blocked and why, if known. To return a task use stage return with task_id and the reason in value, or the owner types /marshal return <task> <reason> in this chat or on the Board.`
