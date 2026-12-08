package tui

import (
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
)

// AccessMode defines whether a capability is Read, Write, or Execute.
type AccessMode string

const (
	AccessRead    AccessMode = "READ"
	AccessWrite   AccessMode = "WRITE"
	AccessExecute AccessMode = "EXECUTE"
)

// Capability defines a single user-operable Community feature across CLI and TUI.
type Capability struct {
	ID            string     // Unique identifier e.g. "goal.edit"
	Category      string     // e.g. "GOAL", "TEAM", "POLICY"
	Name          string     // Human-readable title
	Description   string     // Purpose and effect
	Access        AccessMode // READ, WRITE, EXECUTE
	CLISurface    string     // CLI command equivalent
	TUISurface    string     // TUI slash command or interactive view
	KeyboardPath  string     // The Board key that runs it (boardKeymap); empty when none does
	PalettePath   string     // palette searchable phrase
	IsDestructive bool       // Requires explicit confirmation if true
	RequiresDep   string     // Optional external dependency e.g. "agy"
	Core          bool       // Shown first when the palette opens with an empty query
	CoreOrder     int        // Display order among Core actions (1..N)
	CoreKey       string     // Single key shown in the palette's core list
	CoreLabel     string     // Short label shown in the palette's core list
}

// CapabilityRegistry manages the catalog of user-operable MARSHAL capabilities.
type CapabilityRegistry struct {
	capabilities map[string]Capability
	orderedIDs   []string
}

// GlobalRegistry holds the canonical capability catalog.
var GlobalRegistry *CapabilityRegistry

func init() {
	GlobalRegistry = NewCapabilityRegistry()
	registerAllCapabilities(GlobalRegistry)
}

// NewCapabilityRegistry creates an empty registry.
func NewCapabilityRegistry() *CapabilityRegistry {
	return &CapabilityRegistry{
		capabilities: make(map[string]Capability),
	}
}

// Register adds a capability to the registry.
func (r *CapabilityRegistry) Register(cap Capability) {
	if _, exists := r.capabilities[cap.ID]; !exists {
		r.orderedIDs = append(r.orderedIDs, cap.ID)
	}
	r.capabilities[cap.ID] = cap
}

// Get retrieves a capability by ID.
func (r *CapabilityRegistry) Get(id string) (Capability, bool) {
	c, ok := r.capabilities[id]
	return c, ok
}

// All returns all registered capabilities in registration order.
func (r *CapabilityRegistry) All() []Capability {
	var list []Capability
	for _, id := range r.orderedIDs {
		list = append(list, r.capabilities[id])
	}
	return list
}

// ToPaletteActions converts registered capabilities into searchable CommandPalette actions.
func (r *CapabilityRegistry) ToPaletteActions() []PaletteAction {
	var actions []PaletteAction
	for _, cap := range r.All() {
		actions = append(actions, PaletteAction{
			ID:          cap.ID,
			Category:    cap.Category,
			Title:       cap.Name,
			Description: cap.Description,
			Command:     cap.TUISurface,
			Shortcut:    cap.KeyboardPath,
			Core:        cap.Core,
			CoreOrder:   cap.CoreOrder,
			CoreKey:     cap.CoreKey,
			CoreLabel:   cap.CoreLabel,
		})
	}
	return actions
}

// ParityAuditReport summarizes the feature-parity status.
type ParityAuditReport struct {
	TotalCapabilities int
	ReadOnlyCount     int
	MutableCount      int
	TUIMappedCount    int
	CLIOnlyRemaining  int
	BlockedByDepCount int
}

// AuditParity verifies that all capabilities are mapped to TUI with zero CLI-only gaps.
func (r *CapabilityRegistry) AuditParity() ParityAuditReport {
	report := ParityAuditReport{
		TotalCapabilities: len(r.capabilities),
	}

	for _, cap := range r.capabilities {
		if cap.Access == AccessRead {
			report.ReadOnlyCount++
		} else {
			report.MutableCount++
		}

		// Mapped means the capability names a TUI surface. It deliberately does
		// not imply the surface was exercised: whether a command actually
		// dispatches is established by TestEveryRegisteredCommandIsDispatched
		// and the PTY conformance suite, not by a non-empty string here.
		if cap.TUISurface != "" {
			report.TUIMappedCount++
		} else {
			if cap.CLISurface != "" {
				report.CLIOnlyRemaining++
			}
		}

		if cap.RequiresDep != "" {
			report.BlockedByDepCount++
		}
	}

	return report
}

