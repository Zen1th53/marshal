# v0.4.4

Safer recovery, clearer readiness, and an architecture you can inspect where you work.

## Changed

- **Detached execution host.** `marshal serve` owns the project lifecycle independently of any terminal: it admits runs, keeps recovery polling, and serves the Web Board while detached. `marshal tui --serve-host` attaches to that host as a client; closing the TUI leaves the host and Board running, and Board decisions continue. Operator socket mutations and one-use Board links are enabled only after the runtime worker-socket exclusion proof passes; until then observation stays available but mutations and links are refused. The legacy in-TUI runtime remains the default; `--execution-host` selects a shared execution host inside that legacy mode.
- **Readiness reflects the checks.** Before the first probe the Board says checking;
  missing access, unavailable tools and unknown capacity show a reason instead of ready.
- **Updates ask first.** Installation shows the current and target versions and needs
  confirmation. Unsafe or incompatible releases are refused; a failed installation
  leaves the existing binary in place. Running sessions keep their original build.
- **First launch explains setup before changing the repository.** The prompt shows
  the files and commit, the workers' starting point, host execution and telemetry.
  Declining leaves the repository unchanged; unattended setup needs explicit consent.
- **Detach and quit are distinct.** Leaving an active Board offers detach by default
  or stop everything. Detach and closing the terminal leave work running; reopen
  the project to return.
- **Task states follow an enforced transition table.** Invalid moves are refused
  rather than silently skipping review or reopening completed work.
- **Web card actions identify the decision.** Buttons carry a typed action bound
  to the card shown; stale or repeated decisions are refused.
- **Architecture findings sit on the diagram.** Parts, connections and areas open
  in-place popovers with severity, status, source and file evidence. Filter by
  severity or show only problem places, without leaving the drawing.
- **A consistent Board style.** Navigation, cards, tables and controls share the
  same visual language across the Web Board, including narrow screens.
- **Structured chat comes first.** Qualified providers use structured messages and
  correlated replies, with terminal paste as fallback. Pending messages survive
  restart without automatically resending an uncertain delivery.
- **Any qualified provider can perform the final check.** A different implementing
  family is preferred; a fresh session, observed model identity and evidence bound
  to the exact commit are required. Pin a family with `final-provider`, or keep
  `any`. If no provider qualifies, the run pauses with the reason.
- **Roomier architecture review.** The browser review opens with more space for
  nested parts and routed connections, keeping labels readable.

## Fixed

- **Recovery across interrupted merges and closes.** Crash-recovery tests cover
  interruptions around durable merge and close steps, including an advanced target
  branch and a partially updated checkout. Recovery checks recorded evidence
  before completing the operation or refusing unsafe continuation.
- **More stable tests.** Terminal and worker-launch tests wait for observable
  readiness rather than relying on fixed delays.
