package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Zen1th53/marshal/internal/adapter/opencode"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/google/uuid"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/bundle"
	"github.com/Zen1th53/marshal/internal/doctor"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/reinjection"
	"github.com/Zen1th53/marshal/internal/store"
)

// handleDoctor runs the canonical system diagnostics and renders a structured report.
func (h *CommandHandler) handleDoctor(ctx context.Context, verbose bool) (string, error) {
	root := h.ws.workDir
	if root == "" || root == "." {
		cwd, err := os.Getwd()
		if err == nil {
			root = cwd
		}
	}

	report := doctor.Check(ctx, root, doctor.Options{})

	th := h.ws.theme
	if th == nil {
		th = NewTheme(ThemeDefault, true, true)
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s SYSTEM DIAGNOSTICS [Verdict: %s]\n",
		th.Colorize(th.Marshal, "╭─"),
		th.RenderBadge(string(report.Verdict)),
	))
	b.WriteString(fmt.Sprintf("%s%s\n", th.BoxTRight, strings.Repeat(th.BoxHoriz, 50)))

	hidden := 0
	for _, res := range report.Results {
		if !verbose && !doctor.NeedsAttention(res.Verdict) {
			hidden++
			continue
		}
		badge := th.RenderBadge(string(res.Verdict))
		b.WriteString(fmt.Sprintf("%s %s %-20s %s\n",
			th.BoxVert,
			PadRight(badge, 14),
			res.Name,
			th.Colorize(th.Muted, res.Detail),
		))
	}
	if hidden > 0 {
		b.WriteString(fmt.Sprintf("%s %s\n", th.BoxVert, th.Colorize(th.Muted, fmt.Sprintf("%d more checks are fine or optional; /doctor --verbose lists them.", hidden))))
	}
	b.WriteString(fmt.Sprintf("%s%s\n", th.BoxBottomLeft, strings.Repeat(th.BoxHoriz, 50)))

	if report.Verdict != doctor.Pass {
		b.WriteString("Run marshal doctor from the project root for detailed checks; use marshal init if the project is not initialized.\n")
	}
	return b.String(), nil
}

// handleTasks handles /tasks and /task subcommands.
// taskScopeFlag strips a trailing "--scope project|active" and reports the
// requested scope. Project scope is the default; it is always labelled.
func taskScopeFlag(args []string) ([]string, string, bool) {
	for i, arg := range args {
		if !strings.EqualFold(arg, "--scope") {
			continue
		}
		if i != len(args)-2 {
			return nil, "", false
		}
		scope := strings.ToLower(args[i+1])
		if scope != "project" && scope != "active" {
			return nil, "", false
		}
		return args[:i], scope, true
	}
	return args, "project", true
}

// scopedTasks lists the project's tasks, or only those of the active plan.
// The returned label says which, so a session-oriented screen never shows
// project-wide work without saying so.
func (h *CommandHandler) scopedTasks(ctx context.Context, scope string) ([]model.Task, string, error) {
	tasks, err := h.ws.store.ListTasks(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("list tasks: %w", err)
	}
	if scope == "project" {
		return tasks, "scope: project, all tasks in this project", nil
	}
	a, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || a == nil || a.runtime == nil {
		return nil, "", errNoActiveScope
	}
	rt := a.runtime
	active, err := rt.ActivePlanScope(ctx)
	if err != nil {
		return nil, "", errNoActiveScope
	}
	filtered := tasks[:0:0]
	for _, t := range tasks {
		if active.TaskIDs[t.ID] {
			filtered = append(filtered, t)
		}
	}
	return filtered, fmt.Sprintf("scope: active plan %s v%d", active.PlanID, active.PlanVersion), nil
}

var errNoActiveScope = errors.New("no active plan: the active scope is unavailable; use --scope project")

func (h *CommandHandler) handleTasks(ctx context.Context, args []string, line string) (string, error) {
	args, scope, ok := taskScopeFlag(args)
	if !ok {
		return "Usage: /tasks [list|ownership] [--scope project|active]", nil
	}
	if len(args) == 0 || strings.EqualFold(args[0], "list") {
		if h.ws.store == nil {
			return msgNoProjectData, nil
		}
		tasks, label, err := h.scopedTasks(ctx, scope)
		if errors.Is(err, errNoActiveScope) {
			return "Tasks: " + err.Error(), nil
		}
		if err != nil {
			return "", err
		}
		if len(tasks) == 0 {
			if scope == "active" {
				return "No tasks in the active plan (" + label + ").", nil
			}
			return "No tasks in store. Use /task create <title> in an authenticated workspace.", nil
		}

		th := h.ws.theme
		if th == nil {
			th = NewTheme(ThemeDefault, true, true)
		}

		var b strings.Builder
		b.WriteString(fmt.Sprintf("TASKS (%d total; %s):\n", len(tasks), label))
		for _, t := range tasks {
			owner := "(none)"
			if t.OwnerAgentID != nil {
				owner = *t.OwnerAgentID
			}
			status := string(t.Status)
			if t.ControlState != "" {
				status = t.ControlState
			}
			badge := th.RenderBadge(status)
			b.WriteString(fmt.Sprintf("  %-8s %s %-20s [Owner: %s | Risk: %s]\n",
				t.ID, PadRight(badge, 14), t.Title, owner, t.Risk))
		}
		return b.String(), nil
	}

	sub := strings.ToLower(args[0])
	switch sub {
	case "create", "assign", "pause", "resume", "cancel", "retry":
		return h.handleTaskMutation(ctx, args)
	case "inspect":
		return h.handleInspect(ctx, "task", args[1])

	case "ownership":
		if len(args) != 1 {
			return "Usage: /tasks ownership [--scope project|active]", nil
		}
		return h.handleTaskOwnership(ctx, scope)

	default:
		return "Usage: /task [list|create|inspect|assign|pause|resume|cancel|retry|ownership]", nil
	}
}

func (h *CommandHandler) handleTaskOwnership(ctx context.Context, scope string) (string, error) {
	if h.ws.store == nil {
		return msgNoProjectData, nil
	}
	tasks, label, err := h.scopedTasks(ctx, scope)
	if errors.Is(err, errNoActiveScope) {
		return "Ownership: " + err.Error(), nil
	}
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("WORK OWNERSHIP TABLE (" + label + "):\n")
	b.WriteString(fmt.Sprintf("%-8s %-16s %-12s %-8s %s\n", "TASK", "OWNER", "STATUS", "RISK", "BLOCKED BY"))
	b.WriteString(strings.Repeat("─", 60) + "\n")
	for _, t := range tasks {
		owner := "(none)"
		if t.OwnerAgentID != nil {
			owner = *t.OwnerAgentID
		}
		blockedBy := "-"
		if len(t.Dependencies) > 0 {
			blockedBy = strings.Join(t.Dependencies, ", ")
		}
		b.WriteString(fmt.Sprintf("%-8s %-16s %-12s %-8s %s\n",
			t.ID, owner, t.Status, t.Risk, blockedBy))
	}
	return b.String(), nil
}

