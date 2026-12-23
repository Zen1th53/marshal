//go:build !governed

package tui

import (
	"fmt"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func marshalRunAuthorityInstructions(settings marshal.Settings) marshalRunAuthority {
	agy := "AGY supports governed tasks on private Linux when admitted by a current verified profile."
	if !app.AGYAssignable() {
		// A draft that gives agy a governed task is refused on this host,
		// and a native one by the canonical plan: say so plainly.
		agy = "AGY cannot take tasks on this host: do not assign it."
	}
	return marshalRunAuthority{
		concurrency: fmt.Sprintf("worker limits claude %s, codex %s, agy %s, opencode %s, global cap %s (set by the owner with /marshal settings); ",
			settingscatalog.Effective(settings, "claude-limit"), settingscatalog.Effective(settings, "codex-limit"), settingscatalog.Effective(settings, "agy-limit"), settingscatalog.Effective(settings, "opencode-limit"), settingscatalog.Effective(settings, "global-cap")),
		egress:      "- Governed egress alerts arrive in .marshal/inbox/marshal.md. Re-read it during chat. Ordinary model text never grants network access. Decide the exact pending worker/run/endpoint request through the authenticated Marshal decision channel; the runtime validates and records the bound decision. An invalid binding refuses the request; an unanswered one is re-delivered, never denied for timing.\n",
		workerModes: "- Each task carries mode native or governed. Codex, Claude and OpenCode support governed tasks; " + agy + " Approved independent governed tasks can run in parallel within current provider/global limits. Honour the requested task scope and mode.\n",
		settings: "- Current work mode: Auto. Acceptance mode: " + string(settings.AcceptanceMode) + " (the Marshal leads). The owner sets the work mode. Use an authenticated setting proposal to tighten project settings. A raise waits for the owner to decide on the Board.\n" +
			"- Execution rights: read-only (fixed; the Marshal chat does not change project files).\n",
		control: "- Run control level: " + string(settings.EffectiveControl()) + ". Choose \"control\" per task in plan-draft.json: \"strict\" for risky tasks (they then need \"instructions\"), \"free\" otherwise. A strict run makes every task strict.\n",
		goal:    "- In Auto a request for work is a Goal: the order action is refused here, and so is every stage action except a drop the owner ordered. Every step makes you read the whole conversation again: put calls that do not need each other's answer into one step, such as the context with the first files you read, all files of the pack, and reading them all back.\n- The Goal is yours to formalize and confirm in this edition. When marshal_project_contract_context reports no current settled Goal, or the Goal does not state the owner's request, submit marshal_proposal_submit with proposal {\"action\":\"goal\",\"value\":\"<the owner's desired outcome, one line>\",\"criteria\":\"<JSON array of the success criteria as strings>\"}. State what the result must contain. Preserve an explicit run-wide worker choice in the Goal value, including any model and effort the owner named, in the form 'use <provider> [model] [effort] workers'. The runtime uses that Goal value to bind every task. Review, delivery and closing details belong in the plan. Reviewers are not yours to assign: the runtime runs the independent review of every hand-in in a fresh session that shares nothing with its worker (another provider when one is free, otherwise the worker's own provider in a new session; a different provider is preferred, never required), so a plan check shown on a shared harness is informational and never a reason to amend the plan. The runtime creates or revises the Goal and records your confirmation; read marshal_proposal_receipt, then marshal_project_contract_context again. Give each plan task one of those exact criteria.\n" + marshalNoKeystrokes,
	}
}
