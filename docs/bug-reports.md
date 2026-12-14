# Problem reports and crash reports

Marshal has three ways to tell its maintainers that something went wrong:

- **Report a problem**: you write what happened, paste a log if you have
  one, see exactly what would leave your computer, and press **Submit**.
  Nothing is sent without that click, and every report needs its own.
- **Share it yourself**: build the same scrubbed report as a file, read it,
  and attach it to a prefilled GitHub issue. Marshal never sends it.
- **An automatic crash report** that Marshal sends after a crash, only if you
  said yes. It holds a few fixed fields and no text from your computer.

The three are independent of each other and of [telemetry](telemetry.md):
answering one never answers another.

## Report a problem

**On the Web Board:** Settings → **Report a problem**. In the terminal Board,
`/report`, the palette's **Report a problem** (Ctrl+K) and `r` on a pause or
error card open the same form in your browser; `r` fills in which failure it
is about.

| Field | What it is |
|---|---|
| Summary | Required. One line, up to 200 characters. |
| Details | What you did, what you expected, and any log you paste. Up to 32 KiB. |
| Contact | Optional, one line, up to 200 characters. Only secrets and paths are removed from it, so an e-mail address stays readable; leave it empty to stay anonymous. |
| Attach the generated report | On by default: the same scrubbed report `marshal report` builds (version, platform, settings and the last failure). |
| This is a security problem | Marks the report as a security problem. |

**Preview** scrubs everything and shows the exact text that would be sent:
each field, the attached report and how many secrets, paths and names were
removed. **Show the request body** shows the one JSON object itself. Text
over a limit is cut, and the cut is marked in the text (`[cut here: …]`) and
listed under the counts. Changing anything after Preview hides **Submit**
until you preview again. **Submit** scrubs once more and sends exactly what
you saw, once.

Only the secret value and the path are removed; the rest of the line stays.
For example, the message
`The Board froze after merge. log: OPENAI_API_KEY=sk-… path /Users/alice/x.go`
is sent as
`The Board froze after merge. log: OPENAI_API_KEY=[REDACTED] path ~/…/x.go`
and the counts say `1 secret removed, 1 path removed, 0 names removed`. A
path inside your home folder keeps only its file name (`~/…/x.go`), a path
inside the project keeps its place in the project (`<project>/…`), and any
other path becomes `<path>`. A line that is nothing but a secret, such as a
private key block or a token on its own, is replaced as a whole.

**From a terminal**, also when the terminal Board does not start:

```sh
marshal report --send --message "The Board does not open after the update"
marshal report --send --message-file notes.txt   # first line is the summary
some-command 2>&1 | marshal report --send -       # the message from stdin
```

`--contact TEXT` adds a contact, `--no-report` leaves the generated report
out, `--id MR-ABCD2345` attaches the report for that failure and `--security`
marks a security problem. It prints the same preview, asks
`Send this report? [y/N]` in your terminal and prints the same result line.
Without a terminal to answer on, it prints the preview and sends nothing.
Like `marshal report`, it refuses to run inside a session Marshal started for
a provider.

### The result

Every report you submit gets its own new id, `MR-` and 8 letters or digits,
shown in the preview and kept when the report is saved and sent later. The
attached generated report keeps the id `marshal report` shows inside its
text. The form, the CLI and the list under the form
(**Earlier reports**) show one of:

| Result | What happened |
|---|---|
| `Sent — MR-AB2CD3EF` | The Marshal Community Cloud has it. |
| `The server refused: 429 Too Many Requests: … (try again in 2m0s) — MR-…` | The server answered no (too large, too many, or not readable). Nothing is queued. |
| `Saved on this computer, not sent (offline) — MR-… — <path>` | The server could not be reached, or answered 404 or an error. The report is saved and queued. |
| `Saved on this computer, not sent (reports are switched off (MARSHAL_CLOUD_ENDPOINT=off)) — MR-… — <path>` | Saved only; never queued, never sent by itself. |
| `Saved on this computer, not sent (governed edition) — MR-… — <path>` | The governed edition sends nothing; give the file to your administrator. |