// handlePolicy inspects security, network, sandbox, and capability policies.
// handlePolicy separates configured policy from observed gate decisions, and
// never reports an aspect as enforced without execution-bound evidence of it.
func (h *CommandHandler) handlePolicy(ctx context.Context, args []string) (string, error) {
	aspect := "network, sandbox, capability, scope, write and audit"
	if len(args) > 0 {
		aspect = strings.ToLower(args[0])
	}
	verdict := fmt.Sprintf("Policy enforcement status: NOT VERIFIED for %s; no execution-bound observation of it is recorded.", aspect)
	a, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || a == nil || a.runtime == nil {
		return verdict + " TUI is not connected to a runtime.", nil
	}
	readback, err := a.runtime.PolicyReadback(ctx)
	if err != nil {
		return "", fmt.Errorf("read runtime policy: %w; reopen the TUI and check /store", err)
	}
	var b strings.Builder
	b.WriteString("RUNTIME POLICY (configured; not proof of enforcement):\n")
	if readback.RuntimePolicy == "" {
		b.WriteString("  Runtime policy: NONE (no active policy governs runs)\n")
	} else {
		fmt.Fprintf(&b, "  Runtime policy: %s (active)\n", readback.RuntimePolicy)
	}
	switch readback.GateEngine {
	case "configured":
		b.WriteString("  Gate engine:    CONFIGURED\n")
	default:
		b.WriteString("  Gate engine:    NONE\n")
	}
	b.WriteString("GATE DECISIONS (observed):\n")
	g := readback.Gates
	if g.Allowed+g.Denied == 0 {
		b.WriteString("  None recorded.\n")
	} else {
		digest := g.LastDigest
		if len(digest) > 19 {
			digest = digest[:19]
		}
		fmt.Fprintf(&b, "  %d allowed, %d denied; latest %s at %s (policy %s)\n", g.Allowed, g.Denied, g.LastPoint, g.LastAt, digest)
	}
	b.WriteString(verdict)
	if aspect == "network" {
		status, err := h.handleEgress(ctx, nil)
		if err != nil {
			return "", err
		}
		b.WriteString("\n" + status)
	}
	return b.String(), nil
}

// handleMemory handles epistemic memory inspection and search.
func (h *CommandHandler) handleMemory(ctx context.Context, args []string, line string) (string, error) {
	if text, handled, err := h.handleOperatorMemoryReview(ctx, args); handled {
		return text, err
	}
	if len(args) == 0 {
		// One Memory tab: bare /memory opens the Board's Memory view (key 3);
		// the Web Board's Memory tab is the same queue. Confirming stays an
		// owner action inside that view.
		if h.ws != nil && h.ws.boardVisible() && h.ws.memorySrc() != nil {
			h.ws.openMemoryView()
			return "Memory view opened (Esc closes it). The same queue is the Web Board Memory tab.", nil
		}
		return "SHARED EPISTEMIC MEMORY:\n" +
			"  Choose Memory from Ctrl+K or open the Memory tab on the Web Board.\n" +
			"  Shared memory stores verified records and agent-authority candidates; candidates are not verified facts.\n" +
			"  Use /memory list, /memory search <query>, or /memory provenance <id> to inspect records.\n" +
			"  Use /memory peers to show or change cross-agent visibility.\n" +
			"  Use /memory inject to govern what a starting native session is told\n" +
			"  about the work other coding agents already did in this project.", nil
	}

	switch strings.ToLower(args[0]) {
	case "review", "request", "allow", "deny":
		return h.handleMemoryReview(ctx, args)
	case "inject":
		return h.handleMemoryInject(ctx, args[1:])
	case "peers":
		return h.handleMemoryPeers(args[1:])
	}

	sub := strings.ToLower(args[0])
	switch sub {
	case "list":
		if len(args) != 1 {
			return "Usage: /memory list", nil
		}
	case "search":
		if len(args) < 2 {
			return "Usage: /memory search <query>", nil
		}
	case "provenance":
		if len(args) != 2 {
			return "Usage: /memory provenance <memory_id>", nil
		}
	default:
		return "Usage: /memory [list|search <query>|provenance <id>|inject [channel]|peers [agent authors…]]", nil
	}
	if h.ws.store == nil {
		return msgNoProjectData, nil
	}

	h.ws.mu.RLock()
	projectID := h.ws.state.ProjectID
	h.ws.mu.RUnlock()

	switch sub {
	case "list", "search":
		records, err := h.ws.store.ListMemoryV2(ctx, store.MemoryQueryFilter{
			ProjectID: projectID,
			Limit:     200,
		})
		if err != nil {
			return "", fmt.Errorf("list memory: %w", err)
		}

		query := ""
		if sub == "search" {
			if len(args) < 2 {
				return "Usage: /memory search <query>", nil
			}
			query = strings.ToLower(strings.Join(args[1:], " "))
		}

		var matched []model.MemoryRecordV2
		for _, r := range records {
			if query == "" ||
				strings.Contains(strings.ToLower(r.Title), query) ||
				strings.Contains(strings.ToLower(r.Body), query) {
				matched = append(matched, r)
			}
		}

		if len(matched) == 0 {
			if query == "" {
				return "No memory records stored for this project.", nil
			}
			return fmt.Sprintf("No memory records match %q (searched %d record(s)).", query, len(records)), nil
		}

		var b strings.Builder
		b.WriteString(fmt.Sprintf("MEMORY RECORDS (%d of %d):\n", len(matched), len(records)))
		for _, r := range matched {
			b.WriteString(fmt.Sprintf("  %s [%s/%s] %s\n",
				r.ID, r.Kind, r.Lifecycle, RedactContent(r.Title, nil)))
		}
		return b.String(), nil

	case "provenance":
		r, err := h.ws.store.GetMemoryV2(ctx, projectID, args[1])
		if errors.Is(err, model.ErrNotFound) {
			return fmt.Sprintf("No memory record %s in this project.", args[1]), nil
		}
		if err != nil {
			return "", fmt.Errorf("read memory provenance: %w", err)
		}
		return fmt.Sprintf("MEMORY %s\n  Kind:       %s\n  Lifecycle:  %s\n  Authority:  %s\n  Confidence: %s\n  Digest:     %s\n  Title:      %s",
			r.ID, r.Kind, r.Lifecycle, r.Authority, r.Confidence,
			r.ContentDigest, RedactContent(r.Title, nil)), nil

	default:
		return "Usage: /memory [list|search <query>|provenance <id>|inject [channel]|peers [agent authors…]]", nil
	}
}

