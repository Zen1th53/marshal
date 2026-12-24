// The provider's own functions beside the message box: its commands and the
// project's files as one menu, the model, level and mode of this conversation,
// the stop button, pictures, and conversation facts. Every text is written with
// textContent.
//
// board.post(body) and board.picture(conversation, request, file) resolve with
// the server's answer, board.id() gives a new ID and board.again() waits before
// a lost answer is asked for again. sent(text) tells the thread that a message
// leaves, and returns what takes that back.
//
// update(frame, state) draws and adds stop and keys to the composer's state.
// take(draft) carries out a command of the provider or sends pictures, and
// resolves with nothing for any other message. In every fact null means "not
// known yet", and false or an empty list "not offered".
function createConsoleProvider(composer, board, sent) {
  "use strict";
  const maxPictures = 8, maxBytes = 10 << 20, maxRows = 50, pause = 60;
  const pictureTypes = ["image/png", "image/jpeg", "image/gif", "image/webp"];
  const kinds = {model: "Model", level: "Thinking level", mode: "Mode"};
  const names = {claude: "Claude", codex: "Codex", agy: "Antigravity", opencode: "OpenCode"};

  function make(tag, cls, text) {
    const el = document.createElement(tag);
    el.className = cls || "";
    if (text) el.textContent = text;
    return el;
  }
  function button(cls, label, click) {
    const el = make("button", cls, label);
    el.type = "button";
    el.addEventListener("click", click);
    return el;
  }
  function label(el, text) { if (el.textContent !== text) el.textContent = text; }
  // A small line drawing beside a word, which says the same.
  function icon(...paths) {
    const el = make("span", "cp-icon");
    el.setAttribute("aria-hidden", "true");
    if (!document.createElementNS) return el;
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 16 16");
    for (const d of paths) {
      const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
      path.setAttribute("d", d);
      svg.append(path);
    }
    el.append(svg);
    return el;
  }

  const partIcons = {
    folder: ["M1.5 4.5v8h13v-7h-7l-1.500-2h-4.500z"],
    branch: ["M4.500 5.200a1.700 1.700 0 1 0 0-3.400 1.700 1.700 0 0 0 0 3.400ZM4.500 14.200a1.700 1.700 0 1 0 0-3.400 1.700 1.700 0 0 0 0 3.400ZM11.500 6.700a1.700 1.700 0 1 0 0-3.400 1.700 1.700 0 0 0 0 3.400Z", "M4.500 5.200v5.600M11.500 6.700c0 2.600-7 1.600-7 4.100"],
    plan: ["M8 7.600a2.600 2.600 0 1 0 0-5.200 2.600 2.600 0 0 0 0 5.200ZM3 14c.4-3 2.400-4.600 5-4.600s4.600 1.600 5 4.600"]
  };
  // How far the thinking goes, as a part of a ring.
  function ringMark() {
    const el = icon("M8 2a6 6 0 1 1 0 12 6 6 0 0 1 0-12Z", "M8 2a6 6 0 1 1 0 12 6 6 0 0 1 0-12Z");
    el.className = "cp-icon cp-ring";
    el.querySelectorAll?.("path").forEach(path => path.setAttribute?.("pathLength", "1"));
    return el;
  }

  const input = composer.element.querySelector("textarea"), row = input.parentElement;
  const above = make("div", "cp-above");
  // What goes on beside the answer: the to-do list, sub-agents, commands.
  const doing = button("cp-doing", "", () => open("about", doing));
  doing.setAttribute("aria-haspopup", "dialog");
  doing.hidden = true;
  const menu = make("div", "cp-menu");
  menu.id = "cp-menu";
  menu.hidden = true;
  // Keep the caret in the message.
  menu.addEventListener("mousedown", e => e.preventDefault());
  const menuSaid = make("div", "cp-menu-said");
  menuSaid.setAttribute("role", "status");
  menuSaid.hidden = true;
  const chips = make("div", "cc-queue cp-pictures");
  above.append(doing, menu, menuSaid, chips);
  const bar = make("div", "cp-bar");
  const pick = {}, value = {}, ring = ringMark();
  for (const kind of Object.keys(kinds)) {
    pick[kind] = button("cp-pick cp-pick-" + kind, "", () => open(kind, pick[kind]));
    pick[kind].setAttribute("aria-haspopup", "dialog");
    pick[kind].append(make("span", "cp-name", kinds[kind] + ":"), ...(kind === "model" ? [ring] : []), value[kind] = make("span", "cp-value"));
  }
  // The model and its thinking are one choice in one window.
  const pair = make("span", "cp-pair");
  pair.append(pick.model, pick.level);
  const file = make("input", "");
  file.type = "file";
  file.accept = pictureTypes.join(",");
  file.multiple = true;
  file.hidden = true;
  const picture = button("cp-pick cp-picture", "", () => canPicture() && file.click());
  picture.append(make("span", "cp-word", "Add a picture"), icon("M8 3.2v9.6M3.2 8h9.6"));
  const add = button("cp-pick", "Add to this turn", () => composer.act(addToTurn, composer.text()));
  const line = button("cp-facts", "", () => open("about", line));
  line.setAttribute("aria-haspopup", "dialog");
  bar.append(pair, pick.mode, picture, file, line);
  // A phone shows the model and its thinking, and the rest on demand.
  const more = button("cp-more", "⋯", () => {
    const expanded = more.getAttribute("aria-expanded") !== "true";
    more.setAttribute("aria-expanded", String(expanded));
    bar.setAttribute("data-open", String(expanded));
  });
  more.setAttribute("aria-expanded", "false");
  more.setAttribute("aria-label", "Conversation options");
  row.insertBefore(more, row.querySelector(".cc-submit"));
  composer.tools.append(add);
  add.hidden = true;
  const said = make("div", "cc-feedback cp-said");
  said.setAttribute("role", "status");
  const notes = make("div", "cp-notes");
  const dialog = make("dialog", "cp-dialog");
  composer.element.insertBefore(above, row);
  row.insertBefore(bar, input.nextSibling || row.querySelector(".cc-functions"));
  row.after(said, notes, dialog);
  input.setAttribute("aria-haspopup", "listbox");
  input.setAttribute("aria-autocomplete", "list");

  const store = createConsoleProvider.pictureStore?.();
  let conversation = "", facts = null, quotas = [], engines = {}, dirty = 0, owner = false, online = false, disposed = false;
  let most = 0, hinted = "";    // the Board's limit for a message; a draft that was questioned once
  let provider = "", place = null, placing = null, asked = 0, wasRunning = false, drawnBar = "", drawnNotes = "", drawnDoing = "[]", listed = "";
  let catalog;
  let setting = null;          // the pick that waits for the provider
  let waiting = null;          // the pick that follows it
  let pictures = [];           // {file, id, request, conversation}
  let unsure = null;           // a message whose answer was lost: {key, id}
  let searching = false, failedAt = 0;
  let rows = [], active = 0, from = 0, search = 0, timer = null, left = null, moved = false;
  let shown = "", shownFor = "", opener = null, about = "";
  const positions = {};
  const modelFilter = make("input", "cp-filter");
  modelFilter.type = "search";
  modelFilter.placeholder = "Search models…";
  modelFilter.setAttribute("aria-label", "Search models");
  modelFilter.addEventListener("input", () => {
    positions.model = 0;
    paint();
  });
  // The window of the model and its thinking. Its parts stay while it is open,
  // so that what moves in it is never cut short by a frame.
  const seek = make("label", "cp-seek");
  seek.append(icon("M7 12A5 5 0 1 0 7 2a5 5 0 0 0 0 10ZM10.7 10.7 14 14"), modelFilter);
  const makers = make("div", "cp-makers"), models = make("div", "cp-models"), foot = make("div", "cp-foot");
  makers.setAttribute("role", "tablist");
  makers.setAttribute("aria-orientation", "vertical");
  makers.setAttribute("aria-label", "Providers");
  const ticked = {};           // the choice that had the tick at the last drawing
  let maker = "";              // whose models the window shows
  const thinking = consoleLevel(() => optionsFor("level"), o => choose("level", o, true));
  const thinks = make("span", "cp-thinks", "Thinking");
  // Where the engine does not say how hard it thinks there is no bar to move:
  // a few words stand there, and the levels it offers as plain buttons.
  const unsaid = make("span", "cp-unsaid");
  let unsaidKey = "";
  function levelUnsaid(options, usable, other) {
    const key = JSON.stringify([options, usable, other]);
    if (key !== unsaidKey) {
      unsaidKey = key;
      unsaid.replaceChildren(make("span", "", other ? "Choose a model first." : usable ? "Not known. Choose:" : "Not known yet."),
        ...(usable && !other ? options : []).map(o => button("cp-level", o.name || o.id, () => choose("level", o, true))));
    }
    return unsaid;
  }
  // The models of one provider: the one that answers here, or another one the
  // Board has a list of.
  function modelsOf(p) {
    const list = p === provider && facts?.model?.options || engines[p]?.model?.options;
    return (list || []).map(o => p === provider ? o : {...o, provider: p});
  }
  // An engine that only builds and reviews keeps its place in the window, and
  // says there that it cannot lead a conversation.
  const aside = p => p === "opencode" && p !== provider;
  const makersKnown = () => ["claude", "codex", "agy", "opencode", provider]
    .filter((p, i, all) => p && all.indexOf(p) === i && (p === provider || modelsOf(p).length));
  function optionsFor(kind) {
    if (kind !== "model") return facts?.[kind]?.options || [];
    const query = modelFilter.value.trim().toLowerCase();
    if (!query) return aside(maker) ? [] : modelsOf(maker || provider);
    return makersKnown().filter(p => !aside(p)).flatMap(modelsOf).filter(o =>
      [names[o.provider || provider], o.name, o.id, o.meaning].join(" ").toLowerCase().includes(query));
  }

  // The engine whose models the window shows. Without facts of a conversation,
  // and for every other engine, the Settings know what it offers.
  const looked = () => maker || provider;
  const offered = kind => looked() === provider && facts?.[kind]?.options || kind !== "mode" && engines[looked()]?.[kind]?.options || null;
  const nameOf = p => names[p] || (p ? p[0].toUpperCase() + p.slice(1) : "The provider");
  const who = () => names[provider] || (provider ? provider[0].toUpperCase() + provider.slice(1) : "The provider");
  const running = () => facts?.turn?.state === "running" && facts.turn.id ? facts.turn.id : "";
  const word = line => line.slice(1).split(" ", 1)[0].toLowerCase();

  // One press is one request. A lost answer is asked for again under the same
  // ID, so that it never becomes a second action.
  async function ask(send) {
    for (let tries = 0; ; tries++) {
      const answer = await send().catch(() => null);
      if (answer?.status === "done" || answer?.status === "refused") return answer;
      if (disposed || tries === 20) return {status: "lost", text: "Not known whether this was done. Look at the conversation before you try again."};
      await board.again();
    }
  }
  function request(body, id) {
    const whole = {conversation, request: id || board.id(), ...body};
    return ask(() => board.post(whole));
  }
  const result = answer => answer.status === "done" ? {accepted: true, message: answer.text} : {message: answer.text};

  // What Marshal itself knows: the folder, the branch and its own commands.
  function here() {
    if (!place && Date.now() - asked < 5000) return placing;
    if (!placing) asked = Date.now();
    const id = conversation;
    if (!placing) placing = board.post({conversation, action: "here"}).then(answer => {
      placing = null;
      if (disposed || id !== conversation || !answer?.place) return;
      place = answer.place;
      board.place?.(id, place);
      catalog?.refreshCommands?.();
      draw();
      if (menuKind() === "command") look();
    }, () => { placing = null; });
    return placing;
  }

  // Commands.

  function lines() {
    const all = [];
    const manual = mode === "manual";
    const own = new Set((place?.names || []).map(n => n.toLowerCase()));
    for (const c of place?.commands || []) {
      if (!c.manual || manual) all.push({text: c.line, meaning: c.meaning, hint: c.hint, of: "Marshal"});
    }
    for (const c of facts?.commands || []) {
      const twin = own.has(c.name.toLowerCase());
      all.push({text: "/" + (twin ? provider + ":" : "") + c.name, meaning: c.description,
        of: who() + (c.kind === "skill" ? " skill" : "")});
    }
    return all;
  }

  // What the draft calls: a command of the provider, a reason why it cannot, or
  // nothing for everything that is not the provider's.
  function called(draft) {
    const match = /^\/(\S+)(?:\s+([^]*))?$/.exec(draft.trim());
    if (!match) return null;
    const name = match[1], text = (match[2] || "").trim(), low = name.toLowerCase();
    const find = n => facts?.commands?.find(c => c.name === n);
    const prefix = provider + ":";
    if (provider && low.startsWith(prefix)) {
      const rest = name.slice(prefix.length);
      if (find(rest)) return {name: rest, text};
      if (find(name)) return {name, text};
      return {reason: facts?.commands ? who() + " has no command /" + rest + "." : "The commands of " + who() + " are not known yet."};
    }
    const command = find(name);
    // The name could be Marshal's.
    if (command && !place?.names?.length) return {reason: "Marshal's own commands are not known yet, so /" + name + " was not sent. Try again, or type /" + prefix + name + " for " + who() + "'s."};
    if (!(place?.names || []).some(n => n.toLowerCase() === low)) return command ? {name, text} : null;
    if (command && !(place.commands || []).some(c => word(c.line) === low)) {
      return {reason: "/" + name + " is Marshal's command and works in the terminal. For " + who() + "'s own, type /" + prefix + name + "."};
    }
    return null;
  }

  // The nearest command to a mistyped one, by Marshal's rule in the terminal: a
  // beginning that fits only one, else at most two wrong letters.
  function meant(name) {
    const low = name.toLowerCase(), prefix = provider + ":";
    const all = new Set((place?.names || []).map(n => n.toLowerCase()));
    if (!all.size) return "";
    for (const c of facts?.commands || []) {
      const own = c.name.toLowerCase();
      all.add(all.has(own) ? prefix + own : own);
      if (low === own || low === prefix + own) return "";
    }
    if (all.has(low)) return "";
    const starts = [...all].filter(n => low.length > 2 && n.startsWith(low));
    if (starts.length === 1) return starts[0];
    let near = "", best = low.length < 4 ? 2 : 3;
    for (const n of all) {
      const d = Math.abs(n.length - low.length) < best ? distance(low, n) : best;
      if (d < best) [near, best] = [n, d];
    }
    return near;
  }
  // Wrong, missing, extra and swapped letters.
  function distance(a, b) {
    const d = Array.from({length: a.length + 1}, (_, i) => [i]);
    for (let j = 1; j <= b.length; j++) d[0][j] = j;
    for (let i = 1; i <= a.length; i++) for (let j = 1; j <= b.length; j++) {
      d[i][j] = Math.min(d[i - 1][j] + 1, d[i][j - 1] + 1, d[i - 1][j - 1] + (a[i - 1] === b[j - 1] ? 0 : 1));
      if (i > 1 && j > 1 && a[i - 1] === b[j - 2] && a[i - 2] === b[j - 1]) d[i][j] = Math.min(d[i][j], d[i - 2][j - 2] + 1);
    }
    return d[a.length][b.length];
  }

  // Names what a repeated press means: the same words and pictures are the same
  // message as long as nobody knows whether it arrived.
  async function once(key, send) {
    if (unsure?.key !== key) unsure = {key, id: board.id()};
    const answer = await send(unsure.id);
    if (answer.status !== "lost") unsure = null;
    return answer;
  }

  async function take(draft) {
    if (!conversation || !online) return null;
    const command = /^\s*\//.test(draft);
    if (pictures.length) {
      return command ? {message: "Pictures go with a message, not with a command. Remove them first."} : sendPictures(draft);
    }
    // The Board's own way takes short messages only. This one takes them whole.
    if (!command) return owner && most && draft.length > most ? sendWhole(draft) : null;
    if (!place) await here();
    const call = called(draft);
    if (!call) {
      // A path is no command. The same line a second time is meant as it is.
      const name = /^\/([a-z][\w:.-]*)(?:\s|$)/i.exec(draft.trim())?.[1];
      const near = name && hinted !== draft ? meant(name) : "";
      hinted = near ? draft : "";
      return near ? {message: "Not sent: there is no /" + name + ". Did you mean /" + near + "? Send it again to send it as it is."} : null;
    }
    if (call.reason) return {message: call.reason};
    const back = sent("/" + call.name + (call.text ? " " + call.text : ""));
    const answer = await once(JSON.stringify([conversation, draft]), id => request({action: "command", value: call.name, text: call.text}, id));
    if (answer.status !== "done") back();
    return result(answer);
  }

  async function sendWhole(draft) {
    const back = sent(draft);
    const answer = await once(JSON.stringify([conversation, draft, []]), id => request({action: "send", text: draft}, id));
    if (answer.status !== "done") back();
    return result(answer);
  }

  function addToTurn(draft) {
    return once(JSON.stringify([conversation, "add", draft]), id => request({action: "add", turn: running(), text: draft}, id)).then(result);
  }

  function stop() { return request({action: "stop", turn: running()}).then(result); }

  // Pictures. They stay in this page until their message is sent.

  function canPicture() {
    if (!owner || !online) return false;
    if (facts?.can?.pictures === false) {
      said.textContent = who() + " does not offer pictures in a message.";
      return false;
    }
    return true;
  }
  function size(bytes) { return bytes < 1 << 20 ? Math.max(1, Math.round(bytes / 1024)) + " KB" : (bytes / (1 << 20)).toFixed(1) + " MB"; }

  function keep(files) {
    if (!files.length || !canPicture()) return;
    const out = [];
    for (const f of files) {
      const name = f.name || "Picture";
      if (!pictureTypes.includes(f.type)) out.push(name + " is not a PNG, JPEG, GIF or WebP picture.");
      else if (f.size > maxBytes) out.push(name + " is larger than 10 MB.");
      else if (pictures.length >= maxPictures) out.push(name + " is one too many: a message takes " + maxPictures + " pictures.");
      else pictures.push({file: f, name});
    }
    said.textContent = out.length ? "Left out: " + out.join(" ") : "";
    drawPictures();
  }

  // A small drawing of the picture. It is a canvas because the page loads
  // pictures from Marshal's address only.
  function preview(p) {
    if (p.preview || typeof createImageBitmap !== "function") return p.preview;
    const canvas = p.preview = make("canvas", "cp-preview");
    canvas.setAttribute("aria-hidden", "true");
    canvas.width = canvas.height = 1;
    createImageBitmap(p.file).then(image => {
      const scale = Math.min(1, 96 / Math.max(image.width, image.height));
      canvas.width = Math.max(1, Math.round(image.width * scale));
      canvas.height = Math.max(1, Math.round(image.height * scale));
      canvas.getContext("2d").drawImage(image, 0, 0, canvas.width, canvas.height);
      image.close();
    }).catch(() => { canvas.hidden = true; });
    return canvas;
  }

  // The pictures come back after a reload. A message that was sent takes them
  // out again, and what a closed tab left behind goes after a day.
  store?.load().then(files => {
    if (disposed || !files?.length || pictures.length) return;
    pictures = files.slice(0, maxPictures).map(file => ({file, name: file.name || "Picture"}));
    drawPictures();
  });

  function drawPictures() {
    store?.save(pictures.map(p => p.file));
    chips.replaceChildren(...pictures.map(p => {
      const chip = make("div", "cc-item");
      const remove = button("", "Remove", () => {
        pictures = pictures.filter(other => other !== p);
        drawPictures();
        input.focus();
      });
      remove.setAttribute("aria-label", "Remove " + p.name);
      const small = preview(p);
      if (small) chip.append(small);
      chip.append(make("span", "", p.name + " · " + size(p.file.size)), remove);
      return chip;
    }));
  }

  async function sendPictures(draft) {
    const mine = pictures.slice(), to = conversation, ids = [];
    for (const p of mine) {
      if (!p.id || p.conversation !== to) {
        if (p.conversation !== to || !p.request) Object.assign(p, {conversation: to, request: board.id(), id: ""});
        const answer = await ask(() => board.picture(to, p.request, p.file));
        if (answer.status !== "done") {
          if (answer.status === "refused") p.request = "";
          return {message: p.name + ": " + answer.text + " The message was not sent."};
        }
        p.id = answer.picture;
      }
      ids.push(p.id);
    }
    if (to !== conversation) return {message: "Another conversation is open now. The message was not sent."};
    const back = sent(draft);
    const answer = await once(JSON.stringify([to, draft, ids]), id => request({action: "send", text: draft, pictures: ids}, id));
    if (answer.status === "done") {
      pictures = pictures.filter(p => !mine.includes(p));
      drawPictures();
    } else {
      back();
      // The host may not have them any more.
      if (answer.status === "refused") for (const p of mine) p.id = p.request = "";
    }
    return result(answer);
  }

  // The menu at the caret.

  function menuKind() { return menu.hidden && menuSaid.hidden ? "" : shownFor; }

  function shut() {
    clearTimeout(timer);
    search++;
    rows = [];
    moved = false;
    shownFor = "";
    menu.hidden = menuSaid.hidden = true;
    menu.replaceChildren();
    input.removeAttribute("aria-activedescendant");
    input.removeAttribute("aria-controls");
  }

  function say(text) {
    menuSaid.hidden = !text;
    label(menuSaid, text || "");
  }

  function show(kind, next, start) {
    // A row that was gone to stays marked when a late list comes in.
    const was = shownFor === kind && moved && rows[active]?.text;
    shownFor = kind;
    rows = next.slice(0, maxRows);
    from = start;
    active = Math.max(0, rows.findIndex(r => r.text === was));
    moved = moved && active > 0;
    menu.hidden = !rows.length;
    // A list without options is no list.
    if (rows.length) menu.setAttribute("role", "listbox");
    else menu.removeAttribute("role");
    menu.setAttribute("aria-label", kind === "file" ? "Files of the project" : "Commands");
    menu.replaceChildren(...rows.map((r, i) => {
      const el = make("div", "cp-row");
      el.id = "cp-row-" + i;
      el.setAttribute("role", "option");
      el.append(make("code", "", r.label || r.text + (r.hint ? " " + r.hint : "")));
      if (r.meaning) el.append(make("span", "cp-meaning", r.meaning));
      if (r.of) el.append(make("span", "cp-of", r.of));
      el.addEventListener("click", () => { active = i; accept(); });
      return el;
    }));
    mark();
  }

  function mark() {
    [...menu.children].forEach((el, i) => {
      el.setAttribute("aria-selected", String(i === active));
      if (i === active) el.scrollIntoView?.({block: "nearest"});
    });
    if (rows.length) {
      input.setAttribute("aria-controls", menu.id);
      input.setAttribute("aria-activedescendant", "cp-row-" + active);
    } else input.removeAttribute("aria-activedescendant");
  }

  function mention(path) {
    return /[\s'"\\]/.test(path) ? '@"' + path.replace(/["\\]/g, "\\$&") + '"' : "@" + path;
  }

  // The draft with the marked row in it.
  function filled() {
    const r = rows[active], caret = input.selectionStart;
    const rest = input.value.slice(caret), text = r.text + (/^\s/.test(rest) ? "" : " ");
    return {value: input.value.slice(0, from) + text + rest, caret: from + text.length};
  }

  function accept() {
    const next = filled();
    input.value = next.value;
    input.setSelectionRange(next.caret, next.caret);
    input.focus();
    shut();
    input.dispatchEvent(new Event("input", {bubbles: true}));
  }

  function look() {
    clearTimeout(timer);
    const mine = ++search;
    const before = input.value.slice(0, input.selectionStart);
    if (!conversation || !online || !owner || input.selectionStart !== input.selectionEnd || before === left) return shut();
    left = null;
    if (/^\/[^\n]*$/.test(before) && !input.value.includes("\n")) {
      if (!place) here();
      const typed = before.toLowerCase(), all = lines();
      const starts = all.filter(r => r.text.toLowerCase().startsWith(typed));
      // The provider's own is also found by its name alone.
      const inside = typed.includes(" ") || typed.length < 2 ? [] :
        all.filter(r => !starts.includes(r) && r.text.toLowerCase().includes(typed.slice(1)));
      const hit = all.find(r => r.hint && typed === r.text + " ");
      if (hit) {
        show("command", [], 0);
        return say(hit.text + " " + hit.hint);
      }
      if (typed === "/" && !facts?.commands) say("The commands of " + who() + " are not known yet.");
      else say("");
      show("command", [...starts, ...inside], 0);
      if (menu.hidden && menuSaid.hidden) shut();
      return;
    }
    const match = /(?:^|\s)@(?:"([^"\n]*)|([^\s"']*))$/.exec(before);
    if (!match) return shut();
    const query = match[1] ?? match[2], start = before.lastIndexOf("@", before.length - query.length);
    if (shownFor !== "file") show("file", [], start);
    say(rows.length ? "" : "Searching…");
    timer = setTimeout(async function find() {
      // One search at a time, and a rest after one that failed: when the files
      // cannot be listed, every try can take long. The newest text waits.
      const rest = searching ? pause : failedAt + 2000 - Date.now();
      if (rest > 0) {
        timer = setTimeout(find, rest);
        return;
      }
      searching = true;
      const answer = await board.post({conversation, action: "files", text: query}).catch(() => null);
      searching = false;
      failedAt = answer?.status === "done" ? 0 : Date.now();
      // Only the newest search counts, and none after the menu was closed.
      if (disposed || mine !== search) return;
      if (answer?.status !== "done") {
        show("file", [], start);
        return say("Could not search the project. Keep typing.");
      }
      const files = answer.files || [];
      show("file", files.map(path => ({text: mention(path), label: path})), start);
      say(!files.length ? "No matching file." : answer.more ? "There are more. Type on to narrow it down." : "");
    }, pause);
  }

  // The composer asks this first for every key that is not part of an input
  // method. True means that the key is used up.
  function key(e) {
    const plain = !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey;
    if (!plain) return false;
    const listed = shownFor && !menu.hidden;
    if (e.key === "Escape") {
      if (menuKind()) {
        left = input.value.slice(0, input.selectionStart);
        shut();
      } else if (running() && !e.repeat) {
        if (facts.can?.stop === false) said.textContent = who() + " does not offer to stop a turn.";
        else composer.act(stop);
      } else return false;
    } else if (listed && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
      moved = true;
      active = (active + (e.key === "ArrowUp" ? -1 : 1) + rows.length) % rows.length;
      mark();
    } else if (listed && (e.key === "Tab" || e.key === "Enter" && filled().value.trim() !== input.value.trim())) {
      accept();
    } else return false;
    e.preventDefault();
    return true;
  }

  // The dialog: one list for a pick, or everything known about the conversation.

  function chosen(kind) {
    const c = facts?.[kind], now = c?.options?.find(o => o.id === c.current);
    return now?.name || c?.current || "";
  }

  // A mode the owner chose can hold although this connection does not list it.
  const kept = kind => kind === "mode" && facts?.keptMode || "";
  const inForce = kind => [chosen(kind), kept(kind)].filter((name, i, all) => name && all.indexOf(name) === i).join(" · ");

  function open(what, source) {
    shut();
    shown = what;
    opener = source;
    modelFilter.value = maker = "";
    for (const kind of Object.keys(kinds)) {
      positions[kind] = Math.max(0, optionsFor(kind).findIndex(o => o.id === facts?.[kind]?.current));
    }
    about = "";
    if (what === "about") here();
    paint();
    stand(source);
    if (!dialog.open) dialog.showModal();
    (what === "level" && !why("level") && (foot.contains(thinking.element) ? thinking.element : foot.querySelector("button")) ||
      dialog.querySelector(".cp-list-" + what) || dialog.querySelector("[role=listbox]") || dialog.querySelector("button") || modelFilter).focus();
    document.activeElement?.querySelector(".cp-at")?.scrollIntoView?.({block: "nearest"});
  }
  // Right above the message box, where its button is. A window without room for
  // it there is centred by its style.
  function stand(source) {
    const box = row.getBoundingClientRect?.();
    if (!box || !source) return;
    const from = pair.contains(source) ? pair : source;
    const at = from.offsetWidth ? from.getBoundingClientRect().left : box.left;
    dialog.style.cssText = `--cp-left:${Math.round(at)}px; --cp-edge:${Math.round(box.right)}px; --cp-start:${Math.round(box.left)}px; --cp-bottom:${Math.round(innerHeight - box.top + 8)}px`;
  }
  function close() {
    if (!shown) return;
    thinking.settle();
    shown = "";
    dialog.close();
    (opener?.disabled || bar.contains(opener) ? input : opener)?.focus();
  }

  function why(kind) {
    const options = offered(kind);
    const many = {model: "models", level: "thinking levels", mode: "modes"}[kind];
    if (!options) return "The " + many + " of " + nameOf(looked()) + " are not known yet.";
    if (!options.length && kept(kind)) return kept(kind) + " is in force, chosen by you. It holds since this conversation started, and it cannot be changed here.";
    if (!options.length) return nameOf(looked()) + " does not offer a choice of " + many + " here.";
    return "";
  }

  // The line above the box, only with what the provider said.
  function drawDoing() {
    const todo = facts?.todo || [], done = todo.filter(t => t.state === "done").length;
    const now = todo.find(t => t.state === "running") || todo.find(t => t.state !== "done");
    const parts = [];
    if (todo.length && (now || running())) parts.push(done + " of " + todo.length + (now ? " · " + now.step : " done"));
    // A provider that does not say which kind it is has helpers.
    const count = {agent: 0, background: 0, "": 0};
    for (const h of facts?.helpers || []) if (h.state === "running") count[h.kind in count ? h.kind : ""]++;
    const many = (n, one) => n + " " + one + (n === 1 ? "" : "s");
    if (count.agent) parts.push(many(count.agent, "sub-agent"));
    if (count[""]) parts.push(many(count[""], "helper") + " running");
    if (count.background) parts.push(many(count.background, "background command") + (running() ? " running" : " still running"));
    const key = JSON.stringify(parts);
    if (key === drawnDoing) return;
    drawnDoing = key;
    doing.hidden = !parts.length;
    doing.replaceChildren(...parts.map(text => make("span", "", text)));
    doing.setAttribute("aria-label", "About this conversation: " + parts.join(", "));
  }

  function paint() {
    if (!shown) return;
    const combined = shown === "model" || shown === "level";
    const key = JSON.stringify([shown, facts, place, positions, maker, engines, modelFilter.value, owner, online, setting?.kind, setting?.option, waiting?.option.id, said.textContent, quotas, shown === "about" && accountLimits()]);
    if (key === about) return;
    about = key;
    const activeElement = dialog.contains(document.activeElement) && document.activeElement;
    const focused = activeElement && activeElement.getAttribute("data-choice");
    const title = shown === "about" ? "This conversation" :
      combined ? "Model and thinking" : kinds[shown] + " of this conversation";
    dialog.setAttribute("aria-label", title);
    if (combined) return paintModels(activeElement, focused);
    const head = make("div", "cp-head");
    const x = button("cp-close", "×", close);
    x.setAttribute("aria-label", "Close");
    head.append(make("h2", "", title), x);
    const body = shown === "about" ? everything() : [...choices(shown), hint()];
    dialog.replaceChildren(head, ...body);
    dialog.setAttribute("data-kind", shown);
    if (activeElement) {
      const target = focused && dialog.querySelector(".cp-list-" + focused);
      (target || x).focus();
      target?.querySelector(".cp-at")?.scrollIntoView?.({block: "nearest"});
    }
  }
  const hint = () => make("p", "cp-hint", !online ? "Disconnected." : owner ? "It counts for this conversation only." : "This page can only be read.");

  // The conversation draws "Working" with the model that answers here.
  function tell() {
    globalThis.consoleLiving?.marshal({provider, model: facts?.model?.current, level: facts?.level?.current});
  }

  function paintModels(activeElement, focused) {
    makers.replaceChildren(...providers());
    models.replaceChildren(...choices("model"));
    // Another engine's thinking is chosen after its model: its levels only show here.
    const other = looked() !== provider;
    const reason = !other && facts?.model?.current && facts.level?.options && !facts.level.options.length ? "This model has no thinking levels." : why("level"), failed = /not changed|did not take|is your Marshal now/.test(said.textContent) && said.textContent;
    const level = other ? engines[looked()]?.level : facts?.level, options = offered("level") || [];
    const wanted = waiting?.kind === "level" ? waiting.option.id : setting?.kind === "level" ? setting.option : level?.current;
    // A model that is on its way shows its own kind at once, and its levels
    // when the provider names them.
    const coming = setting?.kind === "model" && setting;
    globalThis.consoleLiving?.control(thinking, {provider: coming?.other || looked(), model: coming?.option || (other ? "" : facts?.model?.current), activity: running() ? "working" : "idle"});
    const at = options.findIndex(o => o.id === wanted), usable = online && owner && !other && !!facts && !coming?.other;
    if (!reason && at >= 0) thinking.update(options, at, usable);
    const inFoot = activeElement && foot.contains(activeElement), bar = reason ? null : at >= 0 ? thinking.element : levelUnsaid(options, usable, other);
    foot.replaceChildren(...(reason ? [make("p", "cp-hint", reason)] : [thinks, bar]));
    if (reason || !online || !owner || failed) foot.append(!online || !owner ? hint() : make("p", "cp-hint", failed || ""));
    if (dialog.getAttribute("data-kind") !== "models") {
      dialog.setAttribute("data-kind", "models");
      dialog.replaceChildren(seek, makers, models, foot);
    }
    seek.hidden = !(offered("model")?.length > 1 || makersKnown().length > 1);
    if (!activeElement || activeElement === modelFilter) return;
    if (activeElement.classList?.contains("cp-maker")) return makers.querySelector("[aria-selected=true]")?.focus();
    if (inFoot && bar) {
      const next = bar === thinking.element ? bar : bar.contains(activeElement) ? activeElement : bar.querySelector("button");
      return (next || modelFilter).focus({preventScroll: true});
    }
    const target = focused && dialog.querySelector(".cp-list-" + focused);
    if (target) target.focus({preventScroll: true});
    else if (focused) modelFilter.focus();
    target?.querySelector(".cp-at")?.scrollIntoView?.({block: "nearest"});
  }

  // Whose models are shown. The letter stands for the name where there is no room.
  function providers() {
    const shownNow = maker || provider, searching = !!modelFilter.value.trim(), known = makersKnown();
    const light = make("i", "cp-light");
    light.style.transform = "translateY(" + 100 * Math.max(0, known.indexOf(shownNow)) + "%)";
    if (searching) light.style.opacity = "0";
    return [light, ...known.map(p => {
      const name = names[p] || p[0].toUpperCase() + p.slice(1), on = !searching && p === shownNow;
      const el = button(aside(p) ? "cp-maker cp-aside" : "cp-maker", "", () => {
        maker = p;
        modelFilter.value = "";
        positions.model = Math.max(0, optionsFor("model").findIndex(o => !o.provider && o.id === facts?.model?.current));
        paint();
      });
      el.append(make("i", "cp-letter", {codex: "X"}[p] || name[0]), make("span", "cp-maker-name", name));
      el.setAttribute("role", "tab");
      el.setAttribute("aria-selected", String(on));
      el.setAttribute("aria-label", name + roomLeft(p));
      el.setAttribute("data-hint", "none");
      el.title = name + roomLeft(p);
      el.tabIndex = p === shownNow ? 0 : -1;
      return el;
    })];
  }
  function roomLeft(p) {
    if (aside(p)) return ", workers and reviews only";
    const mine = quotas.filter(q => q.provider === p);
    const least = mine.length === 1 && !mine[0].stale && !mine[0].err ?
      Math.min(...(mine[0].rows || []).filter(r => !r.otherModel && r.percentLeft >= 0 && !(Date.parse(r.resetsAt) <= Date.now())).map(r => r.percentLeft)) : Infinity;
    return Number.isFinite(least) ? ", " + Math.floor(least) + "% of the limit left" : "";
  }

  function choices(kind) {
    const reason = why(kind);
    if (reason) return [make("p", "", reason)];
    const options = optionsFor(kind);
    if (kind === "model" && aside(maker) && !modelFilter.value.trim()) return [make("p", "", names[maker] + ": workers and reviews only. Another engine leads this conversation.")];
    if (!options.length) return [make("p", "", "No matching models.")];
    const c = facts?.[kind] || {}, list = make("div", "cp-list cp-list-" + kind);
    list.setAttribute("data-choice", kind);
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", kinds[kind]);
    list.tabIndex = 0;
    const at = positions[kind] = Math.min(positions[kind], options.length - 1);
    list.setAttribute("aria-activedescendant", "cp-" + kind + "-" + at);
    options.forEach((o, i) => {
      const el = make("div", "cp-row" + (i === at ? " cp-at" : ""));
      el.id = "cp-" + kind + "-" + i;
      el.setAttribute("role", "option");
      const used = !o.provider && o.id === c.current;
      el.setAttribute("aria-selected", String(used));
      if (!online || !owner || o.forbidden) el.setAttribute("aria-disabled", "true");
      el.append(make("strong", "", o.name || o.id));
      const next = setting?.kind === kind && setting.option === o.id;
      if (next) el.setAttribute("data-next", "");
      if (o.forbidden) el.append(make("span", "cp-meaning", "Not available: " + o.forbidden));
      else if (o.meaning || o.provider && modelFilter.value.trim()) el.append(make("span", "cp-meaning", [modelFilter.value.trim() && names[o.provider || provider], o.meaning].filter(Boolean).join(" · ")));
      if (used) {
        // It draws itself when the choice is new, not each time the list is shown.
        const tick = make("span", ticked[kind] && ticked[kind] !== o.id ? "cp-of cp-drawn" : "cp-of");
        ticked[kind] = o.id;
        tick.append(icon("m3 8.4 3.2 3.2L13 4.8"), make("span", "cp-word", c.chosenBy === "owner" ? "in use, chosen by you" : "in use"));
        el.append(tick);
      }
      el.addEventListener("click", () => {
        if (!dialog.open || !dialog.contains(el)) return;
        positions[kind] = i;
        choose(kind, o);
      });
      list.append(el);
    });
    return [list];
  }

  // stay keeps the window open: the thinking is tried out in it.
  // The window of the model stays: its thinking level is the next choice there.
  async function choose(kind, option, stay = kind === "model") {
    if (!owner || !online || option.forbidden) return paint();
    const c = facts?.[kind] || {};
    if (!stay) {
      close();
      input.focus();
    }
    // One request at a time. A pick in the meantime goes out next, so that a
    // level and then a model take two clicks and no waiting.
    if (setting) {
      waiting = {kind, option, conversation};
      return draw();
    }
    if (!option.provider && option.id === c.current && c.chosenBy === "owner") return;
    const mine = setting = {kind, conversation, generation: facts?.generation, option: option.id, other: option.provider};
    said.textContent = "";
    draw();
    const answer = await request({action: kind, value: option.id, ...(option.provider && {provider: option.provider})});
    if (disposed || setting !== mine) return;
    if (answer.status !== "done") {
      setting = null;
      said.textContent = kinds[kind] + " not changed. " + answer.text;
      draw();
      return following();
    }
    // What is shown comes from the provider, never from the pick.
    mine.now = answer.current || "";
    // The change of the engine is told in Marshal's own words.
    said.textContent = mine.now === option.id || !mine.now && !mine.other ? "" :
      mine.other ? answer.text || "" : who() + " did not take it and uses " + mine.now + ".";
    settle();
    draw();
  }
  function settle() {
    if (!setting || setting.now === undefined) return;
    // The answer can come before the first facts of the new engine's conversation.
    if (setting.other && (!facts || setting.other !== provider)) return;
    const c = facts?.[setting.kind];
    if (!facts || setting.generation !== facts.generation || !setting.now || c.current === setting.now) {
      setting = null;
      following();
    }
  }
  // The levels of the model before are not always those of the new one.
  const optionsOf = next => next.option.provider || facts?.[next.kind]?.options?.some(o => o.id === next.option.id);
  function following() {
    const next = waiting;
    waiting = null;
    if (next?.conversation === conversation && optionsOf(next)) choose(next.kind, next.option, true);
  }

  // What is left of the limits of the account this conversation uses, as the
  // Board's last frame has it; "" while that account's limits are not known.
  function accountLimits() {
    const mine = quotas.filter(q => q.provider === provider);
    const quota = mine.length > 1 ? facts?.account && mine.find(q => q.email === facts.account) : mine[0];
    if (!quota || facts?.account && quota.email && quota.email !== facts.account) return "";
    const lines = (quota.rows || []).filter(r => !r.otherModel).flatMap(r => {
      const left = r.exactLeft ?? r.percentLeft, reset = Date.parse(r.resetsAt);
      // After the reset the old figure says nothing.
      if (!(left >= 0) || reset <= Date.now()) return [];
      return [(r.label || [r.family, r.window].filter(Boolean).join(" ")) + ": " + (left > 0 && left < 1 ? "less than 1" : Math.floor(left)) + "% left" +
        (Number.isFinite(reset) ? ", resets " + new Date(reset).toLocaleString([], {month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23"}) : "")];
    });
    if (lines.length && (quota.stale || quota.err)) lines.push("This is an older reading.");
    return lines.join("\n");
  }

  function everything() {
    const list = make("dl", "cp-about");
    // What nothing is known about is named once, in the last row.
    const unknown = [];
    const row = (name, value) => {
      if (value === "Not known yet.") unknown.push(name);
      else if (value !== undefined) list.append(make("dt", "", name), make("dd", "", value));
    };
    const known = value => value || "Not known yet.";
    const offers = can => can === true ? "Yes." : can === false ? who() + " does not offer it." : "Not known yet.";
    const f = facts || {}, can = f.can || {};
    const pickable = kind => [chosen(kind) && chosen(kind) + (f[kind].chosenBy === "owner" ? " (chosen by you)" : ""),
      kept(kind) && kept(kind) + " (chosen by you, in force since the start)"].filter(Boolean).join(" · ") || why(kind) || "Not known yet.";
    row("Provider", (provider ? who() : "Not known yet.") + (f.cliVersion ? " " + f.cliVersion : ""));
    row("Connection", !f.connection ? undefined : f.connection === "direct" ? "Marshal's own connection." : "Over the ACP adapter " + f.connection.replace(/^ACP /, "") + ".");
    row("Title", f.title || undefined);
    row("Signed in", f.signedIn === true ? "Yes." : f.signedIn === false ? "No. Limits shows how to sign in." : "Not known yet.");
    row("Account", known(f.account));
    row("Plan", known(f.plan));
    row("Account limits", known(accountLimits()));
    row("Folder", known(place?.folder));
    row("Branch", known(place?.branch));
    for (const kind of Object.keys(kinds)) row(kinds[kind], pickable(kind));
    const c = f.context;
    row("Context", c && c.used != null ? c.used.toLocaleString("en-US") + (c.size ? " of " + c.size.toLocaleString("en-US") : "") + " tokens" : "Not known yet.");
    const u = f.usage;
    row("Last answer", u && u.outputTokens != null ? u.outputTokens.toLocaleString("en-US") + " tokens" + (u.modelTime ? " in " + (u.modelTime / 1000).toFixed(1) + " s" : "") : "Not known yet.");
    row("Commands", f.commands ? f.commands.length ? f.commands.length + "." : who() + " does not offer any here." : "Not known yet.");
    row("Files", "Type @ to name a file of the project.");
    row("Pictures", offers(can.pictures));
    row("Stop a turn", can.stop === true ? "Yes: Esc, or the stop button." : offers(can.stop));
    row("Add to a running turn", can.steer === false ? who() + " does not offer it. Your message waits for its turn." : offers(can.steer));
    row("Asks before it acts", offers(can.permission));
    row("Questions with choices", offers(can.question));
    row("Continue later", offers(can.resume));
    row("Copy the conversation", offers(can.copy));
    row("Compact", offers(can.compact));
    const items = (values, text) => values ? values.length ? values.map(text).join("\n") : "None." : "Not known yet.";
    row("To-do list", items(f.todo, t => t.step + (t.state ? " (" + t.state.replace(/_/g, " ") + ")" : "")));
    row("Helpers", items(f.helpers, h => h.name + (h.state ? " (" + h.state + ")" : "")));
    row("Tool servers", items(f.toolServers, t => t.name + ": " + (t.connected === true ? "connected" : t.connected === false ? "failed" : "not known")));
    if (unknown.length) list.append(make("dt", "", "Not known yet"), make("dd", "", unknown.join(", ")));
    return [list];
  }

  makers.addEventListener("keydown", e => {
    const step = {ArrowDown: 1, ArrowUp: -1}[e.key], all = [...makers.querySelectorAll("button")];
    if (!step || !all.length) return;
    e.preventDefault();
    all[(all.indexOf(document.activeElement) + step + all.length) % all.length].click();
  });
  dialog.addEventListener("cancel", e => { e.preventDefault(); close(); });
  dialog.addEventListener("click", e => { if (e.target === dialog) close(); });
  dialog.addEventListener("keydown", e => {
    if (e.isComposing || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    if (e.key === "Escape") {
      e.preventDefault();
      return close();
    }
    if (e.target === modelFilter && e.key === "ArrowDown") {
      e.preventDefault();
      dialog.querySelector(".cp-list-model")?.focus();
      return;
    }
    const kind = e.target.getAttribute("data-choice");
    if (kind === "level") return;
    // Typing on the list searches it.
    if (kind === "model" && e.key.length === 1 && e.key !== " " && !seek.hidden) return modelFilter.focus();
    const options = optionsFor(kind), at = positions[kind];
    if (!options?.length || e.target.getAttribute("role") !== "listbox") return;
    const to = {ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: options.length - 1}[e.key];
    if (to !== undefined) {
      e.preventDefault();
      positions[kind] = (to + options.length) % options.length;
      paint();
    } else if (e.key === "Enter" && !e.repeat) {
      e.preventDefault();
      choose(kind, options[at]);
    }
  });

  // Conversation options and the summary shown in Functions.

  // A new value takes the place of the old one with a short fade.
  function change(el, text) {
    if (el.textContent === text) return;
    const known = el.textContent && text !== "setting…";
    el.textContent = text;
    el.className = "cp-value";
    if (!known || document.hidden) return;
    void el.offsetWidth;
    el.className = "cp-value cp-new";
  }

  let mode = "", statusPct = null;
  function contextPercent() {
    const c = facts?.context;
    return Number.isFinite(c?.used) && c.used >= 0 && c.size > 0 ? Math.round(100 * c.used / c.size) : null;
  }

  function draw() {
    const full = contextPercent() ?? statusPct;
    // The first ones stay longest when there is no room.
    const parts = [
      provider ? who() + " " + (facts?.cliVersion || "version ?") : "Provider ?",
      "context " + (full === null ? "?" : full + "%"),
      place?.folder || "folder ?", place?.branch || "branch ?",
      facts?.signedIn === false ? "not signed in" : facts?.plan || "",
      facts?.account || "", facts?.connection || ""
    ];
    const writes = owner && !!input.value.trim() && !/^\s*\//.test(composer.text()) && !pictures.length;
    const labels = Object.keys(kinds).map(kind => {
      // What is not known takes no room beside the box.
      const unknown = kind === "model" ? "Model" : inForce(kind) || !facts?.[kind]?.options?.length ? "" : kind === "mode" ? "Mode" : "Thinking";
      return [kind, setting?.kind === kind ? "setting…" : inForce(kind) || unknown];
    });
    const key = JSON.stringify([parts, dirty, setting?.kind, setting?.option, owner, online, labels, running(), facts?.can?.steer, writes]);
    if (key !== drawnBar) {
      tell();
      drawnBar = key;
      line.replaceChildren(...parts.map((text, i) => {
        if (!text) return null;
        const el = make("span", i === 1 && full >= 85 ? "cp-full" : i === 1 && full >= 60 ? "cp-filling" : "");
        const part = ["provider", "context", "folder", "branch", "plan", "account", "connection"][i];
        if (partIcons[part]) el.append(icon(...partIcons[part]));
        el.append(document.createTextNode?.(text) || make("span", "", text));
        el.setAttribute("data-part", part);
        if (part === "branch" && dirty) el.append(make("span", "cp-dirty", "?" + dirty));
        return el;
      }).filter(Boolean), icon("M8 14.2A6.2 6.2 0 1 0 8 1.8a6.2 6.2 0 0 0 0 12.4ZM8 7.4v3.4M8 5.1v.1"));
      line.setAttribute("aria-label", "About this conversation: " + parts.filter(Boolean).join(", "));
      for (const [kind, now] of labels) {
        change(value[kind], now);
        const next = setting?.kind === kind && facts?.[kind]?.options?.find(o => o.id === setting.option);
        // The words on the way, for the eye. A screen reader hears "setting…".
        if (next) pick[kind].setAttribute("data-next", next.name || next.id);
        else pick[kind].removeAttribute("data-next");
        pick[kind].setAttribute("aria-label", kinds[kind] + ": " + (setting?.kind === kind || inForce(kind) ? now : "not known yet"));
        if (kind !== "model") pick[kind].hidden = !now;
        pick[kind].disabled = !online;
      }
      const levels = facts?.level?.options || [], level = levels.findIndex(o => o.id === facts.level.current);
      ring.style.setProperty?.("--rest", levels.length && level >= 0 ? String(1 - (level + 1) / levels.length) : "1");
      picture.hidden = !owner;
      picture.disabled = !online;
      add.hidden = !(running() && facts.can?.steer === true && writes);
      add.disabled = !online;
    }
    paint();
  }

  // What the host noted about this conversation, for example a file that did not
  // go out with the message. Warnings about the computer have their own place.
  function drawNotes() {
    const own = (facts?.signals?.warnings || []).filter(w => w.rule === "message-files" || w.rule === "rule-refused" || w.rule.startsWith("choice-"));
    const key = JSON.stringify(own);
    if (key === drawnNotes) return;
    drawnNotes = key;
    notes.replaceChildren(...own.map(w => make("p", "cc-reason", [w.reason, w.reading, w.suggestion && w.suggestion + "."].filter(Boolean).join(" "))));
  }

  // Whether the frame belongs to the change to another engine that was chosen
  // here: the conversation before it, one that has no facts yet, or the new one.
  function follows(frame) {
    const now = frame?.conversation;
    return !!setting?.other && (!now?.facts?.provider || now.id === conversation || now.facts.provider === setting.other);
  }

  function update(frame, state) {
    const now = frame?.conversation;
    online = !!frame;
    if (!frame) {
      shut();
      drawnBar = "";
      draw();
      return state;
    }
    if ((now?.id || "") !== conversation) {
      // Another engine can answer in a conversation of its own. The window in
      // which it was chosen stays for its thinking level.
      // Its facts can come later than the conversation.
      const chosen = follows(frame);
      conversation = now?.id || "";
      waiting = place = unsure = left = null;
      hinted = "";
      asked = 0;
      if (chosen) setting.conversation = conversation;
      else {
        setting = null;
        said.textContent = "";
      }
      shut();
      if (!chosen) close();
    }
    facts = now?.facts || null;
    provider = (facts?.provider || frame.marshal?.provider || "").trim().toLowerCase();
    owner = !!frame.act;
    quotas = frame.limits || [];
    engines = {...frame.settings?.engines, ...frame.settings?.talked}; // what it offered when it talked comes first
    dirty = frame.console?.status?.repository?.dirty || 0;
    mode = frame.console?.mode || "";
    const pct = frame.console?.status?.contextPct;
    statusPct = Number.isFinite(pct) && pct >= 0 && pct <= 100 ? pct : null;
    most = frame.act?.sayMax || 0;
    above.hidden = bar.hidden = more.hidden = said.hidden = notes.hidden = !conversation;
    if (!conversation) {
      add.hidden = true;
      return state;
    }
    // The agent can have changed the branch.
    if (!place && !placing || wasRunning && !running()) here();
    wasRunning = !!running();
    settle();
    draw();
    drawDoing();
    drawNotes();
    const list = JSON.stringify(facts?.commands || null);
    if (list !== listed) {
      listed = list;
      if (document.activeElement === input && input.value.startsWith("/")) look();
    }
    state.contextPct = contextPercent() ?? statusPct;
    if (contextPercent() !== null) state.contextWindow = facts.context.size;
    catalog = state;
    if (owner) {
      state.commands = lines;
      state.terminalCommands = () => (place?.names || []).filter(name =>
        !place.commands?.some(command => word(command.line) === name.toLowerCase()));
    }
    state.pickers = () => [
      ...Object.keys(kinds).map(kind => [kinds[kind], pick[kind]]),
      ["About this conversation", line],
      ...(owner && facts?.can?.pictures !== false ? [["Add a picture", picture]] : [])
    ].filter(([, control]) => !control.disabled && !control.hidden);
    state.key = owner ? key : null;
    state.streaming = !!running();
    state.stop = owner && running() && facts.can?.stop !== false ? stop : null;
    return state;
  }

  const onInput = e => {
    // The page itself put an earlier message or a draft there: no menu for it.
    left = e?.recalled ? input.value.slice(0, input.selectionStart) : null;
    look();
    draw();
  };
  const onCaret = e => { if (e.type === "click" || /^(Arrow(Left|Right)|Home|End)$/.test(e.key)) look(); };
  const onBlur = () => shut();
  const onPaste = e => {
    const files = [...(e.clipboardData?.files || [])];
    // Text that was copied together with a picture of itself is text.
    if (!conversation || !files.some(f => f.type.startsWith("image/")) || e.clipboardData.getData("text/plain")) return;
    e.preventDefault();
    keep(files);
  };
  const onDrag = e => { if (conversation && [...(e.dataTransfer?.types || [])].includes("Files")) e.preventDefault(); };
  const onDrop = e => {
    onDrag(e);
    if (conversation && e.dataTransfer?.files?.length) keep([...e.dataTransfer.files]);
  };
  input.addEventListener("input", onInput);
  input.addEventListener("keyup", onCaret);
  input.addEventListener("click", onCaret);
  input.addEventListener("blur", onBlur);
  input.addEventListener("paste", onPaste);
  composer.element.addEventListener("dragover", onDrag);
  composer.element.addEventListener("drop", onDrop);
  file.addEventListener("change", () => { keep([...file.files]); file.value = ""; });

  return {update, take, follows, dispose() {
    disposed = true;
    shut();
    close();
  }};
}

// The pictures of the message box in this browser, for this tab. Without the
// browser's database they last as long as the page.
createConsoleProvider.pictureStore = function () {
  "use strict";
  let tab, last = Promise.resolve();
  try {
    if (typeof indexedDB === "undefined") return null;
    tab = sessionStorage.getItem("marshal-board-tab");
    if (!tab) sessionStorage.setItem("marshal-board-tab", tab = Date.now().toString(36) + Math.random().toString(36).slice(2));
  } catch { return null; }
  const day = 24 * 3600 * 1000;
  const done = request => new Promise((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
  async function open() {
    const request = indexedDB.open("marshal-board-pictures", 1);
    request.onupgradeneeded = () => request.result.createObjectStore("tabs");
    return done(request);
  }
  // One after another, so that an older list never replaces a newer one.
  function use(work) {
    return last = last.then(async () => {
      const db = await open();
      try { return await work(db.transaction("tabs", "readwrite").objectStore("tabs")); } finally { db.close(); }
    }).catch(() => null);
  }
  return {
    load: () => use(async tabs => {
      const [keys, all] = await Promise.all([done(tabs.getAllKeys()), done(tabs.getAll())]);
      keys.forEach((key, i) => { if (key !== tab && !(Date.now() - all[i].at < day)) tabs.delete(key); });
      return all[keys.indexOf(tab)]?.files;
    }),
    save: files => use(tabs => done(files.length ? tabs.put({at: Date.now(), files}, tab) : tabs.delete(tab)))
  };
};
