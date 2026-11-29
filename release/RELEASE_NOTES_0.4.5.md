# v0.4.5

Install and diagnostics fixes found by installing 0.4.4 as a new user.

## Fixed

- **The installer no longer depends on the GitHub API.** When the anonymous API
  limit is used up, which happens on shared networks, the installer reads the
  latest release from the release page instead of stopping.
- **`marshal doctor` reports bubblewrap correctly.** The namespace probe no longer
  runs inside the worker boundary, which nested sandboxes and reported a working
  bubblewrap as unable to create namespaces.

## Changed

- **`marshal serve` says it is running.** It prints how to open the Board, attach a
  terminal and stop the host.