// handleMemoryInject governs how a starting Marshal chat is told what the
// other providers already did in this project. Conversations of the owner's own
// get no briefing.
func (h *CommandHandler) handleMemoryInject(ctx context.Context, args []string) (string, error) {
	h.ws.mu.RLock()
	root := h.ws.workDir
	runtime := h.ws.runtime
	h.ws.mu.RUnlock()
	if runtime != nil {
		root = runtime.ProjectRoot()
	}

	if len(args) == 0 {
		configured := loadInjectChannel(root)
		var b strings.Builder
		fmt.Fprintf(&b, "CROSS-AGENT MEMORY INJECTION:\n")
		fmt.Fprintf(&b, "  Configured:  %s\n", configured)
		for _, provider := range []string{"claude", "codex", "opencode", "antigravity"} {
			channel, note := resolveInjectChannel(provider, configured)
			fmt.Fprintf(&b, "  %-17s %s\n", providerDisplayName(provider)+" uses:", channel)
			if note != "" {
				fmt.Fprintf(&b, "                    %s\n", note)
			}
		}
		b.WriteString("\nChannels:\n")
		b.WriteString("  auto           Claude: system prompt, Codex: developer instructions, OpenCode/Agy: MARSHAL's briefing directory (default)\n")
		b.WriteString("  system-prompt  Append to the agent's system prompt; costs no turn (Claude only)\n")
		b.WriteString("  project-doc    Write a marked block into AGENTS.md / CLAUDE.md; costs no turn\n")
		b.WriteString("  prompt         Pass as the opening prompt; always works, consumes one turn\n")
		b.WriteString("  off            Start the Marshal with no briefing\n")
		b.WriteString("\nIt applies to the Marshal chat from its next start. Conversations of your own start without it.\n")
		b.WriteString("\n  /memory inject <channel>     Change the channel\n")
		b.WriteString("  /memory inject preview [claude|codex|opencode|agy|antigravity]   Show the briefing a provider would receive\n")
		b.WriteString("  /memory inject clear         Remove MARSHAL blocks from the project documents\n")
		return b.String(), nil
	}

	if (strings.EqualFold(args[0], "preview") && len(args) > 2) ||
		(!strings.EqualFold(args[0], "preview") && len(args) != 1) {
		return "Usage: /memory inject <channel>|preview [claude|codex|opencode|agy|antigravity]|clear", nil
	}

	switch strings.ToLower(args[0]) {
	case "clear":
		cleared, err := clearProjectDocBlock(root)
		if err != nil {
			return "", fmt.Errorf("clear project document blocks: %w", err)
		}
		if cleared == 0 {
			return "No MARSHAL memory block found in AGENTS.md or CLAUDE.md.", nil
		}
		return fmt.Sprintf("Removed the MARSHAL memory block from %d project document(s).", cleared), nil

	case "preview":
		provider := "claude"
		if len(args) > 1 {
			provider = strings.ToLower(args[1])
		}
		if provider == "agy" {
			provider = "antigravity"
		}
		if provider != "claude" && provider != "codex" && provider != "opencode" && provider != "antigravity" {
			return "Usage: /memory inject preview [claude|codex|opencode|agy|antigravity]", nil
		}
		briefing, err := h.ws.crossAgentBriefing(ctx, provider)
		if err != nil {
			return "", fmt.Errorf("compile cross-agent briefing: %w", err)
		}
		if strings.TrimSpace(briefing) == "" {
			return fmt.Sprintf("No other provider has recorded work in this project, so %s would receive no briefing.", provider), nil
		}
		channel, note := resolveInjectChannel(provider, loadInjectChannel(root))
		header := fmt.Sprintf("BRIEFING FOR %s via %s (%d bytes):\n", strings.ToUpper(provider), channel, len(briefing))
		if note != "" {
			header += note + "\n"
		}
		return header + "\n" + briefing, nil
	}

	channel, err := parseInjectChannel(args[0])
	if err != nil {
		return err.Error(), nil
	}
	if err := saveInjectChannel(root, channel); err != nil {
		return "", fmt.Errorf("save injection channel: %w", err)
	}
	h.ws.publishFileSetting(injectChannelPath(root), "memory-channel")
	var providers, notes []string
	for _, provider := range []string{"claude", "codex", "opencode", "antigravity"} {
		resolved, note := resolveInjectChannel(provider, channel)
		providers = append(providers, fmt.Sprintf("%s: %s", providerDisplayName(provider), resolved))
		if note != "" {
			notes = append(notes, note)
		}
	}
	confirmation := fmt.Sprintf("Cross-agent injection channel set to %s (%s).", channel, strings.Join(providers, ", "))
	if len(notes) > 0 {
		confirmation += "\n" + strings.Join(notes, "\n")
	}
	return confirmation, nil
}

// handleMemoryPeers shows or sets the shared channel: who joins it, and who
// each agent sees in it.
//
// Visibility is per reader because that is the question an operator actually
// has. Models differ in what they can use — a strong one does better seeing
// everything the others did, a weaker one does worse — so the two directions
// between any pair are set separately and are allowed to disagree.
func (h *CommandHandler) handleMemoryPeers(args []string) (string, error) {
	h.ws.mu.RLock()
	root := h.ws.workDir
	runtime := h.ws.runtime
	h.ws.mu.RUnlock()
	if runtime != nil {
		root = runtime.ProjectRoot()
	}

	cfg, problems := loadChannelConfig(root)
	if len(args) == 0 {
		return h.renderChannel(root, cfg, problems, ""), nil
	}

	name := canonicalProvider(args[0])
	if len(args) == 1 {
		return "Usage: /memory peers <agent> <agents|all|none>", nil
	}
	list := strings.Join(args[1:], " ")
	fields := splitList(list)
	if len(fields) == 0 || (mentionsNone(list) && len(fields) != 1) {
		return "Usage: /memory peers <agent|participants> <agents|all|none> (none must be used alone)", nil
	}

	if name == "participants" {
		if mentionsNone(list) {
			return "Usage: /memory peers participants <agents|all> (an empty participant list means all agents)", nil
		}
		joined, bad := parseProviderList("", list)
		if len(bad) > 0 {
			return fmt.Sprintf("%s: not an agent MARSHAL runs. Agents: %s.",
				strings.Join(bad, ", "), strings.Join(knownProviders, ", ")), nil
		}
		cfg.participants = joined
		if err := saveChannelConfig(root, cfg); err != nil {
			return "", fmt.Errorf("save channel configuration: %w", err)
		}
		return h.renderChannel(root, cfg, nil, ""), nil
	}

	if !isKnownProvider(name) {
		return fmt.Sprintf("%q is not an agent MARSHAL runs. Agents: %s.",
			args[0], strings.Join(knownProviders, ", ")), nil
	}
	authors, bad := parseProviderList(name, list)
	if len(bad) > 0 {
		return fmt.Sprintf("%s: not an agent MARSHAL runs. Agents: %s.",
			strings.Join(bad, ", "), strings.Join(knownProviders, ", ")), nil
	}
	cfg.sees[name] = authors
	if err := saveChannelConfig(root, cfg); err != nil {
		return "", fmt.Errorf("save channel configuration: %w", err)
	}
	return h.renderChannel(root, cfg, nil, name), nil
}

