package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// The Marshal chat reads MARSHAL's state through MARSHAL's tools only. Its
// state database, the host's journal of conversations (it holds the exact text
// of waiting messages), the side files of both, the knowledge index and the
// database backups are MARSHAL's private state: a Marshal that opens them
// itself (agy once ran sqlite3 on .marshal/state.db to work out a decision)
// reads around the tools and can act on a half-written or stale state. Where
// the provider CLI offers a per-launch rule, the Marshal chat is started so
// that it cannot read or write them:
//
//   - Antigravity: its conversation takes no per-launch rule, but it runs the
//     hooks of the project. A hook of Marshal's refuses each tool call that
//     names the private state, sqlite3 or tmux, also one that agy would not ask
//     about (app.AgyGuardAnswer). It reads the words of a command: one that
//     hides the name of the file is held back only by agy's question to the
//     owner. In the governed edition the sandbox hides the files instead.
//   - Codex: "none" entries in MARSHAL's read-only permission profile
//     (codexMarshalConfineFlags), which its sandbox applies to every shell
//     command. Only while that profile is on: with execution rights
//     small-tasks, and in the default edition's Manual mode, the launch keeps
//     the person's own sandbox and only the protocol rule holds. Codex has no
//     setting that adds a "none" entry without a permission profile, and a
//     profile replaces the person's own sandbox_mode (and its writable roots
//     and network setting), which the free Manual chat must not do.
//   - Claude Code: Read and Edit deny rules and Bash(sqlite3:*) in the
//     launch's --settings (claudeMarshalStateSettings). Claude applies a Read
//     deny to its file tools and to shell reads of the file such as cat. In
//     the default edition's Manual mode the chat has its shell back, so these
//     prefix rules are the only layer: python or perl opening state.db, a
//     full-path or wrapped tmux, or curl to the loopback pages are held back
//     only by the protocol rule and the owner's own Claude permissions.
//     Command denies that would catch them ("curl localhost") would also
//     refuse the owner's plain orders, so none are added.
//   - OpenCode: deny rules for its file tools and its shell on each private
//     path, and for sqlite3 and tmux, in the launch's own configuration
//     (openCodeMarshalStateDeny; schema checked against OpenCode 2.4.1). As
//     with Claude Code these are pattern rules: a wrapped command that never
//     names the path is held back only by the protocol rule.
//
// MARSHAL's MCP server is started by the provider outside its sandbox, so
// the tools keep their access.
//
// The architecture review's directory (.marshal/architecture/) is private
// state as well: its review state is the owner's Accept record, and the
// Marshal reads the architecture through its tools only. tmux is denied as a
// command too: the Board can run in a tmux pane, and a Marshal that reads or
// types into that pane acts as the owner. Codex's
// read-only profile already refuses the tmux socket (its sandbox has no
// network), so Claude, agy and OpenCode get a command rule.

// marshalPrivateStatePaths are the paths under .marshal/ only MARSHAL's tools
// read or write. A path ending in "/" is a directory.
func marshalPrivateStatePaths() []string { return app.MarshalPrivateStatePaths() }

// codexMarshalStateFilesystem are the permission-profile entries that take
// every access to MARSHAL's private state from the Codex Marshal chat, in
// the profile's workspace-relative form.
func codexMarshalStateFilesystem() []string {
	var entries []string
	for _, rel := range marshalPrivateStatePaths() {
		entries = append(entries, fmt.Sprintf("%q=\"none\"", statepath.DirName+"/"+strings.TrimSuffix(rel, "/")))
	}
	return entries
}

// claudeMarshalStateDenyRules are the Claude Code deny rules for MARSHAL's
// private state, relative to the project (the launch's working directory).
// One pattern covers a database and all of its side files. The rules
// that hold in every Claude session go with them.
func claudeMarshalStateDenyRules() []string {
	patterns := []string{"./" + statepath.DirName + "/state.db*", "./" + statepath.DirName + "/" + hostlog.FileName + "*"}
	for _, rel := range marshalPrivateStatePaths() {
		if strings.HasSuffix(rel, "/") {
			patterns = append(patterns, "./"+statepath.DirName+"/"+rel+"**")
		}
	}
	var rules []string
	for _, p := range patterns {
		rules = append(rules, "Read("+p+")", "Edit("+p+")")
	}
	return slices.Concat(rules, claudeMarshalDenyCommands, claudeSessionDenyRules())
}

