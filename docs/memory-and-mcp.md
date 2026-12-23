# Memory and MCP Usage

Marshal includes a persistent project memory system and an integrated Model Context Protocol (MCP) server. Together, they allow AI agents to retain project conventions, architectural decisions, and domain context across runs.

---

Use the Web Board’s **Memory** page, the terminal **Memory** view (from **Ctrl+K** or
`/memory` while the Board is shown), or MCP
`memory_recall` to find project memory. Confirming memory as yours stays an owner action in
either place. `/memory list`, `search`, `provenance`, `peers` and `inject` stay for reading and settings. Ordinary Marshal chat stays out of
memory suggestions. Internal memory requests stay out of the conversation.
Upgrades retain historical learning records in the project database.

## Model Context Protocol (MCP) Server

Marshal implements an MCP server enabling IDEs, developer tools, and external agent CLIs to connect directly to the Marshal runtime.

### Starting the MCP Server

You can run the MCP server over a local network port or standard input/output (stdio):

```bash
# Start an HTTP MCP server listening on local loopback
marshal mcp serve --listen 127.0.0.1:8080

# Start a stdio MCP server for direct subprocess integration
marshal mcp serve --stdio --role marshal
```

> [!NOTE]
> By default, the MCP HTTP server listens on loopback (`127.0.0.1:8080`) with bearer-token authentication. Unauthenticated mode (`--insecure`) and `marshal mcp status` reject non-loopback addresses.

### Checking MCP Server Status

`marshal mcp status` lists each provider's MCP connection. It probes an HTTP
server only at the address you name, the one you gave `marshal mcp serve
--listen`; it never probes a fixed port another program may own:

```bash
marshal mcp status
marshal mcp status --endpoint 127.0.0.1:8080
```

