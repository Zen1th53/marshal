# v0.6.1

Fixes for the Web Board. The v0.6.0 offer to review a generated
architecture revision now appears, and confirmations stay tied to what
you saw.

## Fixed

- **Review generated revision appears on the Architecture page.** Two
  page elements shared one id, so the offer stayed hidden. The revision
  history picker keeps working beside it.
- **The Architecture page stays current.** It loads when you open it,
  reloads after you accept, sync or change an element, and a slow older
  response no longer replaces a newer view or your history choice. An
  expired session, no architecture yet and a read failure each say so.
- **Confirmations are bound to the card you saw.** If the card, its
  revision or the plan changes while a confirmation is open, the Board
  closes it and asks again.
- **Confirmations read as plain questions** beside the button that
  opened them, with **Confirm** and **Cancel**.
- **Every Manual task button works.** Build, Review and Integrate on a
  second task were refused as stale.
- **An interrupted action no longer blocks the tab.** Its receipt stays
  with **Check previous outcome**, and other actions keep working.
- **Retry from the Work toolbar shows its confirmation** when no task is
  open.
- **A message you type while the last one sends is kept.**
- **Home is quieter.** The raw mode line and empty panels are gone.
- **Work counts add up.** New **In review** and **Cancelled** filters.
- **Honest labels.** Manual starts with **Save goal**, **Import published
  tasks** appears only when a published draft exists, and duplicate task
  actions are merged into **Retry in a fresh session** and **Change task
  provider**. **Approve delivery** is no longer styled as a danger action.
- **Skip to the section** keeps your page, and a malformed link opens Home.
