# v1.0.4

When a provider refuses a worker's tool, Marshal now says what was refused and how to allow it, from use of 1.0.3.

- **A refused tool is named, with the line that allows it.** A worker that is refused a tool and stops without changes no longer fails with only "stopped without changes". The build failure names the tool, what it tried and the setting that allows it, for example:

  ```text
  order-12 build failed: agy was not allowed to read ~/work/acme-specs/rules.txt (read_file), so it stopped without changes. To allow it: /marshal settings worker-read-dirs ~/work/acme-specs, then /marshal build order-12.
  ```

  It shows on the Board, the Web Board and in the task's note. Marshal collects every refusal from Antigravity (agy) workers (reading, writing, listing folders, commands and MCP tools) and from Claude Code workers (Read, Edit, Write, WebFetch, Bash and the rest). For a tool no setting can allow, the line says so. In the governed edition, Marshal runs the checks at hand-in.
- **A check the worker was not allowed to run is named.** If a worker handed in changes but was refused its check, the task's note says which check. Marshal's own check result still decides whether the check passed.
- **Troubleshooting has a new section,** "A worker was not allowed to …", with what to check before you copy a suggested setting.