// renderChannel draws the arrangement.
//
// Colour carries state and nothing else. Every agent name is the same colour,
// because the name is not the information — whether it contributes, and who it
// is given, is. Colouring each agent differently would make the report look
// like it means more than it says.
func (h *CommandHandler) renderChannel(root string, cfg channelConfig, problems []string, changed string) string {
	th := h.ws.theme
	if th == nil {
		th = NewTheme(ThemeDefault, true, true)
	}
	const nameWidth = 13
	// Padding is computed on the visible text: %-14s counts escape bytes and
	// would leave every coloured column ragged.
	pad := func(text string) string {
		if gap := nameWidth - len(StripANSI(text)); gap > 0 {
			return text + strings.Repeat(" ", gap)
		}
		return text
	}
	name := func(n string) string { return pad(th.Colorize(th.Active, n)) }
	// The row that just changed is marked, because a command that alters state
	// and answers with one line leaves the operator to trust that it worked.
	// The whole arrangement is reprinted so the change is read in context, and
	// the marker says which part of it moved.
	edge := func(agent string) string {
		if agent == changed {
			return th.Colorize(th.Warning, th.GlyphArrowR)
		}
		return th.BoxVert
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s SHARED CHANNEL\n", th.Colorize(th.Marshal, "╭─"))
	fmt.Fprintf(&b, "%s%s\n", th.BoxTRight, strings.Repeat(th.BoxHoriz, 58))

	for _, agent := range knownProviders {
		mark, note := th.Colorize(th.Success, th.GlyphDotFull), "contributes as it works"
		switch {
		case !cfg.joins(agent):
			mark, note = th.Colorize(th.Muted, th.GlyphDotEmpty), "not in the channel"
		case !capturesLive(agent):
			mark, note = th.Colorize(th.Warning, th.GlyphDotHalf), "contributes when it exits"
		}
		fmt.Fprintf(&b, "%s %s %s %s\n", edge(agent), mark, name(agent), th.Colorize(th.Muted, note))
	}

	fmt.Fprintf(&b, "%s%s\n", th.BoxTRight, strings.Repeat(th.BoxHoriz, 58))
	for _, reader := range knownProviders {
		// Only authors actually in the channel are listed. A reader configured
		// for an agent that never joined would otherwise be shown a name that
		// can never appear in its view.
		var authors []string
		for _, author := range cfg.visibleTo(reader) {
			if cfg.joins(author) {
				authors = append(authors, author)
			}
		}
		list := th.Colorize(th.Muted, "nothing")
		if len(authors) > 0 {
			list = th.Colorize(th.Active, strings.Join(authors, ", "))
		}
		fmt.Fprintf(&b, "%s %s %s %s\n", edge(reader), name(reader),
			th.Colorize(th.Muted, "sees"), list)
	}
	fmt.Fprintf(&b, "%s%s\n", th.BoxBottomLeft, strings.Repeat(th.BoxHoriz, 58))

	b.WriteString(th.Colorize(th.Muted,
		"An agent is never shown its own work: it already knows what it did.\n"))
	for _, problem := range problems {
		fmt.Fprintf(&b, "%s %s: %s\n",
			th.Colorize(th.Warning, th.GlyphCross), livePeerPath(root), problem)
	}
	b.WriteString(th.Colorize(th.Muted,
		"\n/memory peers <agent> <agents|all|none>\n/memory peers participants <agents|all>"))
	return b.String()
}

// handleProvider handles provider configuration and status inspection.
func (h *CommandHandler) handleProvider(ctx context.Context, args []string) (string, error) {
	if len(args) > 0 && strings.EqualFold(args[0], "use") {
		return h.handleProviderUse(ctx, args[1:])
	}
	if len(args) > 0 && strings.EqualFold(args[0], "check") {
		// A typed check on request (advanced): the same one-model-call check
		// MARSHAL makes by itself the first time a plan routes work to the
		// provider. It switches nothing on or off and moves no work.
		if len(args) < 2 || len(args) > 3 {
			return "Usage: /provider check <name> [model] (one model call; MARSHAL also checks a provider by itself the first time a plan uses it)", nil
		}
		return h.handleHarness(ctx, append([]string{"verify"}, args[1:]...))
	}
	if len(args) == 0 || strings.EqualFold(args[0], "status") {
		// Report only what the host probe establishes. MARSHAL cannot read a
		// harness's credentials, so presence of the binary is never reported as
		// proof of authentication: an installed harness is AVAILABLE, and
		// whether its credentials work is UNKNOWN until an execution proves it.
		var b strings.Builder
		b.WriteString(providerStatusHeading + "\n")
		if p, note := h.defaultProvider(ctx); p != "" {
			b.WriteString(fmt.Sprintf("  Default: %s (change with /provider use <name>)\n", neutralProviderNames[p]))
		} else {
			b.WriteString("  Default: none. " + note + "\n")
		}
		if !showQualificationLabel {
			// The Marshal build says what each provider is in one plain
			// line: whether it is installed and where, and that sign-in
			// is checked when it first runs.
			for _, pr := range ProbeHarnesses() {
				name := app.ProviderDisplayName(pr.HarnessName)
				if !pr.Installed {
					fmt.Fprintf(&b, "  %s: not installed. Put %s on PATH to use it.\n", name, harnessBinary(pr.HarnessName))
					continue
				}
				fmt.Fprintf(&b, "  %s: installed (%s). Sign-in is checked when it first runs.\n", name, pr.BinaryPath)
			}
			b.WriteString("  Workers use your normal network connection.")
			return strings.TrimRight(b.String(), "\n"), nil
		}
		for _, pr := range ProbeHarnesses() {
			b.WriteString(fmt.Sprintf("  %s\n", pr.HarnessName))
			if !pr.Installed {
				b.WriteString(fmt.Sprintf("    State:  %s\n", StateUnavailable))
				b.WriteString(fmt.Sprintf("    Reason: %s\n", pr.Reason))
				b.WriteString("    Auth:   NOT_RUN (harness absent)\n")
				continue
			}
			b.WriteString(fmt.Sprintf("    State:   %s (%s)\n", pr.State, pr.BinaryPath))
			b.WriteString(fmt.Sprintf("    Version: %s\n", pr.Version))
			b.WriteString(fmt.Sprintf("    Model:   %s\n", h.providerModelLine(ctx, pr.HarnessName)))
			b.WriteString("    Auth:    UNKNOWN (no execution performed)\n")
			b.WriteString(providerEgressLine)
		}
		return b.String(), nil
	}

	if strings.EqualFold(args[0], "config") {
		// Credentials are deliberately not accepted here. A secret typed as a
		// command argument lands in the composer, the command history and the
		// activity transcript, so the TUI refuses the value and points at the
		// harness's own credential flow, which stores it outside MARSHAL.
		if len(args) >= 3 {
			return "Refusing to accept a credential as a command argument: it would enter " +
				"the transcript and command history.\n" +
				"Configure the provider through its own harness (for example `claude`, " +
				"`codex` or `opencode` login), then run /provider status to confirm what " +
				"MARSHAL can see.", nil
		}
		if len(args) < 2 {
			return "Usage: /provider config <harness|provider>", nil
		}

		// MARSHAL reaches providers through harnesses, so an API provider name
		// resolves to the harness that serves it. This command inspects; it
		// changes no configuration.
		requested := strings.ToLower(args[1])
		name := map[string]string{"anthropic": "claude", "claude-code": "claude", "openai": "codex", "agy": "antigravity", "google": "antigravity", "gemini": "antigravity"}[requested]
		if name == "" {
			name = requested
		}
		via := ""
		if name != requested {
			via = fmt.Sprintf(" (provider %s is reached through the %s harness)", requested, name)
		}
		const configure = "\n  This inspects the harness; it changes no configuration.\n  Configure: model with /model select <codex|claude> <model>, Codex reasoning effort with /effort, credentials with the harness's own login."
		for _, pr := range ProbeHarnesses() {
			if pr.HarnessName != name {
				continue
			}
			if !pr.Installed {
				return fmt.Sprintf("Harness %s%s: %s\n  %s%s", name, via, StateUnavailable, pr.Reason, configure), nil
			}
			return fmt.Sprintf("Harness %s%s: %s (%s)\n  Version: %s\n  Model:   %s\n  Credentials are held by the harness; MARSHAL does not store them.\n  Auth state: UNKNOWN until an execution establishes it.%s",
				name, via, pr.State, pr.BinaryPath, pr.Version, h.providerModelLine(ctx, name), configure), nil
		}
		return fmt.Sprintf("Unknown harness or provider %q. Known harnesses: claude, codex, opencode, antigravity (providers anthropic, openai, google map to them). Run /provider status to see what this host provides.", requested), nil
	}

	return "Usage: /provider [status|use <name>|check <name> [model]|config <name>]", nil
}

// harnessBinary is the executable a harness runs as.
func harnessBinary(harness string) string {
	if harness == "antigravity" {
		return "agy"
	}
	return harness
}

// failedCheckError is a failed check of a provider as the owner reads it: what
// went wrong with the provider and what to do about it. An error that is not
// the provider's own state keeps its text.
func failedCheckError(provider string, err error) error {
	if !errors.Is(err, model.ErrUnavailable) || errors.Is(err, errNoRuntime) {
		return err
	}
	name := app.ProviderDisplayName(provider)
	again := " Then run /harness verify " + provider + " again."
	if verifySignedOut(provider, err) {
		return plainSentence(name+" is not signed in. Sign in to it in your own terminal."+again, err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return plainSentence(name+" did not answer Marshal's check in time. See that it starts in your own terminal."+again, err)
	}
	cause, _, _ := strings.Cut(err.Error(), "\n")
	cause = strings.TrimSpace(strings.ReplaceAll(cause, model.ErrUnavailable.Error()+": ", ""))
	if at := strings.LastIndex(cause, "OpenCode "); at >= 0 && strings.HasSuffix(cause, opencode.UpdateAdvice) {
		return plainSentence(redaction.Private(cause[at:])+"."+again, err)
	}
	const noAdapter = " did not start: the ACP adapter "
	if _, missing, found := strings.Cut(cause, noAdapter); found { // the provider's program is not at fault
		missing = strings.TrimRight(Truncate(redaction.Private(RedactContent(missing, nil)), 300), ".")
		return plainSentence(name+noAdapter+missing+". Marshal's card about the adapter has the next step."+again, err)
	}
	cause = strings.TrimRight(Truncate(redaction.Private(RedactContent(cause, nil)), 200), ".")
	return plainSentence(name+" did not pass Marshal's check: "+cause+". See that it starts in your own terminal, and update or reinstall it if it does not."+again, err)
}

// handleHarness handles harness probe and selection.
func (h *CommandHandler) handleHarness(ctx context.Context, args []string) (string, error) {
	if len(args) >= 2 && (strings.EqualFold(args[0], "verify") || strings.EqualFold(args[0], "verify-native")) {
		if len(args) > 3 || h.ws.runtime == nil {
			return "Usage: /harness verify <provider> <model> | /harness verify-native agy [model]", nil
		}
		modelName := ""
		if len(args) == 3 {
			modelName = args[2]
		}
		var profile model.HarnessProfile
		var err error
		native := strings.EqualFold(args[0], "verify-native")
		if native && canonicalNeutralProvider(args[1]) != "agy" {
			return "Usage: /harness verify-native agy [model]", nil
		}
		// "verify agy" takes the probe agy actually supports here, so the
		// owner never needs to know there are two.
		if canonicalNeutralProvider(args[1]) == "agy" && app.AgyVerifiesNatively() {
			native = true
		}
		provider := firstNonEmpty(canonicalNeutralProvider(args[1]), strings.TrimSpace(args[1]))
		if native {
			profile, err = h.ws.runtime.VerifyNativeAgyWorker(ctx, modelName)
		} else {
			profile, err = h.ws.runtime.VerifyMarshalWorker(ctx, args[1], modelName)
		}
		if err != nil {
			h.ws.recordVerifyNote(provider, "", err)
			return "", failedCheckError(provider, err)
		}
		// The first line is what the owner needs: the provider is ready and
		// which model it runs. How it was checked follows as detail.
		ready := fmt.Sprintf("%s is ready (%s)", canonicalNeutralProvider(args[1]), profile.InstalledVersion)
		if profile.DefaultModel != "" {
			ready += " · runs " + profile.DefaultModel
		}
		verified := ready + fmt.Sprintf("\nDetails: verified in sandbox through proxy; evidence %s", profile.ProbeEvidenceID)
		if profile.FeatureSupport["sandbox"] == model.StatusUnsupported {
			verified = ready + fmt.Sprintf("\nDetails: native print with the CLI's own permissions and sign-in; evidence %s", profile.ProbeEvidenceID)
		}
		// The verified version is also checked against the native chat
		// transport's qualified range, and the contract is recorded.
		line, recErr := h.ws.recordChatTransportQualification(ctx, args[1], profile.InstalledVersion, profile.ProbeEvidenceID)
		if recErr != nil {
			line += " (not recorded: " + recErr.Error() + ")"
		}
		out := verified + "\n" + line
		// Whoever ran the verify (the owner's key, the Providers view, a typed
		// command, or the Marshal), write the same Activity note and refresh
		// every surface that shows the provider's state now.
		h.ws.recordVerifyNote(provider, out, nil)
		h.ws.providerChecked(args[1])
		h.ws.refreshProviders(ctx)
		h.ws.requestRepaint()
		return out, nil
	}

	if len(args) == 0 || strings.EqualFold(args[0], "status") || strings.EqualFold(args[0], "probe") {
		probes := ProbeHarnesses()
		var b strings.Builder
		b.WriteString(fmt.Sprintf("HARNESS CAPABILITY PROBE (%d harnesses):\n", len(probes)))
		for _, p := range probes {
			b.WriteString(fmt.Sprintf("  %-12s State: %-14s Version: %-16s\n",
				strings.ToUpper(p.HarnessName), p.State, p.Version))
			if p.Reason != "" && !p.Installed {
				b.WriteString(fmt.Sprintf("    Reason: %s\n", p.Reason))
			}
		}
		return b.String(), nil
	}

	if strings.EqualFold(args[0], "select") {
		return "Harness selection was NOT applied: Runtime has no authenticated canonical execution-profile service.", nil
	}

	return "Usage: /harness [probe|status|select <role> <harness>]", nil
}

// modelChoiceHint says how the one model-and-effort choice is made.
const modelChoiceHint = "Set both: /model <provider> <model> <effort> · only the effort: /effort <level> (alias of /model effort <level>) · list one provider: /models <provider> (alias of /model list <provider>)."

// handleModel shows execution preferences, lists the models with their efforts
// and sets defaults for future workers. /models and /effort are its aliases.
func (h *CommandHandler) handleModel(ctx context.Context, args []string) (string, error) {
	if len(args) == 0 || strings.EqualFold(args[0], "show") {
		current, err := h.renderModelSelections(ctx)
		if err != nil || h.ws.runtime == nil || h.ws.runtime.Marshal() == nil {
			return current, err
		}
		// The model and its effort are one choice: the choices come with the
		// current selection.
		models, err := h.lookupModels(ctx, nil, "/models")
		if err == context.Canceled {
			return "", err
		}
		if err != nil {
			return current, nil
		}
		return current + "\nMODELS AND THEIR EFFORTS:\n" + models + "\n" + modelChoiceHint, nil
	}
	if strings.EqualFold(args[0], "list") {
		// /models is an alias of /model list.
		rest := args[1:]
		return h.lookupModels(ctx, rest, strings.TrimSpace("/models "+strings.Join(rest, " ")))
	}
	if canonicalNeutralProvider(args[0]) != "" && len(args) == 1 {
		// /model <provider> lists that provider's models with their efforts.
		return h.lookupModels(ctx, args, "/models "+args[0])
	}
	if strings.EqualFold(args[0], "effort") {
		if len(args) < 2 {
			return "Usage: /effort <minimal|low|medium|high|xhigh|max|ultra|default>", nil
		}
		// One choice sets both stores: the default effort of the default
		// provider's workers, and the effort governed Codex runs request
		// (what /effort alone used to set). default is the built-in effort.
		provider, note := h.defaultProvider(ctx)
		reply := ""
		if provider != "" {
			var err error
			if reply, err = h.setWorkerModelDefaults(ctx, provider, "", args[1]); err != nil {
				return "", err
			}
		}
		codex, err := h.setCodexEffort(ctx, args[1])
		if err != nil {
			return reply, err
		}
		if provider == "" {
			return strings.TrimSpace(codex + "\n" + note), nil
		}
		return strings.TrimSpace(reply + "\n" + codex), nil
	}
	if len(args) != 3 && !strings.EqualFold(args[0], "select") {
		return "Usage: " + modelUsage, nil
	}
	if !strings.EqualFold(args[0], "select") {
		return h.setWorkerModelDefaults(ctx, canonicalNeutralProvider(args[0]), args[1], args[2])
	}
	a, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || a == nil || a.runtime == nil || a.localControl == nil {
		return msgNothingChanged, nil
	}
	adapter := strings.ToLower(args[1])
	if adapter == "antigravity" {
		adapter = "agy"
	}
	if !slices.Contains(app.ModelPreferenceAdapters, adapter) {
		return fmt.Sprintf("Model selection was NOT applied: %s runs do not read a model preference. Supported: %s.", args[1], strings.Join(app.ModelPreferenceAdapters, ", ")), nil
	}
	revision, _, err := a.runtime.ModelPreferenceRevision(ctx, adapter)
	if err != nil {
		return "", fmt.Errorf("read model preference: %w", err)
	}
	e := app.CommandEnvelope{ProjectID: a.runtime.ProjectIdentity(), SessionID: a.sessionID, TargetID: "model:" + adapter,
		ExpectedVersion: revision, IdempotencyKey: uuid.NewString()}
	preference, err := a.runtime.CommandSetModel(a.localControl.Context(ctx), e, adapter, args[2])
	if err != nil {
		return fmt.Sprintf("Model selection was NOT applied: %v", err), nil
	}
	if adapter == "opencode" {
		return openCodeSelectionReply(preference), nil
	}
	return fmt.Sprintf("Future governed %s runs will use %s (preference revision %d). Runs already started keep their model.", adapter, preference.Model, preference.Revision), nil
}

func openCodeSelectionReply(preference model.ExecutionModelPreference) string {
	return fmt.Sprintf("%s New OpenCode sessions will use %s (preference revision %d). Workers use it after a check. Marshal checks it when a plan first uses it, or you can run /provider check opencode now. Runs already started keep their model.", openCodeRole, preference.Model, preference.Revision)
}

func (h *CommandHandler) lookupModels(ctx context.Context, args []string, line string) (string, error) {
	// Only an interactive Board command has a pending answer to replace.
	if h.ws.uiEvents == nil || ctx.Value(commandSourceKey{}) != commandSourceBoard {
		return h.handleNeutral(ctx, "models", args, line)
	}
	h.ws.publishBoardAnswer("Looking up models… Ctrl+C to cancel.", false, nil)
	h.ws.requestRepaint()
	result, err := h.handleNeutral(ctx, "models", args, line)
	// A provider may turn cancellation into timeout text. Return the lane's
	// cancellation so it can deliver the answer after the context ends.
	if ctx.Err() == context.Canceled {
		return "", context.Canceled
	}
	return result, err
}

// setWorkerModelDefaults validates the model and effort together, then
// commits both to the project settings in one revision.
func (h *CommandHandler) setWorkerModelDefaults(ctx context.Context, provider, modelName, effort string) (string, error) {
	if h.ws.runtime == nil || h.ws.runtime.Marshal() == nil {
		return configStoreUnavailable, nil
	}
	reply, _, err := h.ws.commitWorkerChoice(ctx, provider, modelName, effort, nil)
	return reply, err
}

// commitWorkerChoice is the one writer of a worker's model-and-effort choice,
// shared by /model and the Web Board: it checks the model and effort together
// against what the provider offers, then saves both in one settings revision
// or neither. An empty model keeps the current one. For both halves none
// names the provider's own and default restores the built-in choice. bind,
// when set, is the settings revision the caller was looking at; a newer one
// refuses the choice.
func (w *Workspace) commitWorkerChoice(ctx context.Context, provider, modelName, effort string, bind *int64) (string, int64, error) {
	if w.runtime == nil || w.runtime.Marshal() == nil {
		return "", 0, errors.New("no project is open; reopen MARSHAL in an initialized project")
	}
	service := w.runtime.Marshal()
	record, err := service.Store.GetMarshalSettings(ctx, service.ProjectID)
	if err != nil {
		return "", 0, err
	}
	if bind != nil && record.Revision != *bind {
		return "", record.Revision, errors.New("the settings changed since this page was drawn; refresh the page and choose again")
	}
	next := record.Value
	if modelName != "" {
		if err := next.SetWorkerDefaultModel(provider, modelName); err != nil {
			return "", record.Revision, err
		}
	}
	if err := next.SetWorkerDefaultEffort(provider, strings.ToLower(strings.TrimSpace(effort))); err != nil {
		return "", record.Revision, err
	}
	selectedModel, selectedEffort := next.WorkerDefault(provider)
	if _, err := service.ResolveWorkerChoice(ctx, provider, selectedModel, selectedEffort); err != nil {
		if errors.Is(err, model.ErrUnavailable) {
			// The provider's CLI could not list its models (missing, or it
			// did not answer). The check says so in full; the generic
			// "unavailable" answer told the owner his project data was not
			// loaded.
			text := strings.Replace(err.Error(), model.ErrUnavailable.Error()+": ", "", 1)
			return "", record.Revision, plainSentence(text, err)
		}
		return "", record.Revision, err
	}
	revision, changes, err := service.Store.CommitMarshalSettings(ctx, service.ProjectID, next, record.Revision, "owner")
	if err != nil {
		return "", record.Revision, err
	}
	for _, change := range changes {
		if change.Revision == revision {
			w.publishSettingChange(change)
		}
	}
	return fmt.Sprintf("New %s tasks will use %s · effort %s.", provider, workerDefaultText(selectedModel), workerDefaultText(selectedEffort)), revision, nil
}

func workerDefaultText(value string) string {
	if value == "" {
		return "provider default"
	}
	return value
}

// renderModelSelections reports the preferences read by each execution path.
func (h *CommandHandler) renderModelSelections(ctx context.Context) (string, error) {
	if h.ws.store == nil {
		return configStoreUnavailable, nil
	}
	var b strings.Builder
	if service := h.ws.runtime.Marshal(); service != nil {
		record, err := service.Store.GetMarshalSettings(ctx, service.ProjectID)
		if err != nil {
			return "", fmt.Errorf("read worker defaults: %w", err)
		}
		provider := h.ws.currentMarshalProvider()
		own := h.ws.marshalOwnFor(ctx, provider, record.Value, nil)
		b.WriteString("MARSHAL MODEL SETTINGS:\n")
		switch own.provider {
		case "":
			fmt.Fprintln(&b, "  No Marshal provider is chosen yet.")
		case "opencode":
			fmt.Fprintln(&b, "  "+openCodeRole)
		case "agy":
			fmt.Fprintln(&b, "  Antigravity · Gemini 4 Neon · high effort when available")
		default:
			fmt.Fprintf(&b, "  %s · model %s · effort %s\n", own.name, own.modelText(), own.effortText())
		}
		b.WriteString("WORKER DEFAULTS (APPLIED TO NEW NATIVE TASKS):\n")
		for _, provider := range app.ModelPreferenceAdapters {
			modelName, effort := record.Value.WorkerDefault(provider)
			fmt.Fprintf(&b, "  %-12s %s · effort %s\n", provider, workerDefaultText(modelName), workerDefaultText(effort))
		}
		b.WriteString("GOVERNED EXECUTION PREFERENCES:\n")
		for _, adapter := range app.ModelPreferenceAdapters {
			_, current, err := h.ws.runtime.ModelPreferenceRevision(ctx, adapter)
			if err != nil {
				return "", fmt.Errorf("read model preference: %w", err)
			}
			if adapter == "codex" && current != "" {
				pref, err := h.ws.runtime.CodexModelPreference(ctx)
				if err != nil {
					return "", fmt.Errorf("read Codex preference: %w", err)
				}
				current = pref.Model + " · effort " + workerDefaultText(pref.Effort)
			}
			fmt.Fprintf(&b, "  %-12s %s\n", adapter, workerDefaultText(current))
		}
		return strings.TrimSuffix(b.String(), "\n"), nil
	}
	return "Execution model preferences are unavailable without an open project runtime.", nil
}

// currentRoutePlan asks the advisory router what it would select right now.
func (h *CommandHandler) currentRoutePlan(ctx context.Context) (model.ULTRARoutePlan, error) {
	if h.ws.router == nil {
		return model.ULTRARoutePlan{}, fmt.Errorf("routing adviser unavailable")
	}
	h.ws.mu.RLock()
	goal := h.ws.state.Goal
	h.ws.mu.RUnlock()

	req := model.ULTRARouteRequest{GoalID: goal.ID, GoalRevision: goal.Revision,
		FixedRole: model.RoleDeveloper, Risk: model.R1}
	if goal.Risk != "" {
		req.Risk = goal.Risk
	}
	return h.ws.router.Route(ctx, req)
}

// handleEffort distinguishes probed capabilities and advisory defaults from
// an execution-bound selection, and refuses mutations Runtime cannot apply.
func (h *CommandHandler) handleEffort(ctx context.Context, args []string) (string, error) {
	if h.ws.store == nil {
		return configStoreUnavailable, nil
	}
	if len(args) > 0 {
		return h.setCodexEffort(ctx, args[0])
	}
	var applied string
	if a, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority); ok && a != nil && a.runtime != nil {
		preference, err := a.runtime.CodexModelPreference(ctx)
		switch {
		case errors.Is(err, model.ErrNotFound):
			applied = "CODEX EXECUTION EFFORT (read by future governed Codex runs):\n  No Codex model is selected; runs use the model's own default effort.\n"
		case err != nil:
			return "", fmt.Errorf("read reasoning preference: %w; reopen the TUI and check /store", err)
		default:
			effort := preference.Effort
			if effort == "" {
				effort = "model default"
			}
			applied = fmt.Sprintf("CODEX EXECUTION EFFORT (read by future governed Codex runs):\n  Model %s, effort %s (preference revision %d)\n  Claude runs read no reasoning effort.\n", preference.Model, effort, preference.Revision)
		}
	}
	plan, err := h.currentRoutePlan(ctx)
	if err != nil {
		return "", fmt.Errorf("read reasoning preference: %w; the advisory router is unavailable, reopen the TUI", err)
	}
	profile, err := h.ws.store.GetHarnessProfile(ctx, plan.Harness)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return "", fmt.Errorf("read reasoning preference: %w; reopen the TUI and check /store", err)
	}
	knobs := "UNKNOWN (no probed capability metadata)"
	if profile != nil && len(profile.ReasoningKnobs) > 0 {
		knobs = strings.Join(profile.ReasoningKnobs, ", ")
	}
	return applied + fmt.Sprintf("REASONING EFFORT (NOT APPLIED TO RUNTIME):\n  Harness (advisory route): %s\n  Selected effort: UNKNOWN (no canonical preference read-back)\n  Advisory route default: %s\n  Probed reasoning knobs: %s", plan.Harness, orNone(plan.ReasoningEffort), knobs), nil
}

