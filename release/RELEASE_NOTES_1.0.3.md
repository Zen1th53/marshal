# v1.0.3

Worker permissions you can extend, and clearer check failures, from use of 1.0.2.

- **Workers can read named folders and run named commands.** Two new settings let Claude Code and Antigravity (agy) workers read folders outside the task's worktree and run extra commands, in Auto and Manual. They apply to the next build, also in a run that is already open. Set them on either Board under Settings, or in chat:

  ```text
  /marshal settings worker-read-dirs ~/work/acme-specs
  /marshal settings worker-allow-commands php, node, npx
  ```

  Separate entries with commas. Folders are read only. Marshal refuses the home folder itself, the filesystem root, SSH and provider sign-in folders and Marshal's own state, and says why on the Board. Leave the value empty to clear it. Grant only programs you trust, because a granted command can run project code. Codex, OpenCode and the governed edition are unchanged. See "What workers may run and read" in the provider docs.
- **Your own Antigravity and Claude Code rules are kept.** Marshal merges its rules for an agy worker with the allows and denies in your `~/.gemini/antigravity-cli/settings.json`, and denies win. It does not change that file. For a Claude Code worker, the rules in the project's `.claude/settings.json` and `.claude/settings.local.json` now follow the task into its worktree.
- **A compound check runs as one command.** For a check such as `cd tools && node check.mjs`, the worker gets a single script command it is allowed to run, instead of being refused part of the chain.
- **"What failed" names the real error.** When a check fails, the Board and the merge refusal show the line that matters, such as `Error: Cannot find module 'is-number'` or a "command not found" line, instead of a stray `}` or a banner. A missing module or command also tells you that checks run in a clean checkout.
- **Installed dependencies are reused when the lockfile matches.** A check runs in a clean checkout of the hand-in. If the task's worktree or your main checkout already has `node_modules` (for npm, pnpm, yarn or bun) or `vendor` (for Composer) installed, with a byte-identical lockfile beside it, and Git ignores that folder, Marshal clones it into the check's checkout. The clone uses copy-on-write, so the original is never changed. A `[marshal] reused …` line in the check output says which folder was used. Marshal never installs dependencies for you. Add `npm ci` or the like to the check when the lockfile changed. See "Where checks run" in Getting started.
