// Report a problem. Nothing in Marshal takes a report yet, so the page says that
// and asks for nothing.
import {make, heading} from "./console-places.js";

export function mountConsoleView(slot) {
  const root = make("div", "cv pl-root"), none = make("div", "cv-none");
  slot.append(root);
  heading(root, "Report a problem");
  none.append(make("b", "", "Nothing here yet."), make("p", "", "Reports cannot be sent from this page yet."));
  root.append(none);
  return {update() {}, dispose() { root.remove(); }};
}
