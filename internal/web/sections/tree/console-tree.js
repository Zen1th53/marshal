// Only the current project snapshot owns a card. Repeated frames leave the
// reader's disclosure, focus and unfinished branch description alone.
import {sectionDraft, make, press} from "./console-places.js";

export function mountTree(slot, map, send, open, focus) {
  let version, key, grow, progress, changing, folded = false, shown = false;
  const hint = make("p", "tree-note", "Your next message below changes the plan.", {role: "status"});
  // page tells whether a conversation stands over the card, and whether a question that is
  // answered first does. On the page of the map it tells whether the project has none yet.
  function update(state, folder, message, page) {
    version = state?.Version;
    const asks = state && (state.Question || state.Plan || state.Suggestion || state.Offer.Show || state.Failure || state.Running || state.Progress || message);
    const folds = !!page?.talking && (page.under || !asks);
    const next = JSON.stringify([folder, folds, !!page?.unmapped, message, state?.Running ? {...state, Version: undefined, Progress: undefined} : state?.Version]);
    if (next === key) {
      if (progress && progress.textContent !== state.Progress) progress.textContent = state.Progress;
      return;
    }
    const previous = slot.querySelector(".tree-card input");
    const focused = previous && document.activeElement === previous;
    const saved = sectionDraft(folder, "tree", "branch");
    progress = null;
    key = next;
    slot.replaceChildren();
    grow = null;
    if (folds !== folded) [folded, shown] = [folds, !!focused];
    if (!state) return;
    const {Offer: offer, Study: study, Plan: plan, Question: q, Suggestion: branch, Chosen: chosen} = state;
    if (plan?.Text !== changing) changing = undefined;
    const card = make("section", "tree-card", null, {"aria-label": "Project tree"});
    const error = make("p", "tree-error", "", {role: "alert"});
    const line = (text, cls) => { if (text) card.append(make("p", cls, text)); };
    function row() {
      const box = make("div", "tree-actions");
      card.append(box);
      return box;
    }
    function action(box, label, kind, fields = {}, first = false) {
      const button = press(label, async (b, event) => {
        if (event?.detail > 1) return;
        const data = typeof fields === "function" ? fields() : fields;
        if (!data) return;
        const answer = await send(b, kind, {version: state.Version, ...data});
        if (answer?.status === "done") {
          if (kind === "suggest" && saved.read()?.text.trim() === data.words) saved.keep(null);
          if (kind === "change") {
            changing = plan.Text;
            error.remove();
            slot.querySelector(".tree-card")?.append(hint);
            hint.scrollIntoView?.({block: "nearest"});
            focus();
          }
        } else {
          error.textContent = answer?.text || "Marshal is not answering.";
          box.after(error);
          error.scrollIntoView?.({block: "nearest"});
        }
      }, first ? "first" : "");
      box.append(button);
      return button;
    }
    function disclose(box, label, lines) {
      const panel = make("div", "tree-details");
      const toggle = press(label, b => {
        if (panel.isConnected) panel.remove();
        else {
          panel.replaceChildren(...lines.map(text => make("p", "", text)));
          box.after(panel);
          if (panel.offsetTop + panel.offsetHeight > card.scrollTop + card.clientHeight) card.scrollTop = box.offsetTop;
        }
        b.setAttribute("aria-expanded", String(panel.isConnected));
      }, "quiet", {"aria-expanded": "false"});
      box.append(toggle);
    }
    if (state.Progress || state.Running) {
      progress = make("p", "tree-progress", state.Progress);
      card.append(progress);
      if (state.Running) action(row(), "Stop", "stop");
    }
    if (q) {
      line(q.Text);
      line(q.Plan);
      line(q.Reason, "tree-note");
      const answers = row();
      for (const c of q.Choices || []) action(answers, c.Label, "answer", {question: q.ID, choice: c.ID});
    }
    if (!state.Running && offer.Show) {
      line(offer.Text);
      const buttons = row();
      action(buttons, offer.Study, "study", {}, true);
      action(buttons, offer.Later, "later");
    }
    // Put off, it waits in the menu of the map. Without a map there is no menu, so it waits here.
    if (map && page?.unmapped && offer.Study && !offer.Show && !study && !state.Running && !state.Progress && !state.Failure) {
      line(offer.Text);
      action(row(), offer.Study, "study");
    }
    if (!state.Running && !offer.Show && (state.Progress || state.Failure) && (map ? offer.Study && !study : offer.Study || study)) {
      action(row(), "Study again", "study");
    }
    let restore;
    if (study && (map || !study.Saved && !state.Running && !branch)) {
      const p = study.Proposal;
      line(p.Summary);
      const buttons = row();
      if (chosen) buttons.append(make("strong", "tree-chosen", "✓ " + chosen));
      if (!state.Running && (!chosen || map)) {
        for (const choice of [p.Choice, p.Leave]) {
          if (choice !== chosen) action(buttons, choice, "choose", {choice}, choice === p.Choice);
        }
      }
      disclose(buttons, p.Ask, [p.Why]);
      disclose(buttons, "Show tree breaks", [...study.Findings || [], ...study.Limits || []]);
      if (map && !state.Running) {
        if (!q && !branch && !state.Failure) {
          const hide = press("Hide study", () => {
            slot.replaceChildren(show);
            show.focus();
          }, "quiet");
          const show = press("Show study", () => {
            slot.replaceChildren(card);
            hide.focus();
          });
          restore = () => { if (show.isConnected) show.click(); };
          buttons.append(hide);
        }
        action(buttons, "Study again", "study");
        if (!state.Stale) buttons.append(press("Open the map", open, "quiet"));
      }
    }
    if (!map && message && state.CanPlan && !plan && !branch && !q && !state.Running) action(row(), "Plan this as a tree", "plan", message);
    if (!map && plan && !state.Running) {
      line(plan.Text);
      const buttons = row();
      action(buttons, plan.Start, "start", {}, true);
      action(buttons, plan.Change, "change");
    }
    if (branch) {
      line(branch.Question);
      const buttons = row();
      if (branch.Choices?.length) {
        for (const c of branch.Choices) action(buttons, c.Label, "father", {choice: c.ID});
      } else action(buttons, branch.Yes, "grow", {}, true);
      action(buttons, branch.No || "Not now", "cancel"); // none of the places may be the right one
      if (branch.Why) disclose(buttons, "Why this way?", [branch.Why]);
    } else if ((map || chosen && study && !study.Saved) && state.CanGrow && !state.Running) {
      const buttons = row(), words = make("input", "", null, {placeholder: "What should the branch do?", "aria-label": "What should the branch do?"});
      const draft = saved.read();
      let part = draft?.part || "", revision = draft?.revision || 0;
      const target = make("strong", "", draft?.name || "");
      words.value = draft?.text || "";
      words.oninput = () => saved.keep(words.value ? {text: words.value, part, revision, name: target.textContent} : null);
      buttons.append(target, words);
      const submit = action(buttons, "Grow a branch", "suggest", () => {
        if (!words.value.trim()) { words.focus(); return null; }
        return {words: words.value.trim(), part, revision};
      });
      grow = (id, name, at) => {
        restore?.();
        revision = at;
        part = id;
        target.textContent = name;
        words.placeholder = "What should grow under " + name + "?";
        words.oninput();
        if (words.value.trim()) submit.click();
        else words.focus();
      };
    }
    line(state.Failure, "tree-error");
    if (state.Stale || study && !study.Saved && !map && !branch && !state.Running) {
      row().append(press("Open the map", open, "quiet"));
    }
    if (state.Failure && !card.querySelector("button")) row().append(press("Ask Marshal", focus, "quiet"));
    if (!card.children.length) return;
    // Nothing but the offer: a map that has the whole window is not covered by it.
    if (offer.Show && !study && !plan && !q && !branch && !state.Progress && !state.Running && !state.Failure) card.classList.add("tree-offer");
    card.append(error);
    if (folds) {
      const what = asks ? "Show the question about the tree" : "Show the project tree";
      const fold = press("", () => { shown = !shown; draw(); }, "cv-act quiet tree-fold");
      const draw = () => {
        card.hidden = !shown;
        fold.textContent = shown ? what.replace("Show", "Hide") : what;
        fold.setAttribute("aria-expanded", String(shown));
      };
      draw();
      slot.append(fold);
    }
    slot.append(card);
    if (focused) {
      const input = card.querySelector("input");
      input?.focus({preventScroll: true});
      input?.setSelectionRange?.(previous.selectionStart, previous.selectionEnd);
    }
    if (changing) {
      card.append(hint);
      hint.scrollIntoView?.({block: "nearest"});
    }
  }
  return {update, grow: (...args) => grow?.(...args), study: button => send(button, "study", {version})};
}
