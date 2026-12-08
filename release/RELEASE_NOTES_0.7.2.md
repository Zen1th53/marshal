# v0.7.2

## Run progress and recovery

- Default Auto drafts the architecture revision it needs for delivery and
  tells you when it is ready to review. Accept it in the Web Board and Auto
  continues on its own. Delivery still requires a passing final check.
- Manual keeps worker tasks for the same goal in one run, so follow-up tasks
  and earlier hand-ins stay together.
- If Marshal is killed, run `marshal` again in the project to recover the
  session. Recovery keeps interrupted builds’ uncommitted work in their
  checkouts, shows the paths on the Board, and pins committed tips. The interrupted task is queued to build again. In
  Manual, confirm the next build when the Board offers it.
- Auto frees a worker slot at hand-in, so an eligible queued task can start
  while the previous hand-in is being reviewed. Worker caps still apply.

## Auto keeps going

- Tasks that edit the same file no longer block each other. Marshal holds the
  second task until the first has merged, then builds it on top.
- When a reviewer or the final checker cannot run (out of credits, over its
  limit, or refused by its CLI), Marshal moves the check to another provider
  and records the move in Activity. If no provider is left, the run pauses
  and the Board lists what you can do.
- Accepting an architecture revision while the final check runs no longer
  pauses the run.
- After a crash, an Auto run continues by itself when you start Marshal
  again. Manual still waits for you.
- `/marshal close` closes a paused run without delivering. The work stays on
  the run's integration branch and the reply names it.
- Questions on the Board are cleared once they are answered or the run has
  moved on.

## Terminal

- While the Board asks for a work mode, press `a` or `A` for Auto and `m` or
  `M` for Manual. The keys also work while the startup planner picker is open.
- The Board shows why a plan was refused and which workers are ready to use.
  In Manual, you can return a hand-in with a reason from the action palette
  or with `/marshal return <task> <reason>`. The task stays visible and the
  reason carries into rework.
- After a goal finishes, `/marshal architecture` opens the accepted map.
  If you move the whole project and the old location is gone, run `marshal`
  in the new folder to reopen the project with its existing tasks and history.

## Web Board

- Home and Work show what the planner is doing, when it needs an answer in
  the terminal, which workers are active, and why tasks are waiting. Task
  rows can show that work was sent back and is now building again.
- Actions show their outcome, including refusals. If a used Board link is
  refused and actions pause, press `w` in the terminal and open the fresh
  link to restore access.

## Provider limits

Claude and OpenCode Go are checked periodically and after their workers finish.
Codex refreshes eligible homes automatically and on request. The Boards show
when figures were read and explain when they are stale or unavailable.

- **Claude Code.** For Claude subscription limits, Marshal uses
  `CLAUDE_CODE_OAUTH_TOKEN` if set. Otherwise, on macOS it tries the
  `Claude Code-credentials` Keychain entry (with a directory-specific suffix
  when configured), then falls back to `.credentials.json`. On Linux it
  reads `.credentials.json` directly. The credential directory is `~/.claude`
  by default, overridden by `CLAUDE_SECURESTORAGE_CONFIG_DIR` or
  `CLAUDE_CONFIG_DIR` in that order. Marshal asks Anthropic's Claude
  subscription usage service at `api.anthropic.com/api/oauth/usage`.
- **OpenCode.** Marshal reads the `credential` table in `opencode.db`
  (or the database set by `OPENCODE_DB`) in read-only mode. It uses legacy
  `auth.json` when there is no current credential table. Both default files
  live in `$XDG_DATA_HOME/opencode` or `~/.local/share/opencode`.
  `OPENCODE_AUTH_CONTENT` overrides the file lookup. The environment-key
  fallback tries `OPENCODE_GO_API_KEY` then `OPENCODE_API_KEY`. Marshal asks
  OpenCode Go at `opencode.ai/inference/go/v1/usage`, or OpenCode Console at
  `opencode.ai/zen/go/v1/usage` when the credential has a selected workspace.
  These figures cover the Go allowance.
- **Codex.** Marshal reads account metadata from `auth.json` in the active
  Codex home (`$CODEX_HOME` or `~/.codex`) and checks other signed-in
  `~/.codex-*` homes for distinct accounts. It uses session logs and cached
  readings for display. For an eligible home's live refresh, Marshal asks
  the local `codex app-server` for `account/rateLimits/read`. Codex handles
  the sign-in and the upstream request.

## Architecture review

The architecture drawing opens at a readable scale, with a compact layout
when space is tight and better contrast in the light theme. The Board keeps
the review in sync with the latest proposal and shows when acceptance still
needs your attention. You can answer clarification questions in the review.

## Docs and install

The setup, workflow, and keyboard guides reflect current Board behavior.
Manual installation now shows how to verify the SHA-256 checksum for the
exact archive you downloaded and install the binary on macOS or Linux.