func (h *CommandHandler) handleBackup(ctx context.Context, args []string) (string, error) {
	if len(args) == 0 {
		return "Usage: /backup [create|restore <backup_path>]", nil
	}

	if h.ws.store == nil {
		return configStoreUnavailable, nil
	}

	switch strings.ToLower(args[0]) {
	case "create":
		// Write a real, integrity-verified backup artifact. store.Backup writes
		// to a temporary sibling, verifies it, and only then publishes it, so a
		// reported path always names a file that exists and passed verification.
		dir := filepath.Join(h.ws.workDir, statepath.DirName, "backups")
		path := filepath.Join(dir, fmt.Sprintf("backup-%s.db", time.Now().UTC().Format("2006-01-02T150405.000000000Z")))
		meta, err := h.ws.store.Backup(ctx, path)
		if err != nil {
			return "", fmt.Errorf("create backup: %w; check that the project backup directory is writable, reopen the TUI and check /store", err)
		}
		return fmt.Sprintf("Backup written and verified:\n  Path:     %s\n  Schema:   v%d\n  SHA-256:  %s\n  Created:  %s",
			path, meta.SchemaVersion, meta.DatabaseSHA256, meta.CreatedAt.UTC().Format(time.RFC3339)), nil

	case "restore":
		if len(args) < 2 {
			return "Usage: /backup restore <backup_path>", nil
		}
		// Restoring swaps the live database out from under an open session, so
		// it is not performed from inside a running workspace. Verify the
		// artifact here and direct the operator to the offline path.
		expectedProjectID := ""
		if h.ws != nil {
			expectedProjectID = h.ws.projectID
			if expectedProjectID == "" && h.ws.runtime != nil {
				expectedProjectID = h.ws.runtime.ProjectIdentity()
			}
		}
		meta, err := store.VerifyBackup(ctx, args[1], expectedProjectID, 0)
		if err != nil {
			return "", fmt.Errorf("verify backup %s: %w; use /backup restore <backup_path> with an existing verified backup file", args[1], err)
		}
		offline := "Offline: exit the TUI, stop the daemon, then run marshal state restore <backup_path>."
		if len(args) == 2 {
			if !store.DatabaseInUseCheckSupported() {
				return fmt.Sprintf("Backup %s verified (schema v%d, SHA-256 %s).\nRestore from a live session needs open-file inspection (Linux). %s",
					args[1], meta.SchemaVersion, meta.DatabaseSHA256, offline), nil
			}
			digest := strings.TrimPrefix(meta.DatabaseSHA256, "sha256:")
			return fmt.Sprintf("Backup %s verified (schema v%d, SHA-256 %s).\n"+
				"Nothing has changed yet. Restoring replaces the whole project state. The current state is backed up first, and the restore is refused while any MARSHAL window or the daemon has the database open.\n"+
				"To restore now: /backup restore %s confirm %s\n%s", args[1], meta.SchemaVersion, meta.DatabaseSHA256, args[1], digest[:12], offline), nil
		}
		return h.restoreBackup(ctx, args[1], meta.DatabaseSHA256, args[3])

	default:
		return "Usage: /backup [create|restore <backup_path>]", nil
	}
}

