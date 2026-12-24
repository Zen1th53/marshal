# The stand-in for the two adapters

Marshal can run Claude Code and Codex through two adapters that speak the Agent
Client Protocol: `@agentclientprotocol/claude-agent-acp` and
`@agentclientprotocol/codex-acp`. This package plays both of them, without a
network and without a sign-in. A small file, the scenario, says what happens.

The answers are written after the adapters' published source (0.119.2 and
2.17.0), not recorded. So a test with the stand-in shows what Marshal does with
an answer. It does not show that an adapter gives that answer.

## In a Go test

```go
s, err := acptest.Named("permission") // or acptest.Read([]byte(`{...}`))
r := &acptest.Runner{Face: acptest.Codex, Scenarios: []acptest.Scenario{s}}
// give r to the session as chattransport.DriverOptions.Runner
r.Params("session/new") // what Marshal sent
r.Journal()             // everything it sent, and what the stand-in did
```

`Scenarios` has one entry for each start, and the last one stays. The runner
keeps the sessions, so a later start can continue them. The package does not
import package `acp`; the tests inside `acp` can use it.

## In a box

```sh
CGO_ENABLED=0 go build -o acp-standin ./tools/acp-standin
./acp-standin new "$HOME/kit"                # make it where it is used: it cannot be moved
"$HOME/kit/acp-standin" serve "$HOME/kit" 127.0.0.1:4873 &
export PATH="$HOME/kit/bin:$PATH"           # npm, node, claude, codex
export MARSHAL_ADAPTER_REGISTRY=http://127.0.0.1:4873/registry/v1/latest/registry.json
```

A program can be hidden by leaving it out of PATH. For "no Node on this machine",
link only `npm`, `claude` and `codex` from `kit/bin`, and make sure that the box has no
other `node`.

`kit.json` is read again at every call, so change it between two steps:

| Field | Values |
|---|---|
| `network` | `up`, `down` (npm fails, the registry breaks the connection) |
| `registry.answer` | empty, `error`, `broken`, `huge` (more than 16 MiB), `silent` |
| `npm.mode` | empty, `fail`, `hang`, `half` (some files, then it hangs), `wrong-version`, `no-entry` |
| `npm.seconds` | how long an install takes |
| `node` | what `node --version` prints |
| `vendors.claude`, `vendors.codex` | `version`, and `run`: the program that gets every call except `--version` |
| `adapters.claude`, `adapters.codex` | `registry`: the version the registry names; `versions`: each version npm knows with its scenario |

A bad new version, for example:

```json
"codex": {"registry": "2.18.0", "versions": {"2.17.0": "plain", "2.18.0": "dies-at-start"}}
```

A scenario of your own is a file in the kit that ends in `.json`; write its name
in the place of `plain`. `acp-standin check FILE` reads it and names mistakes.

`kit/journal.jsonl` has one line for each thing that happened: `called` (a
program of the kit with its arguments), `installed`, `registry`, `start` (an
adapter with the settings Marshal passed in the environment), `got` (each message
from Marshal), `turn`, `tool` (with the answer it got, and whether it ran),
`answer`, `child` and `end`. Of the environment only the names in
`acptest.Variables` are written. The messages are written whole.

Do not send a signal to a `pid` from the journal. Marshal can start an adapter
in a number space of its own, and outside of it the same number is another
program. Look for the path of the kit in the command line instead.

A program that does not want to end stops after ten minutes by itself.

## A scenario

`acp-standin scenarios` lists the ones that come along, and `acp-standin
scenarios NAME` prints one to start from. The fields are explained in
`scenario.go`. An unknown word is an error.

```json
{
  "about": "A command needs a permission, then the plan is used up.",
  "on": {"initialize": {"wait": "3s"}},
  "turns": [
    {"steps": [
      {"say": "I use {model} in the mode {mode}."},
      {"tool": {"name": "Bash", "input": {"command": "make check"}, "output": "ok", "ask": true}}
    ]},
    {"steps": [{"limit": {"resets_in": "45s"}}]}
  ]
}
```

- `on` changes the answer to one request: `wait`, `silent`, `crash`, `error`,
  and `times` to do it only for the first requests.
- `turns` are played in order in each process; after the last one every message
  gets a short answer.
- A step has exactly one action: `say`, `think`, `tool`, `question`, `helper`,
  `plan`, `title`, `mode`, `quota`, `account`, `wait`, `hold`, `limit`, `error`,
  `stop`, `crash`, or `send` for a message of any form.

## Where the two faces differ

| | Claude Code | Codex |
|---|---|---|
| Option for the thinking level | `effort` | `reasoning_effort` |
| Mode of a new session | `auto`, or `_meta.claudeCode.options.permissionMode` | `agent`, or `INITIAL_AGENT_MODE` |
| Tools that were taken away (`_meta.claudeCode.options.tools`, `disallowedTools`) | a call of one fails, nobody is asked, and the journal says `"ran":false` | does not read them |
| Name of a tool | `name` and `_meta.claudeCode.toolName` | only `exec_command` has a `name` |
| What a command printed | text in `content` | pieces in `_meta.terminal_output_delta`, its end in `_meta.terminal_exit` |
| The start of a call | an empty `rawInput` and a title that says nothing, then an update with both | whole |
| A change of a file | `rawInput`, and a `diff` in the `content` of the update and of the request | a `diff` in the `content` of the start, no `rawInput`; the request for a permission names only the files |
| A tool of an MCP server | `mcp__server__tool` | title `server: tool`, `_meta.is_mcp_tool_call` |
| A no to a request | the turn goes on | the turn ends as cancelled |
| A sub-agent | its steps carry `_meta.claudeCode.parentToolUseId` | one call; its steps are not shown, its requests are |
| A question | `question_0`, own words in `question_0_custom` | the question is the field's title, own words in `choice_note` |
| Limits | pool `plan`, meters `five_hour`, `seven_day` | pool `codex`, meters `primary`, `secondary` |

## What it does not play

Tools do not run: a tool step only reports itself. The tools of an MCP server
are not called, and the server is not started. The models and their names are
examples. `session/list`, `session/options`, `session/delete`, `providers/*`
and `authenticate` are announced where the adapters announce them, and refused
when called.
