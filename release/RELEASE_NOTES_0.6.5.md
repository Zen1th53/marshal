# v0.6.5

Run `marshal report`, type `/report` in the terminal Board, or choose
**Settings → Report a problem** in the Web Board. You can read the scrubbed
report and decide whether to share it. Marshal never uploads that file.

After the first crash, Marshal asks once whether to send automatic crash
reports. **Always** sends the current and future reports. **This time** sends
only the reports in the prompt and asks again after the next crash. **Never**
keeps reports local and stops the prompts.

An automatic report sends only the report format version, report ID, crash
signature, failure kind and error class, Marshal version, commit, build date,
edition and state schema version, OS, CPU architecture and WSL status, Go and
tmux versions, terminal program name, provider CLI names and their versions
and sign-in status when known, Marshal function names from the stack, and
the crash time rounded to the minute. It never sends paths, panic or error
messages, logs, code, diffs, prompts, transcripts, project data, environment
values, command arguments, credentials, or your telemetry installation ID.

`MARSHAL_CLOUD_ENDPOINT=off` and `crash-reports never` both keep crash reports
local. Crashes recorded with either setting stay local even if you enable
sending later. You can still build a report yourself.
