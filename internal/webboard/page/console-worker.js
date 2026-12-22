// The live output of one worker, in a dialog over the Console.
//
// open(task, worker, trigger, evGet) shows what the newest worker of the task
// prints. task is its ID as the frame gives it, worker the name to show,
// trigger the button that gets the focus back, and evGet(path) the page's own
// authenticated read. It returns close(). It is only a view: nothing here
// reaches the worker.

// The dialog holds this many lines. The host keeps more of them.
const kept = 1000;
const pause = 150, retry = 1000;

const doc = document;
let view = null, showing = 0;

function node(tag, cls, text) {
  const el = doc.createElement(tag);
  if (cls) el.className = cls;
  if (text) el.textContent = text;
  return el;
}
function button(cls, text, click) {
  const el = node("button", cls, text);
  el.type = "button";
  el.addEventListener("click", click);
  return el;
}
function count(n, one, many) { return n + " " + (n === 1 ? one : many); }

function build() {
  const dialog = node("dialog", "cp-dialog cw-dialog");
  const title = node("h2");
  title.id = "console-worker-title";
  dialog.setAttribute("aria-labelledby", title.id);
  const shut = button("cw-close", "×", () => dialog.close());
  shut.setAttribute("aria-label", "Close worker output");
  const head = node("div", "cp-head");
  head.append(title, shut);
  const earlier = node("p", "cw-note");
  const lines = node("div", "cw-lines");
  lines.tabIndex = 0;
  lines.setAttribute("role", "region");
  lines.setAttribute("aria-label", "Worker output");
  const skipped = node("p", "cw-note");
  const state = node("p", "cw-state");
  state.setAttribute("role", "status");
  const latest = button("cw-latest", "Jump to latest", () => {
    lines.focus({preventScroll: true});
    toEnd();
  });
  const foot = node("div", "cw-foot");
  foot.append(state, latest);
  dialog.append(head, earlier, lines, skipped, foot);

  let following = true, top = 0;
  const atEnd = () => lines.scrollHeight - lines.clientHeight - lines.scrollTop <= 4;
  function toEnd() {
    following = true;
    lines.scrollTop = lines.scrollHeight;
    top = lines.scrollTop;
    latest.hidden = true;
  }
  // A scroll can move the lines before its event arrives, so the place itself
  // says what the reader wants.
  function track() {
    if (atEnd()) following = true;
    else if (lines.scrollTop < top) following = false;
    top = lines.scrollTop;
    latest.hidden = following;
  }
  lines.addEventListener("scroll", track);

  return view = {dialog, title, earlier, lines, skipped, state, track,
    settle() {
      if (following) toEnd();
      else top = lines.scrollTop;
    },
    // trim drops the oldest lines and keeps what is read where it is.
    trim() {
      const extra = lines.childElementCount - kept;
      if (extra <= 0) return 0;
      const height = lines.scrollHeight, at = lines.scrollTop;
      for (let i = 0; i < extra; i++) lines.firstChild.remove();
      if (!following) lines.scrollTop = Math.max(0, at - (height - lines.scrollHeight));
      return extra;
    },
    reset() {
      lines.replaceChildren();
      earlier.textContent = skipped.textContent = "";
      toEnd();
    }};
}

function hint(el, text) {
  if (el.textContent !== text) el.textContent = text;
}

export function open(task, worker, trigger, evGet) {
  const v = view || build();
  const host = trigger?.closest?.("#console-shell") || doc.getElementById("console-shell") || doc.body;
  if (v.dialog.open) v.dialog.close();
  if (v.dialog.parentNode !== host) host.append(v.dialog);
  const mine = ++showing;
  const current = () => mine === showing;

  v.title.textContent = "Worker output: " + [worker, task].filter(Boolean).join(" · ");
  v.reset();
  hint(v.state, "Reading its output …");

  function closed() {
    // The event comes later than the closing: this one is of the worker before.
    if (current() && v.dialog.open) return;
    v.dialog.removeEventListener("close", closed);
    if (!current()) return;
    showing++;
    // The sheet with the trigger can have closed meanwhile.
    for (const el of [trigger, doc.getElementById("console-open-runs"), doc.getElementById("console-more")]) {
      el?.focus();
      if (el && doc.activeElement === el) return;
    }
  }
  v.dialog.addEventListener("close", closed);
  v.dialog.showModal();
  v.lines.focus({preventScroll: true});

  let left = 0, lost = 0, next = "";
  function add(entry) {
    // A provider that streams says its answer once more in the result.
    if (entry.result) {
      const last = [...v.lines.children].slice(-entry.lines.length);
      if (last.length === entry.lines.length && last.every((el, i) => el.textContent === entry.lines[i])) return;
    }
    v.lines.append(...entry.lines.map(line => node("div", line.startsWith("> ") ? "cw-step" : "", line)));
  }

  async function follow() {
    while (current()) {
      const path = "/api/worker-output?" + (next ? "id=" + encodeURIComponent(next) : "task=" + encodeURIComponent(task));
      const reply = await evGet(path).catch(() => null);
      if (!current()) return;
      const page = reply?.d;
      let wait = pause;
      if (reply?.ok && Array.isArray(page?.entries)) {
        v.track();
        if (page.restarted) {
          v.lines.replaceChildren(node("div", "cw-note", "(shown again from the start of what is kept)"));
          left = lost = 0;
        }
        page.entries.forEach(add);
        left += v.trim();
        lost += page.skipped || 0;
        hint(v.earlier, left ? "(" + count(left, "earlier line is", "earlier lines are") + " not shown here)" : "");
        hint(v.skipped, lost ? "(" + count(lost, "line", "lines") + " skipped)" : "");
        hint(v.state, !page.ended ? "The worker is running." :
          "The worker has ended" + (Number.isInteger(page.exitCode) ? " (exit code " + page.exitCode + ")" : "") + ".");
        v.settle();
        if (page.ended) return;
        next = page.next;
      } else if (reply && [400, 401, 404].includes(reply.code)) {
        // Nothing was kept, or the page was signed out: asking again cannot help.
        hint(v.state, page?.text || "The output cannot be read here.");
        return;
      } else {
        hint(v.state, "The output cannot be read now. Trying again.");
        wait = retry;
      }
      await new Promise(done => setTimeout(done, wait));
    }
  }
  follow();
  return () => { if (current()) v.dialog.close(); };
}
