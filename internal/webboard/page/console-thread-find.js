// Navigate only the rows already loaded. Leave the transcript DOM (including
// Markdown, selection and open tool rows) intact when the query changes.
export function mountThreadFind({element, viewport, node, label, turn, jump}) {
  const bar = node("div", "ct-find");
  const input = node("input", "ct-query");
  input.type = "search";
  input.placeholder = "Find";
  input.setAttribute("aria-label", "Find in loaded messages");
  const count = node("span", "ct-count");
  count.setAttribute("role", "status");
  let turns = [], rows = [], prompts = [], matches = [], selected, pinned;

  function button(text, name, click) {
    const el = node("button", "ct-nav", text);
    el.type = "button";
    el.title = name;
    el.setAttribute("aria-label", name);
    el.addEventListener("click", click);
    return el;
  }

  const back = button("↑", "Previous match", () => step(-1));
  const forward = button("↓", "Next match", () => step(1));
  const previous = button("↑ Prompt", "Previous prompt", () => prompt(-1));
  const next = button("↓ Prompt", "Next prompt", () => prompt(1));
  const sticky = button("", "Show prompt", () => go(pinned));
  sticky.className = "ct-pinned";
  sticky.hidden = true;
  const copy = turn.copyButton("Copy conversation", () => turn.transcript(turns));
  const shut = button("✕", "Close the search", () => { hide(); viewport.focus({preventScroll: true}); });
  bar.append(input, count, back, forward, previous, next, copy.button, copy.result, shut, sticky);
  // The tools show while the search has the focus, so a press on one keeps it there.
  bar.addEventListener("mousedown", event => { if (event.target !== input) event.preventDefault(); });
  bar.hidden = true;
  element.insertBefore(bar, viewport);

  // The search stands on the page only while it is used. It opens from the
  // sections' menu and from Functions.
  let wanted = false;
  function hide() {
    wanted = false;
    bar.hidden = true;
    input.value = "";
    find(false);
  }
  bar.ready = () => !!turns.length;
  bar.open = () => {
    if (!turns.length) return;
    wanted = true;
    bar.hidden = false;
    input.focus();
  };
  // An empty search goes when the owner turns to something else on the page,
  // not when he looks at another window for a moment.
  bar.addEventListener("focusout", () => setTimeout(() => {
    if (wanted && !input.value && !bar.contains(document.activeElement)) hide();
  }));

  function go(view) {
    if (!view) return;
    jump(view.row.getBoundingClientRect().top - viewport.getBoundingClientRect().top);
    scroll();
  }

  function select(view) {
    selected?.row.classList.toggle("ct-match", false);
    selected = view;
    selected?.row.classList.toggle("ct-match", true);
    const n = matches.indexOf(selected);
    label(count, matches.length ? (n + 1) + "/" + matches.length : input.value.trim() ? "No matches" : "");
    back.disabled = forward.disabled = !matches.length;
  }

  function find(move) {
    const query = input.value.trim().toLowerCase();
    matches = query ? rows.filter(v => v.text().toLowerCase().includes(query)) : [];
    select(!move && matches.includes(selected) ? selected : matches[0]);
    if (move) {
      cursor = null;
      go(selected);
    }
  }

  function step(by) {
    if (!matches.length) return;
    select(matches[(matches.indexOf(selected) + by + matches.length) % matches.length]);
    go(selected);
  }

  // A prompt near the bottom may not scroll all the way to the top.
  // Keep that position while stepping, until the reader scrolls elsewhere.
  let cursor, position;
  function prompt(by) {
    const edge = viewport.getBoundingClientRect().top;
    let target;
    if (cursor && position === viewport.scrollTop && prompts.includes(cursor)) {
      target = prompts[prompts.indexOf(cursor) + by];
    } else if (by > 0) {
      target = prompts.find(v => v.row.getBoundingClientRect().top > edge + 1);
    } else {
      target = prompts.findLast(v => v.row.getBoundingClientRect().top < edge - 1);
    }
    if (!target) target = by > 0 ? prompts[0] : prompts.at(-1);
    go(target);
    cursor = target;
    position = viewport.scrollTop;
  }

  function scroll() {
    const edge = viewport.getBoundingClientRect().top;
    pinned = prompts.findLast(v => v.row.getBoundingClientRect().top < edge);
    sticky.hidden = !pinned || pinned.row.getBoundingClientRect().bottom > edge;
    label(sticky, sticky.hidden ? "" : pinned.text());
  }

  input.addEventListener("input", () => find(true));
  input.addEventListener("keydown", event => {
    if (event.isComposing) return;
    if (event.key === "Enter") step(event.shiftKey ? -1 : 1);
    else if (event.key === "Escape") {
      hide();
      viewport.focus({preventScroll: true});
    } else return;
    event.preventDefault();
    event.stopPropagation();
  });

  function update(snapshot, entries) {
    turns = snapshot.available ? snapshot.turns || [] : [];
    bar.hidden = !wanted || !turns.length;
    const partial = snapshot.truncated || snapshot.resync || snapshot.earlier;
    label(copy.button, "Copy conversation" + (partial ? " (" + turns.length + " loaded)" : ""));
    rows = [];
    prompts = [];
    for (const {view, kind} of entries.values()) {
      if (kind === "prompt") prompts.push(view);
      if (kind !== "time") rows.push(view);
    }
    find(false);
    scroll();
  }

  return {update, scroll};
}
