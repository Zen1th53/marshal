// The saved copies of what Marshal keeps for this project, at the end of Settings.
// What cannot be taken back asks once more in its own place.
import {make, press} from "./console-places.js";

const size = n => n >= 1e9 ? +(n / 1e9).toFixed(1) + " GB" : n >= 1e6 ? +(n / 1e6).toFixed(1) + " MB" : Math.max(1, Math.round(n / 1e3)) + " KB";
const when = at => new Date(at).toLocaleString(undefined, {year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23"});

export function createConsoleCopies(board) {
  const root = make("section", "cs-section"), picker = make("input", null, null, {type: "file", "aria-label": "A copy from a file"});
  picker.hidden = true;
  let state = null, offline = false, drawn = "", sure = "", said = {id: "", text: ""}, waits = false;
  const act = (b, action, id) => board.press(b, "copies", action, {id});
  const note = (id, text) => { said = {id, text}; draw(); };

  async function down(copy) {
    note(copy.id, "The file is being made…");
    const text = await board.save("/api/places/copies?what=file&id=" + encodeURIComponent(copy.id), "marshal-copy.bin");
    note(copy.id, text || "Your browser has the file.");
  }
  picker.onchange = async () => {
    const file = picker.files?.[0];
    picker.value = "";
    if (!file || waits) return;
    waits = true;
    note("", "The file is being read…");
    const answer = await board.send("/api/copies", file).catch(() => null);
    waits = false;
    note("", answer?.status === "done" ? "The copy is in the list." : answer?.text || "Marshal is not answering.");
  };

  function row(copy, can) {
    const li = make("li"), acts = make("div", "cs-acts");
    li.append(make("b", "", when(copy.made)), make("span", "", [copy.name, size(copy.size)].filter(Boolean).join(" · ")));
    if (copy.safety) li.append(make("small", "", "Made by itself before another copy was brought back"));
    else if (!copy.same) li.append(make("small", "", "Of another project"));
    const ask = (action, words, yes, no) => {
      acts.append(make("span", "", words), press(yes, b => { sure = ""; return act(b, action, copy.id).then(() => draw(true)); }, "cs-quiet"), press(no, () => { sure = ""; draw(); }, "cs-quiet"));
    };
    if (sure === "restore/" + copy.id) ask("restore", "What Marshal keeps now is saved as a copy first. Your own files stay as they are.", "Yes, bring it back", "Leave it");
    else if (sure === "remove/" + copy.id) ask("remove", "It cannot be brought back.", "Remove for good", "Keep it");
    else {
      const add = (is, name, click) => { if (is) acts.append(press(name, click, "cs-quiet", {"aria-label": name + ": " + when(copy.made)})); };
      add(can.restore, "Bring it back", () => { sure = "restore/" + copy.id; draw(); });
      add(can.check, "Check it", b => act(b, "check", copy.id).then(d => { if (d) note(copy.id, "It is whole."); }));
      add(can.open, "Save it as a file", () => down(copy));
      add(can.remove, "Remove", () => { sure = "remove/" + copy.id; draw(); });
    }
    li.append(acts);
    if (said.id === copy.id && said.text) li.append(make("small", "", said.text, {role: "status"}));
    return li;
  }

  function draw(anew) {
    const key = JSON.stringify([state, offline, sure, said, waits]);
    if (key === drawn && !anew) return;
    drawn = key;
    root.hidden = !state?.ready;
    root.replaceChildren();
    if (root.hidden) return;
    const can = offline ? {} : state.can || {}, list = make("ul", "cs-changes"), foot = make("div", "cs-acts");
    root.append(make("h2", "", "Saved copies"), make("p", "cs-lead", "A copy holds what Marshal keeps for this project, such as conversations, memory and the map. Your own files are not in it."));
    if (state.then) root.append(make("p", "cs-note cs-warn", state.then, {role: "status"}));
    if (state.trouble) root.append(make("p", "cs-note cs-bad", state.trouble, {role: "status"}));
    list.append(...(state.copies || []).map(copy => row(copy, can)));
    if (list.children.length) root.append(list);
    else if (state.loaded && !state.trouble) root.append(make("p", "cs-none", "There is no copy yet."));
    if (state.unreadable) root.append(make("p", "cs-none", state.unreadable === 1 ? "One copy cannot be read." : state.unreadable + " copies cannot be read."));
    if (can.save) foot.append(press("Save a copy now", b => act(b, "save", "").then(d => { if (d) note("", "The copy is in the list."); }), "cv-act"));
    if (can.take) {
      const take = press("Add a copy from a file", () => picker.click(), "cv-act quiet");
      take.disabled = waits;
      foot.append(take, picker);
    }
    if (!said.id && said.text) foot.append(make("small", "", said.text, {role: "status"}));
    if (foot.children.length) root.append(foot);
  }

  return {element: root, update(frame, view) { state = frame.places?.copies; offline = !!view.offline; draw(); }};
}
