# v0.9.3

Built by Marshal itself: fewer controls, and the work moves without waiting on you.

- **No budget.** Marshal has no budget any more: `/budget`, the token, money and wall-time goal limits, the 8-hour goal pause, the budget settings and the "spent / limit" lines are gone, in the terminal and on the Web. Old projects open as before; a stored limit is ignored. Your providers' own 5-hour and weekly limits are still respected.
- **A calmer Home.** The terminal Home shows the header with your 5-hour and weekly limits, Now, From you and one key line: `⏎ chat · w web · s say · ^X stop · q quit`, with the rest under `^K more`. `^X` shows only while work runs and still asks twice.
- **A merge refuses only on a real conflict.** When another task changed the same file, Marshal merges three-way instead of sending the work back as stale. It refuses only on a real Git conflict, naming the files, or when the merged result does not build in both editions.
- **Providers check themselves when used.** Home and the Web no longer ask you to check a provider. The first time a plan uses one, Marshal checks it once and writes one Activity line; a failed check stops only that task and asks you. A provider in its limit window is never called.
- **One card for the plan and for a crash.** Accepting the plan and answering "the run stopped unexpectedly" are From-you cards, the same on the terminal and the Web.
- **Manual is the chat on the Web too.** The Manual button row left the Web Home; the chat box does what the buttons did, and its hint shows two example sentences.
- **Fewer settings to look at.** Locked settings show as locked, the low-level rows are under Advanced, and the switches that weaken a check are Owner only. The model and its effort are one choice in `/model`.

## Upgrade

Nothing to do. Run the installer or `marshal update install`; your projects and settings are kept. Stored budget values are ignored.
