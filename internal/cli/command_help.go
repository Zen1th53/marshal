package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// Static usage is resolved before dispatch, so help never opens a runtime or
// invokes a handler. Parent commands list their own children, including aliases.
// commandSynopsis is the shared catalog plus the edition-private commands.
const commandSynopsis = baseCommandSynopsis + editionCommandSynopsis

const baseCommandSynopsis = `telemetry status
telemetry disable
telemetry enable
telemetry register
report [--output PATH] [--id MR-XXXXXXXX] [--security] [--send [--message TEXT | --message-file PATH | -] [--contact TEXT] [--no-report]]
init
doctor [--probe-providers] [--deep] [--verbose]
board [--open]
status
agent register --name NAME --role ROLE [--provider PROVIDER] [--model MODEL]
agents
tasks
task import tasks.json [--dry-run]
task show TASK-ID
task claim TASK-ID --agent AGENT-ID [--revision N]
task retry TASK-ID --run RUN-ID --revision N [--request-id ID]
run pause RUN-ID [--revision N] [--request-id ID]
run resume RUN-ID [--revision N] [--request-id ID]
run stop RUN-ID [--revision N] [--request-id ID]
task release TASK-ID
run TASK-ID [--adapter ADAPTER] [--model MODEL] [--agent AGENT-ID] [--revision N]
logs TASK-ID
cancel TASK-ID
adapter probe NAME
mcp serve [--listen ADDR] [--insecure]
mcp status
mcp stdio [--insecure]
egm status [--provider PROVIDER]
egm install --provider PROVIDER
egm record --stage STAGE --provider PROVIDER --egm-version VERSION --file PATH
events
artifacts
verify [-- command args...]
reconcile --file-state STATE.json
memory status
memory recall QUERY
memory show MEM-ID
memory list [--category=C] [--view=active|candidate|awaiting|confirmed|all] [--include-sessions] [--include-tombstoned]
memory candidates
memory promote MEM-ID [--dry-run]
memory confirm MEM-ID [--category=C] [--rationale=TEXT] [--revision=N --digest=D]
memory edit MEM-ID (--body=TEXT | --body-file=PATH) [--title=T] [--category=C] [--rationale=TEXT] [--revision=N --digest=D]
memory reject MEM-ID [--reason=TEXT]
memory tombstone MEM-ID --reason=TEXT [--dry-run]
memory review-legacy [--category=C] [--limit=N] [--confirm]
memory audit
memory remember TITLE BODY [--kind=KIND] [--category=C]
memory write TITLE BODY [--kind=KIND] [--category=C]
legal audit
legal export --output PATH
setup
setup status
update
update check
update status
update install
update apply
architecture serve [--proposal FILE] [--layout FILE] [--provider PROVIDER] [--no-open]
architecture draft [--request REQUEST] [--output FILE] [--provider PROVIDER]
architecture feedback [--provider PROVIDER]
architecture check [--commit REV]
architecture create [--register]
architecture sync [--allow FROM:TO]... [--register]
help [COMMAND]
auth token create --name NAME [--kind=KIND] [--capabilities LIST]
auth token list
auth token revoke --id ID
state backup --output PATH
state verify-backup PATH
state restore PATH
tui [SESSION-ID] [--theme THEME] [--no-color] [--no-animation] [--serve-host]
codex [NATIVE-CODEX-ARGUMENTS...]
claude [NATIVE-CLAUDE-ARGUMENTS...]
opencode [NATIVE-OPENCODE-ARGUMENTS...]
agy [NATIVE-AGY-ARGUMENTS...]
serve
daemon
version`

var commandHelp = buildCommandHelp()

var commandDescriptions = map[string]string{
	"serve": "Start a detached host for the current project.",
}

func buildCommandHelp() map[string]string {
	help := map[string]string{}
	lines := strings.Split(commandSynopsis, "\n")
	for _, line := range lines {
		fields := strings.Fields(line)
		n := 0
		for n < len(fields) && fields[n][0] >= 'a' && fields[n][0] <= 'z' && !strings.Contains(fields[n], ".") {
			n++
		}
		path := strings.Join(fields[:n], " ")
		help[path] = "Usage: marshal " + line + "\n"
		for i := 1; i < n; i++ {
			parent := strings.Join(fields[:i], " ")
			if _, ok := help[parent]; !ok {
				help[parent] = "Usage: marshal " + parent + " <command>\n"
			}
		}
	}
	keys := make([]string, 0, len(help))
	for key := range help {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, parent := range keys {
		var children []string
		for _, key := range keys {
			if strings.HasPrefix(key, parent+" ") && !strings.Contains(strings.TrimPrefix(key, parent+" "), " ") {
				children = append(children, strings.TrimPrefix(help[key], "Usage: marshal "))
			}
		}
		if len(children) > 0 {
			help[parent] += "\nCommands:\n  " + strings.Join(children, "  ")
		}
		if description := commandDescriptions[parent]; description != "" {
			help[parent] += "\n" + description + "\n"
		}
		help[parent] += "\nOptions: -h, --help (usage); --json (structured output)\n"
	}
	return help
}

func dispatcherHelp(args []string, out io.Writer) bool {
	requested := false
	tokens := []string{}
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "-h" || arg == "--help" {
			requested = true
			continue
		}
		if arg == "--json" {
			continue
		}
		tokens = append(tokens, arg)
	}
	// `help COMMAND` is the same static usage as `COMMAND --help`.
	if len(tokens) > 1 && tokens[0] == "help" {
		if _, ok := commandHelp[tokens[1]]; ok {
			requested = true
			tokens = tokens[1:]
		}
	}
	if !requested {
		return false
	}
	// Native provider commands pass their arguments, help included, to the
	// provider's own CLI.
	if len(tokens) > 0 {
		switch tokens[0] {
		case "codex", "claude", "opencode", "agy":
			return false
		}
	}
	if len(tokens) == 0 {
		fmt.Fprint(out, usage)
		return true
	}
	path := ""
	for _, token := range tokens {
		next := strings.TrimSpace(path + " " + token)
		if _, ok := commandHelp[next]; !ok {
			break
		}
		path = next
	}
	if path == "" {
		return false
	}
	fmt.Fprint(out, commandHelp[path])
	return true
}

func nativeCommand(name string) bool {
	switch name {
	case "codex", "claude", "opencode", "agy":
		return true
	}
	return false
}

// Global flags stop at -- and at native-provider arguments. Work on a copy so
// callers can safely reuse their argument slice.
func globalJSON(args []string) ([]string, bool) {
	filtered := make([]string, 0, len(args))
	enabled := false
	passthrough := false
	for _, arg := range args {
		if !passthrough && arg == "--json" {
			enabled = true
			continue
		}
		filtered = append(filtered, arg)
		if arg == "--" || (len(filtered) == 1 && nativeCommand(arg)) {
			passthrough = true
		}
	}
	return filtered, enabled
}
