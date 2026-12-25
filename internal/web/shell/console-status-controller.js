import { renderStatus } from "./console-status.js";

// The line at the foot of the page. What stands on it is chosen in Settings.
export function mountStatus(root, board) {
  let api, drawn;
  let lost = 0; // when the connection went

  function update(frame, connected, downAt, place) {
    lost = connected ? 0 : lost || downAt || board.now();
    const layout = frame?.statusLine;
    if (drawn && (!layout || drawn.folder !== frame.folder)) {
      api.destroy();
      api = drawn = null;
    }
    if (!layout || drawn && drawn.frame === frame && drawn.system === frame.system && drawn.place === place && drawn.connected === connected) return;
    drawn = { frame, folder: frame.folder, system: frame.system, place, connected };
    // Keep the measured branch and its counts together. The conversation
    // supplies a folder and, when there is no git reading, a branch name.
    const repo = frame.console?.status?.repository;
    const repository = { ...(repo || { branch: place?.branch }), path: repo?.path || place?.folder || frame.top?.project };
    const options = { snapshot: frame, repository, layout, lost, now: board.now, engine: board.engine };
    if (api) api.update(options);
    else api = renderStatus(root, options);
  }

  return { update, tick() { api?.tick(); } };
}
