package webboard

import (
	"strings"
	"unicode/utf8"
)

const MarshalRestartKey = "marshal-choice-restart"

func validCommandTarget(c Command) bool {
	if c.Op == "task/stop" && c.Target.Kind == "run" {
		return c.RunID != "" && c.Target.ID == c.RunID && c.AttemptID != ""
	}
	if IsManualOp(c.Op) {
		if c.Target.ID == "" || c.AttemptID == "" {
			return false
		}
		switch c.Op {
		case "manual/approve", "manual/build", "manual/build.skip-tests", "manual/build.from-scratch", "manual/review", "manual/accept-unreviewed", "manual/merge", "manual/drop", "manual/check", "manual/close":
			return c.Target.Kind == "run" && c.Target.ID == c.RunID && c.Revision > 0
		case "manual/goal":
			return c.Target.Kind == "project" && c.RunID == "" && c.Revision == 0
		case "manual/plan", "manual/architecture":
			return c.RunID == "" && (c.Target.Kind == "project" && c.Revision == 0 || c.Target.Kind == "goal" && c.Revision > 0)
		default:
			return c.Target.Kind == "goal" && c.RunID == "" && c.Revision > 0
		}
	}
	switch c.Target.Kind {
	case "memory":
		return c.Target.ID == "project" && c.RunID == "" && c.AttemptID == "" && strings.HasPrefix(c.Op, "memory/")
	case "architecture-element":
		return c.Target.ID != "" && c.RunID == "" && c.AttemptID == "" && (c.Op == "architecture/note.add" || c.Op == "architecture/finding.status")
	case "setting":
		if c.Target.ID == MarshalRestartKey {
			return c.Op == "settings/set" && c.RunID == "" && c.AttemptID != ""
		}
		return c.RunID == "" && c.AttemptID == "" && strings.HasPrefix(c.Op, "settings/")
	case "run":
		return c.Target.ID != "" && c.Target.ID == c.RunID && c.AttemptID != "" && strings.HasPrefix(c.Op, "run/")
	case "team":
		return c.Target.ID != "" && c.RunID == "" && c.AttemptID != "" && strings.HasPrefix(c.Op, "team/")
	case "task", "lane":
		return c.Target.ID != "" && c.RunID != "" && c.AttemptID != "" && strings.HasPrefix(c.Op, c.Target.Kind+"/")
	}
	return false
}

func validWorkPayload(c Command) bool {
	p := c.Payload
	if !memoryFieldsEmpty(p) {
		return false
	}
	if IsManualOp(c.Op) {
		if p.Key != "" || p.Value != "" || p.Enabled != nil || p.Reason != "" || p.Provider != "" || p.Model != "" || p.ApprovalID != "" {
			return false
		}
		switch c.Op {
		case "manual/architecture":
			return utf8.RuneCountInString(p.Text) <= SayMax
		case "manual/goal", "manual/plan":
			return utf8.RuneCountInString(p.Text) <= SayMax && (c.Target.Kind != "project" || strings.TrimSpace(p.Text) != "")
		default:
			return p.Text == ""
		}
	}
	switch c.Op {
	case "run/chat.send", "run/plan.comment", "run/architecture.comment", "run/goal.intake", "run/goal.amend.propose":
		// An owner message: its words only, bounded like the Board's own say.
		return c.Target.Kind == "run" && strings.TrimSpace(p.Text) != "" && utf8.RuneCountInString(p.Text) <= SayMax &&
			p.Key == "" && p.Value == "" && p.Enabled == nil && p.Reason == "" && p.Provider == "" && p.Model == "" && p.ApprovalID == ""
	}
	if p.Text != "" || p.Key != "" || p.Value != "" || p.Enabled != nil || len(p.Reason) > 2000 || len(p.Provider) > 128 || len(p.Model) > 128 {
		return false
	}
	switch c.Op {
	case "task/stop":
		return p.Reason == "" && p.Provider == "" && p.Model == "" && p.ApprovalID == ""
	case "task/reassign", "task/model.set":
		return p.Provider != "" && p.Model == "" && p.ApprovalID == ""
	case "task/return":
		return strings.TrimSpace(p.Reason) != "" && p.Provider == "" && p.Model == "" && p.ApprovalID == ""
	case "task/approve-task", "task/deny-task":
		return p.ApprovalID != "" && p.Provider == "" && p.Model == ""
	case "task/retry", "task/retry.debug", "task/skip", "task/accept", "lane/nudge", "lane/restart", "run/pause", "run/stop", "run/resume", "run/close", "run/stop-workers", "run/amend.deny":
		return p.Provider == "" && p.Model == "" && p.ApprovalID == ""
	}
	return false
}

// TeamOps are the provider, session and architecture actions of the Team and
// Architecture pages. They are bound to the state they were offered for (the
// attempt id) rather than to a run, so they work before any run exists.
var TeamOps = []string{"team/provider.choose", "team/provider.check", "team/provider.verify", "team/provider.route-around", "team/provider.signin.start", "team/session.import.request", "team/architecture.open", "team/architecture.sync", "team/telemetry.choose", "team/crash-reports.choose", "team/tools.reconnect", "team/update.install", "team/chat.retry", "team/chat.new"}

// IsTeamOp reports whether op is one of TeamOps.
func IsTeamOp(op string) bool {
	for _, o := range TeamOps {
		if o == op {
			return true
		}
	}
	return false
}

// validTeamPayload admits only the identity the capability named: a provider
// name, an opaque candidate id or nothing. A path, a credential or a free
// value is never part of a team action.
func validTeamPayload(c Command) bool {
	p := c.Payload
	if !memoryFieldsEmpty(p) || p.Key != "" || p.Model != "" || p.ApprovalID != "" || len(p.Reason) > 2000 || len(p.Provider) > 128 {
		return false
	}
	switch c.Op {
	case "team/provider.choose", "team/provider.check", "team/provider.verify", "team/provider.route-around", "team/provider.signin.start":
		return p.Provider != "" && p.Provider == c.Target.ID && p.Value == "" && p.Enabled == nil
	case "team/session.import.request", "team/architecture.open", "team/tools.reconnect", "team/update.install", "team/chat.retry", "team/chat.new":
		return p.Provider == "" && p.Value == "" && p.Enabled == nil
	case "team/architecture.sync":
		// "allow" allows the uses the accepted architecture does not have;
		// "review" leaves them to the owner.
		return p.Provider == "" && p.Enabled == nil && (p.Value == "review" || p.Value == "allow")
	case "team/telemetry.choose":
		return p.Provider == "" && p.Enabled == nil && (p.Value == "keep" || p.Value == "off")
	case "team/crash-reports.choose":
		// The automatic crash report preference: always, never or ask.
		return p.Provider == "" && p.Enabled == nil && (p.Value == "always" || p.Value == "never" || p.Value == "ask")
	}
	return false
}

func IsManualOp(op string) bool {
	switch op {
	case "manual/goal", "manual/plan", "manual/architecture", "manual/tasks", "manual/tasks.import", "manual/approve", "manual/use-plan", "manual/build", "manual/build.skip-tests", "manual/build.from-scratch", "manual/review", "manual/accept-unreviewed", "manual/merge", "manual/drop", "manual/check", "manual/close":
		return true
	}
	return false
}
