package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/update"
)

// msgNoProjectData is shown when a read needs project data that isn't loaded.
const msgNoProjectData = "Your project data isn't loaded. Restart Marshal from your project folder."

// msgNothingChanged is shown when a mutation can't run because no project is open.
const msgNothingChanged = "Nothing was changed: this needs an open project. Restart Marshal from your project folder."

// CommandHandler dispatches interactive slash commands in the TUI workspace.
type CommandHandler struct {
	ws          *Workspace
	memoryReads operatorMemoryReadState
	// Priority commands can cancel an offer while the ordinary lane is running.
	pendingUpdate atomic.Pointer[update.Release]
	// What the owner of this window was asked to confirm, and the owners of the
	// windows attached to this one.
	confirmations
	clients         clientConfirmations
	report          *tuiReport
	workControlMu   sync.Mutex
	stoppedMarshal  string
	stoppedDispatch string
	stoppedPlanning *manualStageMark
	stoppedManual   []marshal.ManualAttempt
	workControlRev  atomic.Int64
	stops           atomic.Int64 // Stops begun, for a step that starts by itself
}

func NewCommandHandler(ws *Workspace) *CommandHandler {
	return &CommandHandler{ws: ws}
}

// Handle processes an interactive slash command line.
func (h *CommandHandler) Handle(ctx context.Context, line string) (string, error) {
	rawLine := line
	line = strings.TrimSpace(line)
	if line == "" {
		return "", nil
	}

	parts := strings.Fields(line)
	cmd := strings.ToLower(parts[0])
	if answer, err, handled := h.inHost(ctx, rawLine); handled {
		return answer, err
	}
	sequence := h.asked(ctx).commandSequence.Add(1)
	if cmd != "/update" {
		h.pendingUpdate.Store(nil)
	}
	// A pending /goal cancel is confirmed by /goal cancel confirm straight after
	// it or withdrawn by any other command, so a confirm typed later cannot
	// cancel a goal the person stopped asking about.
	if h.ws != nil && !(cmd == "/goal" && len(parts) == 3 && strings.EqualFold(parts[1], "cancel") && strings.EqualFold(parts[2], "confirm")) {
		h.askGoalCancel(ctx, nil)
	}
	// Backup paths may contain spaces; parse argv rather than splitting them.
	if cmd == "/backup" {
		var err error
		parts, err = nativeArgs(line)
		if err != nil {
			return "Usage: /backup [create|restore <backup_path>] (quote paths with spaces): " + err.Error(), nil
		}
	}
	if integrationCommand(cmd) {
		var err error
		parts, err = nativeArgs(line)
		if err != nil {
			return "Usage: " + cmd + " (quote complete arguments): " + err.Error(), nil
		}
	}
	if usage := configCommandUsage(parts); usage != "" {
		return usage, nil
	}
	if usage := workCommandUsage(parts); cmd != "/cancel" && usage != "" {
		return usage, nil
	}

	// Read commands must render the current canonical revision, rather than
	// the cache from before a runtime update.
	switch cmd {
	case "/goal", "/roster", "/agents", "/claims", "/evidence", "/why", "/inspect", "/export", "/route", "/policy":
		if err := h.ws.RefreshState(ctx); err != nil {
			return "", fmt.Errorf("refresh command state: %w", err)
		}
	}

	switch cmd {
	case "/egress":
		return h.handleEgress(ctx, parts[1:])

	case "/help", "/?":
		if len(parts) == 1 {
			return paletteHelp() + "\nF11: " + f11Help + "\n/help all lists the full command reference.", nil
		}
		if len(parts) == 2 && parts[1] == "all" {
			return h.helpAll(ctx), nil
		}
		return "Usage: /help [all]", nil

	case "/quit", "/exit":
		if len(parts) != 1 {
			return "Usage: /quit or /exit", nil
		}
		h.ws.requestQuit(ctx)
		return stopEverythingAsk, nil

	case "/goal":
		if len(parts) >= 2 {
			switch verb := strings.ToLower(parts[1]); verb {
			case "create", "edit", "add-constraint", "rm-constraint":
				return h.handleGoalMutation(ctx, verb, goalCommandText(rawLine))
			case "cancel":
				return h.handleGoalCancel(ctx, goalCommandText(rawLine))
			case "constraints":
				if len(parts) != 2 {
					return goalUsage, nil
				}
				return h.handleGoalConstraints(ctx)
			case "version", "diff", "criteria", "donotdo", "progress":
				return h.handleGoalReport(ctx, verb, parts[2:])
			default:
				return h.handleGoalShortForm(ctx, strings.TrimSpace(strings.TrimPrefix(line, parts[0])))
			}
		}
		state := h.ws.GetUIState()
		if state.Goal.ID == "" || state.Goal.Confirmation == model.ConfirmationCancelled {
			return "No active goal set. Use /goal <sentence>.", nil
		}
		return fmt.Sprintf("Active Goal [v%d]: %s (ID: %s)", state.Goal.Revision, RedactContent(state.Goal.DesiredOutcome, state.KnownSecrets), state.Goal.ID), nil

	case "/update":
		return h.handleUpdate(ctx, parts[1:])

	case "/report":
		return h.handleReport(ctx, parts[1:], sequence)

	case "/status":
		return h.handleStatus(ctx)
	case "/verification":
		if len(parts) != 2 {
			return "Usage: /verification <verification_id>", nil
		}
		return h.handleVerification(ctx, parts[1])

	case "/review":
		if len(parts) == 2 && strings.HasPrefix(parts[1], "ver-") {
			return h.handleVerification(ctx, parts[1])
		}
		return h.handleNeutral(ctx, "review", parts[1:], line)

	case "/inspect":
		if len(parts) < 2 {
			return "Usage: /inspect [claim|evidence|checkpoint|task|handoff|approval] <id>", nil
		}
		if len(parts) >= 3 {
			return h.handleInspect(ctx, parts[1], parts[2])
		}
		return h.handleInspect(ctx, "", parts[1])

	case "/approve":
		return h.handleApprovalDecision(ctx, parts[1:], true)

	case "/reject":
		return h.handleApprovalDecision(ctx, parts[1:], false)

	case "/route":
		return h.handleRoute(ctx, parts[1:])

	case "/agents", "/roster":
		return h.handleAgents(ctx)

	case "/claims":
		return h.handleClaims(ctx)

	case "/evidence":
		if len(parts) < 2 {
			return "Usage: /evidence <evidence_id> | /evidence list", nil
		}
		if strings.EqualFold(parts[1], "list") {
			return h.handleEvidenceList(ctx)
		}
		return h.handleEvidence(ctx, parts[1])

	case "/why":
		return h.handleWhy(ctx)

	case "/msg", "/say":
		return h.handleCollaboration(ctx, "message", parts[1:])

	case "/handoff":
		return h.handleCollaboration(ctx, "handoff", parts[1:])

	case "/checkpoint":
		if len(parts) == 1 {
			return h.handleCheckpointRead(ctx, []string{"list"})
		}
		if !strings.EqualFold(parts[1], "create") {
			return h.handleCheckpointRead(ctx, parts[1:])
		}
		return h.handleCheckpointCreate(ctx, strings.Join(parts[2:], " "))

	case "/rollback":
		return h.handleRollback(ctx, parts[1:])

	case "/pause":
		return h.controlWork(ctx, false, nil)

	case "/resume":
		if len(parts) > 1 && !strings.EqualFold(parts[1], "all") && !strings.HasPrefix(parts[1], "run:") {
			return h.handleNeutral(ctx, "resume", parts[1:], line)
		}
		return h.controlWork(ctx, true, nil)

	case "/cancel":
		return h.confirmRunCancel(ctx, parts[1:], sequence)

	case "/doctor":
		if len(parts) > 1 && (strings.EqualFold(parts[1], "codex") || strings.EqualFold(parts[1], "provider")) {
			return h.handleCodex(ctx, []string{"doctor"}, line)
		}
		// Quiet by default: failures and warnings only; every check with --verbose.
		return h.handleDoctor(ctx, len(parts) > 1 && (parts[1] == "--verbose" || parts[1] == "-v"))

	case "/tasks", "/task":
		if len(parts) > 1 && !strings.EqualFold(parts[1], "list") && !strings.EqualFold(parts[1], "inspect") && !strings.EqualFold(parts[1], "ownership") && !strings.EqualFold(parts[1], "--scope") {
			return h.handleTaskMutation(ctx, parts[1:])
		}
		return h.handleTasks(ctx, parts[1:], line)

	case "/policy":
		return h.handlePolicy(ctx, parts[1:])

	case "/memory":
		return h.handleMemory(ctx, parts[1:], line)

	case "/provider", "/providers":
		return h.handleProvider(ctx, parts[1:])

	case "/harness":
		return h.handleHarness(ctx, parts[1:])

	case "/models":
		// An alias of /model list: the model and its effort are one choice.
		return h.handleModel(ctx, append([]string{"list"}, parts[1:]...))

	case "/model":
		// The one model-and-effort choice: it lists the models with their
		// efforts and sets both (/model <provider> <model> <effort>).
		if len(parts) == 2 && !oneOf(strings.ToLower(parts[1]), "show", "list", "select", "effort") && canonicalNeutralProvider(parts[1]) == "" {
			return h.handleNeutral(ctx, "model", parts[1:], line)
		}
		return h.handleModel(ctx, parts[1:])

	case "/effort":
		// An alias of /model effort <level>; bare /effort shows the choice.
		if len(parts) == 1 {
			return h.handleModel(ctx, nil)
		}
		return h.handleModel(ctx, append([]string{"effort"}, parts[1:]...))

	case "/permission":
		return h.handlePermission(ctx, parts[1:])
	case "continue", "/continue":
		if cmd == "/continue" && len(parts) > 1 {
			return h.handleContinue(ctx, parts[1:])
		}
		if len(parts) == 1 {
			return h.controlWork(ctx, true, nil)
		}
		return "Usage: continue", nil
	case "/marshal":
		if len(parts) > 1 && strings.EqualFold(parts[1], "import") {
			return h.ws.marshalImport(ctx, marshalImportArgs(rawLine))
		}
		if len(parts) >= 3 && strings.EqualFold(parts[1], "settings") &&
			(len(parts) > 3 && parts[2] == settingscatalog.CodexHomeKey ||
				settingscatalog.WorkerGrantKey(parts[2]) || settingscatalog.EditionLabel == "default" && strings.EqualFold(parts[2], settingscatalog.WorkerTestCommandKey)) {
			value := strings.TrimSpace(line)
			for _, part := range parts[:3] {
				value = strings.TrimSpace(strings.TrimPrefix(value, part))
			}
			parts = append(parts[:3], value)
		}
		// /marshal amend <sentence> is the typed alias of /goal <sentence>: the
		// same router decides between a new goal, a goal edit and a plan
		// amendment. The Marshal's own amend proposal does not come through
		// here (it calls handleMarshal), so it still amends the plan.
		if len(parts) >= 3 && strings.EqualFold(parts[1], "amend") &&
			!(len(parts) == 3 && (strings.EqualFold(parts[2], "approve") || strings.EqualFold(parts[2], "deny"))) {
			return h.handleGoalShortForm(ctx, goalCommandText(rawLine))
		}
		return h.handleMarshal(ctx, parts[1:])

	case "/backup":
		return h.handleBackup(ctx, parts[1:])

	case "/store":
		return h.handleStore(ctx, parts[1:])

	case "/export":
		return h.handleExport(ctx, parts[1:])

	case "/alignment":
		return h.handleAlignment(ctx, parts[1:])

	case "/notify":
		return h.ws.notifyCommand(parts[1:]), nil

	case "/diff":
		if len(parts) > 2 {
			return diffUsage, nil
		}
		if len(parts) == 2 && parts[1] != "staged" && parts[1] != "unstaged" && parts[1] != "untracked" {
			return h.handleDiffSource(ctx, parts[1])
		}
		scope := ""
		if len(parts) == 2 {
			scope = parts[1]
		}
		return h.handleDiffScope(ctx, scope)

	case "/approvals":
		return h.handleApprovals(ctx, parts[1:])

	case "/approval":
		return h.handleApproval(ctx, parts[1:])

	case "/codex":
		return h.handleCodex(ctx, parts[1:], line)

	case "/claude":
		return h.handleClaude(ctx, parts[1:], line)

	case "/opencode":
		return h.handleOpenCode(ctx, parts[1:], line)
	case "/agy", "/antigravity":
		return h.handleAntigravity(ctx, parts[1:], line)

	case "/task-model":
		// The model a task runs on: the picker the Board's w opened on a
		// task row, now that the home screen draws no task list.
		if len(parts) != 2 {
			return "", fmt.Errorf("usage: /task-model <task id>")
		}
		h.ws.openTaskModelPicker(ctx, parts[1])
		return "", nil

	case "/view":
		return h.ws.handleViewCommand(ctx, parts[1:])

	case "/focus":
		return h.ws.handleViewCommand(ctx, []string{"focus"})

	case "/takeover", "/take-over":
		return h.ws.handleTakeoverCommand(ctx, parts[1:]...)

	case "/stop":
		if len(parts) > 2 || len(parts) == 2 && !oneOf(strings.ToLower(parts[1]), "all", "workers") {
			return "Usage: /stop", nil
		}
		return h.controlWork(ctx, false, nil)

	case "/mcp":
		return h.handleNeutral(ctx, "mcp", parts[1:], line)

	case "/plugin", "/plugins":
		return h.handleNeutral(ctx, "plugin", parts[1:], line)

	case "/apply":
		return h.handleNeutral(ctx, "apply", parts[1:], line)

	case "/sessions":
		return h.handleSessions(ctx, parts[1:])

	case "/fork":
		return h.handleNeutral(ctx, "fork", parts[1:], line)

	case "/search":
		return h.handleNeutral(ctx, "search", parts[1:], line)

	case "/features":
		return h.handleNeutral(ctx, "features", parts[1:], line)

	case "/skills":
		return h.handleNeutral(ctx, "skills", parts[1:], line)

	case "/skill":
		return h.handleNeutral(ctx, "skill", parts[1:], line)

	case "/login":
		return h.handleNeutral(ctx, "login", parts[1:], line)

	case "/logout":
		return h.handleNeutral(ctx, "logout", parts[1:], line)

	default:
		if !strings.HasPrefix(line, "/") {
			// Plain text runs nothing. Launching an agent spends the operator's
			// tokens and can touch the worktree, so it happens only when they
			// name one: a typo, a stray paste or a command typed without its
			// slash must never be read as consent to start a session.
			return plainTextRunsNothing(line, h.ws.knownCommand), nil
		}
		if strings.EqualFold(cmd, "/settings") {
			return "There is no /settings command. Use /marshal settings to see and change the settings.", nil
		}
		h.ws.mu.RLock()
		names := slices.Concat(h.ws.commandNames, marshalAliases)
		h.ws.mu.RUnlock()
		if near := nearestCommand(cmd, names); near != "" {
			return fmt.Sprintf("Unknown command %q. Did you mean %s? Nothing was run.", cmd, near), nil
		}
		if c := h.ws.composerChat(); c.id != "" && c.facts != nil && c.facts.Commands != nil && sourceOfContext(ctx) == commandSourceBoard {
			return fmt.Sprintf("Unknown command %q: neither Marshal nor %s has it here. If it is one of %s's own, it works only in %s's own terminal. Type /help for Marshal's.", cmd, c.name(), c.name(), c.name()), nil
		}
		return fmt.Sprintf("Unknown command %q. Type /help for available commands.", cmd), nil
	}
}