// claudeSessionDenyRules hold in every Claude Code session: no command as root,
// and nobody opens the owner's credential.
func claudeSessionDenyRules() []string {
	return append(marshal.ClaudeRootDenyRules(), marshal.ClaudeOperatorDenyRules()...)
}

// claudeMarshalDenyCommands are the shell commands the Claude Marshal chat may
// never run: sqlite3 reads MARSHAL's state database behind its tools, and
// tmux reads or types into a pane where the owner has the Board open. WebFetch of this
// computer's loopback is denied too: the owner's review page and Web Board
// listen there, and the Marshal has no business with either. So is reading
// /proc: a browser the opener started keeps the link it was given in its
// command line there, readable by any process of the same user.
var claudeMarshalDenyCommands = []string{"Bash(sqlite3:*)", "Bash(tmux:*)", "WebFetch(domain:127.0.0.1)", "WebFetch(domain:localhost)", "Read(//proc/**)"}

// claudeMarshalStateSettings adds claudeMarshalStateDenyRules to a Claude
// Code --settings JSON object (empty for none) and returns it, or false when
// the value is not a JSON object (a settings file the person named).
func claudeMarshalStateSettings(value string) (string, bool) {
	return claudeDenySettings(value, claudeMarshalStateDenyRules())
}

// claudeDenySettings is claudeMarshalStateSettings for any deny rules.
func claudeDenySettings(value string, denied []string) (string, bool) {
	settings := map[string]any{}
	if strings.TrimSpace(value) != "" {
		if err := json.Unmarshal([]byte(value), &settings); err != nil || settings == nil {
			return "", false
		}
	}
	permissions, ok := settings["permissions"].(map[string]any)
	if !ok {
		if _, present := settings["permissions"]; present {
			return "", false
		}
		permissions = map[string]any{}
		settings["permissions"] = permissions
	}
	var deny []any
	if existing, present := permissions["deny"]; present {
		list, ok := existing.([]any)
		if !ok {
			return "", false
		}
		deny = list
	}
	for _, rule := range denied {
		if !slices.Contains(deny, any(rule)) {
			deny = append(deny, rule)
		}
	}
	permissions["deny"] = deny
	data, err := json.Marshal(settings)
	if err != nil {
		return "", false
	}
	return string(data), true
}

// denyMarshalStateToClaude adds the private-state deny rules to a Claude
// Marshal chat launch, whatever its execution rights: into the launch's own
// --settings JSON when it has one (the read-only confinement's), otherwise as
// a --settings of its own before the opening cue. A --settings naming a file
// is the person's and is left as it is; the protocol rule then holds alone.
func denyMarshalStateToClaude(args []string) []string {
	return denyToClaude(args, claudeMarshalStateDenyRules())
}

// denyToClaude adds deny rules to a Claude Code launch.
func denyToClaude(args, denied []string) []string {
	for i, a := range args {
		if a == "--" {
			break
		}
		value, inline := "", false
		switch {
		case a == "--settings" && i+1 < len(args):
			value = args[i+1]
		case strings.HasPrefix(a, "--settings="):
			value, inline = strings.TrimPrefix(a, "--settings="), true
		default:
			continue
		}
		merged, ok := claudeDenySettings(value, denied)
		if !ok {
			return args
		}
		out := slices.Clone(args)
		if inline {
			out[i] = "--settings=" + merged
		} else {
			out[i+1] = merged
		}
		return out
	}
	settings, _ := claudeDenySettings("", denied)
	at := len(args) - len(trailingMarshalCue("claude", args))
	if at > 0 && args[at-1] == "--" {
		at--
	}
	return slices.Concat(args[:at], []string{"--settings", settings}, args[at:])
}

