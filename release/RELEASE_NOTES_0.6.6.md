# v0.6.6

Large folders no longer freeze Marshal. If you open a folder that is too
large to scan, Marshal asks you to open your project folder instead.
Marshal chat finishes setting up before the provider starts and shows a
reason if setup fails.

An unanswered architecture request no longer leaves the review page stuck.
Marshal sends one reminder and tells you if the request still goes
unanswered. Choose **Retry request** to send it again or **Withdraw request**
to clear it and keep it in **History**. Withdrawing lets you submit another
request or accept the architecture. The **Builder** picker shows the same
live provider limits as the Web Board header.

Limits show each account's plan and half-masked email
(for example, `dev…@example.com`) when available. Each signed-in Codex account
Marshal finds in your Codex folders has its own limits row. The header and
readiness checks use the account your workers run with.

- Readiness shows reset times in your local time and includes the date for
  resets farther away.
- Antigravity shows each model family's limits on its own line in Readiness.
- Disabled Antigravity limits are labeled **disabled**.
- When Claude has no current figures to show, Marshal says **Claude has not
  reported limits**.
- OpenCode says **Limits not exposed by opencode** wherever limits are shown.
- Whole percentages display without a decimal, while small fractions can
  still show as `0.3%` or `<0.1%`.
- The terminal and Web Board round reset countdowns the same way, including
  seconds when a reset is close.
- The terminal Home page marks old Marshal limits with `~`.
- Codex can update the plan even if it returns no usable limits. The age of
  the last limit reading stays accurate.
- **Refresh limits** reports what happened for each account, including when
  Codex will allow another read.