func (h *CommandHandler) handleAgents(ctx context.Context) (string, error) {
	h.ws.mu.Lock()
	defer h.ws.mu.Unlock()

	if len(h.ws.state.Participants) == 0 {
		return "No registered team participants. Harness availability is discovered when the workspace refreshes.", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("TEAM ROSTER (%d agents):\n", len(h.ws.state.Participants)))
	for _, p := range h.ws.state.Participants {
		active := "unavailable"
		if p.IsActive {
			active = "available"
		}
		sb.WriteString(fmt.Sprintf("  • %-14s | Role: %-10s | Harness: %-12s | Model: %-18s | %s\n",
			p.AgentID, p.Role, p.Harness, p.Model, active))
	}
	return sb.String(), nil
}

func (h *CommandHandler) handleClaims(ctx context.Context) (string, error) {
	h.ws.mu.Lock()
	defer h.ws.mu.Unlock()

	if len(h.ws.state.Claims) == 0 {
		return "No claims registered under the active goal.", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("CLAIMS (%d total):\n", len(h.ws.state.Claims)))
	for _, c := range h.ws.state.Claims {
		crit := ""
		if c.Criticality.IsCritical() {
			crit = " [CRITICAL]"
		}
		sb.WriteString(fmt.Sprintf("  [%-9s]%s %s: %s\n",
			c.State, crit, c.ID, RedactContent(c.NormalizedText, nil)))
	}
	return sb.String(), nil
}