Marshal keeps its `.marshal/` folder and database private to your account.
If a recursive permission change opened them to other users, Marshal sets them
back to owner-only when it opens the project or starts its MCP server, so the
Marshal chat's tools keep connecting. See
[Troubleshooting](troubleshooting.md#the-provider-couldnt-reconnect-to-marshal).

### Authentication Tokens

By default, the HTTP MCP server requires authentication using bearer tokens:

```bash
# Generate a token for an external client
marshal auth token create --name ide-extension

# List existing tokens
marshal auth token list

# Revoke a token
marshal auth token revoke --id <token-id>
```

---

## Project Memory System

Marshal keeps project memory in `.marshal/state.db`. Memory holds design artifacts, imported
sessions, task outcomes, decisions the Marshal saved, and notes you wrote. A record is not
binding just because it exists. What a record can do depends on its state and on who confirmed it.

### Memory states

| State | Lifecycle and authority | What it can do |
|---|---|---|
| **Candidate** | `candidate`, agent authority | Nothing yet. Workers and imports propose candidates. You keep them (they become durable) or reject them: open **Memory** from **Ctrl+K**, then press `a` or `r`, or `marshal memory promote` (at your terminal) and `marshal memory reject`. In the default edition the Marshal may also answer the keep or decline request for an imported session itself. A record kept that way stays agent authority: it binds nothing, and only your confirm makes memory binding. |
| **Durable, awaiting your confirmation** | `durable` or `verified`, agent authority | Workers can recall it. It cannot be listed in the project contract's `required`. |
| **Confirmed** | `durable` or `verified`, operator or policy authority | Everything a durable record can do. It also enters the contract inventory, so the Marshal can make it required. |
| Rejected, superseded or tombstoned | `rejected`, `superseded`, `tombstoned` | Kept for history only; never recalled. |

**The Marshal's notes apply at once, as agent authority.** In the default edition the Marshal saves
decisions and notes through its bound live MCP session (`marshal_memory_candidate_submit` or
`memory_remember`). Those records are durable right away and workers can recall them. They stay
agent authority until you confirm them. Session history (scope `session`, imported conversation
episodes) and task memory are never confirmed directly: save the decision as its own memory. They
are not listed as awaiting your confirmation. You can still tombstone durable task memory.

### Memories that wait for a review

A memory that the Marshal proposed for review and did not answer about stays unreviewed; it is never kept by itself. After 20 minutes it becomes a card under **From you**.

Memories imported from earlier chats share one card, for example `12 imported memories to review`. **Review** opens the memory list and decides nothing. **Not now** puts the card aside until more arrive or Marshal starts again. On the Web Board you can edit or reject an imported memory; keep one from the terminal's **Memory** view.

### Confirming memory

When nothing else waits for you, the Board's **From you** row says how many saved rules wait for
your confirmation ("nothing urgent · 2 saved rules wait for your confirmation (3, then a)").

Only owner-confirmed memory can be required by the project contract. You can confirm a record in
three places:

- **Web Board**: the **Memory** tab. Choose **Awaiting confirmation**, open a record, then
  **Confirm as owner memory**, **Preview** and **Confirm**.
  Search on the tab matches title and body text and ignores case for ASCII letters only.
- **Terminal Board**: choose **Memory** from **Ctrl+K**. In **AWAITING YOUR CONFIRMATION**, select the record, then press
  `a`. The Board shows the whole record and warns about the contract; `Enter` confirms it. A
  record taller than your screen scrolls with `j`, `k`, `PgDn` and `PgUp`, and `Enter` confirms
  it only after you have read it to the end.
- **CLI**: `marshal memory confirm MEM-…`, at an interactive terminal. It prints the whole
  record and asks you to type the last six characters of its ID. `marshal memory edit`,
  `marshal memory promote`, `marshal memory review-legacy --confirm` and a `marshal memory
  tombstone` of owner memory work the same way (the batch asks you to type `confirm N`). Run
  without a terminal, for example from an agent's tool call or a pipe, these commands refuse and
  change nothing.

The Marshal and workers are not meant to confirm memory. The protocol tells the Marshal to ask
you to confirm on the Web Board Memory tab or the Board's Memory view, and never names a command
for it.

**What the terminal check is, and what it is not.** It stops careless and protocol-driven use:
when an agent's tool runs `marshal memory confirm` without a terminal, the command is refused. It
is not a security boundary. Any program running as your OS user can open a pseudo-terminal, read the
ID characters from the prompt and type them, and that passes the check. Such a program could also
write Marshal's owner-only state database directly. The Board keys and the Web Board session
prove at most that the request comes from your OS user (a Web Board link works for whoever holds
it), not that you pressed the key. The real boundary is the OS account. In the default edition
agents run as your user with no OS sandbox around them, so an agent that is determined to confirm
memory can; Marshal offers no mode that runs agents as another OS user.

A confirm can also set the category (`--category=` on the CLI). Each confirm is bound to the
record's revision and content digest. If the record changed since you read it, the confirm is
refused and you reload it. A confirm makes the record operator authority. It records who confirmed
it and when, with an optional rationale.

```bash
# Confirm one record, optionally changing its category and saying why
marshal memory confirm MEM-12345 --category=decision --rationale="agreed in review"

# Review every durable agent record by category, then confirm them all
marshal memory review-legacy
marshal memory review-legacy --category=requirement --confirm
```

**Only decisions, requirements and preferences bind workers.** A confirmed `note`, `done` or
`architecture` record is not sent to workers in the brief as binding owner memory. Confirm and
edit say so on every surface (the Board's confirm overlay, the Web Board and the CLI) and offer the
categories that do bind: choose `decision`, `requirement` or `preference` to bind workers.

`marshal memory review-legacy` lists the durable agent records that are not session history,
grouped by category with counts. Use it for memory saved before owner confirm existed. With
`--confirm` it confirms each listed record at its listed revision and digest, then prints how many
were confirmed, skipped or stale. It first shows how much of the mandatory budget the batch would
use. If the batch would go past either cap, it refuses and writes nothing.

**A rule from unconfirmed memory is a suggestion.** When an architecture rule restates a record an
agent saved that you have not confirmed (for example "every public function has a docstring"), the
Accept screen shows it as "Suggested (not confirmed): …" and the final check does not enforce it.
It becomes a binding rule when you confirm that record.

**The final check judges the run's change.** A rule broken only in lines the run did not change
(an old function without a docstring, say) is reported in Activity as "Found in code this run did
not change (not blocking delivery)" and does not stop delivery. A break in a line the run changed
still stops it.

### Categories

Every record shows one of six categories: `decision`, `requirement`, `preference`,
`architecture`, `done` and `note`. The category is stored with the record and does not change its
content digest. A record without one is shown as `architecture` when it came from the architecture
workspace, as `decision` when its kind is `decision`, and as `note` otherwise.

The Marshal passes a category as the `kind` parameter of `marshal_memory_candidate_submit` and
`memory_remember`. A new `decision` record is kind `decision`; every other category is kind
`semantic`. On the CLI use `--category=` (`--kind=` stays the memory kind):

```bash
marshal memory remember --category=preference "Indentation" "Go code is indented with tabs"
```

### Editing, rejecting and tombstoning

- **Edit** (Web Board **Edit**, or `marshal memory edit MEM-… --body=TEXT` or `--body-file=PATH`,
  with optional `--title=`, `--category=` and `--rationale=`) never rewrites a record. It saves a
  new owner-confirmed record that supersedes the old one. The old record becomes `superseded` and
  names its replacement.
- **A correction from the Marshal** names the confirmed record it replaces (the `corrects`
  parameter of `marshal_memory_candidate_submit` and `memory_remember`). Until you confirm it the
  old rule stays in force, and the Board and the Web Board Memory tab show the new record as
  "Correction of MEM-…". Confirming it retires the old record as `superseded` in the same step;
  it is never recalled as active again. The Marshal states the rule itself and does not write
  that you said or approved it.
- **Reject** (Web Board **Reject**, `r` in the terminal Memory view, or
  `marshal memory reject MEM-… --reason=TEXT`) applies to candidates only.
- **Tombstone** (Web Board **Tombstone**, or `marshal memory tombstone MEM-… --reason=TEXT`)
  retires a durable or verified record. It needs a reason on every surface. With `--dry-run` the
  CLI reads the record and makes the same checks without retiring it. Retiring owner memory
  (owner-confirmed, or required by the project contract) on the CLI has the same terminal check as
  confirming it: it prints the record and asks you to type the last six characters of its ID.
  Agent memory binds nothing, so its tombstone and `--dry-run` need no terminal.
- Reject has no terminal check: it applies to candidates only, and a candidate is never owner
  memory and binds nothing.

Confirm and edit apply only to project memory: task memory, private memory and memory restricted
to one reader are refused, as they are left out of the awaiting list. You can still tombstone them.

### Changes to confirmed memory and the project contract

In the default edition the Marshal binds memory to work through the accepted **project contract**.
The contract lists each eligible record in `required` with one class: `policy`, `constraint`,
`critical_decision`, `additional_fact` or `context_only`. Every class except `context_only` is
mandatory: workers receive the record in full.

The contract's inventory must name every owner-confirmed record. So **any change of confirmed
memory makes the accepted contract out of date**. That covers a confirm, an edit and a tombstone.
Planning and dispatch then wait until the Marshal reads `marshal_project_contract_inventory`
again, submits the contract, and you accept it. Work that is running pauses at its next task. The
surfaces say so before you act and in their answer. A confirmed record enters the required packet
only after the Marshal classifies it in a submitted contract and you accept that contract.

A final check that the out-of-date contract stops says so in plain words: "The project contract
changed after you confirmed a memory record: accept the updated architecture on the Web Board." The final
check always reads the contract accepted at that moment. When the Marshal has submitted the
updated contract, the run waits for your Accept and then continues by itself.

A record you confirm or retire while an architecture revision waits for your Accept never strands
that Accept. When the change alters none of the revision's rules (a record you just confirmed, or a
context record that went away), Marshal carries the revision onto the current confirmed memory by
itself: the newly confirmed record is added as project context, and your Accept applies at once.
When the change alters a rule the revision requires (a required record was retired or its text
changed), the Accept is not applied; you read one line, "A memory record you confirmed changed the
project rules: review the updated architecture on the Web Board", and the updated revision is already
waiting for review. "Architecture accepted · continuing" appears only after an Accept applied;
while it is being applied the run reads "Applying your Accept".

An edit of a record that the accepted contract requires needs a **rebind**: the Marshal submits
the contract again naming the new record. The answer names both records.

The governed edition has no project contract, so these changes never make a contract out of date.

### Recall and briefing

- **Workers** recall durable and verified records, within project, scope, access, freshness and
  context budgets. Owner-confirmed decisions, requirements and preferences come first. They are
  never dropped to make room for optional recall: if the brief is too long they are reduced to an
  ID list that the worker reads with `memory_recall`. Worker context excludes raw session history,
  including the project knowledge in a worker's first prompt: imported session episodes stay with
  the Marshal. In the governed edition, too, confirmed decisions, requirements and preferences go
  to the binding section, past the ten-record cap of optional recall; other confirmed records are
  optional context there.
- **Conversations of your own** (`/claude`, `/codex`, `/agy`, `/opencode`) do not get the briefing described here in 1.1.0, nor Marshal's MCP tools. What you say there still reaches the memory review.
- **The Marshal chat** starts with a briefing. It opens with a **Project memory
  (confirmed by the owner)** section listing the confirmed decisions, requirements and preferences.
  Then come the other agents' recent sessions: for a conversation episode, its start and its end.
  `/memory inject` chooses how the briefing is delivered (`auto`, `system-prompt`, `prompt` or
  `off`). `project-doc` is retired: a launch with it delivers the briefing through the private
  channel instead and writes nothing into the project's documents. `/memory inject preview` shows the briefing, and `/memory peers` chooses which
  agents' work is shared.
- **Where the briefing travels.** Marshal passes it to Claude Code and to Codex as a command-line
  argument (`--append-system-prompt`, `-c developer_instructions=`), and the `prompt` channel
  passes it as a command-line argument for every provider. The Marshal chat's own instructions
  reach Claude Code and Codex the same way, including a provider-switch handoff's list of
  confirmed memory (category, title and ID). While such a session runs, its command line
  holds the Project memory section (up to 3 KiB of confirmed decisions, requirements and
  preferences) and the other agents' session excerpts (up to 8 KiB). Every process of your user
  can read a command line, and so can other local accounts: on macOS with `ps`, on Linux with `ps`
  or `/proc/<pid>/cmdline` unless `/proc` is mounted with `hidepid`. Memory restricted to one
  reader never enters the briefing. OpenCode and Antigravity read a briefing from a file Marshal
  writes with owner-only permissions (folder `0700`, file `0600`) under `.marshal/briefing/`, so
  it is not on their command line unless you choose the `prompt` channel. `/memory inject off`
  removes only this briefing from the command line: the Marshal chat's instructions,
  including a handoff's list of confirmed-memory titles, always travel on the command line for
  Claude Code and Codex. On a machine you share with other accounts, the only full protection is to
  keep secrets out of memory you confirm, titles included.
- **A key typed in the chat** is not kept verbatim. The shared channel
  (`.marshal/stream/events.jsonl`) and the chat tail a provider switch hands over replace every
  value a secret detector recognizes (API keys, cloud and chat tokens, database URLs with a
  password, private keys) with `[REDACTED secret]`; the rest of the message stays.
- **A provider switch** hands the new Marshal a goal handoff. It includes a **Confirmed project
  memory** list (category, title and ID) before the open decisions. When the goal leaves no room
  for that list, or some confirmed entries cannot be listed, one line still points to
  `memory_recall`, so confirmed memory is never dropped without a word.
- **MCP** `memory_recall` and `project_context` use the memory service. `project_context` searches
  with the current goal or project purpose and architecture when no query is given.
- **The project index is built on demand.** Opening Marshal does not index the project. The first
  `project_context`, `project_overview` or search query, an architecture draft or check, or the
  planner's context read for a goal starts the build. Until it finishes, a query answers at once
  that the project is still indexing, with its progress (for example `Indexing this project: 1,240
  of 5,800 files`); the Board shows the same line. Ask again once it is done.

Retrieval receipts store a query digest rather than the raw query text. An empty `query_text`
therefore does not mean the caller searched with an empty query.

### Limits

| Limit | Value |
|---|---|
| Memory title | 256 bytes, one line |
| Memory body | 16 KiB (16384 bytes) on every write surface |
| One MCP proposal frame (request or response) | 64 KiB |
| Contract inventory page | 32 records |
| Required project-context packet | 112 KiB |
| Records the contract can require | 256 |
| Status warning | at 80% of either the record or the byte budget |

Owner-confirmed memory shares the 112 KiB packet. About seven confirmed records with 16 KiB bodies
fill it. Confirm, edit, promote and `review-legacy` refuse to go past either cap: tombstone or
merge old entries first.

### Memory status

`marshal memory status` and the MCP `memory_status` tool report what the store holds. The report
gives the total and the counts by lifecycle, authority and category. It counts session history,
candidates, records awaiting your confirmation and confirmed records. It also gives the share of
the mandatory budget that confirmed memory uses:

```text
status=healthy records=N saved_candidates=N awaiting=N confirmed=N mandatory_estimate=N% schema=vN
```

In the terminal **Memory** view the header leaves out earlier provider sessions Marshal imported
and set aside itself: they are not records you rejected, and are named as "earlier sessions kept
as history". Each record says "saved by the Marshal" or "confirmed by you".

`saved_candidates` counts candidates saved in the store. In the default edition a live MCP memory
submission that still waits for its decision card on the Board is not counted yet; answer it on
that card. The mandatory share is an estimate from raw title and body bytes: dispatch measures the
encoded contract, which is larger, so a project near the cap can be refused before 100%.

From 80% the report carries a warning. At 100%, or when a read fails, it is not healthy and says
why.

### Earlier sessions (advanced)

Marshal opens in any folder and reads nothing from your earlier Claude or Codex sessions at
launch: no scan, no import, no count on the Board. The Home screen and the first run do not
mention them either. When you want that history, you ask for it:

- `/sessions` lists this project's conversations with title and time. Enter opens one, and the first row starts a new one. `/sessions pin <id>` keeps a conversation at the top and `/sessions rename <id> <name>` gives it a name; both are rows in the list too. With Codex and Claude Code (2.0.73 or newer), the open conversation can be copied (`/sessions copy`). Where the provider offers it, it can be taken back to an earlier message (`/sessions back`); files are not changed back.
- `/continue <claude|codex> <exact provider folder>` loads that project's earlier work into the
  Marshal's inbox as labelled, read-only data. In the governed edition you decide the read first,
  unless a read grant for the folder is already stored. In the default edition the runtime applies
  an ordinary read itself and records it; a credential location always comes to you.
- You can also ask the Marshal in chat to continue earlier work and name the provider folder. It
  does so only when you ask, and the read is decided the same way as for `/continue`.
- What a load suggests to remember arrives as memory candidates, handled as described under
  "Memory states" above.

The project preference `session-import off` (`/marshal settings session-import off`) stops the
Marshal's own requests to continue earlier work.

---

## CLI Memory Commands

You can also inspect and manage memory directly from your terminal:

```bash
# Check memory health, counts and the mandatory budget
marshal memory status

# List active memory (tombstoned records are omitted)
marshal memory list

# Filter by category or view; include session history or tombstoned records
marshal memory list --category=decision --view=awaiting
marshal memory list --view=all --include-sessions --include-tombstoned

# List pending unverified memory candidates
marshal memory candidates

# Manually record an explicit project convention
marshal memory remember "API Style" "All endpoints must return JSON with camelCase keys"

# Recall using exact terms from that record's title or body
marshal memory recall "endpoints return JSON"

# Show details of a specific memory record
marshal memory show MEM-12345

# Keep a candidate as durable owner memory (at your terminal; type the
# last six characters of the ID when asked). It is a confirm: the same
# checks, notice and audit event
marshal memory promote MEM-12345

# Confirm a durable agent record as owner memory (at your terminal)
marshal memory confirm MEM-12345

# Edit a record: saves a new owner-confirmed record that supersedes it
marshal memory edit MEM-12345 --body-file=notes/api-style.md

# Reject a candidate
marshal memory reject MEM-12345 --reason="duplicate"

# Tombstone (retire) an outdated or incorrect memory record (owner memory: at
# your terminal; type the last six characters of the ID when asked)
marshal memory tombstone MEM-12345 --reason="replaced by the new style guide"

# Review agent memory saved before owner confirm, by category
marshal memory review-legacy

# List all project memory records with lifecycle states and content digests
marshal memory audit
```