// denyRootToClaudeSession denies commands run as root and the owner's credential to a Claude Code session
// opened from the Board. The Marshal chat gets these rules with its
// private-state ones (denyMarshalStateFiles). The option goes ahead of the
// person's own subcommand, or into the --settings they gave.
func denyRootToClaudeSession(root string, args []string) []string {
	if codexArgsHave(args, "--settings") {
		return denyToClaude(args, claudeSessionDenyRules())
	}
	settings, _ := claudeDenySettings("", claudeSessionDenyRules())
	return insertBeforeKickoff("claude", root, args, []string{"--settings", settings})
}

// marshalProcessStart is when this Marshal process started: a task-states
// cache older than that was not written by it (marshalStatesHookArgs).
var marshalProcessStart = time.Now()

// shellQuote quotes one word for a POSIX shell command line.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// marshalStatesHookArgs gives a Claude Marshal chat launch a UserPromptSubmit
// hook, in the launch's own inline --settings (the one denyMarshalStateToClaude
// left there, in Manual and Auto alike): with every owner message the hook
// prints the current "Task states now: …" line as additional context, read
// from the cache file the running Marshal keeps (`marshal mcp states-hook`
// opens no store and prints nothing on any failure). The settings live in the
// launch's arguments only, so the hook ends with the session and nothing is
// written to the owner's ~/.claude files. Other providers, and a --settings
// naming the person's file, keep today's behaviour.
func marshalStatesHookArgs(provider, root string, args []string) []string {
	if canonicalNeutralProvider(provider) != "claude" {
		return args
	}
	command := strings.Join([]string{shellQuote(marshalMCPBinary()), "mcp", "states-hook", "--project", shellQuote(root), "--owner-pid", strconv.Itoa(os.Getpid()), "--not-before", strconv.FormatInt(marshalProcessStart.UnixMilli(), 10)}, " ")
	for i, a := range args {
		if a == "--" {
			break
		}
		value, inline := "", false
		switch {
		case a == "--settings" && i+1 < len(args):
			value = args[i+1]
		case strings.HasPrefix(a, "--settings="):
			value, inline = strings.TrimPrefix(a, "--settings="), true
		default:
			continue
		}
		merged, ok := withStatesHook(value, command)
		if !ok {
			return args
		}
		out := slices.Clone(args)
		if inline {
			out[i] = "--settings=" + merged
		} else {
			out[i+1] = merged
		}
		return out
	}
	return args
}

// withStatesHook adds the UserPromptSubmit hook to a --settings JSON object,
// keeping everything else in it; false when the value is not such an object.
func withStatesHook(value, command string) (string, bool) {
	settings := map[string]any{}
	if strings.TrimSpace(value) != "" {
		if err := json.Unmarshal([]byte(value), &settings); err != nil || settings == nil {
			return "", false
		}
	}
	hooks, ok := settings["hooks"].(map[string]any)
	if !ok {
		if _, present := settings["hooks"]; present {
			return "", false
		}
		hooks = map[string]any{}
		settings["hooks"] = hooks
	}
	var groups []any
	if existing, present := hooks["UserPromptSubmit"]; present {
		list, ok := existing.([]any)
		if !ok {
			return "", false
		}
		// A saved argv from an earlier launch carries that launch's hook (and
		// its owner pid): drop it, the current one replaces it.
		for _, g := range list {
			if text, _ := json.Marshal(g); !strings.Contains(string(text), "mcp states-hook") {
				groups = append(groups, g)
			}
		}
	}
	hooks["UserPromptSubmit"] = append(groups, map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command, "timeout": 1}}})
	data, err := json.Marshal(settings)
	if err != nil {
		return "", false
	}
	return string(data), true
}

// denyMarshalStateFiles adds the provider's private-state rules to a Marshal
// chat launch that the launch has not already received elsewhere: Claude's
// here; agy's come with its session settings (configureMarshalMCP) and
// Codex's with its read-only permission profile (confineMarshalChat).
func denyMarshalStateFiles(provider string, args []string) []string {
	if canonicalNeutralProvider(provider) == "claude" {
		return denyMarshalStateToClaude(args)
	}
	return args
}