func (h *CommandHandler) handleWhy(ctx context.Context) (string, error) {
	h.ws.mu.Lock()
	locked := true
	defer func() {
		if locked {
			h.ws.mu.Unlock()
		}
	}()

	// Explain the exact route /route last computed, while it still describes
	// the current goal revision. A route for another revision is stale.
	if last := h.ws.lastRoute; last != nil {
		goal := h.ws.state.Goal
		if last.goalID == goal.ID && last.goalRevision == goal.Revision {
			return "ADVISORY ROUTING EXPLANATION (NOT APPLIED):\n" + last.explanation, nil
		}
		h.ws.lastRoute = nil
		return fmt.Sprintf("The last route (%s) was computed for goal %s revision %d, and the goal has changed since. Run /route again.",
			last.request, orNone(last.goalID), last.goalRevision), nil
	}

	router, goalID := h.ws.router, h.ws.state.Goal.ID
	h.ws.mu.Unlock()
	locked = false
	if router != nil {
		plan, err := router.Route(ctx, model.ULTRARouteRequest{
			GoalID:    goalID,
			FixedRole: model.RoleDeveloper,
			Risk:      model.R1,
		})
		if err == nil {
			return fmt.Sprintf("ADVISORY ROUTING EXPLANATION (NOT APPLIED):\nDefault developer route at R1.\n%s", plan.Explanation), nil
		}
	}

	return "No route explanation is available yet.", nil
}