A development build that would talk to the production Community Cloud also
saves only, and says so.

### Queued reports

A report saved offline is offered once, the next time you start Marshal in a
terminal:

```
1 problem report was not sent — send now / keep / delete
[s] send now  [k] keep  [d] delete  (Enter: keep)
```

**Send now** sends it as it was previewed. **Keep** moves it to `saved/`,
where it is never sent by itself. **Delete** removes it. The question is not
asked again for the same report.

### Delete a saved report

Saved problem reports are JSON files in `problem-reports/` in the folder
under [Where reports and failure records are kept](#where-reports-and-failure-records-are-kept):
`pending/` (queued), `saved/` (kept), and `results.json` (the last 20 results
the list under the form shows). Delete any of them, or the whole
`problem-reports/` folder, at any time.

### What is sent

One JSON POST to `<cloud endpoint>/v1/problem-reports`, at most 96 KiB:

```json
{"id":"MR-AB2CD3EF","signature":"…","kind":"manual","version":"…","os":"darwin","arch":"arm64","edition":"default",
 "summary":"…","details":"…","report":"…","contact":"","security":false}
```

The summary, details and attached report are scrubbed as described under
[What is never collected](#what-is-never-collected); the contact goes through
the secret passes only. The request carries no installation id, no
authorization and no cookies. A report sent this way does not change your
telemetry or crash report choice.

## Share it yourself

Run this in a terminal:

```sh
marshal report
```

It works even when the Board will not open. It runs from any folder,
including your home folder, without tmux, the daemon, a network connection
or the project lock, and with telemetry off. Marshal saves the report as one
Markdown file, prints its exact bytes, and asks what to do next:

| Key | What happens |
|---|---|
| `g` | Opens a prefilled GitHub issue form in your own browser. You attach the file yourself after reading it. |
| `c` | Copies the whole report to your clipboard. Clipboard history and sync may keep a copy. |
| `f` | Keeps the file and stops. |
| `e` | You edited the file: Marshal scrubs it again and shows the new bytes. |

Before `g` opens anything, Marshal says exactly what the link carries: the
Marshal version and edition, OS and architecture, WSL, the error kind and
class, the report id and its signature. The report text is not in the link.
`g` and `c` preview any changes to the file before asking you to confirm.

Other ways to build the same report:

- **In the terminal Board:** `/report --terminal` (or `/report` when the Web
  Board cannot open), then `/report g`, `/report c`, `/report f` or
  `/report e`. Opening the issue and copying each ask for
  `/report g confirm` or `/report c confirm` first.
- **On the Web Board:** Settings → **Report a problem** → under **Or share
  it yourself**, **Build report**. The page shows a short summary. The full
  text appears only when you open it, **Download** saves the file, and
  **Open a prefilled GitHub issue** opens the issue form. This part of the
  page does not save or send anything itself.

Options:

```sh
marshal report --id MR-ABCD2345    # report a specific failure
marshal report --output report.md  # save somewhere else
marshal report --security          # a security problem: no public issue
marshal --json report              # only save the file and print its path
```

With `--security`, Marshal never offers a public issue. It shows the
private advisory form from [SECURITY.md](https://github.com/Zen1th53/marshal/blob/main/.github/SECURITY.md)
instead. A Marshal agent cannot build a report: the command refuses to run
inside a session Marshal started for a provider.

In the governed edition, `marshal report` only saves the file. Give it to
your administrator.

## What the generated report contains

- The report id (`MR-` and 8 letters or digits) and the failure signature.
- The Marshal version, commit, build date, edition and state schema.
- OS, architecture, WSL, Go version, tmux version and the terminal program
  name.
- Which provider CLIs are on your PATH, with their version and sign-in
  state when Marshal already knows them. Marshal never runs a provider to
  find out.
- Your telemetry, update-check and cloud-endpoint settings, as on or off.
- Whether the folder has Marshal state, and whether its database opens.
- The failure you report, and up to 10 recent ones: the kind, error class,
  command name, exit code, which part of Marshal saw it, when, and the names
  of Marshal's own functions on the stack.
- If the terminal Board's process ended badly: its exit status and the
  Go panic or fatal error class and Marshal function names from its stack.
- Any part that could not be read, as one line each.

## What is never collected

The generated report never contains source code, diffs, prompts,
transcripts, pane content, project memory, the state database, environment
values, command arguments, Git remotes, branch names, your installation id
or any key. A report you write holds only what you write and paste, after
the same scrubbing.

Before a report is written or previewed, Marshal removes:

1. the values of credential environment variables it knows about;
2. anything that looks like a secret (tokens, keys, passwords), and any line
   that still looks like one apart from the markers already placed;
3. absolute paths, your user, host and project names, tmux session names,
   email addresses and IP addresses.

The **Scrubbing** section says how much each step removed, and Marshal lists
anything you should still check by eye. Read the whole report before you
share it.

## Where reports and failure records are kept

Marshal keeps the last 20 failures, the crash log and saved reports in one
folder per user, never in `~/.config`:

| System | Folder |
|---|---|
| macOS | `~/Library/Logs/Marshal` |
| Linux and WSL2 | `$XDG_STATE_HOME/marshal`, or `~/.local/state/marshal` |

Saved reports go to `reports/` in that folder, problem reports you wrote to
`problem-reports/`. The folder is readable only by you. Delete it at any time; Marshal creates it again when it needs it.

When a command fails for a real reason, Marshal prints one line such as
`Error MR-ABCD2345. To report it: marshal report`. Usage errors and refusals
do not get an id.

## Automatic crash reports

When Marshal fails, the next start asks you once whether to send anonymous
crash reports: as one "From you" card on the Board and the Web Board's home
(**Always send** with `y` or `⏎` · **Never send** with `n`; nothing is sent
until you answer, and the answer is kept), or in the terminal:

```
Marshal hit a problem last time (MR-ABCD2345). Send anonymous crash reports to the Marshal Community Cloud?
[a] always  [t] this time  [n] never
```

- **Always** sends this report and every later one without asking.
- **This time** (this terminal prompt only; the Board card has no such choice)
  sends only the reports it asked about and asks again at the next crash.
- **Never** sends nothing and does not ask again.
- **Enter** sends nothing now.

Marshal remembers **Always** and **Never**. Nothing is asked or sent without
a terminal, on `--json` or MCP paths, or while the question is unanswered.
This choice is separate from telemetry: turning telemetry on or off does not
answer it, and answering it does not change telemetry.

An automatic report holds only fixed fields: the report id, signature, kind
and class of the failure, the Marshal version, commit, build date, edition
and state schema, OS, architecture, WSL, the Go and tmux versions, the
terminal program name, the provider names with their version and sign-in
state, the names of Marshal's own functions on the stack, and the time
rounded to the minute. It never holds paths, error messages, code, prompts,
transcripts, environment values, command arguments or your installation id.
The exact format is [crash-report-schema.json](crash-report-schema.json), and
[Telemetry](telemetry.md) shows a full example. The report id is the one
`marshal report` shows, so a report you also share by hand can be matched to
it.

Reports go to the Marshal Community Cloud in the background. It files one
private issue per signature for the maintainers and counts repeats by version
and OS. Nothing is published.

### Turn automatic crash reports off

Any of these stops them:

- answer **Never** at the question;
- in the terminal Board, run `/marshal settings crash-reports never`
  (`always` sends them, `ask` asks again at the next crash);
- on the Web Board, open **Team** and choose **Never send** under Crash
  reports;
- set `MARSHAL_CLOUD_ENDPOINT=off`, which turns off every connection to the
  Marshal Community Cloud, telemetry included.

Crashes that occur with **Never** set or with the Cloud endpoint switched
off stay local even if you enable reports later. `marshal report` still works.

Automatic crash reports keep their fixed fields. Text you write goes only in
a report you submit yourself under [Report a problem](#report-a-problem).
