// The lists beside the message box: files of the project, and the engine's own
// functions. Each opens with one press; the files open with "@" in the text as
// well. A press on a row puts its words into the box and changes nothing else.
// Every text is written with textContent.
//
// host.find(text) resolves with {files, more}, or with {text} when it could not
// look. host.commands() gives the engine's functions, or null while they are not
// known. host.who() names the engine, host.open() says whether the box can be
// written in, and host.canFind() whether there is somebody to ask for files.
function createConsoleBox(input, host) {
  "use strict";
  const pause = 120;
  function make(tag, cls, text) {
    const el = document.createElement(tag);
    el.className = cls || "";
    if (text) el.textContent = text;
    return el;
  }
  function button(cls, text, click) {
    const el = make("button", cls, text);
    el.type = "button";
    el.addEventListener("click", event => { if (!(event?.detail > 1)) click(event); });
    return el;
  }

  const files = button("cp-pick cx-files", "Name a file", () => toggle("files", files));
  const functions = button("cp-pick cx-functions", "Its functions", () => toggle("functions", functions));
  for (const el of [files, functions]) {
    el.setAttribute("aria-expanded", "false");
    el.setAttribute("aria-controls", "cx-list");
    el.hidden = true;
  }
  const element = make("div", "cx-box"), top = make("div", "cx-top"), list = make("div", "cx-list"), said = make("p", "cx-said");
  element.hidden = true;
  element.setAttribute("role", "group");
  list.id = "cx-list";
  said.setAttribute("role", "status");
  const search = make("input", "cp-filter");
  search.type = "search";
  const close = button("cp-close", "×", () => { shut(); input.focus(); });
  close.setAttribute("aria-label", "Close the list");
  top.append(search, close);
  element.append(top, list, said);

  let kind = "", typed = false, from = 0, to = 0, active = 0, turn = 0, timer = null, left = null, drawn = "";

  function shut() {
    if (!kind) return;
    clearTimeout(timer);
    turn++;
    kind = drawn = "";
    typed = false;
    element.hidden = true;
    list.replaceChildren();
    for (const el of [files, functions]) el.setAttribute("aria-expanded", "false");
  }
  function say(text) { if (said.textContent !== text) said.textContent = text; said.hidden = !text; }

  function toggle(which, source) {
    if (kind === which && !typed) { shut(); return input.focus(); }
    shut();
    if (!host.open()) return;
    kind = which;
    from = input.selectionStart ?? input.value.length;
    to = input.selectionEnd ?? from;
    element.hidden = false;
    top.hidden = false;
    source.setAttribute("aria-expanded", "true");
    search.value = "";
    search.placeholder = which === "files" ? "Find a file of the project" : "Find a function of " + host.who();
    search.setAttribute("aria-label", search.placeholder);
    element.setAttribute("aria-label", which === "files" ? "Files of the project" : "Functions of " + host.who());
    look();
    search.focus();
  }

  function look() {
    if (kind === "functions") return offer();
    clearTimeout(timer);
    const mine = ++turn, text = typed ? input.value.slice(from + 1, to).replace(/^"/, "") : search.value.trim();
    if (!list.children.length) say("Looking…");
    timer = setTimeout(async () => {
      const answer = await host.find(text).catch(() => null);
      // Only the newest question counts, and none after the list was closed.
      if (mine !== turn || kind !== "files") return;
      const found = answer?.files || [];
      rows(found.map(path => ({name: path, words: mention(path)})));
      say(!answer || answer.text ? answer?.text || "The project could not be searched. Try again." :
        !found.length ? "No file has this in its path." : answer.more ? "There are more. Write a piece of the path to find them." : "");
    }, pause);
  }

  function offer() {
    const all = host.commands(), query = search.value.trim().toLowerCase();
    const fits = (all || []).filter(c => [c.name, c.description].join(" ").toLowerCase().includes(query));
    rows(fits.map(c => ({name: c.name.replace(/[-_:]+/g, " "), about: c.description, hint: c.hint, words: "/" + c.name})));
    say(!all ? "The functions of " + host.who() + " are not known yet. They come with its first reply." :
      !all.length ? host.who() + " has no functions of its own here." : !fits.length ? "No function has this in its name." : "");
  }

  function rows(next) {
    const key = JSON.stringify(next);
    if (key === drawn) return;
    drawn = key;
    active = 0;
    list.replaceChildren(...next.map(r => {
      const el = button("cx-row", "", () => take(r));
      el.append(make("strong", "", r.name));
      if (r.about) el.append(make("span", "", r.about));
      return el;
    }));
    mark();
  }
  // While "@" is written the focus stays in the text, so the row that Enter
  // takes is marked.
  function mark() {
    [...list.children].forEach((el, i) => {
      if (typed && i === active) { el.setAttribute("data-at", ""); el.scrollIntoView?.({block: "nearest"}); } else el.removeAttribute("data-at");
    });
  }

  // A path with a space in it stands in quotes, so that its end is known.
  function mention(path) {
    return /[\s'"\\]/.test(path) ? '@"' + path.replace(/["\\]/g, "\\$&") + '"' : "@" + path;
  }

  function put(value, caret) {
    shut();
    input.value = value;
    input.setSelectionRange?.(caret, caret);
    input.focus();
    left = value.slice(0, caret);
    input.dispatchEvent(new Event("input", {bubbles: true}));
  }

  function take(r) {
    const now = input.value;
    if (kind === "functions") {
      // A function stands at the beginning. Another one takes its place.
      const rest = now.replace(/^\s*\/(\S+)\s*/, (all, name) => (host.commands() || []).some(c => c.name === name) ? "" : all);
      const value = r.words + " " + rest.trimStart();
      put(value, value.length);
      return host.say(r.hint ? "Goes to " + host.who() + " with what you write behind it: " + r.hint : "");
    }
    const before = now.slice(0, from), after = now.slice(to);
    const start = before && !/\s$/.test(before) ? before + " " : before;
    put(start + r.words + (/^\s/.test(after) ? "" : " ") + after, (start + r.words).length + 1);
  }

  function written() {
    const caret = input.selectionStart, before = input.value.slice(0, caret);
    const match = host.canFind() && host.open() && caret === input.selectionEnd && before !== left && /(?:^|\s)@(?:"([^"\n]*)|([^\s"']*))$/.exec(before);
    if (!match) {
      if (typed) shut();
      return;
    }
    left = null;
    if (kind && !typed) shut();
    if (!kind) {
      kind = "files";
      typed = true;
      element.hidden = false;
      top.hidden = true;
      element.setAttribute("aria-label", "Files of the project");
    }
    to = caret;
    from = before.lastIndexOf("@", caret - (match[1] ?? match[2]).length);
    look();
  }

  function key(e) {
    if (!typed || !kind) return false;
    const all = list.children;
    if (e.key === "Escape") {
      left = input.value.slice(0, input.selectionStart);
      shut();
    } else if (all.length && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
      active = (active + (e.key === "ArrowUp" ? -1 : 1) + all.length) % all.length;
      mark();
    } else if (all.length && (e.key === "Enter" || e.key === "Tab")) all[active].click();
    else return false;
    e.preventDefault();
    return true;
  }

  search.addEventListener("input", look);
  input.addEventListener("input", written);
  element.addEventListener("keydown", e => {
    if (e.isComposing) return;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      shut();
      input.focus();
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      const all = [search, ...list.children], at = all.indexOf(document.activeElement);
      e.preventDefault();
      all[(at + (e.key === "ArrowUp" ? -1 : 1) + all.length) % all.length].focus();
    } else if (e.key === "Enter" && e.target === search) {
      e.preventDefault();
      if (!e.repeat) list.children[0]?.click();
    }
  });

  function update() {
    const usable = host.open(), commands = host.commands();
    files.hidden = !usable || !host.canFind();
    // An engine that has none does not get a button for them.
    functions.hidden = !usable || !commands?.length;
    // Marshal's own functions have a button too, so this one says whose it opens.
    const whose = host.who() + " functions";
    if (functions.textContent !== whose) functions.textContent = whose;
    if (!usable || kind === "functions" && functions.hidden) shut();
    else if (kind === "functions") offer();
  }

  return {element, buttons: [files, functions], key, update, shut, dispose() { shut(); input.removeEventListener?.("input", written); }};
}