const f11Help = "Switch focus between chat and Board"

func (h *CommandHandler) helpText() string {
	help := `MARSHAL Terminal Workspace Commands:
  /status                  Show the run, its tasks, what it waits for, and readiness
  /goal                    Show the active goal
  /goal <sentence>         Set a new goal, or change the current one (or amend the running plan)
  /goal add-constraint|rm-constraint|cancel  Change the goal's constraints, or cancel it
  /goal version|diff|criteria|constraints|donotdo|progress  Read goal reports
  /roster, /agents         List registered participants, fixed roles, and harnesses
  /claims                  List active claims
  /evidence <id>|list      Inspect claim evidence or list stored artifacts
  /policy                  Read configured policy and observed gate decisions
  /memory                  Open the Memory view (also in Ctrl+K and on the Web Board)
  /memory [list|search <query>|provenance <id>]  Read project memory records
  /memory peers [agent authors…]  Show or set cross-agent visibility
  /memory inject [chan]    Govern how a native session receives the other agents' work
  /inspect [kind] <id>     Inspect a claim, evidence, checkpoint, task, handoff, approval, or agent
  /permission read <allow|deny> <path>  Record a session-only read decision
  /permission credential <request|revoke> <provider>  Control project credential use
  /egress [status|allow|revoke]  Inspect per-run endpoints; operator-only allow/revoke <run-id> <host[:port]>
  /approve [approval_id]    Approve a pending authenticated decision
  /reject [approval_id]     Reject a pending authenticated decision
  /route [key=value ...]   Compute an advisory route; it is not applied to Runtime
  /why                     Explain advisory routing
  /msg, /say <agent|all> <text>  Message the team session as the local owner (also typed in the Web chat box)
  /handoff <role> <summary> Hand the session turn to the active participant of a role (also in the Web chat box)
  /checkpoint create <reason>  Snapshot the project files
  /task create|assign|pause|resume|cancel|retry  Change a task
  /export                  Export an evidence bundle
  /rollback <id> [confirm <digest>]  Preview, then restore a snapshot (recovery point kept)
  /stop                    Stop running work and keep it
  continue                 Continue work stopped here
  /review [instructions]   Native review (Codex only); governed commit review takes no instructions
  /approval [inspect|diff] <id>  Inspect an approval; /codex approval for native policy
  /diff [staged|unstaged|untracked]  Open the working-tree diff (also in Ctrl+K); default: combined
  /diff branch|turn|<task>|<commit>  Open the diff of this branch, of the chat's last turn, of a task or of a recent commit; s goes to the next one
  /models [provider]       List models of the default provider, or of each installed provider
  /model [show]            Show execution model preferences and saved harness defaults
  /model <slug>            Select a model of the default provider (Codex, Claude)
  /model <provider> <model> <effort>   Set defaults for new native workers
  /model effort <level>               Set effort for the default provider
  /model select <provider> <model>    Set the model future governed runs use
  /harness [probe|status|select <role> <harness>]  Probe availability; selection unavailable
  /effort [<level>|default]  Show or set the reasoning effort future Codex runs request
  /provider [status|use <name>|check <name> [model]|config <name>]  Probe availability, choose the default provider, check one now (/providers alias)
  /backup [create|restore <backup_path> [confirm <digest>]]  Create a verified snapshot; preview, then restore one
  /store [check quick|check full|counts]  Schema, quick check and inventory; full can take long (5s timeout)
  /alignment [scope|violations|blast|deletions|status]  Advisory alignment results for this session's tasks
  /alignment resolve run:<run>/<task>#<n> <acknowledged|goal-amendment-needed> <reason>  Record a decision
  /features [list|enable <feature>|disable <feature>]  Native feature flags (Codex only)
  /login [provider]        Open the default provider's own login
  /logout [provider]       Open the default provider's own logout
  /mcp [list|add|rm]       Manage MCP servers of the default provider
  /plugin /plugins [list|add|rm]   Manage plugins of the default provider (not OpenCode)
  /apply <codex_task_id>   Apply a Codex cloud task diff (Codex only; snapshot first)
  /skills                  List local Codex skills (Codex only)
  /skill install <name>    Install a project-local Codex skill (Codex only)
  /fork [id|--last]        Fork a native session of the default provider
  /doctor [--verbose|codex|provider] Failures and warnings only (--verbose: every check), or native Codex doctor
  /search [on|off]         Open a native session with that search setting (Codex only)
  /codex [subcommand]      Full Codex control plane (status, models, review, exec, run, cli)
  /claude [subcommand]     Full Claude control plane (status, models, doctor, exec, run)
  /opencode [subcommand]   Native OpenCode sessions (new, continue, resume, fork, cli, run)
  /agy /antigravity [subcommand] Native Antigravity sessions (new, continue, resume, cli, prompt)
  /view [console|board|classic|chat|worker|show <agent>|hide|takeover] Choose what this terminal shows
  /focus                   Return to Marshal; the same as F11 in a conversation of your own
  /takeover, /take-over    Stop a worker and go on with its conversation yourself
  /task-model <task>       Choose the model a task runs on
  <prompt...>              Plain text runs nothing; use provider exec/run/prompt or a quoted prompt
  Unknown provider subcommands run nothing; /<provider> cli passes native arguments
  /update [install]        Check for a newer MARSHAL release, or install it
  /report [--id MR-…]      Report a problem: open the Web Board form (write, paste a log, preview, Submit); r on a pause or error card does the same
  /report --terminal       Build the scrubbed report here and preview it, then g issue · c copy · f keep · e re-check
  /verification <id>       Inspect a canonical verification run
  /help                    Short overview; /help all for this full reference
  /quit, /exit             Exit TUI workspace (session remains durable in SQLite)

Board Home:
  Ctrl+K: Action palette · F11: ` + f11Help + ` · Ctrl+X or Shift+X twice: Stop

Composer:
  /  or  @                 Opens the command menu as you type
  Up / Down                Move the highlight; the draft is left alone
  Tab / Shift+Tab          Cycle candidates into the draft; never submit
  Enter                    Accept a candidate; run a finished command with no explicit selection
  Esc                      Dismiss the menu, keeping what you typed
  Paste                    Long or multi-line pastes collapse to a placeholder
                           and are restored in full when you submit
  Select & copy            Works with the terminal's own selection` + operatorMemoryReviewHelp()
	return help + "\n\n" + marshalUsage + `
  Guidance only: /marshal models, deliver and plan-* name the real command paths and run nothing.
`
}

