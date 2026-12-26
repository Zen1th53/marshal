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
        label(who, text);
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
        ...(turn.swap ? [["Swap", {action: "swap"}, turn.swapSays]] : [])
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
    return {name, presses, below, nameOf, columns};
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
    const who = button("cp-who", "", () => act.openWho(who)), choices = {};
    who.setAttribute("aria-haspopup", "dialog");
    for (const one of ["both", "lead", "second"]) {
      choices[one] = button("cp-who-one", "", () => act.who(one));
    }
    choices.both.textContent = "to both";

    // In the model window: whose model is chosen there, and the way to one or two.
    const tabs = make("div", "cp-seats"), seats = {};
    for (const one of ["lead", "second"]) {
      seats[one] = button("cp-seat", "", () => act.seat(one));
      tabs.append(seats[one]);
    }
    const swap = button("cp-seat-act", "Swap", () => act.send({action: "swap"}));
    swap.title = "The second leads from the next message on";
    const remove = button("cp-seat-act", "Remove the second model", () => act.send({action: "second", value: "remove"}));
    tabs.append(swap, remove);
    const more = make("div", "cp-adding"), add = button("cp-add", "Add a second model", () => act.send({action: "second", value: "add"}));
    add.title = "It answers beside the first one and only advises";
    const says = make("p", "cp-hint");
    more.append(add, says);

    function put(el, text) { if (el.textContent !== text) el.textContent = text; }
    const called = (list, id, name) => list?.find(o => o.id === id)?.name || name?.(id) || id || "";

    // state: {facts, usable, online, picked, seat, setting}
    function update({facts, usable, online, picked, seat, setting}) {
      const s = facts?.second, model = s && called(s.model.options, s.model.current, id => s.model.name || names()?.modelName(id)), level = s && called(s.level.options, s.level.current, names()?.levelName);
      chip.hidden = who.hidden = tabs.hidden = !s;
      const adds = !s && facts?.adds;
      // Where no engine can be the second, the reason stands there instead of the button.
      more.hidden = !!s || !(facts?.can?.two || adds?.says) || !usable;
      add.hidden = !facts?.can?.two;
      put(add, "Add a second model" + (adds?.model ? ": " + adds.model : ""));
      put(says, adds?.says || "");
      says.hidden = !adds?.says;
      if (!s) return;
      const engine = names()?.engineName(s.provider) || s.provider;
      for (const [kind, words] of [["model", model || engine], ["level", level]]) {
        const {pick} = value[kind];
        put(value[kind], setting === kind ? "setting…" : words);
        pick.hidden = !words && setting !== kind;
        pick.disabled = !online;
        pick.setAttribute("aria-label", (kind === "model" ? "Second model: " + engine + " " : "Thinking level of the second model: ") + (words || "not known yet"));
      }
      const lead = called(facts.model?.options, facts.model?.current, id => facts.model?.name || names()?.modelName(id));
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
      put(seats.lead, "Lead: " + (lead || facts.leads));
      put(seats.second, "Second: " + (model || engine));
      for (const one of Object.keys(seats)) seats[one].setAttribute("aria-pressed", String((seat || "lead") === one));
      swap.disabled = remove.disabled = !usable;
    }
    return {chip, who, recipients: Object.values(choices), tabs, more, update};
  }

  return Object.freeze({thread, controls, nameOf});
})();
