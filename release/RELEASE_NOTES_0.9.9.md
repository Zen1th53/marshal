# v0.9.9

Auto finishes when a task has nothing to change, and you can drop or re-plan a task without losing work.

- **A task with nothing to change is not a failure.** The planner no longer makes tasks that change no code; checks of the existing code belong in the plan or the final check. When a worker hands in no changes and says why, the review judges that claim against the criteria and can accept it. A paused run names the right edition and offers to drop the task.
- **Drop a task in Auto too.** Your drop order from the chat, the Board task card or the Web works in Auto as in Manual: the work stays on its branch and the task no longer blocks merges or delivery.
- **An amended plan keeps the merged work.** Resuming a paused run with an amended plan keeps the run and its merged tasks and builds only the changed or new tasks. Removals wait for your approval. The paused card offers the action that resumes.
- **A task in a re-planned run can start.** A re-planned run's task gets its own lane checked against the approved base, and a refused start names the conflicting paths and scopes.
- **A refused Board command is shown.** A Board command that is refused or fails shows its reason on the Board instead of disappearing.

## Upgrade

Nothing to do. Run the installer or `marshal update install`; your projects and settings are kept.