// helpAll is /help all (and its alias /marshal help): the full reference, which
// ends with the /marshal reference, plus the Manual commands in Manual mode.
func (h *CommandHandler) helpAll(ctx context.Context) string {
	help := paletteHelp() + "\n" + h.helpText()
	if manual, err := h.ws.manualMode(ctx); err == nil && manual {
		help += manualUsageExtras()
	}
	return h.qualifiedHelp(ctx, help)
}

// manualUsageExtras is what the /marshal reference adds in Manual mode.
func manualUsageExtras() string {
	extras := "\n" + manualUsage()
	if marshal.ManualSafeguardsOptional {
		extras += "  /marshal build <task> --skip-tests   Build without running the task checks\n" +
			"  /marshal accept-unreviewed <task>    Accept the hand-in without review\n" + manualEditUsage
	}
	return extras
}

// plainTextRunsNothing explains why a bare line did nothing, and names the ways
// to actually run something.
//
// The commonest reason for landing here is a command typed without its leading
// slash, so that case is answered with the command rather than with a lecture.
func plainTextRunsNothing(line string, known func(string) bool) string {
	trimmed := strings.TrimSpace(line)
	if first := strings.Fields(trimmed); len(first) > 0 && known != nil {
		if candidate := "/" + first[0]; known(candidate) {
			return fmt.Sprintf("Nothing was run. Did you mean %s?\n"+
				"  Commands need their leading slash.", candidate)
		}
	}
	return "Nothing was run: plain text does not start an agent.\n" +
		"  /codex exec <prompt>   Send this to Codex\n" +
		"  /claude exec <prompt>  Send this to Claude\n" +
		"  /opencode run <prompt> Open a native OpenCode session\n" +
		"  /agy prompt <prompt>     Open a native Antigravity session\n" +
		"  Ctrl+K           Find native provider sessions by name\n" +
		"  /help all         List every command"
}

// knownCommand reports whether a token names a command this workspace has.
func (w *Workspace) knownCommand(candidate string) bool {
	if w == nil || w.completer == nil {
		return false
	}
	if w.uiEvents != nil {
		w.mu.RLock()
		defer w.mu.RUnlock()
		for _, name := range w.commandNames {
			if name == candidate {
				return true
			}
		}
		return false
	}
	_, matches := w.completer.Suggest(candidate, len([]rune(candidate)))
	for _, m := range matches {
		if m == candidate {
			return true
		}
	}
	return false
}
