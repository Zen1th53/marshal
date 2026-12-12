# Problem reports and crash reports

Marshal has two ways to tell its maintainers that something went wrong:

- **A problem report** that you build, read and share yourself. Marshal never
  sends it. Use it for any bug.
- **An automatic crash report** that Marshal sends after a crash, only if you
  said yes. It holds a few fixed fields and no text from your computer.

The two are independent of each other and of [telemetry](telemetry.md).

## Build a problem report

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

- **In the terminal Board:** `/report`, then `/report g`, `/report c`,
  `/report f` or `/report e`. Opening the issue and copying each ask for
  `/report g confirm` or `/report c confirm` first.
- **On the Web Board:** Settings → **Report a problem** → **Build report**.
  The page shows a short summary. The full text appears only when you open
  it, and **Download** saves the file. The Web Board does not save or send
  anything itself.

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

## What a problem report contains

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

A problem report never contains source code, diffs, prompts, transcripts,
pane content, project memory, the state database, environment values,
command arguments, Git remotes, branch names, your installation id or any
key.

Before the report is written, Marshal removes:

1. the values of credential environment variables it knows about;
2. anything that looks like a secret (tokens, keys, passwords), and any line
   that still looks like one;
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

Saved reports go to `reports/` in that folder. The folder is readable only by
you. Delete it at any time; Marshal creates it again when it needs it.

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
