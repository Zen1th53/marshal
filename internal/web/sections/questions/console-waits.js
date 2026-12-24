// What waits for the user in other places stands here together, first what holds
// an engine up. One press opens the place, and the question is answered there. A
// memory is answered right here.
import "./console-ask.js";
import {make, press, rows, plural} from "./console-places.js";

const buttons = {chat: "Open the conversation", tasks: "Open in Tasks", architecture: "Open Architecture", memory: "Open Memory"};
const few = 3;

// open(wait, button) opens the place of one of them; choose(button, wait, choice)
// answers one that has its choices with it.
export function mountWaits(slot, open, choose) {
  const box = make("section", "cw-box", null, {"aria-label": "Waits for you elsewhere"});
  const title = make("h2"), list = make("ul"), more = press("", () => { all = !all; paint(); }, "cv-act quiet");
  box.append(title, list, more);
  let waits = [], all = false;
  function paint() {
    if (!waits.length) return box.remove();
    if (!box.isConnected) slot.append(box);
    const asks = waits.filter(w => w.blocks).length, rest = waits.length - asks;
    title.textContent = [asks && plural(asks, "question waits", "questions wait") + " in another place", rest && (asks ? rest + " more" : plural(rest, "thing", "things")) + (rest === 1 ? " waits" : " wait") + " for your word"].filter(Boolean).join(", ");
    rows(list, all ? waits : waits.slice(0, Math.max(few, asks)), w => JSON.stringify([w.place, w.id, w.name, w.text, w.body, w.seen, w.choices]), w => {
      const li = make("li"), words = make("div");
      words.append(make("b", "", w.name || "Without a title"), make("span", "", consoleAsk.brief(w.text)));
      const called = ": " + (w.name || "Without a title"), here = choose && w.choices?.length;
      if (here) {
        if (w.replaces) words.lastChild.textContent += " It takes the place of “" + w.replaces + "”.";
        if (w.body && w.body !== w.name) words.append(make("p", "cw-body", w.body));
      }
      const acts = here ? w.choices.map((c, i) => press(c.label, b => choose(b, w, c), i ? "cv-act" : "cv-act first", {"aria-label": c.label + called})) : [];
      acts.push(press(buttons[w.place] || "Open", b => open(w, b), here ? "cv-act quiet" : w.blocks ? "cv-act first" : "cv-act", {"aria-label": (buttons[w.place] || "Open") + called}));
      li.append(words, ...acts);
      li.dataset.blocks = String(!!w.blocks);
      return li;
    }, () => {});
    more.hidden = waits.length <= Math.max(few, asks);
    more.textContent = all ? "Show fewer" : "Show all " + waits.length;
  }
  return {update(next) { waits = next || []; paint(); }};
}
