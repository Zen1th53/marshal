# v0.9.12

The right account and model, and one chat order for several steps.

- **Workers use the Codex home Marshal uses.** Workers, reviewers, final checks and limit readers now get the Codex home (and HOME and Claude config) of the Marshal you started, even inside a tmux server started earlier without them; the header names the home really in use.
- **The tasks step picks a valid worker model.** Task drafts only use models the provider offers; when no planner or worker was chosen, Marshal picks a signed-in one and says which, and corrects an unsupported model itself.
- **One chat order merges several tasks.** "Merge a and b, then build c" runs each step in order with the usual checks; a refused step names the task and why, and the steps that do not depend on it still run.

## Upgrade

Nothing to do. Run the installer or `marshal update install`; your projects and settings are kept.
