# v0.7.8

## Web Board

- **Web Board Settings redesigned.** Settings are grouped into named sections with a section list, one compact row each (plain name, one line of meaning, current value in words, raw key small), the right control for each type (segmented choice, switch, select, number), a filter and a phone layout. A change shows "Changed" with its effect; one bar counts the changes and applies them after a review, through the same server preview and confirmation. Locked settings show why. The `ghost danger` buttons (for example Stop the run's workers) keep a visible border.
- **Web Board pages redesigned.** Every page is centred and starts with its title and one line of purpose. The phone header is compact: project, mode and state on one line, the From-you ask as one tappable line, and provider limits as one summary line that opens on tap; the theme choice moved into Settings (Appearance) and stays in the wide header. Limit windows read `5h`, `weekly` or `30d` everywhere, never minutes. **Team** shows one card per provider (2 by 2 on a wide screen, one column on a phone) with a plain health line (Ready, Needs sign-in, Limit reached and when it resets), small meters, and the technical facts behind **Details**. **Work** lists the task title first with its id small, the worker in words ("claude · worker 1") and a state chip with its time; the lane stays in the task details. **Stop workers…** opens a small box with the optional reason and a confirm. **Memory** searches from the top, opens the first record beside the list, says what memory is when there is none, uses plain states (Proposed, Awaiting your confirmation, Confirmed by you) and shows list then record on a phone. **Activity** names each kind in words with an icon and groups by day. **Home** says "Give Marshal a goal in the terminal chat" when there is no run, and shows the run summary right after what waits for you. In **Architecture** the diagram help sits behind a "?" and **Full screen** stands out.

## Start-up

- **Marshal does not study your project when it starts.** Opening Marshal no longer sizes, hashes or indexes a Git project, however large: the Board is usable at once and uses no CPU for it. The project index is built only when a function needs it (the architecture, the planner's project context read, a search or knowledge query), and the Board shows "Indexing this project" only while a build really runs. A search or knowledge query made before the index is ready says it is indexing, with progress, instead of answering as if the project were empty. The launch size check of a Git project is gone, so its "size check did not finish" notice is gone too; the size limits apply when a function reads the project files.

## Upgrade

Nothing to do.