// FormatAuditReport outputs a formatted audit string matching user criteria.
func (r *CapabilityRegistry) FormatAuditReport() string {
	rep := r.AuditParity()
	var b strings.Builder
	b.WriteString("=== MARSHAL TUI v2 Capability Parity Audit ===\n")
	b.WriteString(fmt.Sprintf("Total capabilities:            %d\n", rep.TotalCapabilities))
	b.WriteString(fmt.Sprintf("Read-only:                     %d\n", rep.ReadOnlyCount))
	b.WriteString(fmt.Sprintf("Mutable:                       %d\n", rep.MutableCount))
	b.WriteString(fmt.Sprintf("TUI mapped:                    %d / %d\n", rep.TUIMappedCount, rep.TotalCapabilities))
	b.WriteString(fmt.Sprintf("CLI-only remaining:            %d\n", rep.CLIOnlyRemaining))
	b.WriteString(fmt.Sprintf("Blocked by external dependency: %d\n", rep.BlockedByDepCount))
	return b.String()
}

func registerAllCapabilities(r *CapabilityRegistry) {
	r.Register(Capability{ID: "verification.status", Category: "VERIFICATION", Name: "Inspect Process 06 verification", Description: "Read canonical evidence-driven verification state", Access: AccessRead, CLISurface: "", TUISurface: "/review <verification_id>", PalettePath: "verification status"})
	// Reports on historical Process 08 optimization cycles.
	r.Register(Capability{ID: "optimization.cycle.status", Category: "OPTIMIZATION", Name: "Inspect Process 08 optimization cycle", Description: "Read a canonical optimization cycle with its vetoes and blocked paths", Access: AccessRead, CLISurface: "", TUISurface: "/optimization <optimization_id>", PalettePath: "optimization cycle"})
	r.Register(Capability{ID: "optimization.candidates", Category: "OPTIMIZATION", Name: "Inspect optimization candidates", Description: "List candidates with their declared effects and cluster identity", Access: AccessRead, CLISurface: "", TUISurface: "/optimization <optimization_id>", PalettePath: "optimization candidates"})
	r.Register(Capability{ID: "optimization.counterfactuals", Category: "OPTIMIZATION", Name: "Inspect counterfactual evaluations", Description: "Read alternate-route comparisons with their stated limitations", Access: AccessRead, CLISurface: "", TUISurface: "/optimization <optimization_id>", PalettePath: "optimization counterfactuals"})
	r.Register(Capability{ID: "optimization.manifests", Category: "OPTIMIZATION", Name: "Inspect benchmark manifests", Description: "Read pinned benchmark provenance, including which runs were official", Access: AccessRead, CLISurface: "", TUISurface: "/optimization <optimization_id>", PalettePath: "optimization manifests"})
	// Goal controls
	// Each lifecycle verb is registered separately: TUISurface names exactly one
	// command so the palette, completion, and conformance harness can all parse
	// it. A combined "a, b, c" surface parses as a single unknown command.
	r.Register(Capability{
		ID: "goal.pause", Category: "GOAL", Name: "Pause Goal",
		Description: "Pause the active collaborative session",
		Access:      AccessWrite, CLISurface: "marshal pause",
		TUISurface: "/pause", PalettePath: "goal pause",
		Core: true, CoreOrder: 5, CoreKey: "p", CoreLabel: "pause everything",
	})
	r.Register(Capability{
		ID: "goal.resume", Category: "GOAL", Name: "Resume Goal",
		Description: "Resume a paused collaborative session",
		Access:      AccessWrite, CLISurface: "marshal resume",
		TUISurface: "/resume", PalettePath: "goal resume",
	})
	r.Register(Capability{
		ID: "goal.cancel", Category: "GOAL", Name: "Cancel Goal",
		Description: "Cancel active goal execution and record termination",
		Access:      AccessWrite, CLISurface: "marshal cancel",
		TUISurface: "/cancel", PalettePath: "goal cancel",
		IsDestructive: true,
	})

	// 2. Team & Collaboration Domain (10)
	r.Register(Capability{
		ID: "team.list", Category: "TEAM", Name: "List Participants",
		Description: "List all active agents, roles, and status",
		Access:      AccessRead, CLISurface: "marshal agents",
		TUISurface: "/roster", PalettePath: "agents list",
	})
	r.Register(Capability{
		ID: "team.message", Category: "TEAM", Name: "Message Agent",
		Description: "Send direct instruction to a specific agent",
		Access:      AccessWrite, CLISurface: "marshal msg @agent",
		TUISurface: "@<agent> <message>", PalettePath: "message agent",
	})
	r.Register(Capability{
		ID: "team.broadcast", Category: "TEAM", Name: "Broadcast Message",
		Description: "Send broadcast instruction to entire active team",
		Access:      AccessWrite, CLISurface: "marshal msg @team",
		TUISurface: "@team <message>", PalettePath: "message team broadcast",
	})
	r.Register(Capability{
		ID: "team.pause_resume", Category: "TEAM", Name: "Pause/Resume Agent",
		Description: "Pause or resume individual agent execution",
		Access:      AccessWrite, CLISurface: "marshal pause @agent",
		TUISurface: "/pause @<agent>", PalettePath: "agent pause resume",
	})
	r.Register(Capability{
		ID: "team.handoff", Category: "TEAM", Name: "Manage Handoffs",
		Description: "Initiate, inspect, and transition tasks between agents",
		Access:      AccessWrite, CLISurface: "marshal handoff",
		TUISurface: "/handoff", PalettePath: "handoff task",
	})

	// 3. Harness & ULTRA Domain (10)
	r.Register(Capability{
		ID: "harness.discover", Category: "HARNESS", Name: "Probe Harnesses",
		Description: "Probe local PATH and APIs for installed harnesses",
		Access:      AccessExecute, CLISurface: "marshal harness probe",
		TUISurface: "/harness probe", PalettePath: "harness probe discover",
	})
	r.Register(Capability{
		ID: "harness.status", Category: "HARNESS", Name: "Harness Status",
		Description: "Inspect discovered versions, paths, and availability",
		Access:      AccessRead, CLISurface: "marshal harness status",
		TUISurface: "/harness status", PalettePath: "harness status",
	})
	r.Register(Capability{
		ID: "harness.select", Category: "HARNESS", Name: "Select Harness",
		Description: "Unavailable until Runtime provides an authenticated execution-profile service",
		Access:      AccessWrite, CLISurface: "marshal harness select",
		TUISurface: "/harness select", PalettePath: "harness select",
	})
	r.Register(Capability{
		ID: "model.select", Category: "HARNESS", Name: "Select Model",
		Description: "Choose the model future governed codex or claude runs use (/model select <codex|claude> <model>)",
		Access:      AccessWrite, CLISurface: "marshal model select",
		TUISurface: "/model select", PalettePath: "model select",
	})
	registerMarshalModelChoices(r)
	r.Register(Capability{
		ID: "native.effort", Category: "HARNESS", Name: "Set Reasoning Effort",
		Description: "Unavailable until Runtime provides an authenticated execution-profile service",
		Access:      AccessWrite, CLISurface: "marshal effort",
		TUISurface: "/effort", PalettePath: "reasoning effort set",
	})
	r.Register(Capability{
		ID: "ultra.toggle", Category: "HARNESS", Name: "ULTRA Entitlement Status",
		Description: "Report that ULTRA is unavailable without a verified entitlement",
		Access:      AccessRead, CLISurface: "",
		TUISurface: "/ultra toggle", PalettePath: "ultra toggle mode",
	})

	// 4. Claims & Claim Graph Domain (8)
	r.Register(Capability{
		ID: "claim.inspect", Category: "CLAIMS", Name: "Inspect Claim",
		Description: "Detailed inspection of claim statement, support, counter-evidence",
		Access:      AccessRead, CLISurface: "marshal inspect C-...",
		TUISurface: "/inspect C-<id>", PalettePath: "claim inspect",
	})

	// 5. Evidence Domain (8)
	r.Register(Capability{
		ID: "evidence.export", Category: "EVIDENCE", Name: "Export Evidence Bundle",
		Description: "Export self-contained evidence bundle for external audit",
		Access:      AccessExecute, CLISurface: "marshal export evidence",
		TUISurface: "/export evidence", PalettePath: "evidence export bundle",
	})

	// 6. Alignment & Guard Domain (6)
	r.Register(Capability{
		ID: "alignment.scope", Category: "ALIGNMENT", Name: "View Scope Boundary",
		Description: "Inspect allowed paths and operational scope boundaries",
		Access:      AccessRead, CLISurface: "marshal alignment scope",
		TUISurface: "/alignment scope", PalettePath: "alignment scope",
	})
	r.Register(Capability{
		ID: "alignment.violations", Category: "ALIGNMENT", Name: "Inspect Violations",
		Description: "View detected out-of-scope modifications and warnings",
		Access:      AccessRead, CLISurface: "marshal alignment violations",
		TUISurface: "/alignment violations", PalettePath: "alignment violations",
	})
	r.Register(Capability{
		ID: "alignment.blast_radius", Category: "ALIGNMENT", Name: "Blast Radius",
		Description: "Compare predicted vs observed file change blast radius",
		Access:      AccessRead, CLISurface: "marshal alignment blast",
		TUISurface: "/alignment blast", PalettePath: "alignment blast radius",
	})
	r.Register(Capability{
		ID: "alignment.deletion_check", Category: "ALIGNMENT", Name: "Deletion Warnings",
		Description: "Inspect deletion-as-satisfaction anti-pattern warnings",
		Access:      AccessRead, CLISurface: "marshal alignment deletions",
		TUISurface: "/alignment deletions", PalettePath: "alignment deletion warnings",
	})
	r.Register(Capability{
		ID: "alignment.escalate", Category: "ALIGNMENT", Name: "Resolve Escalation",
		Description: "Approve or reject scope expansion request",
		Access:      AccessWrite, CLISurface: "marshal alignment resolve",
		TUISurface: "/alignment resolve", PalettePath: "alignment resolve escalation",
	})
	r.Register(Capability{
		ID: "alignment.guard_status", Category: "ALIGNMENT", Name: "Guard Status",
		Description: "Inspect overall Alignment Guard operational state",
		Access:      AccessRead, CLISurface: "marshal alignment status",
		TUISurface: "/alignment status", PalettePath: "alignment guard status",
	})

	// 7. Checkpoints & Rollback Domain (7)
	r.Register(Capability{
		ID: "checkpoint.list", Category: "CHECKPOINTS", Name: "List Checkpoints",
		Description: "List all created checkpoints, dates, and file counts",
		Access:      AccessRead, CLISurface: "marshal checkpoint list",
		TUISurface: "/checkpoint list", PalettePath: "checkpoints list",
	})
	r.Register(Capability{
		ID: "checkpoint.create", Category: "CHECKPOINTS", Name: "Create Checkpoint",
		Description: "Create a named handoff checkpoint with file & claim snapshot",
		Access:      AccessWrite, CLISurface: "marshal checkpoint create",
		TUISurface: "/checkpoint create <name>", PalettePath: "checkpoint create",
	})
	r.Register(Capability{
		ID: "checkpoint.inspect", Category: "CHECKPOINTS", Name: "Inspect Checkpoint",
		Description: "Inspect files, claims, and goal version bound to checkpoint",
		Access:      AccessRead, CLISurface: "marshal checkpoint inspect CP-...",
		TUISurface: "/checkpoint inspect CP-<id>", PalettePath: "checkpoint inspect",
	})
	r.Register(Capability{
		ID: "checkpoint.diff", Category: "CHECKPOINTS", Name: "Checkpoint Diff",
		Description: "View code diff between current worktree and checkpoint",
		Access:      AccessRead, CLISurface: "marshal checkpoint diff CP-...",
		TUISurface: "/checkpoint diff CP-<id>", PalettePath: "checkpoint diff",
	})
	r.Register(Capability{
		ID: "checkpoint.rollback", Category: "CHECKPOINTS", Name: "Execute Rollback",
		Description: "Unavailable until authenticated runtime restoration is implemented",
		Access:      AccessExecute, CLISurface: "marshal rollback CP-...",
		TUISurface: "/rollback CP-<id>", PalettePath: "rollback checkpoint",
		IsDestructive: true,
	})
	r.Register(Capability{
		ID: "checkpoint.cancel_rollback", Category: "CHECKPOINTS", Name: "Cancel Rollback",
		Description: "Dismiss pending rollback prompt",
		Access:      AccessWrite, CLISurface: "marshal rollback cancel",
		TUISurface: "/rollback cancel", PalettePath: "rollback cancel",
	})
	r.Register(Capability{
		ID: "checkpoint.history", Category: "CHECKPOINTS", Name: "Rollback History",
		Description: "View historical rollback events and reasons",
		Access:      AccessRead, CLISurface: "marshal rollback history",
		TUISurface: "/rollback history", PalettePath: "rollback history",
	})

	// 8. Budget & Termination Domain (6)
	r.Register(Capability{
		ID: "budget.termination", Category: "BUDGET", Name: "Termination Status",
		Description: "Inspect contract termination state and reason",
		Access:      AccessRead, CLISurface: "marshal termination",
		TUISurface: "/termination", PalettePath: "termination status reason",
	})

	// 9. Approvals Domain (6)
	r.Register(Capability{
		ID: "approval.list", Category: "APPROVALS", Name: "List Approvals",
		Description: "View pending approval requests with risk ratings",
		Access:      AccessRead, CLISurface: "marshal approvals",
		TUISurface: "/approvals", PalettePath: "approvals list",
	})
	r.Register(Capability{
		ID: "approval.inspect", Category: "APPROVALS", Name: "Inspect Approval",
		Description: "View detailed reason, requested paths, and policy rule",
		Access:      AccessRead, CLISurface: "marshal approval inspect <id>",
		TUISurface: "/approval inspect <id>", PalettePath: "approval inspect",
	})
	r.Register(Capability{
		ID: "approval.diff", Category: "APPROVALS", Name: "Approval Diff",
		Description: "Inspect diff associated with an approval request",
		Access:      AccessRead, CLISurface: "marshal approval diff <id>",
		TUISurface: "/approval diff <id>", PalettePath: "approval diff",
	})
	r.Register(Capability{
		ID: "approval.approve", Category: "APPROVALS", Name: "Approve Request",
		Description: "Grant permission for pending action or out-of-scope write",
		Access:      AccessWrite, CLISurface: "marshal approve <id>",
		TUISurface: "/approve <id>", PalettePath: "approve request",
	})
	r.Register(Capability{
		ID: "approval.reject", Category: "APPROVALS", Name: "Reject Request",
		Description: "Deny permission for pending action or out-of-scope write",
		Access:      AccessWrite, CLISurface: "marshal reject <id>",
		TUISurface: "/reject <id>", PalettePath: "reject request",
	})
	r.Register(Capability{
		ID: "approval.history", Category: "APPROVALS", Name: "Approval History",
		Description: "Inspect past approvals, approvers, and timestamps",
		Access:      AccessRead, CLISurface: "marshal approvals history",
		TUISurface: "/approvals history", PalettePath: "approval history",
	})

	// 10. Tasks & Work Activity Domain (7)
	r.Register(Capability{
		ID: "task.list", Category: "TASKS", Name: "List Tasks",
		Description: "List all active, pending, and completed tasks",
		Access:      AccessRead, CLISurface: "marshal tasks",
		TUISurface: "/tasks", PalettePath: "tasks list",
	})
	r.Register(Capability{
		ID: "task.create", Category: "TASKS", Name: "Create Task",
		Description: "Create a new assigned task with priority",
		Access:      AccessWrite, CLISurface: "marshal task create",
		TUISurface: "/task create", PalettePath: "task create",
	})
	r.Register(Capability{
		ID: "task.inspect", Category: "TASKS", Name: "Inspect Task",
		Description: "View task owner, reviewer, files, and dependencies",
		Access:      AccessRead, CLISurface: "marshal task inspect T-...",
		TUISurface: "/task inspect T-<id>", PalettePath: "task inspect",
	})
	r.Register(Capability{
		ID: "task.assign", Category: "TASKS", Name: "Assign Task",
		Description: "Assign owner and reviewer to a task",
		Access:      AccessWrite, CLISurface: "marshal task assign",
		TUISurface: "/task assign", PalettePath: "task assign",
	})
	// One capability per command. A packed surface such as
	// "/task pause / resume / cancel" parses as a single unknown command, so it
	// advertises three controls while providing none that resolve.
	r.Register(Capability{
		ID: "task.pause", Category: "TASKS", Name: "Pause Task",
		Description: "Pause an individual task",
		Access:      AccessWrite, CLISurface: "marshal task pause",
		TUISurface: "/task pause", PalettePath: "task pause",
	})
	r.Register(Capability{
		ID: "task.resume", Category: "TASKS", Name: "Resume Task",
		Description: "Resume a paused task",
		Access:      AccessWrite, CLISurface: "marshal task resume",
		TUISurface: "/task resume", PalettePath: "task resume",
	})
	r.Register(Capability{
		ID: "task.cancel", Category: "TASKS", Name: "Cancel Task",
		Description: "Cancel an individual task",
		Access:      AccessWrite, CLISurface: "marshal task cancel",
		TUISurface: "/task cancel", PalettePath: "task cancel",
		IsDestructive: true,
	})
	r.Register(Capability{
		ID: "task.retry", Category: "TASKS", Name: "Retry Task",
		Description: "Retry a failed or blocked task with fresh context",
		Access:      AccessWrite, CLISurface: "marshal task retry",
		TUISurface: "/task retry T-<id>", PalettePath: "task retry",
		Core: true, CoreOrder: 3, CoreKey: "r", CoreLabel: "restart a task",
	})
	r.Register(Capability{
		ID: "task.ownership", Category: "TASKS", Name: "Task Ownership",
		Description: "View active work ownership, blockers, and leases",
		Access:      AccessRead, CLISurface: "marshal task ownership",
		TUISurface: "/task ownership", PalettePath: "task ownership",
	})

	// 11. Security, Policy & Sandbox Domain (8)
	r.Register(Capability{
		ID: "policy.sandbox", Category: "POLICY", Name: "Open Codex with a sandbox mode",
		Description: "Open native Codex with its read-only or workspace-write sandbox",
		Access:      AccessExecute,
		TUISurface:  "/sandbox read-only", PalettePath: "codex sandbox",
	})
	r.Register(Capability{
		ID: "provider.status", Category: "PROVIDER", Name: "Provider Status",
		Description: "Inspect provider endpoints, auth tokens, and egress availability",
		Access:      AccessRead, CLISurface: "marshal provider status",
		TUISurface: "/provider status", PalettePath: "provider status egress",
	})
	r.Register(Capability{
		ID: "provider.configure", Category: "PROVIDER", Name: "Configure Provider",
		Description: "Set provider API key securely and configure endpoints",
		Access:      AccessWrite, CLISurface: "marshal provider config",
		TUISurface: "/provider config", PalettePath: "provider configure key",
	})

	// 12. Memory & Epistemic Domain (6)
	r.Register(Capability{
		ID: "memory.inspect", Category: "MEMORY", Name: "Inspect Shared Memory",
		Description: "View epistemic knowledge items and shared team state",
		Access:      AccessRead, CLISurface: "marshal memory",
		TUISurface: "/memory", PalettePath: "memory inspect shared",
	})
	r.Register(Capability{
		ID: "memory.search", Category: "MEMORY", Name: "Search Memory",
		Description: "Full-text search over shared epistemic memories and provenances",
		Access:      AccessRead, CLISurface: "marshal memory search <query>",
		TUISurface: "/memory search <query>", PalettePath: "memory search",
	})
	r.Register(Capability{
		ID: "memory.provenance", Category: "MEMORY", Name: "Memory Provenance",
		Description: "Inspect origin agent, timestamp, and verification for memory",
		Access:      AccessRead, CLISurface: "marshal memory provenance",
		TUISurface: "/memory provenance", PalettePath: "memory provenance",
	})
	r.Register(Capability{
		ID: "constraints.reinjection", Category: "EPISTEMIC", Name: "Reinjection Digests",
		Description: "Inspect cryptographic constraint digests re-injected on handoff",
		Access:      AccessRead, CLISurface: "marshal reinjection",
		TUISurface: "/reinjection", PalettePath: "reinjection constraint digests",
	})

	// 13. Operations & Diagnostics Domain (6)
	r.Register(Capability{
		ID: "update.check", Category: "SYSTEM", Name: "Update MARSHAL",
		Description: "Check for a newer published release and install it after verifying its checksum",
		Access:      AccessRead, CLISurface: "marshal update",
		TUISurface: "/update", KeyboardPath: "F10", PalettePath: "update release install version",
	})
	r.Register(Capability{
		ID: "report.problem", Category: "SYSTEM", Name: "Report a problem",
		Description: "Build a scrubbed local problem report, preview it, then open a prefilled GitHub issue, copy it or keep the file",
		Access:      AccessWrite, CLISurface: "marshal report",
		TUISurface: "/report", PalettePath: "report problem bug issue crash",
	})
	r.Register(Capability{
		ID: "doctor.run", Category: "SYSTEM", Name: "System Diagnostics",
		Description: "Run full doctor suite checking database, harnesses, sandbox, and git",
		Access:      AccessRead, CLISurface: "marshal doctor",
		TUISurface: "/doctor", PalettePath: "doctor diagnostics system",
	})
	r.Register(Capability{
		ID: "runtime.status", Category: "SYSTEM", Name: "Runtime Status",
		Description: "Inspect runtime event loop, subscribers, and goroutine health",
		Access:      AccessRead, CLISurface: "marshal runtime",
		TUISurface: "/runtime", PalettePath: "runtime status",
	})
	r.Register(Capability{
		ID: "store.status", Category: "SYSTEM", Name: "Store Status",
		Description: "Inspect SQLite schema version, migration state, and integrity",
		Access:      AccessRead, CLISurface: "marshal store",
		TUISurface: "/store", PalettePath: "store database schema sqlite",
	})
	r.Register(Capability{
		ID: "backup.create", Category: "OPERATIONS", Name: "Create Backup Snapshot",
		Description: "Create a full backup snapshot of session and database state",
		Access:      AccessExecute, CLISurface: "marshal backup create",
		TUISurface: "/backup create", PalettePath: "backup create snapshot",
	})
	r.Register(Capability{
		ID: "backup.restore", Category: "OPERATIONS", Name: "Restore Backup Snapshot",
		Description: "Restore session and database state from a backup archive",
		Access:      AccessExecute, CLISurface: "marshal backup restore <id>",
		TUISurface: "/backup restore <id>", PalettePath: "backup restore",
		IsDestructive: true,
	})
	r.Register(Capability{
		ID: "fingerprint.inspect", Category: "SYSTEM", Name: "Failure Fingerprint",
		Description: "Inspect failure fingerprints and recurring error patterns",
		Access:      AccessRead, CLISurface: "marshal fingerprint",
		TUISurface: "/fingerprint", PalettePath: "failure fingerprint recurring errors",
	})
}

// registerMarshalModelChoices offers the Marshal model choice in the command
// palette: searching "choose marshal model" lists one row per provider this
// edition's Marshal accepts (app.MarshalProviders), and each row runs the same
// /marshal model <provider> command an operator would type. The plain
// /marshal entry comes first so completion describes /marshal itself.
func registerMarshalModelChoices(r *CapabilityRegistry) {
	r.Register(Capability{
		ID: "marshal.session", Category: "MARSHAL", Name: "Marshal",
		Description: "Show the Marshal run status and the /marshal commands",
		Access:      AccessExecute,
		TUISurface:  "/marshal", PalettePath: "marshal status commands",
	})
	for _, provider := range app.MarshalProviders() {
		r.Register(Capability{
			ID: "marshal.model." + provider, Category: "MARSHAL", Name: "Choose Marshal model: " + provider,
			Description: "Make " + provider + " the Marshal model; a running planning chat on another provider is replaced",
			Access:      AccessWrite,
			TUISurface:  "/marshal model " + provider, PalettePath: "choose marshal model " + provider,
		})
	}
}
