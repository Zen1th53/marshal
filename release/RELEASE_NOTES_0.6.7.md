# v0.6.7

Manual build receipts show what the worker said, including what stopped it
when it could explain why. The terminal and Web Board show the exit codes
Marshal observed for the approved checks it ran.

Manual chat uses the permissions of your provider. If a saved chat ran with
Marshal's read-only settings or its settings are unknown, Marshal opens a
fresh chat and carries over recent messages. If a tool is unavailable or
denied, the chat names the tool and tells you why when it can. Workers start
when you ask for them.

Codex task reviews use a model offered by the signed-in account when Marshal
can read its model list. If the second reviewer cannot run, Marshal can try
another provider. In the default edition, a failed Manual review tells you why
it was skipped and leaves the work ready to merge. If an older review left a
task paused, choose **Accept without review** to make it ready to merge.

In Manual, submitting a comment from the architecture review page sends your
words to the open provider terminal. In the default edition you can choose **Accept architecture**
while feedback is still open. The review keeps the request history, and a
late reply cannot change the revision you accepted.