// sessionRuns reads this session's execution runs from the canonical engine.
func (h *CommandHandler) sessionRuns(ctx context.Context) (*runtimeControlAuthority, []execution.ExecutionRun, error) {
	a, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || a == nil || a.runtime == nil {
		return nil, nil, nil
	}
	service, err := a.execution()
	if err != nil {
		return a, nil, nil
	}
	runs, err := service.Engine().ListRuns(ctx)
	if err != nil {
		return a, nil, err
	}
	var mine []execution.ExecutionRun
	for _, run := range runs {
		if run.SessionID == a.sessionID {
			mine = append(mine, run)
		}
	}
	return a, mine, nil
}

// handleStore renders bounded, read-only canonical store diagnostics.
func (h *CommandHandler) handleStore(ctx context.Context, args []string) (string, error) {
	if h.ws.store == nil {
		return configStoreUnavailable, nil
	}
	authority := &runtimeControlAuthority{store: h.ws.store}
	ctx, cancel := context.WithTimeout(ctx, store.DiagnosticTimeout)
	defer cancel()
	fail := func(err error) (string, error) {
		return "", fmt.Errorf("store diagnostics: %w; reopen the TUI and check the project database", err)
	}
	var out strings.Builder
	out.WriteString("STORE STATUS:\n  Backend: SQLite\n")
	if len(args) == 0 {
		ver, err := authority.StoreSchemaVersion(ctx)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(&out, "  Schema: v%d (Latest: v%d)\n", ver, store.LatestSchemaVersion)
	}
	if len(args) == 0 || strings.EqualFold(args[0], "check") {
		check := "quick_check"
		var err error
		if len(args) == 2 && strings.EqualFold(args[1], "full") {
			check = "integrity_check"
			out.WriteString("  Full integrity_check can take long; timeout: 5s.\n")
			err = authority.StoreIntegrity(ctx)
		} else {
			err = authority.StoreQuickCheck(ctx)
		}
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(&out, "  SQLite %s passed.\n", check)
	}
	if len(args) == 0 || strings.EqualFold(args[0], "counts") {
		out.WriteString("  Inventory counts (not proof of health):\n")
		for _, table := range store.CountTables() {
			count, err := authority.ObjectCount(ctx, table)
			if err != nil {
				return fail(err)
			}
			fmt.Fprintf(&out, "    %s: %d\n", table, count)
		}
	}
	return out.String(), nil
}

