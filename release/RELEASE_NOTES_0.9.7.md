# v0.9.7

Clearer answers from the Board, and agy limits read right.

- **y then Enter does what the card says.** On a paused card, `y` then Enter runs the card's own action, such as retrying the task; it no longer answers that there is no stopped work to continue.
- **agy limits per model group.** Antigravity reports its Gemini models and its Claude and GPT models as separate quotas. Marshal now reads each group, so agy is not shown "at its limit" while one group still has room.
- **A refused merge says so.** When a merge you ordered is refused (a conflict or an outdated base), the Board and Activity say the merge was refused and why, instead of calling it a returned review.
- **You can merge a checked hand-in the review returned.** When a hand-in passed its task check, **From you** still offers your merge after a review returns it, and shows the review's warning and first reason. Merge it from either chat, with `y` then Enter, `/marshal merge <task>`, or the task's merge action on the Web.
- **Full screen can always be left.** On the Web Architecture page the Exit full screen button stays visible in full screen, and `Esc` or `f` leaves it.

## Upgrade

Nothing to do. Run the installer or `marshal update install`; your projects and settings are kept.
