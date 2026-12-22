# Recorded Claude Code session: modes, questions, pictures, commands, helpers

Recorded 22 December 2026 with Claude Code 2.1.354 on macOS, model `claude-haiku-5-5`. One process, one session, first try, 42 seconds, $0.02 at list price.

```
claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages
  --permission-prompt-tool mcp__marshal__marshal_permission_prompt
  --thinking=adaptive --thinking-display=summarized
  --allowedTools mcp__marshal --mcp-config <file> --model haiku
```

`--model haiku` was added to keep it cheap. The MCP server `marshal` was a stand-in with only the permission tool; it waited 4 s before each answer. The process got a small environment (`PATH`, `HOME`, `USER`, `SHELL`, `TMPDIR`, language, terminal); Marshal passes on its whole one. A small recorder wrote the lines that Marshal's Claude driver writes, and the driver, played against the recording, writes the same ones.

## Contents of `recorded_claude_functions.jsonl` (382 lines)

| `ms` | Part | What happens |
|---|---|---|
| 0–190 | Start | `initialize`, first `get_context_usage` |
| 191–1919 | Picture | a small blue PNG; the model answers "Blue." |
| 3472–13090 | Mode | the first Write asks; while it waits the mode becomes `acceptEdits`; it is allowed; the second Write does not ask. Then back to `default` |
| 13090–19546 | Question | `AskUserQuestion` with three choices, answered "Medium" |
| 21074–23015 | Command | `/context` typed as a message |
| 24557–29971 | To-do list | asked for; Claude has no such tool and says so |
| 31504–37856 | Helper | one `Agent` call that reads `note.txt` |

`get_context_usage` follows every turn.

Line format: `{"ms": <since the start>, "dir": "...", "msg": {...}}`, in order of arrival. `in` = written to Claude, `out` = written by Claude, `mark` = start and exit (`text` instead of `msg`), `ask` / `answer` = the call of the permission tool and its reply (another process, same clock).

## What was changed

Replaced with placeholders that stay the same everywhere, so links still resolve: all ids (also of the helper), paths (`/project`), dates (a made-up clock; differences are real), account, plan and limits, thinking text and signatures, sockets and memory paths.

- Lists of commands, skills, agents, plugins, servers, connector tools and offered models are cut to a few entries. **The counts and token sums next to them are the original ones.** The same commands are kept in every list, so the lists can be compared.
- The picture is `UElDVFVSRQ==` (the word PICTURE). It is not a real PNG.
- The `/context` report ends after its first table. The original had 28,880 characters.
- `gridRows` is cut to two cells.

Token counts, costs and durations are untouched. The e-mail and plan are the word `SCRUBBED`, so this file cannot test how they are masked or named.

**Tests must use a temporary home folder:** the parser stores each `rate_limit_event` in the user's cache.

## What the stream shows

- **Mode:** answered in 1 ms with `{"mode":"acceptEdits"}`, followed by a `system/status` line with the new `permissionMode`. It applies to the next tool call of the same turn. A request that is already waiting stays open.
- **Question:** comes through the permission tool. The answer goes back as `updatedInput.answers`, by the text of the question. The `tool_result` then says `"Which size do you want?"="Medium"`.
- **Picture:** an `image` block with base64 data between two `text` blocks.
- **`/context`:** `init`, then one `assistant` line with the model `<synthetic>` and the whole report, without streamed pieces, then a `result` with the same text. There is no `local_command_output` line. The report becomes part of the conversation: 41,524 tokens before, 56,399 after.
- **That `result` has `duration_api_ms: 0`**, although the field otherwise counts the whole session: 7560, **0**, 12876. `modelUsage` keeps its totals. `terminal_reason` is missing.
- **To-do list:** `init.tools` never contains a to-do tool.
- **Helper:** `Agent` call → `task_started` → a `user` line with the helper's prompt → its steps → `task_updated`, `task_notification` → `tool_result` of the `Agent` call. The steps carry `parent_tool_use_id`. The helper's own answer comes in `task_notification.summary`, in the `tool_result`, there after a long fixed introduction, and beside it in `tool_use_result.content`, without one. The tool is `Task` in `init.tools` but `Agent` in the call. The model itself wrote `run_in_background: false`.
- **Tokens with a helper:** `usage.output_tokens` leaves the helper out (221), `model_usage_since_last_result` includes it (485).
- **Context size:** `rawMaxTokens` was 1,000,000 up to the first turn and 400,000 from the second on.
- **Tool servers** that need more time appear only in the `init` of the second turn. `commands_changed` comes in between.