// handleExport exports evidence bundle.
// handleExport writes a real evidence bundle assembled from canonical state.
// The bundle carries the active goal, its critical claims and their evidence
// refs, and a deterministic digest over that content, so the exported artifact
// can be verified independently of this process.
func (h *CommandHandler) handleExport(ctx context.Context, args []string) (string, error) {
	if h.ws.store == nil {
		return configStoreUnavailable, nil
	}

	h.ws.mu.RLock()
	goal := h.ws.state.Goal
	claims := h.ws.state.Claims
	participants := h.ws.state.Participants
	commit := h.ws.state.GitStatus.Commit
	h.ws.mu.RUnlock()

	if goal.ID == "" {
		return "No active goal: open a session with a canonical goal before exporting.", nil
	}

	var evidence []model.EvidenceRef
	var unresolved []string
	for _, c := range claims {
		evidence = append(evidence, c.SupportingEvidence...)
		if c.Criticality.IsCritical() && c.State != model.ClaimStateVerified {
			unresolved = append(unresolved, fmt.Sprintf("critical claim %s is %s", c.ID, c.State))
		}
	}

	b, err := bundle.NewEvidenceBundle("", goal,
		reinjection.ComputeConstraintsDigest(goal.Constraints, goal.DoNotDo), commit,
		participants, claims, evidence, unresolved)
	if err != nil {
		return "", fmt.Errorf("assemble evidence bundle: %w", err)
	}

	payload, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode evidence bundle: %w", err)
	}

	dir := filepath.Join(h.ws.workDir, statepath.DirName, "evidence")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create evidence directory: %w; check that %s/evidence is a writable directory", err, statepath.DirName)
	}
	path := filepath.Join(dir, b.BundleID+".json")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		return "", fmt.Errorf("write evidence bundle: %w; check that %s/evidence is a writable directory", err, statepath.DirName)
	}

	return fmt.Sprintf("Evidence bundle written:\n  Path:       %s\n  Goal:       %s [rev %d]\n  Critical:   %d claim(s)\n  Evidence:   %d ref(s)\n  Unresolved: %d\n  Digest:     %s",
		path, b.GoalID, b.GoalRevision, len(b.CriticalClaims), len(b.EvidenceRefs),
		len(b.UnresolvedItems), b.BundleDigest), nil
}

