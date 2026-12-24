# Configuration

Marshal provides project-level configuration files, in-session TUI settings, CLI flags, and environment variables.

> [!WARNING]
> **Host Execution Notice**: In the default edition, workers run under your account using each provider's own sandbox settings. The governed edition adds Marshal's OS confinement. A worker has its own copy of the code (a Git worktree), but it runs as you and can read and change other files on this computer. In default Auto, Marshal approves the imported plan and starts work. If the plan reduces guarantees, Marshal asks you to confirm first. Delivery requires your architecture acceptance and a passing final check. Use **Stop** on the Board (`Ctrl+X` or `Shift+X` twice in the terminal) to stop running work.

---

## In-Session Settings

You can inspect and update orchestration settings directly from the Board command line by typing `/`:

### Viewing Settings

```text
/marshal settings
```

Settings shows configured and effective values, units, scope, source, and when a change applies. The browser Settings page shows the same project rows, grouped by topic (work mode and control, providers and workers, review and checks, architecture, limits, advanced) with a plain name, one line of meaning and the raw key under each, and the latest 100 change records, which stay on the page under **Recent setting changes**. This page and `/marshal settings` are the one settings door; the browser-only **Theme** choice is a row under Advanced. Pick a value and the row shows "Changed" with its effect; the bar at the bottom counts the changes, **Review and apply** lists them, and **Apply** sends each one through the server's preview and confirmation. **Discard** drops them. A setting the edition locks is shown as locked, with its value and the reason, never as editable, here and in `/marshal settings`. The quiet rows are listed under **Advanced** (and under "Advanced" in `/marshal settings`): the stall window, provider limits, the global cap, the failover order and provider enablement (on by default). The three switches that weaken a check, `cross-review`, `design-review` and `architecture-conformance`, are marked **Owner only**: only you can change them, never the Marshal or a worker, and they stay at `required`, `on-demand` and `enforce` until you change them. A model and its effort are one choice: each provider's workers, and the Marshal's own model, have one row with a model field and an effort field, saved together or not at all (in the terminal, `/model <provider> <model> <effort>`; `default` restores the built-in choice and `none` the provider's own). Work mode, which changes only between goals, is locked while a goal is open. Every change to a project setting is recorded with who made it and the old and new value. A run that is already approved keeps the settings it was approved with. A key without a value shows usage and never writes.

Marshal has no budget: it sets no ceiling on tokens, money or time for a task, a plan or a goal. Work stops only for the providers' own 5-hour and weekly limits, the verification timeout, the automatic-retry bound and the pause causes described in these docs. A project saved by an older version that still holds budget values opens normally; the values are ignored.

User defaults use `/marshal settings <key> <value>` too:

