//go:build governed

package driver

import (
	"context"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func WorkerChecks(context.Context, string, []marshal.Check) ([]string, string) { return nil, "" }

// The governed edition keeps its worker confinement unchanged: no extra
// allow rules or writable directories. Its workers are only told, as in every
// edition, that no command runs as root, whatever the owner's own provider
// settings allow.

func claudeWorkerArgs(Request) []string {
	return permissionRules{Deny: marshal.ClaudeRootDenyRules()}.args()
}

const claudeManualShellNote = ""

const claudeWorkerNote = "Claude Code runs headlessly in acceptEdits mode. File edit tools can work, but shell commands that need permission can be denied because nobody can approve them here. Leave the approved checks to MARSHAL, which runs them on your recorded result when checks are enabled. In your final reply, explain exactly what blocked you if you could not finish or made no changes. If a tool was denied, name the tool, what you tried to do, and what remains for the owner."

func codexWorkerArgs() []string { return nil }

func codexWorkerTestEnvironment(_ Request, env []string) ([]string, func() error, error) {
	return env, func() error { return nil }, nil
}

// agyWorkerArgs carries the owner's own rules over, as the default edition
// does, so that a --settings value cannot drop them. An unreadable file has no
// rules to carry.
func agyWorkerArgs(Request) []string {
	rules := permissionRules{Deny: marshal.AgyRootDenyRules()}
	if path, err := marshal.AgySettingsPath(); err == nil {
		if own, err := readPermissionRules(path); err == nil {
			rules.Allow, rules.Ask = own.Allow, own.Ask
			rules.Deny = append(rules.Deny, own.Deny...)
		}
	}
	return rules.args()
}

const agyWorkerNote = "Native agy headless execution: use file tools (view_file, replace_file_content, write_to_file) to inspect and edit the assigned files inside the runtime-assigned worktree. Do not invoke run_command, command_status, ask_permission or ask_question: no interactive command approval is available. Do not run startup routines or use MCP tools. Do not commit or push; MARSHAL records the file changes and runs all acceptance commands after you finish."