// handleAlignment handles alignment guard state.

// handleDiff toggles the interactive diff viewer.
func (h *CommandHandler) handleDiff(ctx context.Context) (string, error) {
	return h.handleDiffScope(ctx, "")
}

const diffUsage = "Usage: /diff [staged|unstaged|untracked|branch|turn|<task>|<commit>]"

// handleDiffSource opens the diff view on something other than the working tree.
func (h *CommandHandler) handleDiffSource(ctx context.Context, name string) (string, error) {
	id, err := h.ws.diffSourceNamed(ctx, name)
	if err != nil {
		return diffUsage + ". " + h.ws.webSecret(err.Error()) + ".", nil
	}
	if err := h.ws.openDiffSource(ctx, id, name); err != nil {
		return "Nothing to show: " + h.ws.webSecret(err.Error()) + ".", nil
	}
	return "Diff viewer opened (s: next source, n/p: hunks, Esc or q: close).", nil
}

func (h *CommandHandler) handleDiffScope(ctx context.Context, scope string) (string, error) {
	if h.ws.diffViewer == nil {
		return "Diff viewer unavailable. Open marshal tui in an initialized Git project (marshal init), then retry /diff.", nil
	}
	if h.ws.uiEvents == nil {
		h.ws.diffViewer.scope = scope
		if err := h.ws.diffViewer.Toggle(); err != nil {
			return fmt.Sprintf("Diff error: %v. Check that the project is a Git worktree, then retry /diff.", err), nil
		}
		if h.ws.diffViewer.IsOpen() {
			return "Diff viewer opened (press Esc or q to close, n/p for hunks).", nil
		}
		return "Diff viewer closed.", nil
	}
	viewer := NewDiffViewer(h.ws.theme, h.ws.workDir)
	viewer.scope = scope
	if err := viewer.Open(); err != nil {
		return fmt.Sprintf("Diff error: %v. Check that the project is a Git worktree, then retry /diff.", err), nil
	}
	h.ws.postUI(ctx, func() {
		if h.ws.diffViewer.IsOpen() {
			h.ws.diffViewer.Close()
		} else {
			h.ws.diffViewer = viewer
		}
	})
	return "Diff viewer updated (press Esc or q to close, n/p for hunks).", nil
}

// setCodexEffort records the reasoning effort future governed Codex runs
// request for the selected model, through the authenticated operator
// boundary. "default" returns to the model's own default.
func (h *CommandHandler) setCodexEffort(ctx context.Context, level string) (string, error) {
	a, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || a == nil || a.runtime == nil || a.localControl == nil {
		return msgNothingChanged, nil
	}
	level = strings.ToLower(level)
	if level == "default" {
		level = ""
	}
	revision, current, err := a.runtime.ModelPreferenceRevision(ctx, "codex")
	if err != nil {
		return "", fmt.Errorf("read reasoning preference: %w", err)
	}
	if current == "" {
		return "Reasoning effort was NOT applied: select a Codex model first with /model select codex <model>; the effort is validated against that model.", nil
	}
	e := app.CommandEnvelope{ProjectID: a.runtime.ProjectIdentity(), SessionID: a.sessionID, TargetID: "effort:codex",
		ExpectedVersion: revision, IdempotencyKey: uuid.NewString()}
	preference, err := a.runtime.CommandSetEffort(a.localControl.Context(ctx), e, "codex", level)
	if err != nil {
		return fmt.Sprintf("Reasoning effort was NOT applied: %v", err), nil
	}
	effort := preference.Effort
	if effort == "" {
		effort = "the model's default effort"
	}
	return fmt.Sprintf("Future governed Codex runs of %s will request %s (preference revision %d). Runs already started keep theirs.", preference.Model, effort, preference.Revision), nil
}

// providerModelLine names the model a harness's governed runs would use: the
// execution preference for Codex and Claude, otherwise the harness default,
// which the probe does not establish.
func (h *CommandHandler) providerModelLine(ctx context.Context, harnessName string) string {
	if harnessName == "codex" || harnessName == "claude" {
		if a, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority); ok && a != nil && a.runtime != nil {
			if revision, current, err := a.runtime.ModelPreferenceRevision(ctx, harnessName); err == nil && current != "" {
				return fmt.Sprintf("%s (execution preference, revision %d)", current, revision)
			}
		}
	}
	return UnknownModel + " (harness default; not established by probe)"
}

// restoreBackup performs a coordinated restore once the operator confirmed
// the backup's digest, and swaps the workspace onto the reopened runtime.
func (h *CommandHandler) restoreBackup(ctx context.Context, path, digest, confirmed string) (string, error) {
	a, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || a == nil || a.runtime == nil || a.localControl == nil {
		return msgNothingChanged, nil
	}
	if len(confirmed) < 12 || !strings.HasPrefix(strings.TrimPrefix(digest, "sha256:"), confirmed) {
		return fmt.Sprintf("Restore was NOT performed: %q does not match the backup's digest; run /backup restore %s to see it again.", confirmed, path), nil
	}
	e := app.CommandEnvelope{ProjectID: a.runtime.ProjectIdentity(), SessionID: a.sessionID, TargetID: "state:" + path, IdempotencyKey: uuid.NewString()}
	result, err := a.runtime.CommandRestoreState(a.localControl.Context(ctx), e, path, digest)
	if result.Runtime != nil && result.Runtime != a.runtime && a.replaceRuntime != nil {
		a.replaceRuntime(result.Runtime)
	}
	if err != nil {
		recovery := ""
		if result.RecoveryPath != "" {
			recovery = " The state before the attempt is backed up at " + result.RecoveryPath + "."
		}
		return fmt.Sprintf("Restore was NOT performed: %v.%s", err, recovery), nil
	}
	return fmt.Sprintf("Project state restored from %s; the restored database matches the confirmed digest and has been reopened.\nThe previous state is backed up at %s (restore it the same way to undo).",
		path, result.RecoveryPath), nil
}