- `update-check`, `web-auto-open`, `thermal-enabled`, `display-animation`: `on|off`. `web-auto-open` is `off` by default: the Board never opens a browser tab at start unless you turn it on.
- `thermal-trigger` and `thermal-release`: degrees Celsius; release must be below trigger.
- `thermal-window`: 1–60 seconds.
- `display-theme`: `default|light|monochrome|high-contrast|no-color` for the terminal. Use **Settings → Advanced → Theme** on the Web Board for the browser.
- `crash-reports`: `ask|always|never`. `ask` (the default) asks once at the next start after a crash; `always` sends each anonymous crash report without asking; `never` sends none and does not ask again. It is separate from the telemetry choice, and `MARSHAL_CLOUD_ENDPOINT=off` sends nothing whatever it says.
- `read-claude-limits`: `on|off`, `on` by default. `on` lets Marshal use your Claude sign-in to ask Anthropic how much of your 5-hour and weekly limits is left. This read does nothing else, and Marshal never shows or logs the token. `off` stops the read within a few seconds and drops the figures it gave: Marshal then shows the limits Claude Code itself reports on this computer, or shows them as unknown. Only you can change it, never the Marshal or a worker. If the saved preferences cannot be read, Marshal does not make this read. `MARSHAL_NO_USAGE_PROBES` stops it as well.
- `claude-chat-services`: `on|off`, `off` by default. With `off`, a Marshal chat with Claude Code has only Marshal's own tools and the servers in the project's `.mcp.json`. With `on`, it also loads the services connected to your claude.ai account and your personal tool servers, whose tools can use hundreds of thousands of tokens in one turn. It applies when the Marshal chat next starts. Only you can change it, never the Marshal or a worker. It changes nothing for your own `/claude` conversations, which load the tool servers you have set up (over the ACP adapter without the services of your claude.ai account), or for workers, reviewers and checkers, which never do.
- `claude-adapter` and `codex-adapter`: `on|off`, `on` by default. With `on`, your own Claude Code or Codex conversations run over the provider's ACP adapter, which Marshal downloads into its own folder; when the adapter cannot start, Marshal uses its own connection and says why. With `off`, they always use Marshal's own connection. See [ACP adapters](providers.md#acp-adapters). Only you can change it.
- `claude-adapter-updates` and `codex-adapter-updates`: `registry|tested`, `registry` by default. `registry` follows the ACP registry and installs a newer adapter beside the old one. `tested` stays on the version tested with this Marshal and does not look for newer ones. Only you can change it.

These four apply when a conversation next starts. In **Settings** each is chosen with one click, in the terminal and on the Web.

Except for `crash-reports`, `read-claude-limits`, `claude-chat-services` and the four adapter settings, these defaults apply at the next launch. The change history of all of them is saved with them. A flag given at launch or an environment variable wins over a saved default. A Marshal that already runs in the background does not take an environment variable that you set later in a terminal: opening it from that terminal names the variable, and it counts from the next start of the background Marshal. `MARSHAL_NO_UPDATE_CHECK`, `MARSHAL_WEB_OPEN=0`, and `MARSHAL_CLOUD_ENDPOINT=off` retain their opt-outs.

The [Console](console.md) saves its own choices for you, across projects: the status line arrangement (the Default arrangement at first), **Advanced** (off) and **Backdrop** (on). They have no `/marshal settings` command and apply as soon as they are saved.

Project file preferences are `notifications` (`on|off`), `session-import` (`on|off`; nothing is read at launch, see "Earlier sessions (advanced)" in Memory and MCP), and `memory-channel` (the same values as `/memory inject`). Session import never grants permission to read history. These files accept earlier one-line values and save value and audit history together. The fixed policy rows describe the current build and cannot be edited here.

### Changing Settings

```text
/marshal settings control strict
/marshal settings rework-limit 3
/marshal settings acceptance-mode user
```

`/marshal settings <key>` with no value shows the choices, units and when a change applies; it never writes. Each setting says when it applies in the **Applies** column of the tables below: most apply to the **next run**, and provider switches and failover order apply at the **next admission**. An approved run keeps the snapshot it was approved with.

In the default edition the Marshal can also change `acceptance-mode`, `control` and `rework-limit` when you ask it to, without a separate confirmation step. It cannot change the safety limits: `verification-timeout-seconds`, `fresh-session-retry-limit` and `infra-retry-limit`. The request is refused with "Only the owner can change safety limits.", and you change them yourself. In the governed edition the Marshal's proposal opens a popup and nothing changes until you press `A`. The audit and activity trail record every change.

**Auto is locked in 1.1.0 and comes back soon.** Choose **Manual** on the Board before your first goal, in the terminal or on the Web Board's Home; the Web Board shows the current mode in its header. Both show Auto with a lock and **Soon**, and `/marshal settings work-mode auto` is refused with the same sentence. A project that was in Auto [opens in Manual](upgrading.md#upgrading-to-110).

When it is open, Auto drives the pipeline and runs the checks required by the approved plan. Manual waits for your command at each stage and forces nothing. In the default edition the Manual chat is as free as the provider's own CLI: it does plain orders itself and starts a worker when you ask for one. See [Manual planning and delivery](how-it-works.md#manual-planning) for commands and edition policies.

Work mode stays locked while an active goal, current draft, unfinished approved run, or standalone worker can still make progress. A failed planning attempt releases its reservation. A draft whose plan has been replaced no longer holds the setting lock.

If an admitted standalone worker fails during MCP setup in the governed edition, Marshal records the failed run and releases its task lease and work-mode reservation. The audit event reports that MCP setup failed.

Use `/marshal draft discard stored` to abandon the current stored draft. Marshal keeps the draft and plan history and prevents approval of the discarded plan. A separate active goal still holds the lock until it ends. Use `/marshal draft discard` to remove draft files that have yet to be imported.

A new project (no saved settings and no goal or run history) asks for the work mode before the first goal. Until you choose, the header says "choose mode". In the terminal, Home shows `[m/M] Manual · ⊘ Auto · Soon`: press `m` or `M` for Manual. The key also works while the startup planner picker is open. The Web Board's Home shows a Manual button beside the locked Auto. Existing projects are not asked. In Manual mode each stage waits for its command (`/marshal plan`, `/marshal tasks`, `/marshal build <task>`, `/marshal review <task>`, `/marshal merge <task>`, `/marshal check`, `/marshal close`); `y` on Home, then `Enter` a moment later, runs the next one. A chat that is running when you change the mode restarts with the new mode's briefing.

### Who Decides a Setting

Marshal keeps one record of who may choose the value of each setting. The record changes nothing: every setting keeps the value it has. Marshal also keeps, on this computer only, how long checks took, how long workers were silent, how much memory they used and how long limits lasted. It changes no setting because of it.

| Who decides | Settings |
|---|---|
| You | `work-mode`, `acceptance-mode`, `control`, `cross-review`, `design-review`, `architecture-conformance`, `codex-enabled`, `claude-enabled`, `agy-enabled`, `opencode-enabled`, `infra-retry-limit`, `fresh-session-retry-limit`, `verification-timeout-seconds`, `worker-test-command`, `worker-allow-commands`, `worker-read-dirs`, `codex-home`, `thermal-enabled`, `web-auto-open`, `update-check`, `crash-reports`, `read-claude-limits`, `claude-chat-services`, `claude-adapter`, `claude-adapter-updates`, `codex-adapter`, `codex-adapter-updates`, `console-display`, `telemetry`, `notifications`, `session-import` |
| Marshal may, you override | `review-provider`, `final-provider`, `marshal-model`, `marshal-effort`, `claude-worker-model`, `claude-worker-effort`, `codex-worker-model`, `codex-worker-effort`, `agy-worker-model`, `agy-worker-effort`, `opencode-worker-model`, `opencode-worker-effort`, `global-cap`, `codex-limit`, `claude-limit`, `agy-limit`, `opencode-limit`, `failover-order`, `rework-limit`, `worker-stall-minutes`, `manual-build-minutes`, `role-turn-timeout`, `infra-failover-streak`, `infra-cooldown-seconds`, `thermal-trigger`, `thermal-release`, `thermal-window`, `display-theme`, `display-animation`, `memory-channel` |
| Nobody | `independent-verifier`, `design-conformance`, `scheduler`, `preset`, `worker-memory-writes` |

- **You**: the choice is yours. Marshal may suggest a value. It changes `acceptance-mode` or `control` only when you ask it to, as described above. `console-display` holds the Console's status line and its Advanced switch; you change it in the Console, not in Settings.
- **Marshal may, you override**: Marshal may choose the value when you have not set one. A value you set always wins.
- **Nobody**: fixed by the build and shown for information.

Only you can change your safety limits, checks, work mode, provider switches and worker commands, wherever the request comes from. A refused setting says why. Worker commands and the worker test command cannot be given a system package manager or a way of becoming root (`sudo`, `doas`, `su`, `pkexec`, `run0`). A command you saved earlier stays, but a build refuses a saved one that would become root. `worker-allow-commands`, `worker-read-dirs`, `worker-test-command` and `fresh-session-retry-limit` exist only in the default edition; the governed edition does not know them.

**What Marshal would choose.** Settings and `marshal doctor --verbose` can add one line to a setting: what Marshal would choose and why. Nothing is applied. They also say which values are pinned as yours, for example `pinned: you set this value`, and name a settings file that was changed outside Marshal. In the Web Console, with [Advanced](console.md#advanced) on, **Settings** has **Pin this value** for the settings that Marshal may choose (in the terminal, `/marshal settings <key> pin`; a model and its effort are pinned together; saving a setting at the value it already has also makes it yours), and marks a value that was changed outside Marshal; set it again to confirm it. There is no way yet to release a pinned value. Your own preferences, such as the theme or the temperature limits, cannot be pinned and show no pin.

In the governed edition, a setting that its table below shows as locked is fixed too.

### Settings Reference

The tables below are generated from the settings catalogue (`go run ./tools/feature-inventory/cmd/settingsdocs -write docs/configuration.md`, once for each edition) and are checked in CI. Defaults are the effective values a new project uses. Two editions are built from this repository: the **default** edition, and the **governed** edition (`-tags governed`).

#### Default edition

<!-- settings-table:default:begin -->

| Setting | Choices or units | Default | Applies | Notes |
|---|---|---|---|---|
| `work-mode` | manual | `manual` | between goals | Auto follows the pipeline. Manual waits for an owner command at each stage. Value auto is locked: Auto is locked in this version and comes back soon. In Manual you order each step of the same work. |
| `review-provider` | any, codex, claude, opencode, agy | `any` | next hand-in review | Provider for hand-in reviews. Any picks a strong model on an enabled, signed-in provider with room. |
| `final-provider` | any, codex, claude, opencode, agy | `any` | to the next final check, including a retry in this run | Final verifier family: any prefers a different implementing family; a pin still requires native identity, a fresh session and exact commit binding. |
| `acceptance-mode` | marshal, marshal-then-user, user | `marshal` | next run | Approved and running settings keep their snapshot. |
| `control` | free, strict | `free` | next run | Approved and running settings keep their snapshot. |
| `cross-review` | required, off | `required` | next run | Controls optional independent hand-in cross-review for upcoming runs. Omission is recorded per attempt; mandatory architecture verdicts remain required. |
| `design-review` | on-demand, required, off | `on-demand` | next run | Controls pre-approval independent design critique in a fresh session bound to the draft digest. |
| `architecture-conformance` | enforce, warn, off | `enforce` | next run | Auto records architecture findings at hand-in and merge. Enforce can block delivery, where its check uses the accepted architecture. Warn records findings and off skips the check when the plan allows it. Plans with a mandatory architecture obligation lock delivery conformance to enforce. Manual drift is advisory. |
| `rework-limit` | attempts | `2` | next run | Approved and running settings keep their snapshot. Zero allows no rework attempts. |
| `worker-stall-minutes` | minutes | `15` | next run | Approved and running settings keep their snapshot. Zero or off disables the stall watchdog while keeping observation signals; blank restores 15 minutes. |
| `manual-build-minutes` | minutes | `60` | next build | Time one Manual build may take before its worker is stopped (1 to 1440 minutes). The unfinished work stays in the task's worktree and the next build continues from it. Reviews, merges and checks keep their own limit (MARSHAL_ROLE_TURN_TIMEOUT). |
| `codex-enabled` | on, off | `on` | next admission | Controls worker and hand-in review eligibility for this provider. Changes apply when new work starts. |
| `claude-enabled` | on, off | `on` | next admission | Controls worker and hand-in review eligibility for this provider. Changes apply when new work starts. |
| `agy-enabled` | on, off | `on` | next admission | Controls worker and hand-in review eligibility for this provider. Changes apply when new work starts. |
| `opencode-enabled` | on, off | `on` | next admission | Controls worker and hand-in review eligibility for this provider. Changes apply when new work starts. |
| `marshal-model` | text | `provider default` | next Marshal chat start | The model the Marshal chat (the planner) is started with, for the provider that is the Marshal; not the workers' model. Set it on the Board (/marshal settings marshal-model <value>, or m), where it is checked against what that provider offers; default returns to the provider's own. A running chat keeps what it started with. |
| `marshal-effort` | text | `provider default` | next Marshal chat start | The effort the Marshal chat (the planner) is started with, for the provider that is the Marshal; not the workers' effort. Set it on the Board (/marshal settings marshal-effort <value>, or m), where it is checked against what that provider offers; default returns to the provider's own. A running chat keeps what it started with. |
| `codex-limit` | workers | `4` | next run | Approved and running settings keep their snapshot. |
| `claude-limit` | workers | `2` | next run | Approved and running settings keep their snapshot. |
| `agy-limit` | workers | `4` | next run | Approved and running settings keep their snapshot. |
| `opencode-limit` | workers | `4` | next run | Approved and running settings keep their snapshot. |
| `global-cap` | workers | `12` | next run | Approved and running settings keep their snapshot. |
| `failover-order` | string | `codex,claude,agy,opencode` | next admission | Controls provider failover order for new dispatches, reassignments and quota failovers. |
| `worker-test-command` | text | `none` | next Manual build | Test command prefix for Manual workers, followed by the package and test regex. Quote executable paths containing spaces. Omit the value or enter two double quotes to clear it. |
| `worker-allow-commands` | text | `none` | next build | Comma-separated command prefixes for Claude and agy workers in Auto and Manual. Leave blank to clear. |
| `worker-read-dirs` | text | `none` | next build | Comma-separated read-only folders for Claude and agy workers in Auto and Manual. Use absolute paths or ~/ paths. Leave blank to clear. |
| `infra-retry-limit` | attempts | `6` | next run | Approved and running settings keep their snapshot. Zero makes infrastructure retries unlimited; blank restores 6. |
| `infra-failover-streak` | failures | `2` | next run | Approved and running settings keep their snapshot. Zero disables failure-streak cooldown; blank restores 2. |
| `infra-cooldown-seconds` | seconds | `600` | next run | Approved and running settings keep their snapshot. Zero disables provider cooldown after failure streaks; blank restores 600 seconds. |
| `verification-timeout-seconds` | seconds | `1800` | next verification | Zero disables the timeout; blank restores 30 minutes. |
| `fresh-session-retry-limit` | retries | `2` | next retry | Caps automatic retries per task, and the times the Marshal itself recovers a task from an out-of-limit pause (it moves the task to a provider with limit left, or waits until one has limit left). Zero requires your choice for every fresh retry and every limit pause; blank restores two. |
| `claude-worker-model` | string | `sonnet-5.5` | next worker choice | Default model for a native claude worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `claude-worker-effort` | string | `medium` | next worker choice | Default effort for a native claude worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `codex-worker-model` | string | `gpt-6.2-sol` | next worker choice | Default model for a native codex worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `codex-worker-effort` | string | `medium` | next worker choice | Default effort for a native codex worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `agy-worker-model` | string | `gemini-4-neon` | next worker choice | Default model for a native agy worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `agy-worker-effort` | string | `high` | next worker choice | Default effort for a native agy worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `opencode-worker-model` | string | `none` | next worker choice | Default model for a native opencode worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `opencode-worker-effort` | string | `none` | next worker choice | Default effort for a native opencode worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `codex-home` | start, listed home label | `start` | next Codex launch | The Codex home (account) MARSHAL uses for the Codex limit, Codex workers and the Codex planner, by the label the Team view lists (for example ~/.codex-2). start is the CODEX_HOME MARSHAL was started with, else ~/.codex. A CODEX_HOME given at start wins over a saved choice for that run. Workers and chats already running keep their home. When the home in use has no limit left and another listed home has, MARSHAL asks you whether to switch or wait for the reset. It never switches by itself. |

<!-- settings-table:default:end -->

#### Governed edition

<!-- settings-table:governed:begin -->

| Setting | Choices or units | Default | Applies | Notes |
|---|---|---|---|---|
| `work-mode` | manual | `manual` | between goals | Auto follows the pipeline. Manual waits for an owner command at each stage. Value auto is locked: Auto is locked in this version and comes back soon. In Manual you order each step of the same work. |
| `review-provider` | any, codex, claude, opencode, agy | `any` | next hand-in review | Provider for hand-in reviews. Any picks a strong model on an enabled, signed-in provider with room. |
| `final-provider` | any, codex, claude, opencode, agy | `any` | to the next final check, including a retry in this run | Final verifier family: any prefers a different implementing family; a pin still requires native identity, a fresh session and exact commit binding. |
| `acceptance-mode` | marshal, marshal-then-user, user | `marshal-then-user` | next run | Approved and running settings keep their snapshot. |
| `control` | free, strict | `free` | next run | Approved and running settings keep their snapshot. |
| `cross-review` | required, off | `required` | this build | Locked: review policy is locked in this edition. Approved and running settings keep their snapshot. |
| `design-review` | on-demand, required | `on-demand` | next run | Controls pre-approval independent design critique in a fresh session bound to the draft digest. Disabling design review (off) is locked in this edition. Value off is locked: weakening review policy is locked in this edition. |
| `architecture-conformance` | enforce, warn, off | `enforce` | this build | Locked: review policy is locked in this edition. Approved and running settings keep their snapshot. |
| `rework-limit` | attempts | `2` | next run | Approved and running settings keep their snapshot. Zero allows no rework attempts. |
| `worker-stall-minutes` | minutes | `none` | this build | Locked: not used in this edition. Approved and running settings keep their snapshot. |
| `manual-build-minutes` | minutes | `60` | next build | Time one Manual build may take before its worker is stopped (1 to 1440 minutes). The unfinished work stays in the task's worktree for you to look at; the next build starts afresh in a new worktree. Reviews, merges and checks keep their own limit (MARSHAL_ROLE_TURN_TIMEOUT). |
| `codex-enabled` | on, off | `on` | next admission | Controls worker and hand-in review eligibility for this provider. Changes apply when new work starts. |
| `claude-enabled` | on, off | `on` | next admission | Controls worker and hand-in review eligibility for this provider. Changes apply when new work starts. |
| `agy-enabled` | on, off | `on` | next admission | Controls worker and hand-in review eligibility for this provider. Changes apply when new work starts. |
| `opencode-enabled` | on, off | `on` | next hand-in review | Allow OpenCode hand-in reviews in this edition. |
| `marshal-model` | text | `provider default` | next Marshal chat start | The model the Marshal chat (the planner) is started with, for the provider that is the Marshal; not the workers' model. Set it on the Board (/marshal settings marshal-model <value>, or m), where it is checked against what that provider offers; default returns to the provider's own. A running chat keeps what it started with. |
| `marshal-effort` | text | `provider default` | next Marshal chat start | The effort the Marshal chat (the planner) is started with, for the provider that is the Marshal; not the workers' effort. Set it on the Board (/marshal settings marshal-effort <value>, or m), where it is checked against what that provider offers; default returns to the provider's own. A running chat keeps what it started with. |
| `codex-limit` | workers | `4` | this build | Locked: not configurable in this edition. Fixed worker limit. |
| `claude-limit` | workers | `2` | this build | Locked: not configurable in this edition. Fixed worker limit. |
| `agy-limit` | workers | `4` | this build | Locked: not configurable in this edition. Fixed worker limit. |
| `opencode-limit` | workers | `4` | this build | Locked: not configurable in this edition. Fixed worker limit. |
| `global-cap` | workers | `12` | this build | Locked: not configurable in this edition. Fixed worker limit. |
| `failover-order` | policy | `not available` | this build | Locked: not configurable in this edition. Automatic provider failover is not available in this edition. |
| `infra-retry-limit` | attempts | `0` | this build | Locked: not available in this edition. Infrastructure retry is not available in this edition. |
| `infra-failover-streak` | policy | `not available` | this build | Locked: not available in this edition. Automatic provider failover is not available in this edition. |
| `infra-cooldown-seconds` | policy | `not available` | this build | Locked: not available in this edition. Automatic provider failover is not available in this edition. |
| `verification-timeout-seconds` | seconds | `900` | this build | Locked: fixed at 15 minutes in this edition. Repository verification stays fixed at 15 minutes (900 seconds) in this edition. |
| `claude-worker-model` | string | `sonnet-5.5` | next worker choice | Default model for a native claude worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `claude-worker-effort` | string | `medium` | next worker choice | Default effort for a native claude worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `codex-worker-model` | string | `gpt-6.2-sol` | next worker choice | Default model for a native codex worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `codex-worker-effort` | string | `medium` | next worker choice | Default effort for a native codex worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `agy-worker-model` | string | `gemini-4-neon` | next worker choice | Default model for a native agy worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `agy-worker-effort` | string | `high` | next worker choice | Default effort for a native agy worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `opencode-worker-model` | string | `none` | next worker choice | Default model for a native opencode worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `opencode-worker-effort` | string | `none` | next worker choice | Default effort for a native opencode worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value. |
| `codex-home` | start, listed home label | `start` | next Codex launch | The Codex home (account) MARSHAL uses for the Codex limit, Codex workers and the Codex planner, by the label the Team view lists (for example ~/.codex-2). start is the CODEX_HOME MARSHAL was started with, else ~/.codex. A CODEX_HOME given at start wins over a saved choice for that run. Workers and chats already running keep their home. In the governed edition, only the owner can switch Codex accounts. |

<!-- settings-table:governed:end -->

Notes that apply to both tables:

- The Marshal chat's rights are a fixed rule, not a setting: in Auto the chat is read-only and changes no project files; in the governed edition its questions before it uses a tool come to you as cards, and it does what you allow, a change to a project file too; in the default edition's Manual work mode it starts like the provider's own CLI.
- The independent final model check is not a setting. The review policy always reads it as required.
- Older projects may still hold stored `execution-rights`, `ultra-concurrency` and `final-model` values. They are ignored when settings load: they change nothing and never stop a project from opening or running.
- `acceptance-mode` defaults to `marshal` in the default edition and to `marshal-then-user` in the governed edition.
- A value locked by the edition is shown in its row and refused with the reason.

### Concurrency

Marshal runs eligible independent tasks in parallel by default. Worker caps
apply automatically, including to upgraded projects. In the default edition,
set `global-cap` to `1` to run one worker at a time. The default caps are 12 workers total, with up to 4 Codex, 2 Claude, 4 Antigravity, and 4 OpenCode workers. Dependencies and overlapping file scopes can make tasks wait. Older approved plans keep their recorded execution order.

- **Default edition**. Use Settings on the Web Board or the terminal Board commands below to set `global-cap`, `claude-limit`, `codex-limit`, `agy-limit`, and `opencode-limit`. The alias `antigravity-limit` also sets `agy-limit`.
- **Governed edition**. Worker caps are fixed. Governed tasks in an approved plan share an execution base and each merges before the next starts.

```text
/marshal settings claude-limit 4
/marshal settings global-cap 8
/marshal settings failover-order codex,claude,agy,opencode
```

`0` returns a limit to its default. `failover-order` takes provider names separated by commas, spaces or `->`. To keep work away from a provider, switch it off with its `<provider>-enabled` setting. The Web Board shows the limits in **DEFAULTS · this project** and in the Lanes title (`limit claude 4 · agy 4 · total 12`).

To run up to three workers on one OpenCode model in the default edition, sign in to OpenCode and run `/harness verify opencode opencode-go/kimi-k3.1-pro`. Set `/marshal settings opencode-limit 3` and keep `global-cap` at three or higher. Ask the Marshal to assign three independent tasks to OpenCode and check that all three routes show the intended model before approving. Give each task exact, non-overlapping file paths. One registration or runtime-provisioned worker identity can serve all three tasks. Each invocation has its own worktree and session. OpenCode 1.x and 2.x host workers keep their sessions in the configured OpenCode database, where OpenCode can inspect or resume them. OpenCode 2.x also uses that database for saved sign-ins and credential refresh. Each host worker has its own runtime state and PTY socket directory, which Marshal removes when the worker exits.

The provider limit is shared by every model on that provider, so three lanes on the same model use three slots. The same rule applies to Codex, Claude and, where available, Antigravity. The approved plan's settings, dependency and scope checks, provider cooldowns and usage limits still govern when a task can start.

Both editions retry confirmed worker interruptions in a fresh session, once per
interrupted attempt. This uses the existing automatic fresh-session limit. When
the limit or another pause prevents recovery, the Board leaves the decision with
you. See [Interrupted work retries once](board-and-keys.md#interrupted-work-retries-once).

OpenCode can exit with status zero after reporting a failure in its JSON stream. Marshal recognizes structured quota errors and uses the provider’s reset time, including OpenCode 1.x retry headers, for cooldown or a quota pause according to the execution route and edition. Authentication failures and other stream errors do not trigger quota cooldown. When a native worker leaves a partial result after a non-quota, non-authentication stream failure, Marshal retains the hand-in and returns the task for an automatic retry from that commit. The run continues collecting workers and refilling available slots. For a failed worker, the failure details show the provider's own error message, with secrets removed, when there is one. Otherwise, the summary reports any recognized sign-in, provider limit, or lost Marshal tools connection and indicates other stderr errors without quoting provider output.

### Units

`rework-limit` counts attempts, and the thermal preferences above are degrees Celsius and seconds. In the default edition the worker stall window is `worker-stall-minutes` (default 15; `off` or `0` disables the watchdog); the governed edition does not use it.

### Other Controls

- Attention notifications are the `notifications` project preference above: set it in Web Settings or with `/marshal settings notifications on|off`. The old `/notify on|off|status` still works as an alias that writes the same setting, but it is no longer listed in help. The setting also covers the notices that some terminals raise themselves. Inside tmux, screen or Zellij Marshal uses the desktop notice.
- `/memory inject [channel]` sets how the Marshal chat receives the other agents' work; see [Memory and MCP](memory-and-mcp.md).
- `marshal telemetry status|enable|disable` controls anonymous usage counts; `MARSHAL_CLOUD_ENDPOINT=off` disables cloud communication entirely.
- Project setting changes made from the Web Settings page or the command line record the actor, old and new values and revision in the settings change history.

---

## Project Files

When Marshal sets up a project (on first open, or with `marshal init`), it creates standard configuration files in your repository root:

| File | Location | Purpose |
|---|---|---|
| `CAPABILITIES.yaml` | Project root | Project capability declarations and default permissions. |
| `PACK-VERSION.yaml` | Project root | Version specification of the project pack. |
| `RUNTIME-VERSION.yaml` | Project root | Minimal runtime version requirements for the repository. |
| `.marshal/` | Project root (ignored) | Project runtime directory containing `state.db` (SQLite store), task logs, and session data. |

> [!NOTE]
> Project setup excludes `.marshal/` from Git tracking by appending it to `.git/info/exclude`, leaving your `.gitignore` untouched.

Marshal always works with its own copies of the three `.yaml` files. If you edit one in your project, Marshal leaves your file as it is, does not use it, and warns you which file was changed.

---

## Command-Line Flags

Marshal CLI commands accept global flags:

| Flag | Description |
|---|---|
| `--json` | Output command results as structured JSON (suitable for scripting and automation). Can be placed before or after subcommands. |
| `-h`, `--help` | Display command usage and flag descriptions without executing side effects. |

`marshal tui` also takes `--theme THEME`, `--no-color` and `--no-animation`; they override the saved display defaults for that launch.

Example:

```bash
marshal --json status
marshal --json memory list
```

---

## Environment Variables

| Variable | Description |
|---|---|
| `MARSHAL_ACCEPT_SETUP=1` | Accept the first-launch setup (commit Marshal's three project files) without the question, for launches with no terminal. `marshal init` does the same explicitly. |
| `MARSHAL_NO_UPDATE_CHECK=1` | Suppress automatic online checks for new versions of Marshal and of the [ACP adapters](providers.md#acp-adapters). Set when you start `marshal`, it also reaches the Marshal in the background. A Marshal that already runs keeps the setting it started with. |
| `MARSHAL_ADAPTER_REGISTRY` | The address of the ACP registry file, for a mirror of your own. |
| `MARSHAL_PROVIDER_PATH_ONLY=1` | Restrict agent CLI discovery strictly to directories listed in `$PATH`. |
| `MARSHAL_CLOUD_ENDPOINT` | Specify the community cloud endpoint (default: `https://marshal.blackhat.uz`), or set to `off` to disable telemetry and cloud communication entirely. Set when you start `marshal`, it also reaches the Marshal in the background; a Marshal that already runs keeps the setting it started with. Installing with it saves telemetry as off. See [Telemetry](telemetry.md#how-to-opt-out). |
| `MARSHAL_INSTALL_DIR` | Target installation folder when running `install.sh` (default: `$HOME/.local/bin`). |
| `MARSHAL_VERSION` | Specific release tag to install with `install.sh`. |
| `MARSHAL_NO_MODIFY_PATH` | `1` stops `install.sh` from adding the install folder to a shell startup file. |
| `MARSHAL_INSTALL_DEPS` | Accepted for compatibility. The installer always leaves dependencies to you. |
| `MARSHAL_INSTALL_YES` | Accepted for compatibility. The installer always leaves dependencies to you. |
| `MARSHAL_WEB_OPEN` | `1` opens the Web Board in your browser when the Board starts; `0` keeps it closed whatever `web-auto-open` says. `0` also keeps the architecture view, `marshal architecture serve` and `marshal board --open` from opening a window or tab. Use `/marshal web copy` to copy the private link. Unset (the default) follows `web-auto-open`, which is `off`: the Web Board still starts, and `w` or `/marshal web` opens it. |
| `MARSHAL_NO_USAGE_PROBES` | Any non-empty value stops Marshal from probing provider usage (the `agy` listing and `/usage` report, and the Codex app-server read the Web Board's Team page asks for); admission usage is then unknown, and unknown usage never bypasses quota. Codex limits are otherwise read from Codex's session log every 30 seconds; opening the Team page or pressing **Refresh limits** also asks `codex app-server`, at most once every 5 minutes per Codex home, for every signed-in home (`~/.codex` and `~/.codex-*`, one per account; an extra home whose sign-in names no user is never asked), shared by every Marshal process. |
| `MARSHAL_REDUCED_MOTION` | Any value other than empty or `0` turns Board animation in the terminal off. The Web Board follows your system's Reduce motion setting instead. |
| `MARSHAL_OPENCODE_MODEL` | The model Marshal uses for OpenCode, including its harness verification and OpenCode sessions opened from the Board, when no model was chosen with `/model select opencode`. It reaches the Board started by `marshal`. |
| `MARSHAL_ISOLATE_BY_HOME=1` | For tests only. A Marshal started with its own `HOME` then shares no fixed path with the Marshal you use: the few short paths that are the same for every `HOME` (`/tmp/marshal-operator-<uid>`, `/var/tmp/mx` and other temporary folders) move into one private folder, `/tmp/marshal-h<code>`, whose name comes from that `HOME`. You can delete the folder when no Marshal with that `HOME` runs. Set `TMPDIR` as well, to an existing folder, to keep the other temporary files apart. With your account's own home folder it changes nothing. A Marshal started this way does not find one that runs in the same project with another `HOME`, so [changing provider homes](providers.md#changing-provider-homes-while-marshal-is-running) does not work with it. |
| `MARSHAL_CODEX_TRUST_PROFILE` | Default edition: `off` stops Marshal from adding its trust profile to Codex launches. |
| `BOARD_TRUECOLOR` | `1` draws the Board in 24-bit colour, as `COLORTERM=truecolor` or `24bit` does, for a terminal that takes 24-bit colour but does not set `COLORTERM`. |

### Hand-in review provider

In Web Board **Settings → Review and checks → Review provider**, choose
`any`, `codex`, `claude`, `opencode`, or `agy`. In the terminal, use
`/marshal settings review-provider <any|codex|claude|opencode|agy>`.
The default, `any`, chooses a strong model on an enabled, signed-in provider with room. A pinned
provider is required for both review turns when cross-review is enabled, with
a fresh session for each turn. If that provider is unavailable, the review
needs it to recover or an owner setting change. Provider switches apply to
new turns in an open run.

Marshal requires a strong model whenever it automatically chooses a primary
reviewer, independent reviewer, final checker, builder, planner or architecture
model. Free, Flash, Mini, Lite, Nano and similar tiers are available for advice.
If Marshal finds no eligible model, it waits for the owner. Both Boards show
the role and rejection reasons, which also appear in `task_get` when the wait
belongs to a task or its run. An explicit owner choice of a specific model is
kept with a warning if the model is weak. A provider pin by itself still
requires an eligible model.

You can request reviews of several Manual tasks on the same run. Marshal
starts them up to the run's effective concurrency limit and queues the rest.
The Boards count running and queued requests in **reviewing**. The review
deadline starts when the request gets a slot.

Both Boards show a recorded verdict or the reason the request stopped, such
as a provider limit, setup failure or a superseded hand-in. A reported limit
reset time appears when known. The `task_get` report includes the saved
review notice and recent requests. For a current hand-in, you can switch to
an enabled provider with room and request the review again, or choose
**Merge on your own checks** when the task permits it. A superseded request
belongs to the earlier hand-in. Each action on the current hand-in requires
your order.

### Final-check provider

`final-provider` defaults to `any`: Marshal picks a provider that is switched
on, installed, can reach its tools and has room in its limit, and prefers one
that did not build the work. To choose the provider yourself for the next run,
use `/marshal settings final-provider <codex|claude|opencode|agy>`.
Whichever provider checks, the check needs a fresh session, separate from the
workers and reviewers, and a record, taken from the provider's own session records, of which model
checked which commit. If no provider can do the check, the run pauses and says
why. In both editions a run counts as verified only after the final check has
passed. In Manual (default edition) you can deliver a run without it; such a
run is never called verified.

### Chat transport

Marshal draws the Marshal chat itself, on the left of the Board, whichever
provider is the Marshal. It shows the messages and replies and reads the
provider's answers as data. Claude Code's permission questions come to the
Board under **From you**. If the installed provider is too old for this, or the
chat cannot start, Marshal says why and starts nothing in its place.

Each message you send is saved, with an ID, before it is sent, and each reply
is matched to the message it answers. The same message is never delivered
twice, also not after a restart. Messages you write while the Marshal is
answering wait and go in order when the answer ends. A refused message comes
back into the input. A message that was interrupted is kept and
not sent again by itself, because the provider may already have received it.
`/view chat pending` shows its ID and text. Check the
provider's own history, then use `/view chat resolve <message-ID>` to mark it
as dealt with without sending it again. `/view chat new` starts a new
conversation. More is under [Marshal chat](board-and-keys.md#marshal-chat).

A background Marshal that a terminal started ends by itself about five minutes
after its work is done, nothing waits for your answer, and every window and
browser tab of the project is closed; one you start with `marshal serve` runs
until you stop it. A plan that you neither approved nor dropped and a message
that still waits in a conversation count as work to do, so they keep it running
too. All terminals of a project use the same one. From 1.1.0 on, an
older Marshal does not join a newer one: it names both versions and leaves the
running one alone. 1.0.8 and earlier do not notice a newer one. If the running one does not answer,
Marshal says so, leaves it running and starts no second one.

Every Board only shows and steers the background Marshal, which runs the
project. Closing a Board leaves the background Marshal and the Web Board
running. Board buttons and Board links need a local secret, which
Marshal creates by itself in a private file in your home folder
(`~/.marshal-operator/credential`); you do nothing. Marshal never passes that
secret to a provider, in either edition. It refuses agents' requests that name the folder. The default edition does not contain a hostile agent; the governed edition does close the folder to workers. The governed edition also tests, when
the host starts, that workers cannot reach its control sockets, and accepts
the secret only after that test has passed. If the test fails or cannot run,
you can still watch the run, and the host says why buttons are off.
The Board's **Approve delivery** button first shows the exact run it will
deliver and then asks you to confirm. Before it moves your project's branch,
the host checks again that the final check and the delivery belong to that
run. A terminal you attach later sees the same host and the same run.

## Provider sandboxes and governed confinement

The default edition launches providers with their own sandbox and permission
settings. The Codex planner uses Codex's workspace-write sandbox with the
plan output directory as its working directory and the proposal directory as
its only additional writable root. It can read project source and write the
plan pack, draft JSON, ready marker, and file proposals under `.marshal`.
Codex workers use workspace-write rooted at the task worktree. Claude workers
that build a run's tasks use Claude Code's `acceptEdits` permission mode.
In Manual work mode the Marshal chat gets none of these: Codex runs with the
`approval_policy` and `sandbox_mode` of your own Codex configuration, as when
you start `codex` yourself. MARSHAL's private state under `.marshal` is then
protected for Codex only by the Marshal's protocol, not by a sandbox rule: a
Codex permission profile that could deny those paths would replace your own
sandbox settings. Claude keeps deny rules for reading and editing those files
and for `sqlite3`, `tmux`, `sudo`, `doas`, `sudoedit`, `su`, `pkexec` and `run0` commands, but with its shell back they are the
only layer: a command that reaches them another way (another program opening
the database, a full path to `tmux`, `curl` to the local review page) is held
back only by the protocol and by your own Claude permission settings.
Antigravity and OpenCode use their provider-specific permission settings.
Marshal Doctor does not require bubblewrap or Seatbelt in the default edition.

The governed edition adds Marshal's OS confinement. Its workers run on Linux
only: on a Mac this edition can at most plan and review (not tried on a Mac), and
builds nothing. On Linux, Codex and OpenCode cannot complete work inside
Marshal's boundary yet. On Linux amd64 and arm64,
its launch boundary uses a private PID namespace and the host network, with
private tmpfs mounts over the operator directory and known tmux socket
directories. A seccomp supervisor excludes every other host Unix socket pathname;
only exact host-registered worker API and MCP relay endpoints are exceptions.
The supervisor pins those endpoint inodes, copies connection addresses, duplicates
the worker's socket descriptor and performs the connection itself. It never
approves an address in worker memory and then resumes that connection syscall.
Replacing a granted pathname or racing an address cannot redirect it to another
owner socket. The governed sandbox establishes its namespaces before installing
the same destination restrictions; its trusted bootstrap never runs worker code
before the filter is active. Abstract host sockets are refused by the same
supervisor. Mount changes, namespace entry, descriptor theft and io_uring are
refused, including the observer's descriptor handoff exception after bootstrap.
sendto, sendmsg and sendmmsg run in the supervisor from copied bytes: sends to the
connected peer without ancillary data, and requests to the kernel over netlink, are
performed; any other destination or descriptor passing is refused. Ordinary reads
and writes on established sockets remain available. Programs requiring the refused
interfaces can fail under this boundary; there is no unrestricted fallback.

The runtime proof tests live host abstract and pathname sockets, including the
operator directory, every hidden tmux directory, an unrelated directory and
neighbors of registered worker API/MCP sockets. Host connections before and after
each negative probe rule out a dead listener; registered endpoints also require
successful worker connections. Failure to establish namespaces, seccomp
notifications, process inspection or descriptor duplication refuses launch or
leaves the proof unproven. On macOS, the existing sandbox profile and runtime
proof continue to deny outbound Unix sockets except protected, exact registered
worker API and MCP relay paths. Socket and directory descriptors supplied before
launch are refused on both platforms. Trusted launchers remain responsible for
protocol descriptors attached afterward. Revoking a worker endpoint affects new
launches; it does not recall existing connections.
On macOS, the governed edition uses Marshal's Seatbelt profile for Codex
launches with read-only or workspace-write settings. Codex uses
`danger-full-access` inside that boundary to avoid a second Seatbelt application,
which can fail at startup with `sandbox_apply: Operation not permitted`.
The enclosing profile still protects
operator credentials and sockets. The planner has read-only project access,
with write access to its private per-launch temporary directory and these
outputs under the edition's state directory:

- `marshal/plan/REQUIREMENTS.md`, `marshal/plan/00_INDEX.md`, and `marshal/plan/tasks/<id>.md`
- `marshal/plan-draft.json` and `marshal/plan-draft.json.ready`
- `proposals/<request-id>.json` for the file proposal channel, published from the private temporary directory

Direct access to private state is denied. Codex checks have read-only project
access. Workspace-write launches can edit the effective Codex working directory
and explicit `--add-dir` roots. The profile protects `.git`, `.codex`, `.agents`,
and `.aws` in those roots. Marshal removes the private temporary directory when
the launch fails or the process exits.

Confined Codex launches can write their runtime session, thread locks, log and
state paths under the provider home. The profile also grants writes to
`auth.json` and its atomic replacement file. Configuration and other credential
files stay read-only. Codex 0.171 requires a writable `auth.json.lock` to commit
file-backed credentials, so automatic refresh can still fail under this profile.

The outer profile permits Codex's IP connection to its model provider.
Tool commands started by Codex share that IP access. The governed macOS
profile does not enforce Codex's per-tool network restriction. The planner's
scoped MCP service handles proposal submissions through its launch-specific
Unix relay. Codex launches outside Marshal's macOS boundary retain their
provider sandbox settings.

Trusted terminal presentation relays and the egress bootstrap stay outside the
worker boundary; they run fixed host code, never provider commands. They do not
add terminal or egress sockets to the worker allowlist.
Marshal never grants automatic reads of `~/.ssh`, `~/.aws`, `~/.gnupg`, `~/.config/gcloud`, `~/.azure`, `~/.kube`, `~/.docker/config.json`, `~/.netrc`, `~/.git-credentials`, `~/Library/Keychains`, or Codex, Claude and Gemini provider-home auth and credentials JSON.
These boundaries apply to worker launches made through the service, not other
programs the account starts independently; they do not isolate a compromised host
or protect against the account owner or administrator.
`marshal` runs the project in one background Marshal, and every Board is a
window on it.

A major amendment is stored by the background Marshal as a pending preview. It survives a closed terminal and a host restart. `/marshal amend approve`
applies that exact proposal and leaves the revised plan awaiting ordinary plan
approval; `/marshal amend deny` discards it and preserves the active plan.
Execution stays blocked while a proposal awaits a decision. If the run changes
before acceptance, deny the stale proposal before requesting a fresh amendment.
