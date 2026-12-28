// The parts of the page for two models in one conversation: the lead, which is the
// Marshal of it, and the second, which only advises. With one model none of them is
// on the page. Every text is written with textContent.
//
// consolePair.thread(node, label, press) draws what stands in the conversation: whose
// reply it is, with a button of its own to stop it, and the presses below a reply.
// consolePair.controls(make, button, act) draws what stands beside the message box and
// in the model window. press and act carry out one press.
globalThis.consolePair = (() => {
  "use strict";
  const names = () => globalThis.consoleNames;
  const nameOf = turn => [names()?.engineName(turn.engine) || turn.engine, names()?.modelName(turn.model) || turn.model].filter(Boolean).join(" / ");
  const modelOf = turn => names()?.modelName(turn.model) || turn.model || names()?.engineName(turn.engine) || turn.engine;
  // The second click of a double-click is no second press.
  const once = f => event => { if (!(event?.detail > 1)) f(); };

  function thread(node, label, press) {
    // The name over a reply. It stands there from the first moment on.
    function name() {
      const row = node("li", "ct-time ct-voice"), who = node("b", "ct-voice-name"), role = node("span", "ct-voice-role"), stop = node("button", "ct-copy ct-voice-stop", "Stop");
      let of, pressed = false;
      const end = () => press()?.(stop, {action: "stop", value: of.role});
      stop.type = "button";
      // The words above it grow while it is pressed, and a click that ends beside the
      // button would be none. So it stops when the mouse goes down.
      stop.addEventListener("pointerdown", event => {
        pressed = event.button === 0 && event.pointerType !== "touch" && !stop.disabled;
        if (pressed) end();
      });
      stop.addEventListener("click", event => {
        const done = pressed && event.detail;
        pressed = false;
        if (!done) once(end)(event);
      });
      row.append(who, role, stop);
      return {row, button: stop, text: () => who.textContent + " " + role.textContent, render(text, state, grows, data) {
        of = data;
        label(who, data.name || text);
        who.title = text;
        label(role, data.role === "lead" ? "leads" : "advises");
        stop.hidden = !data.runs || !press();
        stop.setAttribute("aria-label", "Stop " + text);
      }};
    }
    // The buttons below a reply: words, and what each of them sends.
    function presses() {
      const row = node("li", "ct-time ct-help ct-presses");
      let drawn = "";
      return {row, text: () => row.textContent, render(text, state, grows, all) {
        const key = JSON.stringify([all, !!press()]);
        if (key === drawn) return;
        drawn = key;
        row.replaceChildren(...(press() ? all : []).flatMap(([words, body, says]) => {
          const el = node("button", "ct-open", words);
          el.type = "button";
          el.addEventListener("click", once(() => press()?.(el, body)));
          return says ? [el, node("span", "ct-says", says)] : [el];
        }));
      }};
    }
    // What can be pressed below a reply.
    function below(turn) {
      return [
        ...(turn.alone ? [["Go on with " + turn.alone.name + " only", {action: "alone", value: turn.alone.who}]] : []),
        ...(turn.act ? [["Let the lead act on this", {action: "act-on", turn: turn.id}]] : []),
        ...(turn.swap ? [["Swap", {action: "swap"}, turn.swapSays && "If you swap: " + turn.swapSays]] : [])
      ];
    }
    function columns() {
      const pair = {row: node("li", "ct-pair")};
      for (const role of ["lead", "second"]) {
        const box = node("section", "ct-column ct-" + role + "-column"), list = node("ol", "ct-list");
        box.append(list);
        pair.row.append(box);
        pair[role] = {box, list, pair};
      }
      return pair;
    }
    return {name, presses, below, nameOf, modelOf, columns};
  }

  function controls(make, button, act) {
    // The second model beside the lead, as the same kind of chip.
    const chip = make("span", "cp-pair cp-two"), value = {};
    for (const kind of ["model", "level"]) {
      const el = button("cp-pick cp-pick-" + kind, "", () => act.open(kind, el));
      el.setAttribute("aria-haspopup", "dialog");
      el.append(value[kind] = make("span", "cp-value"));
      chip.append(el);
      value[kind].pick = el;
    }
    const off = button("cp-two-off", "×", () => act.send({action: "second", value: "remove"}));
    off.title = "Remove the model that advises";
    off.setAttribute("aria-label", off.title);
    chip.append(off);
    const who = button("cp-who", "", () => act.openWho(who)), choices = {};
    who.setAttribute("aria-haspopup", "dialog");
    for (const one of ["both", "discuss", "lead", "second"]) {
      choices[one] = button("cp-who-one", "", () => act.who(one));
    }
    choices.both.textContent = "with the adviser";
    choices.discuss.textContent = "discuss with the adviser";
    choices.discuss.title = "For this message only: they discuss it before anything is changed";

    const heading = make("div", "cp-adviser");
    heading.append(button("cp-back", "← Back", () => act.seat(false)), make("strong", "", "Choose the model that advises"));
    const more = make("div", "cp-adding");
    const add = button("cp-add", "", () => act.seat(true));
    const swap = button("cp-seat-act", "Swap", () => act.send({action: "swap"}));
    swap.title = "The second leads from the next message on";
    const remove = button("cp-seat-act", "remove", () => act.send({action: "second", value: "remove"}));
    remove.setAttribute("aria-label", "Remove the model that advises");
    const says = make("p", "cp-hint");
    more.append(add, remove, swap, says);

    function windowFor(facts, usable, seat) {
      const s = facts?.second, adds = !s && facts?.adds;
      heading.hidden = !seat;
      more.hidden = !!seat || !usable || !(s || facts?.can?.two || adds?.says);
      add.hidden = !s && !facts?.can?.two;
      put(add, s ? "Advises: " + (value.model.textContent || s.name) + " · change" : "+ Add a model that advises");
      swap.hidden = remove.hidden = !s;
      put(says, adds?.says || "");
      says.hidden = !adds?.says;
    }

    function put(el, text) { if (el.textContent !== text) el.textContent = text; }
    const called = (list, id, name) => list?.find(o => o.id === id)?.name || name?.(id) || id || "";

    // state: {facts, usable, online, picked, setting}
    function update({facts, usable, online, picked, setting}) {
      const s = facts?.second, model = s && (s.model.name || called(s.model.options, s.model.current, names()?.modelName)), level = s && called(s.level.options, s.level.current, names()?.levelName);
      chip.hidden = who.hidden = !s;
      if (!s) return;
      const engine = names()?.engineName(s.provider) || s.provider;
      for (const [kind, words] of [["model", model || engine], ["level", level]]) {
        const {pick} = value[kind];
        put(value[kind], setting === kind ? "setting…" : words);
        pick.hidden = !words && setting !== kind;
        pick.disabled = !online;
        pick.setAttribute("aria-label", (kind === "model" ? "Second model: " + engine + " " : "Thinking level of the second model: ") + (words || "not known yet"));
      }
      off.disabled = !usable;
      const lead = facts.model?.name || called(facts.model?.options, facts.model?.current, names()?.modelName);
      put(choices.lead, "only " + (lead || "lead"));
      put(choices.second, "only " + (model || "second"));
      const selected = picked || facts.who || "both";
      put(who, choices[selected].textContent);
      who.title = who.textContent;
      who.disabled = !usable;
      for (const one of Object.keys(choices)) {
        choices[one].setAttribute("aria-pressed", String(selected === one));
        choices[one].disabled = !usable;
      }
    }
    return {chip, who, recipients: Object.values(choices), heading, more, windowFor, update};
  }

  return Object.freeze({thread, controls, nameOf});
})();
