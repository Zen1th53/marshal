# v0.9.6

Less waiting, built by Marshal itself.

- **Choose who reviews.** A new `review-provider` setting (`any`, `codex`, `claude`, `opencode` or `agy`; on the Web Settings page and `/marshal settings review-provider`) picks the provider for reviews. `any` uses a provider with room; a provider you switched off is never used.
- **A carried rebuild finishes its merge.** When a rebuild carries earlier work onto a newer base and Git stops on a conflict, the worker is told which files conflict and to resolve and stage them; files with no conflict markers left are staged for it, and a retry hands in without you staging anything.
- **Evidence is redacted, not erased.** A worker's stored evidence keeps its text; only the secret parts are masked.
- **Board commands never wait in silence.** A merge, retry, build or review typed while another step runs is either run at once or shown as waiting for that step, and run after it; it is never dropped.
- **Retry says what to do.** `/marshal retry` on a task the review sent back now says it was returned and names `/marshal build order-N`.

## Upgrade

Nothing to do. Run the installer or `marshal update install`; your projects and settings are kept.
