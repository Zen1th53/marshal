package tui

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"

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
	// Every lane advances the sequence, so an intervening command cancels a
	// report confirmation without accessing the ordinary lane's report.
	commandSequence atomic.Uint64
	report          *tuiReport
}

func NewCommandHandler(ws *Workspace) *CommandHandler {
	return &CommandHandler{ws: ws}
}

const retiredUltraNote = "ULTRA was removed. Workers run in parallel within their limits."

// Handle processes an interactive slash command line.
func (h *CommandHandler) Handle(ctx context.Context, line string) (string, error) {
	rawLine := line
	line = strings.TrimSpace(line)
	if line == "" {
		return "", nil
	}

	parts := strings.Fields(line)
	cmd := strings.ToLower(parts[0])
	sequence := h.commandSequence.Add(1)
	if cmd != "/update" {
		h.pendingUpdate.Store(nil)
	}
	// A pending /goal cancel is confirmed by /goal cancel confirm straight after
	// it or withdrawn by any other command, so a confirm typed later cannot
	// cancel a goal the person stopped asking about.
	if h.ws != nil && !(cmd == "/goal" && len(parts) == 3 && strings.EqualFold(parts[1], "cancel") && strings.EqualFold(parts[2], "confirm")) {
		h.ws.askGoalCancel(nil)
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
	if usage := workCommandUsage(parts); usage != "" {
		return usage, nil
	}

	// Read commands must render the current canonical revision, rather than
	// the cache from before a runtime update.
	switch cmd {
	case "/budget", "/goal", "/roster", "/agents", "/claims", "/evidence", "/why", "/inspect", "/export", "/route", "/policy", "/context":
		if err := h.ws.RefreshState(ctx); err != nil {
			return "", fmt.Errorf("refresh command state: %w", err)
		}
	}

	switch cmd {
	case "/egress":
		return h.handleEgress(ctx, parts[1:])

	case "/help", "/?":
		if len(parts) == 1 {
			return helpOverview, nil
		}
		if len(parts) == 2 && parts[1] == "all" {
			return h.qualifiedHelp(ctx, h.helpText()), nil
		}
		return "Usage: /help [all]", nil

	case "/quit", "/exit":
		if len(parts) != 1 {
			return "Usage: /quit or /exit", nil
		}
		h.ws.mu.Lock()
		h.ws.exitRequested = true
		h.ws.mu.Unlock()
		return "Exiting MARSHAL terminal workspace. Any durable session data is preserved.", nil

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
			return "No active goal set. Use /goal create <request>.", nil
		}
		return fmt.Sprintf("Active Goal [v%d]: %s (ID: %s)", state.Goal.Revision, RedactContent(state.Goal.DesiredOutcome, state.KnownSecrets), state.Goal.ID), nil

	case "/budget":
		return h.handleGoalLimits(ctx, parts[1:])

	case "/mode":
		modeMeaning := "The mode is a supervision preference: it grants no authority, hard approvals always stay with you."
		if len(parts) < 2 {
			h.ws.mu.RLock()
			mode := h.ws.state.SessionMode
			h.ws.mu.RUnlock()
			return fmt.Sprintf("Current mode: %s (options: manual, auto)\n%s", mode, modeMeaning), nil
		}
		mode := strings.ToLower(parts[1])
		switch mode {
		case "manual", "auto":
			h.ws.mu.Lock()
			h.ws.mode = mode
			h.ws.state.SessionMode = strings.ToUpper(mode)
			h.ws.mu.Unlock()
			return fmt.Sprintf("Operating mode switched to %s. %s", strings.ToUpper(mode), modeMeaning), nil
		case "ultra":
			return retiredUltraNote, nil
		default:
			return "Invalid mode. Supported modes: manual, auto", nil
		}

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

	case "/optimization":
		if len(parts) != 2 {
			return "Usage: /optimization <cycle_id>", nil
		}
		return h.handleOptimizationCycle(ctx, parts[1])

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
		if len(parts) == 2 && strings.EqualFold(parts[1], "all") {
			return h.handleRunControlAll(ctx, "pause")
		}
		return h.handleRunControl(ctx, "pause", parts[1:])

	case "/resume":
		if len(parts) == 2 && strings.EqualFold(parts[1], "all") {
			return h.handleRunControlAll(ctx, "resume")
		}
		// "run:<id>" or no argument controls a MARSHAL run; anything else is
		// native resume syntax such as --last for the default provider.
		if len(parts) > 1 && !strings.HasPrefix(parts[1], "run:") {
			return h.handleNeutral(ctx, "resume", parts[1:], line)
		}
		if len(parts) > 2 {
			return "Usage: /resume [run:<id>|all]  (native session: /resume --last)", nil
		}
		return h.handleRunControl(ctx, "resume", parts[1:])

	case "/cancel":
		return h.handleRunControl(ctx, "cancel", parts[1:])

	case "/doctor":
		if len(parts) > 1 && (strings.EqualFold(parts[1], "codex") || strings.EqualFold(parts[1], "provider")) {
			return h.handleCodex(ctx, []string{"doctor"}, line)
		}
		return h.handleDoctor(ctx)

	case "/tasks", "/task":
		if len(parts) > 1 && !strings.EqualFold(parts[1], "list") && !strings.EqualFold(parts[1], "inspect") && !strings.EqualFold(parts[1], "ownership") && !strings.EqualFold(parts[1], "--scope") {
			return h.handleTaskMutation(ctx, parts[1:])
		}
		return h.handleTasks(ctx, parts[1:], line)

	case "/policy":
		return h.handlePolicy(ctx, parts[1:])

	case "/sandbox":
		if len(parts) == 1 {
			return sandboxStatusText + "\nUsage: /sandbox <read-only|workspace-write>", nil
		}
		return h.handleCodex(ctx, append([]string{"sandbox"}, parts[1:]...), line)

	case "/memory":
		return h.handleMemory(ctx, parts[1:], line)

	case "/provider", "/providers":
		return h.handleProvider(ctx, parts[1:])

	case "/harness":
		return h.handleHarness(ctx, parts[1:])

	case "/models":
		return h.handleNeutral(ctx, "models", parts[1:], line)

	case "/model":
		if len(parts) == 2 && !oneOf(strings.ToLower(parts[1]), "show", "select", "effort") {
			return h.handleNeutral(ctx, "model", parts[1:], line)
		}
		return h.handleModel(ctx, parts[1:])

	case "/effort":
		return h.handleEffort(ctx, parts[1:])

	case "/ultra":
		return retiredUltraNote, nil

	case "/permission":
		return h.handlePermission(ctx, parts[1:])
	case "/continue":
		return h.handleContinue(ctx, parts[1:])
	case "/marshal":
		if len(parts) > 1 && strings.EqualFold(parts[1], "import") {
			return h.ws.marshalImport(ctx, marshalImportArgs(rawLine))
		}
		if len(parts) >= 3 && strings.EqualFold(parts[1], "settings") &&
			(len(parts) > 3 && parts[2] == settingscatalog.CodexHomeKey ||
				settingscatalog.EditionLabel == "default" && strings.EqualFold(parts[2], settingscatalog.WorkerTestCommandKey)) {
			value := strings.TrimSpace(line)
			for _, part := range parts[:3] {
				value = strings.TrimSpace(strings.TrimPrefix(value, part))
			}
			parts = append(parts[:3], value)
		}
		return h.handleMarshal(ctx, parts[1:])

	case "/backup":
		return h.handleBackup(ctx, parts[1:])

	case "/fingerprint":
		return h.handleFingerprint(ctx)

	case "/runtime":
		return h.handleRuntime(ctx)

	case "/store":
		return h.handleStore(ctx, parts[1:])

	case "/export":
		return h.handleExport(ctx, parts[1:])

	case "/blind":
		return h.handleBlind(ctx, parts[1:])

	case "/reinjection":
		return h.handleReinjection(ctx)

	case "/alignment":
		return h.handleAlignment(ctx, parts[1:])

	case "/notify":
		return h.ws.notifyCommand(parts[1:]), nil

	case "/diff":
		if len(parts) > 2 || (len(parts) == 2 && parts[1] != "staged" && parts[1] != "unstaged" && parts[1] != "untracked") {
			return "Usage: /diff [staged|unstaged|untracked]", nil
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

	case "/termination":
		return h.handleTermination(ctx)

	case "/context":
		return h.handleContext(ctx, parts[1:])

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
		if len(parts) > 1 && (parts[1] == "all" || parts[1] == "workers") {
			return h.ws.StopAllWorkers(ctx), nil
		}
		return "Usage: /stop all (stops all background worker sessions while keeping MARSHAL active)", nil

	case "/mcp":
		return h.handleNeutral(ctx, "mcp", parts[1:], line)

	case "/plugin", "/plugins":
		return h.handleNeutral(ctx, "plugin", parts[1:], line)

	case "/apply":
		return h.handleNeutral(ctx, "apply", parts[1:], line)

	case "/sessions":
		if len(parts) != 1 {
			return "Usage: /sessions", nil
		}
		return h.handleSessionInventory(ctx, "")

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

const helpOverview = `Talk to the Marshal: /marshal chat — plan and coordinate work
  /marshal status   View the plan and task progress
  /marshal approve  Approve the drafted plan and start work
  /marshal close    Deliver the verified result
  /status           Workspace status · /models: provider details
  /diff             Review changes · F2: Review · F3: Diff
  Native sessions: /codex · /claude · /opencode · /agy
  F7: Codex · F8: Claude · F9: OpenCode · F12: Antigravity
  F11: ` + f11Help + ` · Ctrl+X: Stop workers · /exit: Exit
  /help all         Full reference (PgUp/PgDn to page) · F1: This overview`

func (h *CommandHandler) helpText() string {
	help := `MARSHAL Terminal Workspace Commands:
  /status                  Show current run status and readiness
  /goal                    Show the active goal
  /goal create|edit|add-constraint|rm-constraint|cancel  Change the goal
  /goal version|diff|criteria|constraints|donotdo|progress  Read goal reports
  /budget [set <key=value>...|clear]  View usage or change goal limits
  /marshal <goal>          Plan with a Marshal model, then marshal the work to agents (/marshal help)
  /mode [manual|auto]       Switch session supervision mode label
  /roster, /agents         List registered participants, fixed roles, and harnesses
  /claims                  List active claims
  /evidence <id>|list      Inspect claim evidence or list stored artifacts
  /policy                  Read configured policy and observed gate decisions
  /context                 Show the advisory context strategy
  /optimization <id>       Inspect a Process 08 governed optimization cycle and refusals
  /memory [list|search <query>|provenance <id>]  Read project memory records
  /memory peers [agent authors…]  Show or set cross-agent visibility
  /memory inject [chan]    Govern how a native session receives the other agents' work
  /inspect [kind] <id>     Inspect a claim, evidence, checkpoint, task, handoff, approval, or agent
  /permission read <allow|deny> <path>  Record a session-only read decision
  /permission credential <request|revoke> <provider>  Control project credential use
  /continue <claude|codex> <path>  Continue project-scoped earlier work after a read grant
  /egress [status|allow|revoke]  Inspect per-run endpoints; operator-only allow/revoke <run-id> <host[:port]>
  /approve [approval_id]    Approve a pending authenticated decision
  /reject [approval_id]     Reject a pending authenticated decision
  /route [key=value ...]   Compute an advisory route; it is not applied to Runtime
  /why                     Explain advisory routing
  /msg, /say <agent|all> <text>  Message the team session as the local owner
  /handoff <role> <summary> Hand the session turn to the active participant of a role
  /checkpoint create <reason>  Snapshot the project files
  /task create|assign|pause|resume|cancel|retry  Change a task
  /export                  Export an evidence bundle
  /rollback <id> [confirm <digest>]  Preview, then restore a snapshot (recovery point kept)
  /pause [run:<id>|all]    Pause a run of this session, or all (stops new dispatch)
  /resume [run:<id>|all]   Resume a paused run, or all; /resume --last: native resume (default provider)
  /cancel [run:<id>]       Cancel a run of this session and its provider turns
  /review [instructions]   Native review (Codex only); governed commit review takes no instructions
  /approval [inspect|diff] <id>  Inspect an approval; /codex approval for native policy
  /termination             Inspect termination state
  /notify on|off|status    bell and desktop notifications
  /diff [staged|unstaged|untracked]  Bounded diff inventory (default: combined)
  /models [provider]       List models of the default provider, or of each installed provider
  /model [show]            Show execution model preferences and saved harness defaults
  /model <slug>            Select a model of the default provider (Codex, Claude)
  /model <provider> <model> <effort>   Set defaults for new native workers
  /model effort <level>               Set effort for the default provider
  /model select <provider> <model>    Set the model future governed runs use
  /harness [probe|status|select <role> <harness>]  Probe availability; selection unavailable
  /effort [<level>|default]  Show or set the reasoning effort future Codex runs request
  /provider [status|use <name>|config <name>]  Probe availability, choose the default provider (/providers alias)
  /sandbox <read-only|workspace-write>  Open native Codex
  /backup [create|restore <backup_path> [confirm <digest>]]  Create a verified snapshot; preview, then restore one
  /fingerprint             Report per-run fingerprint history unavailable
  /runtime                 Report runtime execution health NOT VERIFIED
  /store [check quick|check full|counts]  Schema, quick check and inventory; full can take long (5s timeout)
  /reinjection             Report execution-bound constraint digest NOT VERIFIED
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
  /doctor [codex|provider] Run system diagnostics, or native Codex doctor
  /search [on|off]         Open a native session with that search setting (Codex only)
  /codex [subcommand]      Full Codex control plane (status, models, review, exec, run, cli)
  /claude [subcommand]     Full Claude control plane (status, models, doctor, exec, run)
  /opencode [subcommand]   Native OpenCode sessions (new, continue, resume, fork, cli, run)
  /agy /antigravity [subcommand] Native Antigravity sessions (new, continue, resume, cli, prompt)
  /view [board|classic|chat native|tmux|focus|side-by-side|worker|show <agent>|hide|follow|readonly|takeover] Manage worker layouts and views (/focus alias)
  /takeover, /take-over    Enable interactive typing in the active worker pane
  /task-model <task>       Choose the model a task runs on
  /stop all                Stop all worker sessions while keeping MARSHAL active
  <prompt...>              Plain text runs nothing; use provider exec/run/prompt or a quoted prompt
  Unknown provider subcommands run nothing; /<provider> cli passes native arguments
  /update [install]        Check for a newer MARSHAL release, or install it
  /report [--security]     Build a scrubbed problem report, preview it, then g issue · c copy · f keep · e re-check
  /verification <id>       Inspect a canonical verification run
  /help, /?                Short overview; /help all for this full reference
  /quit, /exit             Exit TUI workspace (session remains durable in SQLite)

Function Keys & Shortcuts:
  F1: Help       F2: Review     F3: Diff viewer
  F4: Status     F5: Models     F6: MCP failure
  F7: Codex      F8: Claude     F9: OpenCode     F12: Antigravity
  F10: Update    F11: ` + f11Help + `    Ctrl+X: Stop all workers

Composer:
  /  or  @                 Opens the command menu as you type
  Up / Down                Move the highlight; the draft is left alone
  Tab / Shift+Tab          Cycle candidates into the draft; never submit
  Enter                    Accept a candidate; run a finished command with no explicit selection
  Esc                      Dismiss the menu, keeping what you typed
  Paste                    Long or multi-line pastes collapse to a placeholder
                           and are restored in full when you submit
  Select & copy            Works with the terminal's own selection` + operatorMemoryReviewHelp()
	return help + `
More /marshal commands (/marshal help lists all):
  /marshal retry <task>    Retry a returned or escalated task
  /marshal reassign <task> <provider> [model] [effort]  Reassign an escalated task
  /marshal cancel <task>   Cancel an escalated task
  /marshal draft discard   Discard an unimported draft
  Guidance only: /marshal pause, models, deliver and plan-* name the real command paths and run nothing.
`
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
		"  F7 / F8 / F9 / F12  Open Codex, Claude, OpenCode, or Antigravity\n" +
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
