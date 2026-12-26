// Documentation: what each section of the page is for, and one press to open it.
// It belongs to this Marshal, so it tells of nothing that is not here.
import {make, press, heading} from "./console-places.js";
import {sections, sectionIcon} from "./console-nav.js";

// One or two sentences for every section, in the order of the menu.
const about = {
  chat: "Write what you want done, and the model you chose answers. What it needs from you comes as a card with buttons. Beside the message box you choose the model, how long it thinks, and what it may do without asking. A second model can be added there, and is asked only for advice.",
  tasks: "Larger work is done here by workers, each in a copy of its own, so that your files stay as they are. When one is ready you look at its changes, and only your Accept brings them into the project.",
  reviews: "Another look at what a worker built, before you accept it. You see what was found and can send it back.",
  architecture: "A drawing of the project: its parts, and what uses what. Select a part to see what it does, or ask about it. A new drawing counts only when you accept it.",
  memory: "What Marshal should still know in the next conversation. An engine can propose something; it is kept only with your word. You can write, change and delete entries yourself.",
  security: "This part comes later.",
  team: "The engines on this computer, which of them are ready, and the accounts they are signed in with.",
  limits: "How much of its plan each account has left, and when it is full again.",
  activity: "What happened in this project, in plain words.",
  logs: "The same in detail, for when something went wrong.",
  host: "How busy this computer is, and how much room is left on it.",
  settings: "How Marshal begins new work, how this window looks, and copies of what Marshal keeps.",
  report: "Tell what went wrong. You see the whole report first, and nothing goes out before you press the button. The version of Marshal is here too."
};

export function mountConsoleView(slot, board) {
  const root = make("div", "cv pl-root");
  slot.append(root);
  heading(root, "Documentation").say("What each part of this window is for. Everything is done with a press; you never have to type a command.");
  const opens = [];
  for (const section of sections) {
    const row = make("section", "gd-part", null, {"data-part": section.id}), icon = make("span", "gd-icon"), words = make("div");
    icon.append(sectionIcon(section.id));
    words.append(make("h2", "", section.name), make("p", "", about[section.id] || section.says));
    const open = press("Open", () => board.show(section.id), "", {"aria-label": "Open " + section.name});
    opens.push([section.id, open]);
    row.append(icon, words, open);
    root.append(row);
  }
  return {
    update(frame, view) {
      for (const [id, open] of opens) {
        open.hidden = !!frame.places?.[id]?.locked;
        open.disabled = !!view.offline && id !== "chat";
      }
    },
    dispose() { root.remove(); }
  };
}
