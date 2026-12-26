// What waits for the user in other places stands here together, first what holds
// an engine up. One press opens the place, and the question is answered there. A
// memory and the question of a worker are answered right here.
import "./console-ask.js";
import {make, press, rows, plural, ago} from "./console-places.js";

const buttons = {chat: "Open the conversation", tasks: "Open in Tasks", architecture: "Open Architecture", memory: "Open Memory"};
const few = 3;

// open(wait, button) opens the place of one of them; choose(button, wait, choice)
// answers one that has its choices with it.
export function mountWaits(slot, open, choose) {
  const box = make("section", "cw-box", null, {"aria-label": "Waits for you"});
  const title = make("h2"), list = make("ul"), more = press("", () => { all = !all; paint(); }, "cv-act quiet");
  // A conversation needs its room: beside it the list scrolls inside itself (see the
  // styles). Over the card of a question, which is answered first, it is one line until
  // it is opened; on a phone too, unless something in it holds a worker up.
  const fold = press("", () => { shown = !shown; paint(); }, "cv-act quiet cw-fold"), phone = matchMedia("(max-width:719px)");
  box.append(title, fold, list, more);
  let waits = [], all = false, shown = false, lead = "", talking = false, card = false, folded = false, now = 0;
  phone.addEventListener?.("change", paint);
  function paint() {
    if (!waits.length) return box.remove();
    if (!box.isConnected) slot.append(box);
    // One that is answered right here does not wait in another place.
    const asks = waits.filter(w => w.blocks).length, rest = waits.length - asks, away = !waits.some(w => w.blocks && w.choices?.length);
    title.textContent = [asks && plural(asks, "question waits", "questions wait") + (away ? " in another place" : " for your answer"), rest && (asks ? rest + " more" : plural(rest, "thing", "things")) + (rest === 1 ? " waits" : " wait") + " for your word"].filter(Boolean).join(", ");
    // The heading of the page says the same already.
    title.hidden = !(asks && rest) && /(in another place|in other places|for your answer|for your word)\.$/.test(lead);
    const folds = talking && (card || phone.matches && !asks), what = (waits.length === 1 ? "what waits" : "the " + waits.length + " things that wait") + (!asks ? " for your word" : away ? " in another place" : " for you");
    if (folds !== folded) [folded, shown] = [folds, false];
    if (folds) title.hidden = true; // the button says it
    fold.hidden = !folds;
    fold.textContent = (shown ? "Hide " : "Show ") + what;
    fold.setAttribute("aria-expanded", String(shown));
    list.hidden = folds && !shown;
    rows(list, all || talking ? waits : waits.slice(0, Math.max(few, asks)), w => JSON.stringify([w.place, w.id, w.name, w.text, w.body, w.seen, w.choices, w.job, w.question]), w => {
      const li = make("li"), words = make("div"), name = make("b", "", w.name || "Without a title");
      words.append(name, make("span", "", consoleAsk.brief(w.text)));
      const asked = words.lastChild;
      const called = ": " + (w.name || "Without a title"), here = choose && w.choices?.length;
      if (here) {
        if (w.replaces) asked.textContent += " It takes the place of “" + w.replaces + "”.";
        if (w.body && w.body !== w.name) words.append(make("p", "cw-body", w.body));
        // Whoever says Yes here has to see what it is said to.
        const shown = w.question ? consoleAsk.show(consoleAsk.read(w.text, w.plan)) : [];
        if (shown.length) words.append(make("div", "cw-asked"));
        words.lastChild.append(...shown);
        if (w.reason) words.append(make("span", "", "The engine says: " + w.reason));
      }
      // After an answer the next one moves up under the pointer: the second click of a
      // double-click is no answer to it.
      const acts = here ? w.choices.map((c, i) => press(c.label, (b, event) => event?.detail > 1 ? null : choose(b, w, c), i ? "cv-act" : "cv-act first", {"aria-label": c.label + called})) : [];
      acts.push(press(buttons[w.place] || "Open", b => open(w, b), here ? "cv-act quiet" : w.blocks ? "cv-act first" : "cv-act", {"aria-label": (buttons[w.place] || "Open") + called}));
      // What is asked is read first. It scrolls inside itself when it is long, so the answers
      // below it are always in sight.
      if (here) {
        const answers = make("div", "cw-acts");
        answers.append(...acts);
        li.className = "cw-here";
        words.className = "cw-words";
        words.tabIndex = 0;
        words.setAttribute("role", "group");
        words.setAttribute("aria-label", "What is asked" + called);
        li.append(words, answers);
      } else li.append(words, ...acts);
      li.dataset.blocks = String(!!w.blocks);
      if (w.since) words.append(make("small", "cw-since"));
      return li;
    }, (li, w) => {
      const since = li.querySelector(".cw-since"), when = since && ago(w.since, now);
      if (since && since.textContent !== when) since.textContent = when && "Asked " + when;
    });
    more.hidden = list.hidden || talking || waits.length <= Math.max(few, asks);
    more.textContent = all ? "Show fewer" : "Show all " + waits.length;
  }
  // page tells what its heading says, whether a conversation stands over the box,
  // whether the card of a question does, and what time it is.
  return {update(next, page) {
    waits = next || [];
    lead = page?.lead || "";
    [talking, card, now] = [!!page?.talking, !!page?.card, page?.now || Date.now()];
    paint();
  }};
}
