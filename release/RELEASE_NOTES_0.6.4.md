# v0.6.4

Provider limits you can trust, shown live without freezing the Board,
and providers checked automatically.

## Added

- **Live limits for every provider.** Codex, Claude, Gemini (agy) and
  opencode limits update on their own in the Web Board header, the Team
  page and the TUI. Each figure says where it came from and how old it
  is. A slow provider never blocks the screen.
- **Refresh limits.** The Team page has a Refresh limits button. For
  Codex it asks Codex itself for the exact account limits, at most once
  every five minutes per Codex home, and every Marshal on the machine
  shares that answer.
- **Providers are checked automatically.** Marshal reads each installed
  provider's version and sign-in state in the background and shows it on
  the Team page. With `MARSHAL_NO_USAGE_PROBES` set it falls back to a
  PATH lookup and says the version check is off.

## Fixed

- A limit window that has already reset no longer marks a worker as out
  of quota.
- A Codex limit that belongs to one model no longer counts as the limit
  for every Codex model.
- Signing out, or a provider that has not reported yet, shows that state
  instead of old figures or "Limit read failed".
- The Team card shows each worker's reason and its sign-in tag again.
- The TUI keeps sampling host health and its heat guard when limits
  are collected in the background.
- **Manual: make tasks works on its own.** Asking the Marshal chat to make
  tasks, or `/marshal tasks`, no longer demands a contract or an approved
  plan; it uses what the project has. A stale architecture card says its
  goal is no longer current and offers a fresh draft instead of a revision
  conflict. The Run view no longer ticks requirements and design you never
  asked for.
