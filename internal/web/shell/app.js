// The page of Marshal: the conversation, and the sections that open beside it.
// It reads the Board's stream, keeps the address (#console/<section>), sends
// what the owner presses (POST /api/act with the frame's one-use token) and
// loads the module of each part. Every value from the frame is written with
// textContent, never as HTML.
"use strict";
(function () {
  var $ = function (id) { return document.getElementById(id); };
  var frame = null, frameAt = 0, lastOK = null;
  var retry = 0, retryTimer = null;

  // The link's secret (?t=…) works once: it is taken out of the address bar
  // and the history at once (the route after # stays) and spent (POST /api/session) for the page's
  // own API secret, which is kept for this tab only, so a reload still
  // works. A copy of the link left anywhere else is then worthless. The
  // secret goes to the server as a bearer header; no cookie is used.
  var tokenKey = "marshal-board-session";
  var linkSecret = null, token = null;
  try { linkSecret = new URLSearchParams(location.search).get("t"); } catch (e) { linkSecret = null; }
  if (linkSecret) {
    try { history.replaceState(null, "", "/" + location.hash); } catch (e) { /* keep going */ }
  } else {
    try { token = sessionStorage.getItem(tokenKey); } catch (e) { token = null; }
  }
  function auth() { return { "Authorization": "Bearer " + token }; }

  // The key of this browser: it came with the first link, and with it the page
  // asks for a fresh link by itself. Every tab of this address has it.
  var againName = "marshal-board-again";
  function againKey(set) {
    try {
      if (set) localStorage.setItem(againName, set);
      else if (set === null) localStorage.removeItem(againName);
      return localStorage.getItem(againName) || "";
    } catch (e) { return ""; }
  }
  // openAgain trades the key for a link and goes there. When that is refused,
  // only a new link of Marshal helps, and the page says so. When nobody answers,
  // Marshal can be closed or run at another address: the page cannot tell.
  var otherWay = " Marshal is running, but it does not know this page any more. Press “Open in browser” in its terminal window.";
  function openAgain() {
    var button = $("console-again"), key = againKey();
    button.disabled = true;
    fetch("/api/again", { method: "POST", headers: { "Authorization": "Bearer " + key }, cache: "no-store", credentials: "omit" })
      .then(function (r) {
        return r.json().catch(function () { return {}; }).then(function (d) {
          if (r.ok && /^\/\?t=[\w-]+$/.test(d.link)) { location.replace(d.link + location.hash); return; }
          // Another tab can have got a newer key meanwhile.
          if (againKey() === key) againKey(null);
          button.disabled = false;
          disconnected("This page could not be opened again.", false, true);
        });
      })
      .catch(function () { button.disabled = false; disconnected("Marshal is not answering.", true); });
  }

  function loseSession() {
    token = null;
    if (commandPreview) {
      closeCommandPreview();
      feedback("", "");
    }
    disposeConsoleAttention();
    disposeConsoleConversation();
    disposeConsoleArchitecture();
    cancelRetry();
    try { sessionStorage.removeItem(tokenKey); } catch (e) { /* in memory only */ }
    // Marshal said that it starts anew, and is back: that is no sign-out.
    if (startsAnew() && againKey()) { openAgain(); return; }
    disconnected(startsAnew() ? "Marshal has started anew, so this page has to be opened again." : "This page is signed out.", false, true);
  }

  // Another folder was opened or a saved copy brought back in this window. Marshal
  // then starts anew and does not know the open pages; each opens itself again.
  function startsAnew() {
    var places = frame?.places || {};
    return !!(places.copies?.then || places.install?.then);
  }

  // Marshal's clock counts down to a reset, also on a device whose own clock
  // is wrong. Its answers have the time to the second, so a small difference
  // is none.
  var clockOff = 0;
  function boardNow() { return Date.now() + clockOff; }

  function boardFetch(path, options) {
    // A late refusal belongs to the session sent, even if a new link has opened.
    var sent = options?.headers?.Authorization;
    return fetch(path, options).then(function (r) {
      if (r.status === 401 && token && sent === auth().Authorization) {
        loseSession();
      }
      var at = Date.parse(r.headers?.get?.("Date"));
      if (at) clockOff = Math.abs(at - Date.now()) > 90000 ? at - Date.now() : 0;
      return r;
    });
  }

  // spendLink trades the link for the API secret, then calls next. A link
  // already used is refused, and the page says so.
  function spendLink(next) {
    if (!linkSecret) { next(); return; }
    var opened = linkSecret;
    linkSecret = null;
    var headers = { "Authorization": "Bearer " + opened }, key = againKey();
    if (key) headers["X-Marshal-Board-Key"] = key;
    fetch("/api/session", { method: "POST", headers: headers, cache: "no-store", credentials: "omit" })
      .then(function (r) {
        return r.json().catch(function () { return null; }).then(function (d) { return { ok: r.ok, d: d || {} }; });
      })
      .then(function (x) {
        if (x.ok && x.d.session) {
          token = x.d.session;
          try { sessionStorage.setItem(tokenKey, token); } catch (e) { /* in memory only */ }
          if (x.d.again) againKey(x.d.again);
          next();
          return;
        }
        // The key that was sent is not good any more.
        if (x.d.again === false && key && againKey() === key) againKey(null);
        disconnected(x.d.text || "This link could not be opened.", false, true);
      })
      .catch(function () { disconnected("Marshal is not answering.", true); });
  }


  // ---- small helpers ----------------------------------------------------
  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined && text !== null) e.textContent = String(text);
    return e;
  }
  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); return node; }
  function show(id, on) { $(id).hidden = !on; }
  function calmMotion() { return window.matchMedia("(prefers-reduced-motion: reduce)").matches; }
  function setText(id, text) { $(id).textContent = text === undefined || text === null ? "" : String(text); }
  function pad(n) { return n < 10 ? "0" + n : "" + n; }
  function cap(s) { s = String(s || ""); return s.charAt(0).toUpperCase() + s.slice(1); }
  function sentence(text) {
    text = String(text || "").trim();
    if (!text) return "";
    text = cap(text);
    return /[.!?…]$/.test(text) ? text : text + ".";
  }
  function plural(n, one, many) { return n + " " + (n === 1 ? one : many || one + "s"); }

  // since is how long ago the frame came; it stops while disconnected, so
  // the clocks do not run on data that is no longer live.
  var downAt = 0;
  function link(href, text, cls) { var a = el("a", cls, text); a.href = href; return a; }

  // Sections are rebuilt only when what they show changed, so a frame that
  // only moved a clock does not take the focus from under the owner.
  var sigs = {}, queuedChatFeedback = false;
  function changed(name, value) {
    var s = JSON.stringify(value);
    if (sigs[name] === s) return false;
    sigs[name] = s;
    return true;
  }

  // ---- routes -------------------------------------------------------------
  // The Console's sections. Most are modules of their own: see
  // "the Console's sections" below.
  var consoleSections = ["chat", "architecture", "logs", "tasks", "reviews", "limits", "host", "settings",
    "memory", "team", "activity", "report", "guide"];
  var ownSections = ["tasks", "reviews", "settings", "memory", "team", "activity", "report", "guide"];
  var route = {};
  function readRoute() {
    // Every section of the Console has an address, and a thing in it another:
    // #console/tasks/T02.
    var asked = /^#console\/([a-z]+)(?:\/(.*))?$/.exec(location.hash);
    if (asked && consoleSections.indexOf(asked[1]) >= 0) {
      var detail = "";
      try { detail = decodeURIComponent(asked[2] || ""); } catch (_) { /* The section opens without it. */ }
      return { view: asked[1], detail: detail };
    }
    return {};
  }
  // The waiting messages, "did this arrive?" and earlier parts of the
  // conversation. Only one that Marshal's host keeps has them.
  var consoleDelivery, deliveryLoading;
  function conversationRequestID() { return crypto.randomUUID ? crypto.randomUUID() : Date.now().toString(36) + "-" + Math.random().toString(36).slice(2); }
  function conversationPause() { return new Promise(function (resolve) { setTimeout(resolve, 1000); }); }
  function conversationPost(body) {
    return boardFetch("/api/conversation", {
      method: "POST", cache: "no-store", credentials: "omit", body: JSON.stringify(body),
      headers: Object.assign({ "Content-Type": "application/json" }, auth())
    }).then(function (r) { return r.json(); });
  }
  function withDelivery(f) {
    if (consoleDelivery) return consoleDelivery.update(f);
    if (!f.conversation) return f;
    if (typeof createConsoleDelivery !== "function") {
      if (!deliveryLoading) {
        deliveryLoading = loadConversationScript("/console-delivery.js").then(function () {
          if ($("offline").hidden) updateConsoleConversation(frame);
        }).catch(function () { deliveryLoading = null; });
      }
      return f;
    }
    consoleDelivery = createConsoleDelivery($("console-thread"), {
      post: conversationPost,
      id: conversationRequestID,
      again: conversationPause,
      begin: function () {
        return frame && frame.act && function () {
          return conversationPost({request: conversationRequestID(), action: "new"}).then(refresh, function () { feedback("bad", "Marshal is not answering."); });
        };
      },
      told: function (good, text) { feedback(good ? "" : "bad", text); refresh(); },
      redraw: function () { if ($("offline").hidden && frame) updateConsoleConversation(frame); }
    });
    // What waits is next to the box it was written in.
    $("console-composer").prepend(document.querySelector(".console-delivery"));
    return consoleDelivery.update(f);
  }

  // The model window and the files, for the same conversations.
  var providerLoading;
  function loadConsoleProvider() {
    if (typeof createConsoleProvider === "function" || providerLoading) return;
    providerLoading = Promise.all([loadConversationScript("/console-box.js"), loadConversationScript("/console-provider.js")]).then(function () {
      if ($("offline").hidden && frame) updateConsoleConversation(frame);
    }).catch(function () { providerLoading = null; });
  }
  function providerFetch(path, type, body) {
    return boardFetch(path, {
      method: "POST", cache: "no-store", credentials: "omit", body: body, headers: Object.assign({ "Content-Type": type }, auth())
    }).then(function (r) { return r.json(); });
  }
  var conversationPlace;
  var providerFunctions = {
    place: function (id, place) {
      if (frame?.conversation?.id !== id) return;
      conversationPlace = {id, project: frame.settingsActions?.projectId, place};
      updateConsoleStatus(frame);
    },
    post: function (body) { return providerFetch("/api/conversation/provider", "application/json", JSON.stringify(body)); },
    attach: function (id, request, file) {
      return providerFetch("/api/conversation/file?" + new URLSearchParams({ conversation: id, request: request, name: file.name || "" }), file.type || "application/octet-stream", file);
    },
    id: conversationRequestID,
    // One press for an engine that cannot be used yet, as on the Team page.
    team: function (button, action, fields) { return pressPlace(button, "team", action, fields); },
    again: conversationPause
  };

  var conversation, conversationProject, conversationOwner, conversationLoading, conversationClosed;
  // An unsent message stays with its project in this tab, across a reload.
  function consoleDraft(project, text) {
    var key = "marshal-board-draft-" + project;
    try {
      if (text === undefined) return sessionStorage.getItem(key) || "";
      if (text) sessionStorage.setItem(key, text);
      else sessionStorage.removeItem(key);
    } catch (e) { /* Without storage the text is only in the box. */ }
    return text || "";
  }
  // sayFromConsole is Home's own message box for a Console without a chat
  // launch to bind to. The Board's answer is the composer's.
  function sayFromConsole(text) {
    var max = frame && frame.act ? frame.act.sayMax : 0, step = followedRequest;
    if (max && text.length > max) return Promise.resolve({message: "Too long: at most " + max + " characters."});
    if (pending) return Promise.resolve({message: "Wait for the previous action to finish."});
    return act({action: "say", text: text}, "Send").then(function (ok) {
      if (ok) {
        // The message itself appears in the conversation. Only what it waits for is news.
        var told = $("feedback").textContent;
        return {accepted: true, replies: followedRequest === step, message: /^(?:Sent|Done|Started)?\.?$/.test(told) ? "" : told};
      }
      return {message: $("command-failure").textContent || "Not sent. Try again."};
    });
  }
  function disposeConsoleConversation() {
    conversationPlace = null;
    if (consoleDelivery) consoleDelivery.dispose();
    consoleDelivery = null;
    if (conversation) conversation.dispose();
    conversation = null;
  }

  var consoleAttention, attentionModule, attentionLoading, attentionFailed, attentionProject, attentionOwner, attentionLaunch;
  function closeAttentionPreview() {
    if (commandPreview && commandPreview.anchor === $("console-attention")) closeCommandPreview();
  }
  function disposeConsoleAttention() {
    if (!consoleAttention) return;
    closeAttentionPreview();
    consoleAttention.dispose();
    consoleAttention = attentionLaunch = null;
  }

  var consoleArchitecture, architectureModules, architectureLoading, architectureProject, architectureOwner;
  var architectureOpen = false, architectureOffline = false;

  // The optional views by their place in architectureModules. One that did not
  // load is asked for again after a pause, under a new address: a browser may
  // remember the failure of the old one.
  var optionalViews = {
    2: again => Promise.all([import("/console-logs.js" + again), import("/console-logs-adapter.js" + again)]),
    4: again => import("/console-health-adapter.js" + again)
  };
  var viewsAskedAt = 0, viewsAsked = 0, viewsLoading = false, viewsCame = false;
  function loadMissingViews() {
    if (viewsLoading || Date.now() - viewsAskedAt < 10000) return;
    var missing = Object.keys(optionalViews).filter(i => !architectureModules[i]);
    if (!missing.length) return;
    viewsLoading = true;
    viewsAsked++;
    Promise.all(missing.map(i => optionalViews[i]("?again=" + viewsAsked).then(function (module) {
      architectureModules[i] = module;
      viewsCame = true;
    }, () => null))).then(function () {
      viewsLoading = false;
      viewsAskedAt = Date.now();
      if (viewsCame && frame) updateConsoleArchitecture(frame, consoleDisplay(frame));
    });
  }

  var consoleLogs, logsOpen = false;
  var consoleHealth, healthFrame, healthSystem, healthView = "";

  function closeHealthPreview() {
    if (commandPreview?.anchor === $("console-health")) {
      closeCommandPreview();
      feedback("", "");
    }
  }

  function showConsoleView(current) {
    var open = current === "architecture", logs = current === "logs";
    var health = current === "limits" || current === "host" ? current : "";
    var own = ownSections.indexOf(current) >= 0 ? current : "";
    if (architectureOpen === open && logsOpen === logs && healthView === health && sectionOpen === own) return;
    leaveSection();
    sectionOpen = own;
    if (consoleHealth) {
      closeHealthPreview();
      consoleHealth.dispose();
      consoleHealth = healthFrame = null;
      $("console-health").hidden = true;
    }
    healthView = health;
    if (architectureOpen) closeCommandPreview();
    architectureOpen = open;
    logsOpen = logs;
    $("console-chat").hidden = $("console-composer").hidden = open || logs || !!health || !!own;
  }

  // A view asked for by an address or a button of the Console, until the views
  // are there. viewHere keeps it open while Advanced is off: the saved switch
  // is the owner's and does not move. Chat ends it.
  var viewAsked = null, viewHere = false;
  function openConsoleView(name, then) {
    viewAsked = {name: name, then: then, step: !!then};
    if (frame) renderConsole(frame);
  }
  function openAskedView(f, saved) {
    var asked = viewAsked, name = asked.name;
    viewAsked = null;
    var module = {logs: 2, limits: 4, host: 4}[name];
    if (module && !architectureModules[module] || name === "logs" && !consoleLogs) {
      feedback("bad", "This view could not be loaded. Reload the page to try again.");
      return;
    }
    viewHere = !saved;
    if (asked.step) rememberConsoleView(name);
    goConsoleView(name);
    openDetail(name, asked.detail);
    if (asked.then) asked.then();
    else if (asked.focus) $("console-views").querySelector('[aria-current="page"]')?.focus();
  }

  function disposeConsoleArchitecture() {
    viewHere = false;
    if (!consoleArchitecture) return;
    showConsoleView("chat");
    if (consoleLogs) {
      consoleLogs.update(frame, {current: ""});
      consoleLogs.dispose();
      consoleLogs = null;
    }
    consoleArchitecture.dispose();
    consoleArchitecture = null;
    architectureOffline = false;
    $("console-map").hidden = true;
  }

  // One outcome is said once, however many places know of it.
  function setupFeedback() {
    var host = $("console-feedback");
    // Adapters can echo the same outcome asynchronously after a receipt.
    // Keep their distinct inline guidance, but announce matching text once.
    if (typeof MutationObserver !== "undefined") {
      var sources = [$("console-attention"), $("console-composer")];
      var echoes = new WeakMap();
      function reconcile() {
        var failure = $("command-failure").textContent;
        var messages = new Set([failure, $("feedback").textContent]);
        // The card in view gives the same reason, with its ways on.
        var onCard = !!failure && Array.from($("console-attention").querySelectorAll(".ca-facts > p")).some(function (line) { return line.textContent === failure; });
        if (onCard) $("command-failure").setAttribute("data-console-repeat", "");
        else $("command-failure").removeAttribute("data-console-repeat");
        // An interrupted receipt can also be the dismissible failure.
        host.querySelectorAll("#command-receipts p, #command-recovery > p").forEach(function (line) {
          line.toggleAttribute("data-console-repeat", !!failure && line.textContent === failure);
          messages.add(line.textContent);
        });
        sources.forEach(function (source) {
          source.querySelectorAll(".ca-status, .ca-outcome, .cc-feedback, .console-functions > [role=status]").forEach(function (line) {
            var text = line.textContent;
            // Dismissal or fading must not reveal the old echo again.
            if (text && messages.has(text)) echoes.set(line, text);
            else if (echoes.get(line) !== text) echoes.delete(line);
            line.hidden = echoes.has(line);
          });
        });
      }
      var feedbackObserver = new MutationObserver(reconcile);
      sources.concat(host).forEach(function (source) {
        feedbackObserver.observe(source, {childList: true, subtree: true});
      });
      reconcile();
    }
  }

  function applyRoute(focus) {
    route = readRoute();
    viewAsked = null;
    if (route.view) {
      // The conversation is on screen already when no other section is open.
      if (route.view !== "chat" || consoleArchitecture) viewAsked = {name: route.view, focus: focus, fromLink: !focus, detail: route.detail};
      consoleViewBack = undefined;
      // The address stays, so that a reload opens the same section. It can be
      // kept and shared.
      try { history.replaceState({consoleView: route.view, asked: true}, "", route.view === "chat" ? "#console" : location.hash); } catch (e) { /* the address stays */ }
    }
    $("console-shell").hidden = false;
    if (!frame) document.title = "Marshal";
    if (frame) render(frame);
    else renderConsole(null);
    if (focus) focusConsoleHeading();
  }

  // ---- the frame's words ---------------------------------------------------

  // merged counts the task rows when the frame has them, else the plan's.
  function merged(f) { return f.tasks.length ? f.tasks.filter(function (t) { return t.state === "merged"; }).length : f.plan.done; }

  // ---- owner actions -----------------------------------------------------
  // Keys that mean nothing on this page are not offered.
  var notHere = { "c": 1, "7": 1, "e": 1, "q": 1, "esc": 1 };
  function cardButtons(f) {
    var d = f.decision, p = f.paused, keys = d ? d.actions : p ? p.actions : [];
    if (d && d.choices && d.choices.length) {
      // Every choice the card offers, each by its own id: a key
      // means only what its choice says.
      return d.choices.filter(function (c) { return c.id !== "architecture.accept-without-diagram"; }).map(function (c) { return { key: c.key, label: c.label, local: !!c.local, choice: c }; });
    }
    var out = [], choices = d && (d.kind === "ask" || d.kind === "guard");
    keys.forEach(function (k) {
      if (notHere[k.key] && !choices || p && p.kind !== "safety" && p.kind !== "rework" && k.key === "x") return;
      if (d && d.kind === "inbox" && k.key === "⏎") return;
      out.push({ key: k.key, label: cap(k.label), local: k.key === "k" && !choices && !!d && (d.kind === "architecture" || d.kind === "plan") });
    });
    if (p && !p.amendedPlanReady && /accept(ed)? architecture|match the accepted architecture/i.test(p.cause || "")) {
      out.unshift({ label: "Open Architecture", section: "architecture" });
    }
    return out;
  }
  // decide sends a choice of the card on screen, bound to the revision
  // and plan digest the page shows.
  function decide(c, extra, label, shown) {
    shown = shown || frame;
    var d = shown && shown.decision;
    if (!d) return Promise.resolve();
    if (d.kind === "imported-memories" && c.value === "allow") {
      // Opens the list and decides nothing.
      location.hash = "#console/memory";
      return Promise.resolve();
    }
    var body = Object.assign({ action: "decide", choice: c.id, value: c.value || "" }, cardBinding(shown));
    Object.keys(extra || {}).forEach(function (k) { body[k] = extra[k]; });
    return act(body, label || c.label);
  }
  var pending = false;
  var cardChanged = "The card changed. Look it over and choose the action again.";
  function cardBinding(f) {
    var d = f.decision;
    return {card: f.act && f.act.card, cardRevision: d ? d.revision : "", planDigest: d && d.plan ? d.plan.digest : ""};
  }
  function sameCardBinding(f, binding) {
    var current = cardBinding(f);
    return current.card === binding.card && current.cardRevision === binding.cardRevision && current.planDigest === binding.planDigest;
  }
  function button(cls, text, onClick) {
    var b = el("button", cls, text);
    b.type = "button";
    b.disabled = pending;
    b.addEventListener("click", onClick);
    return b;
  }

  function runPausedCard(f, label) {
    if (!sameCardBinding(frame, cardBinding(f))) {
      reportCardRefusal(cardChanged);
      return refresh();
    }
    var revision = f.paused.kind === "final_check" ? f.paused.binding : f.act.card;
    return act(Object.assign(cardBinding(f), {action: "decide", choice: "pause/continue", value: "", cardRevision: revision}), label).then(function (ok) {
      if (ok && (f.paused.kind === "new_plan" || f.paused.kind === "plan_check_fix") && !f.paused.amendedPlanReady) {
        openComposer();
        feedback("wait", f.paused.kind === "plan_check_fix" ? "Describe the check correction in the message box and send it." : "Write what to change in the message box and send it.");
      }
      return ok;
    });
  }

  // ---- header and nav ------------------------------------------------------
  // The Board and Console share one saved choice for this browser.
  var consoleTheme;
  var themes = [["system", "Follow system"], ["light", "Light"], ["dark", "Dark"]];
  function setupTheme() {
    var setting = { value: "system" }, system = window.matchMedia("(prefers-color-scheme: light)");
    var saved;
    try { saved = localStorage.getItem("marshal-board-theme"); } catch (e) { /* Follow the system. */ }
    setting.value = saved === "dark" || saved === "light" ? saved : "system";
    var preview, transition;
    function apply() {
      var value = preview || setting.value;
      document.documentElement.dataset.theme = value === "system" ? (system.matches ? "light" : "dark") : value;
    }
    system.addEventListener("change", apply);
    function choose() {
      apply();
      if (keepLook("appearance", setting.value)) return;
      try { localStorage.setItem("marshal-board-theme", setting.value); } catch (e) { /* Keep the choice for this page. */ }
    }
    apply();

    function tryTheme(value) {
      if (preview === value) return;
      preview = value;
      transition?.skipTransition();
      if (document.startViewTransition && window.matchMedia("(prefers-reduced-motion: no-preference)").matches) {
        transition = document.startViewTransition(apply);
      } else apply();
    }
    var openTheme = function () {
      var dialog = el("dialog", "console-theme");
      dialog.setAttribute("aria-label", "Theme");
      dialog.append(el("h2", "", "Theme"), el("p", "", frame?.look ? "Point at one to try it. A click keeps it for every window." : "Point at one to try it. A click keeps it in this browser."));
      var buttons = [];
      function finish(value) {
        if (!dialog.open) return;
        transition?.skipTransition();
        preview = null;
        if (value) { setting.value = value; choose(); }
        else apply();
        window.removeEventListener("hashchange", cancel);
        dialog.close();
        dialog.remove();
      }
      function cancel() { finish(); }
      var current;
      themes.forEach(function (entry) {
        var choice = entry[0], b = el("button", "", entry[1]);
        b.type = "button";
        b.setAttribute("aria-pressed", String(choice === setting.value));
        if (choice === setting.value) current = b;
        b.onfocus = function () { tryTheme(choice); };
        // A theme transition can fire pointerenter under a stationary mouse.
        // Only actual movement should replace the keyboard preview.
        b.onpointermove = function (event) {
          if (event.pointerType === "mouse") b.focus({preventScroll: true});
        };
        b.onclick = function () { finish(choice); };
        buttons.push(b);
        dialog.append(b);
      });
      var close = el("button", "", "Cancel");
      close.type = "button";
      close.onclick = cancel;
      dialog.append(close);
      dialog.oncancel = function (event) { event.preventDefault(); cancel(); };
      dialog.onkeydown = function (event) {
        if (event.isComposing || event.altKey || event.ctrlKey || event.metaKey) return;
        if (event.key === "Escape") { event.preventDefault(); cancel(); }
        if (event.key === "ArrowUp" || event.key === "ArrowDown") {
          event.preventDefault();
          var step = event.key === "ArrowDown" ? 1 : -1;
          buttons[(buttons.indexOf(event.target) + step + buttons.length) % buttons.length].focus();
        }
      };
      window.addEventListener("hashchange", cancel);
      $("console-shell").appendChild(dialog);
      preview = setting.value;
      current.autofocus = true;
      dialog.showModal();
    };
    openTheme.set = function (value) { tryTheme(value); setting.value = value; preview = null; choose(); };
    // Another window, or the Settings page, has changed it.
    openTheme.follow = function (value) {
      if (value === setting.value || preview) return;
      setting.value = value;
      apply();
    };
    consoleTheme = openTheme;
  }

  // The look is a setting where Marshal keeps one. Without it this browser does.
  function keepLook(id, value) {
    if (!frame?.look) return false;
    if (frame.look[id] !== value) pressPlace(null, "settings", "set", {id: id, option: value});
    return true;
  }
  var followed = "";
  function followLook(f) {
    var look = f?.look, now = look ? look.appearance + " " + look.navigation : "";
    if (!look || now === followed) return;
    followed = now;
    if (look.appearance) consoleTheme?.follow(look.appearance);
    var form = look.navigation === "icons" ? "icons" : "menu";
    if (look.navigation && sectionsForm.current() !== form) {
      sectionsForm.now = form;
      if (consoleNav) consoleNav.layout();
    }
  }

  // What Marshal has to say before anything else: what is missing on this
  // computer, and an earlier crash. It stands over the conversation.
  var firstModule, firstLoading, firstHost;
  function updateFirst(f) {
    var host = $("console-first"), install = f?.places?.install;
    if (!host) return;
    var needed = install && ((install.checks || []).some(c => !c.ready && !c.canWait) || install.question || install.outcome);
    if (!needed && !firstHost) return;
    if (!firstModule) {
      if (!firstLoading) firstLoading = Promise.all([import("/console-report.js"), sectionStyle("report")]).then(function (x) {
        firstModule = x[0];
        updateFirst(frame);
      }).catch(function () { firstLoading = null; });
      return;
    }
    if (!firstHost) firstHost = firstModule.mountFirst(host, {press: pressPlace, get: evGet, feedback: feedback});
    firstHost.update(install, !!downAt);
  }

  // What waits for the user in other places. One press opens the place.
  var waitsModule, waitsLoading, waitsHost;
  var waitsPage = {};
  function updateWaits(f) {
    var waits = f && !downAt && f.waits || [];
    if (!waits.length && !waitsHost) return;
    if (!waitsModule) {
      if (!waitsLoading) waitsLoading = import("/console-waits.js").then(function (x) { waitsModule = x; updateWaits(frame); }).catch(function () { waitsLoading = null; });
      return;
    }
    if (!waitsHost) waitsHost = waitsModule.mountWaits($("console-waits"), openWait, (b, wait, choice) => wait.question ? pressPlace(b, "work", "answer", {id: wait.job, question: wait.question, choice: choice.id}) :
      pressPlace(b, wait.place, "choose", {id: wait.id, choice: choice.id, seen: wait.seen}));
    waitsHost.update(waits, waitsPage);
  }
  function openWait(wait, button) {
    if (wait.place !== "chat") return goSection(wait.place, wait.id);
    if (button) button.disabled = true;
    return conversationPost({request: conversationRequestID(), action: "resume", target: wait.id}).then(function (r) {
      if (r.status !== "done") feedback("bad", r.text || "Marshal is not answering.");
      else if (consoleViewNow() !== "chat") goSection("chat");
      return refresh();
    }, function () { feedback("bad", "Marshal is not answering."); }).finally(function () { if (button) button.disabled = false; });
  }

  // The place on the map that the next message is about. The cross takes it back.
  function updateAbout(f) {
    var host = $("console-about"), about = f?.conversation?.facts?.about || "";
    if (!host || !changed("console-about", about)) return;
    host.hidden = !about;
    clear(host);
    if (!about) return;
    var away = el("button", "", "×");
    away.type = "button";
    away.setAttribute("aria-label", "Do not send this place");
    away.onclick = function () {
      away.disabled = true;
      problemPost("/api/conversation/provider", {conversation: frame?.conversation?.id, request: conversationRequestID(), action: "unpoint"})
        .then(refresh, function () { feedback("bad", "Marshal is not answering."); })
        .finally(function () { away.disabled = false; });
    };
    host.append(el("span", "", "About " + about), away);
  }

  var statusLoading;
  function updateConsoleStatus(f) {
    if (typeof consoleStatus !== "undefined" && consoleStatus) {
      var here = conversationPlace;
      if (here && (here.id !== f?.conversation?.id || here.project !== f?.settingsActions?.projectId)) {
        here = conversationPlace = null;
      }
      consoleStatus.update(f, $("offline").hidden, downAt && boardNow() - (performance.now() - downAt), here?.place);
      return;
    }
    if (statusLoading || !f || !f.settingsActions || !f.settingsActions.console) return;
    statusLoading = import("/console-status-controller.js").then(function (module) {
      consoleStatus = module.mountStatus($("console-status"), $("console-edit-status"), {
        // One press saves. The answer resolves with the receipt.
        save: function (cap, value) {
          var body = newSettingRequest(cap, value);
          return {id: body.requestId, done: sendCommandNow(body, {})};
        },
        now: boardNow,
        engine: function () {
          if (!$("offline").hidden) return false;
          if ($("console-composer").hidden) {
            showConsoleView("chat");
            renderConsole(frame);
          }
          var pick = $("console-composer").querySelector(".cp-pick-model");
          if (!pick || pick.disabled || !pick.getClientRects().length) {
            goSection("settings");
            return true;
          }
          pick.click();
          return true;
        }
      });
      updateConsoleStatus(frame);
    }).catch(function () {
      setText("console-offline", "Could not load the status line. Reload this page.");
      show("console-offline", true);
    });
  }

  function closeConsoleMenu(focus) {
    if (consoleNav) consoleNav.close(focus);
  }

  function setupConsoleHints() {
    var shell = $("console-shell"), target, timer, tip, last = -Infinity, watch;
    if (!shell || !shell.addEventListener) return;
    // A button can turn into another one under a resting pointer, or go. What
    // its hint says is over then.
    function still(name) {
      return target?.isConnected && !target.disabled && target.getClientRects().length && nameOf(target) === name;
    }
    function nameOf(button) { return button.getAttribute("aria-label") || button.textContent.trim(); }
    function hide() {
      clearTimeout(timer);
      watch?.disconnect();
      watch = null;
      if (tip) {
        last = performance.now();
        tip.remove();
        tip = null;
      }
      if (target?.matches(".cs-item") && !shell.querySelector(".cs-info")?.hidden) last = performance.now();
      target = null;
    }
    function showHint(event) {
      if (event.pointerType === "touch") return;
      // A tap focuses a button too. The hint is for a keyboard's focus.
      if (event.type === "focusin" && !event.target.matches?.(":focus-visible")) return;
      var button = event.target.closest?.("button");
      if (!button || button === target || button.disabled || button.dataset.hint === "none") return;
      // What a button already says in words is not said twice.
      if (!button.matches(".cs-item") && !button.dataset.hint && !button.getAttribute("aria-keyshortcuts") &&
        /\w{2}/.test(button.innerText)) return;
      hide();
      target = button;
      // Status already has a disclosure with the full, live reading.
      if (button.matches(".cs-item")) {
        shell.dataset.quickHint = String(performance.now() - last < 350);
        timer = setTimeout(function () { last = performance.now(); }, 500);
        return;
      }
      timer = setTimeout(function () {
        if (!button.isConnected || !button.getClientRects().length) return;
        var name = nameOf(button);
        var keys = button.dataset.hint || button.getAttribute("aria-keyshortcuts") || "Enter";
        if (!name) return;
        tip = el("div", "console-hint", name + (keys ? " · " + keys : ""));
        tip.setAttribute("aria-hidden", "true");
        var host = button.closest("dialog") || shell;
        host.insertBefore(tip, host.lastElementChild);
        if (typeof MutationObserver === "function") {
          watch = new MutationObserver(function () { if (!still(name)) hide(); });
          watch.observe(shell, {subtree: true, childList: true, attributes: true, attributeFilter: ["aria-label", "disabled", "hidden"]});
        }
        var box = button.getBoundingClientRect(), size = tip.getBoundingClientRect();
        tip.style.left = Math.max(6, Math.min(innerWidth - size.width - 6, box.left + (box.width - size.width) / 2)) + "px";
        // Over the message box it would hide what is being written.
        var under = button.closest(".cp-bar") && box.bottom + size.height + 6 <= innerHeight;
        tip.style.top = (!under && box.top > size.height + 10 ? box.top - size.height - 6 : box.bottom + 6) + "px";
      }, performance.now() - last < 350 ? 0 : 500);
    }
    shell.addEventListener("pointerover", showHint);
    shell.addEventListener("focusin", showHint);
    for (const type of ["pointerout", "focusout"]) shell.addEventListener(type, function (event) {
      if (target?.contains(event.target) && !target.contains(event.relatedTarget)) hide();
    });
    for (const type of ["keydown", "pointerdown", "scroll"]) shell.addEventListener(type, hide, true);
    window.addEventListener("hashchange", hide);
    window.addEventListener("resize", hide);

    // Close immediately. Only an inert picture fades, so the next key already
    // belongs to the restored control.
    shell.addEventListener("beforetoggle", function (event) {
      var dialog = event.target;
      if (event.newState !== "closed" || !dialog.matches(".cp-dialog,.console-theme,.console-functions dialog") ||
          !dialog.animate || !window.matchMedia("(prefers-reduced-motion: no-preference)").matches) return;
      var rect = dialog.getBoundingClientRect();
      var copy = dialog.cloneNode(true);
      copy.inert = true;
      copy.setAttribute("aria-hidden", "true");
      copy.removeAttribute("id");
      copy.removeAttribute("open");
      copy.querySelectorAll("[id]").forEach(node => node.removeAttribute("id"));
      Object.assign(copy.style, {display: "block", position: "fixed", margin: "0", inset: "auto", left: rect.left + "px",
        top: rect.top + "px", width: rect.width + "px", height: rect.height + "px", zIndex: "10"});
      dialog.after(copy);
      copy.scrollTop = dialog.scrollTop;
      var fade = copy.animate({opacity: [1, 0]}, 80);
      fade.onfinish = fade.oncancel = () => copy.remove();
    }, true);
  }

  // What this browser remembers for itself: whether the empty page has dots, and
  // the newer version that was already told.
  function ownChoice(name, set) {
    try {
      if (set !== undefined) localStorage.setItem("marshal-board-" + name, set);
      return localStorage.getItem("marshal-board-" + name) || "";
    } catch (e) { return ""; }
  }
  var emptyPage = false;
  function drawDots(empty) {
    emptyPage = empty;
    show("console-dots", empty && ownChoice("dots") !== "off");
  }
  function menuButton(menu, text, run) {
    var item = el("button", "", text);
    item.type = "button";
    item.onclick = run;
    menu.appendChild(item);
    return item;
  }
  function setupOwnPage(menu) {
    $("console-skip").onclick = function (event) {
      event.preventDefault();
      var own = [$("console-section"), $("console-health"), $("console-logs"), $("console-map")].find(function (n) { return !n.hidden; });
      var head = own && own.querySelector("h1, h2, button");
      if (!head) return focusConsoleHeading();
      if (head.localName !== "button") head.setAttribute("tabindex", "-1");
      head.focus();
    };
    if (!menu.appendChild) return;
    var dots = menuButton(menu, "Dots on the empty page", function () {
      ownChoice("dots", ownChoice("dots") === "off" ? "on" : "off");
      dots.setAttribute("aria-checked", String(ownChoice("dots") !== "off"));
      drawDots(emptyPage);
    });
    dots.setAttribute("role", "switch");
    dots.setAttribute("aria-checked", String(ownChoice("dots") !== "off"));
    // A link opens Marshal once. Another browser needs its own.
    menuButton(menu, "Link for another browser", function () {
      problemPost("/api/link", {}).then(function (r) {
        if (!r.ok || !r.d.link) return feedback("bad", r.d?.text || "Marshal is not answering.");
        var says = " It opens Marshal once in another browser of this computer, within five minutes.";
        return Promise.resolve().then(function () { return navigator.clipboard.writeText(r.d.link); })
          .then(function () { feedback("ok", "The link is copied." + says); }, function () { feedback("ok", r.d.link + says); });
      }, function () { feedback("bad", "Marshal is not answering."); });
    });
    menuButton(menu, "Documentation", function () { goSection("guide"); });
  }
  // One line when a newer Marshal is there, until it is closed.
  function updateNews(f) {
    var box = $("console-news"), next = f && f.places && f.places.install && f.places.install.update;
    var on = !!next && next.newer && !!next.version && ownChoice("news") !== next.version;
    box.hidden = !on;
    if (!on) return;
    box.querySelector("span").textContent = "Marshal " + next.version + " is there.";
    $("console-news-open").onclick = function () { goSection("report"); };
    box.querySelector("[aria-label='Dismiss update']").onclick = function () { ownChoice("news", next.version); box.hidden = true; };
  }

  function setupConsoleMenu() {
    setupConsoleHints();
    var menu = $("console-menu"), look = $("console-look");
    if (!menu) return;
    if (look && consoleTheme) {
      look.hidden = false;
      look.onclick = function () { consoleTheme.set(document.documentElement.dataset.theme === "light" ? "dark" : "light"); };
    }
    setupOwnPage(menu);
    if (consoleTheme && menu.appendChild) {
      var theme = el("button", "", "Theme");
      theme.type = "button";
      theme.setAttribute("aria-haspopup", "dialog");
      theme.onclick = consoleTheme;
      menu.appendChild(theme);
    }
    window.addEventListener("hashchange", function () { closeConsoleMenu(); });
  }

  // What belongs to the conversation and opens from the sections' menu.
  function inConversation(run) {
    if (consoleViewNow() !== "chat") goSection("chat");
    run();
  }
  function threadSearch() { return $("console-thread").querySelector(".ct-find"); }
  var conversationTools = [
    {id: "conversations", name: "Conversations", ready: () => !!(consoleDelivery && consoleDelivery.hasSessions()),
      run: () => inConversation(() => consoleDelivery.openSessions())},
    {id: "find", name: "Find", ready: () => !!threadSearch()?.ready?.(),
      run: () => inConversation(() => threadSearch().open())}
  ];

  function consolePreferenceAction(f) {
    var settings = f && f.settingsActions;
    if (!token || !settings || !settings.console || !settings.console.preference) return;
    return (settings.capabilities || []).find(function (c) {
      return c.op === "settings/set" && c.target.kind === "setting" && c.target.id === "console-display" && c.token;
    });
  }

  function consoleDisplay(f) {
    return f && f.settingsActions && f.settingsActions.console;
  }

  // These plain scripts only declare factories. Load them once, then use
  // the current route and frame even if either changed during the download.
  function loadConversationScript(src) {
    return new Promise(function (resolve, reject) {
      var script = document.createElement("script");
      script.src = src;
      script.onload = resolve;
      script.onerror = reject;
      document.head.appendChild(script);
    });
  }

  // The button beside the status line opens what the workers do.
  function updateRunsButton(f) {
    var button = $("console-open-runs"), work = f?.places?.work;
    if (!button) return;
    button.hidden = !work?.ready;
    var busy = (work?.jobs || []).filter(j => j.state === "running" && !j.waits).length;
    var text = busy ? "Runs · " + busy : "Runs";
    if (button.textContent !== text) button.textContent = text;
  }

  function consoleTools(f) {
    var items = [];
    if (consoleTheme) items.push(["Theme", "Follow system, light or dark", consoleTheme]);
    var edit = $("console-edit-status");
    if (edit && !edit.hidden && !edit.disabled) items.push(["Status line", "Arrange items", function () {
      $("console-nav").querySelector(".cn-opener")?.focus();
      edit.click();
    }]);
    // Marshal's own Auto. An engine's auto mode is one of its permissions.
    var auto = f.places?.auto;
    if (auto?.locked) items.push([auto.name, "Soon", () => goSection("auto"), auto.does, true]);
    for (const one of f.places?.work?.functions || []) items.push([one.name, one.ready ? one.does : one.why || one.does, () => goSection("tasks", "function:" + one.id)]);
    var diff = Array.from($("console-attention")?.querySelectorAll("button") || []).find(button =>
      button.textContent === "Open diff" && !button.disabled && button.getClientRects().length);
    if (diff) items.push(["Open diff", "Review changes", function () {
      if (!downAt && diff.isConnected && !diff.disabled && diff.getClientRects().length) diff.click();
    }]);
    for (const tool of conversationTools) {
      if (tool.ready()) items.push([tool.name, tool.id === "find" ? "In the messages on this page" : "Open an earlier one or begin a new one", tool.run]);
    }
    if (consoleNav) for (const section of navModule.sections) {
      if (section.id !== consoleViewNow()) items.push([section.name, section.says, () => goSection(section.id)]);
    }
    else items.push(["Settings", "All settings", () => goSection("settings")]);
    for (const group of f.places?.settings?.groups || []) for (const one of group.settings || []) {
      items.push([one.title, one.words || one.why, () => goSection("settings", one.id), [group.heading, one.why].join(" ")]);
    }
    return items;
  }

  function consoleFunctionsHook(slot) {
    var adapter;
    function closePreview() {
      if (commandPreview && commandPreview.anchor === slot) closeCommandPreview();
    }
    return {
      mount: function (composer) {
        adapter = createConsoleFunctionsAdapter({newWorkRequest, sendNow: sendCommandNow});
        adapter.mount(slot, composer);
      },
      update: function (f, state) {
        // Reconcile this preview before the adapter reads its panel and feedback.
        if (!f) closePreview();
        else if (commandPreview && commandPreview.anchor === slot) checkCommandPreview();
        // Only a reconciled chat receipt dismisses the sheet.
        var send = state.send;
        if (send) state.send = async function (text) {
          return await send(text);
        };
        // The adapter ignores null. Withdraw actions while keeping the draft offline.
        state.tools = () => f ? consoleTools(f) : [];
        var build = f?.settingsActions?.capabilities?.find(c => c.op === "manual/build" &&
          c.token && c.taskId && c.attemptId && c.runId && c.target.kind === "run" && c.target.id === c.runId);
        state.buildTask = build?.taskId;
        state.empty = !!f && !f.thread?.turns?.length && !f.console?.attention && !f.top?.run;
        state.contextWindow ??= f?.marshal?.contextWindow;
        adapter.update(f || {}, state);
      },
      dispose: function () {
        closePreview();
        adapter.dispose();
      }
    };
  }

  function updateConsoleConversation(f) {
    if (conversationClosed || !token) return;
    if (!f) {
      if (consoleDelivery) consoleDelivery.lost();
      if (conversation) conversation.update(null);
      return;
    }
    var project = f.settingsActions && f.settingsActions.projectId;
    if (conversation && (project !== conversationProject || !!f.act !== conversationOwner)) {
      disposeConsoleConversation();
    }
    if (!project || !document.head) return;
    var dock = $("console-composer"), slot = $("console-functions");
    var withFunctions = slot && slot.parentElement === dock;
    var loadChat = typeof mountConsoleConversation !== "function" || typeof createConsoleThread !== "function" ||
      typeof createConsoleComposer !== "function";
    var loadFunctions = withFunctions && (typeof createConsoleFunctions !== "function" ||
      typeof createConsoleFunctionsAdapter !== "function");
    if (loadChat || loadFunctions) {
      if (!conversationLoading) {
        var scripts = loadChat ? ["/console-marks.js", "/console-ask.js", "/console-particles.js", "/console-living.js", "/console-level.js", "/console-thread-turn.js", "/console-reading.js", "/console-pair.js", "/console-thread.js", "/console-composer.js", "/console-conversation.js"] : [];
        // The names of engines and models, for the scripts that import nothing.
        if (loadChat) import("/console-engines.js").then(function (module) {
          window.consoleNames = module;
          if ($("offline").hidden && frame) render(frame, true);
        }, function () { /* The names stay as they came. */ });
        conversationLoading = Promise.all(scripts.map(loadConversationScript))
          .then(function () {
            if (loadFunctions) return loadConversationScript("/console-functions.js")
              .then(() => loadConversationScript("/console-functions-adapter.js"));
          }).then(function () {
            if ($("offline").hidden) updateConsoleConversation(frame);
          }).catch(function () {
            if (!conversationClosed && token && $("offline").hidden) {
              setText("console-thread", "Could not load the conversation. Reload this page.");
            }
          });
      }
      return;
    }
    if (!conversation) {
      conversationProject = project;
      conversationOwner = !!f.act;
      if (typeof readConsoleToolOutput !== "function") return;
      createConsoleThread.readOutput = (block, turn) =>
        readConsoleToolOutput(evGet, frame?.conversation?.id, block, turn);
      createConsoleThread.now = boardNow;
      createConsoleThread.signIn = f.act ? function (button, action, fields) { return pressPlace(button, "team", action, fields); } : null;
      // What went wrong is written into the report. Nothing is sent by this.
      createConsoleThread.report = frame?.places?.install?.can?.report ? function (why) { goSection("report", "The reply ended early: " + why); } : null;
      conversation = mountConsoleConversation($("console-thread"), dock, {
        composer: withFunctions ? consoleFunctionsHook(slot) : null,
        composerCapabilities, newWorkRequest, commandCapability, refresh,
        settingPost, settingReceipt, settingSubmitted, rememberSetting, savedSetting,
        forgetSetting, saveInterruptedReceipt, receiptMessage, draft: consoleDraft, say: sayFromConsole, provider: providerFunctions
      });
    }
    if (f.conversation) loadConsoleProvider();
    var drawn = withDelivery(f);
    createConsoleThread.goBack = consoleDelivery && f.act && f.conversation?.facts?.can?.copy ? turn => consoleDelivery.goBack(turn) : null;
    createConsoleThread.two = f.act && f.conversation?.facts?.second ? pressTwo : null;
    conversation.update(drawn);
  }

  // One press about the two models of the conversation. A lost answer is asked for
  // again under the same ID, so that it never becomes a second press.
  function pressTwo(button, body) {
    var whole = {conversation: frame?.conversation?.id, request: conversationRequestID(), ...body};
    button.disabled = true;
    (async function () {
      for (var tries = 0; tries < 20; tries++) {
        var answer = await providerFunctions.post(whole).catch(() => null);
        if (answer?.status === "done") return;
        if (answer?.status === "refused") return feedback("bad", answer.text);
        await conversationPause();
      }
      feedback("bad", "Not known whether this was done. Look at the conversation before you try again.");
    })().finally(function () { button.disabled = false; refresh(); });
  }

  function updateConsoleArchitecture(f, display) {
    if (conversationClosed || !token) return;
    var project = f && (f.settingsActions ? f.settingsActions.projectId : f.top.project);
    var saved = !!(display && display.preference && display.preference.advanced === true);
    // The first frame can come without the settings. The view a link opened
    // stays when they arrive.
    var kept = viewHere ? consoleViewNow() : "chat";
    if (saved) viewHere = false;
    else if (viewAsked) viewHere = true;
    var advanced = saved || viewHere;
    var nav = $("console-views"), map = $("console-map");
    if (consoleArchitecture && (!advanced || !project || project !== architectureProject || !!f.act !== architectureOwner)) {
      var focused = map.contains(document.activeElement) || nav.contains(document.activeElement) ||
        (logsOpen && $("console-logs").contains(document.activeElement)) ||
        (healthView && $("console-health").contains(document.activeElement)) ||
        (sectionOpen && $("console-section").contains(document.activeElement));
      disposeConsoleArchitecture();
      if (advanced && project && kept !== "chat" && !viewAsked) viewAsked = {name: kept};
      if (focused) focusConsoleHeading();
    }
    if (!advanced || !project) return;
    if (!$("offline").hidden) {
      if (consoleArchitecture) {
        architectureOffline = true;
        if (healthView) {
          closeHealthPreview();
          $("console-health").querySelectorAll("button").forEach(button => { button.hidden = true; });
        }
        if (architectureOpen) closeCommandPreview();
        nav.hidden = true;
        // What is open stays to be read. It is asked for again afterwards.
        $("console-chat").hidden = architectureOpen || logsOpen || !!healthView || !!sectionOpen;
        updateConsoleViews(f, consoleViewNow());
      }
      return;
    }
    if (!architectureModules) {
      if (!architectureLoading) {
        architectureLoading = Promise.all([
          import("/console-architecture.js"), import("/console-architecture-adapter.js"),
          // Load optional views independently so one failure leaves the others available.
          optionalViews[2]("").catch(() => null),
          null,
          optionalViews[4]("").catch(() => null)
        ])
          .then(function (modules) {
            architectureModules = modules;
            viewsAskedAt = Date.now();
            if (frame) updateConsoleArchitecture(frame, consoleDisplay(frame));
          }, function () {
            if (!conversationClosed && token) {
              setText("console-offline", "Could not load Architecture. Reload this page.");
              show("console-offline", true);
            }
          });
      }
      return;
    }
    loadMissingViews();
    // The navigation offers what loaded when it was built. Build it again
    // only while the conversation is on screen, so no open view is lost.
    if (viewsCame && consoleArchitecture && !architectureOpen && !logsOpen && !healthView && !sectionOpen &&
        !nav.contains(document.activeElement)) disposeConsoleArchitecture();
    if (!consoleArchitecture) {
      viewsCame = false;
      architectureProject = project;
      architectureOwner = !!f.act;
      var logs = architectureModules[2];
      if (logs) consoleLogs = logs[1].mountConsoleLogsView({logs: $("console-logs"), nav}, logs[0]);
      var instance = architectureModules[1].mountConsoleArchitecture({nav: nav, map: map}, architectureModules[0], {
        get: evGet,
        // One press, for the map alone.
        press: (button, action, fields) => architectureOffline ? Promise.resolve(null) : pressPlace(button, "map", action, fields),
        feedback: feedback,
        open: {
          chat: () => switchView("chat"),
          architecture: () => switchView("architecture"),
          logs: consoleLogs && (() => switchView("logs")),
          limits: architectureModules[4] && (() => switchView("limits")),
          host: architectureModules[4] && (() => switchView("host"))
        }
      });
      function switchView(current) {
        if (instance !== consoleArchitecture || architectureOffline) return;
        rememberConsoleView(current);
        goConsoleView(current);
      }
      consoleArchitecture = instance;
    }
    nav.hidden = false;
    if (architectureOffline) {
      architectureOffline = false;
      $("console-chat").hidden = architectureOpen || logsOpen || !!healthView || !!sectionOpen;
      if (healthView) $("console-health").querySelectorAll("button").forEach(button => { button.hidden = false; });
      // Mark the hidden map stale before reopening so reconnect reads once.
      consoleArchitecture.reload();
    }
    if (architectureOpen && commandPreview && commandPreview.body.op === "architecture/note.add" &&
        ((f.review && f.review.readOnly) || !commandCapability(commandPreview.body))) closeCommandPreview();
    if (viewAsked) openAskedView(f, saved);
    // Back in Chat, a view opened with Advanced off is over.
    if (viewHere && consoleViewNow() === "chat") {
      var inside = nav.contains(document.activeElement);
      disposeConsoleArchitecture();
      if (inside) focusConsoleHeading();
      return;
    }
    if (consoleArchitecture) updateConsoleViews(f, consoleViewNow());
  }

  function consoleViewNow() {
    return architectureOpen ? "architecture" : logsOpen ? "logs" : healthView || sectionOpen || "chat";
  }
  function goConsoleView(current) {
    var returnFocus = healthView && $("console-health").contains(document.activeElement);
    showConsoleView(current);
    renderConsole(frame);
    if (returnFocus) $("console-views").querySelector('[aria-current="page"]')?.focus();
  }
  // The address names the section on screen, also when a button opened it.
  function keepAddress(now) {
    var to = now === "chat" ? "#console" : "#console/" + now;
    if (viewAsked || location.hash === to || now !== "chat" && location.hash.indexOf(to + "/") === 0) return;
    try { history.replaceState(history.state, "", to); } catch (e) { /* the address stays */ }
  }
  // A view the owner opens is a step in the browser's history, so that Back
  // returns to the view before it.
  function rememberConsoleView(current) {
    if (current === consoleViewNow()) return;
    try { history.pushState(viewHere ? {consoleView: current, asked: true} : {consoleView: current}, "", "#console"); } catch (e) { /* Back then leaves the Console. */ }
  }
  var consoleViewBack, consoleAskedBack;
  function returnConsoleView() {
    var current = consoleViewBack;
    consoleViewBack = undefined;
    if (current === undefined || !frame ||
        current === consoleViewNow() || architectureOffline) return;
    if (!consoleArchitecture) {
      if (consoleAskedBack && current !== "chat") openConsoleView(current);
      return;
    }
    goConsoleView(current);
  }

  function updateConsoleViews(f, current) {
    // The navigation must mark the destination before Logs returns focus.
    var advanced = viewHere || undefined;
    consoleArchitecture.update(f, {current, advanced});
    consoleLogs?.update(f, {current, advanced});
    if (healthView && !architectureOffline) updateConsoleHealth(f);
    if (sectionOpen) updateSection(f);
  }

  function updateConsoleHealth(f) {
    var slot = $("console-health");
    if (!consoleHealth) {
      slot.hidden = false;
      slot.scrollTop = 0;
      var pane = architectureModules[4].mountConsoleHealth(slot, healthView, {
        press: function (button, place, action, fields) {
          return pane !== consoleHealth || architectureOffline || !slot.contains(button) ? Promise.resolve(null) : pressPlace(button, place, action, fields);
        },
        get: evGet,
        show: goSection
      });
      consoleHealth = pane;
    }
    // Skip hidden clock renders without delaying a new authority frame or
    // dating a gauge reading later than it arrived.
    if (document.hidden && f === healthFrame && f.system === healthSystem) return;
    healthFrame = f;
    healthSystem = f.system;
    consoleHealth.update(f, boardNow());
  }

  // Every frame reaches the pane, in a hidden tab too: a change looks up its
  // renewed authority in the frame that refresh() has just drawn.
  // ---- the Console's sections ----------------------------------------------
  // console-nav.js draws the way to every section. A section of its own is the
  // module /console-<id>.js with its styles in console-<id>.css:
  //
  //   export function mountConsoleView(slot, board) -> {update(frame, view), dispose(), open(detail)}
  //
  // The slot is empty and scrolls. update comes at once after the mount, with
  // every frame, every five seconds with the host's gauges and when the
  // connection goes; view is {now, offline}. open is optional and gets what
  // stands behind the section in its address (#console/memory/<record>).
  // The board is what a section may use:
  //   get(path), post(path, body)          {ok, code, d}
  //   capabilities()                       the actions the frame offers now
  //   workRequest(cap, payload), settingRequest(cap, value), teamPayload(cap, value)
  //   act(body, button)                    carries it out with this one press
  //   preview(body, button, notify)        asks first, for what cannot be undone
  //   openAccepted(cap, button), refresh(), feedback(kind, text)
  //   frame(), now(), show(section, detail)
  var consoleNav, navModule, navLoading, navView = "chat";
  var sectionOpen = "", section = null, sectionModules = {}, sectionAsked = 0;

  function leaveSection() {
    var slot = $("console-section");
    sectionAsked++;
    if (!sectionOpen) return;
    forgetFailure();
    if (commandPreview?.anchor === slot) {
      closeCommandPreview();
      feedback("", "");
    }
    if (section) section.dispose();
    section = null;
    sectionOpen = "";
    slot.replaceChildren();
    slot.hidden = true;
  }

  // The address is relative: the page stands at "/", and in the showroom in a folder.
  function sectionStyle(id) {
    var href = "console-" + (id === "reviews" ? "tasks" : id) + ".css";
    if (document.querySelector('link[href$="' + href + '"]')) return Promise.resolve();
    return new Promise(function (done) {
      var sheet = document.createElement("link");
      sheet.rel = "stylesheet";
      sheet.href = href;
      sheet.onload = sheet.onerror = done;
      document.head.appendChild(sheet);
    });
  }

  function pressPlace(button, place, action, fields) {
    if (button) button.disabled = true;
    return problemPost("/api/do", Object.assign({}, fields, {section: place, action: action})).then(function (r) {
      if (r.ok && r.d.status === "done") { feedback("", ""); forgetFailure(); return r.d; }
      if (!r.d?.state) feedback("bad", r.d?.text || "Marshal is not answering.");
      return r.d?.state ? r.d : null;
    }, function () { feedback("bad", "Marshal is not answering."); return null; }).finally(function () { if (button) button.disabled = false; });
  }

  function sectionBoard(id, slot) {
    var mine = sectionAsked;
    function here(button) { return mine === sectionAsked && sectionOpen === id && !downAt && (!button || slot.contains(button)); }
    return {
      id: id, get: evGet, post: problemPost, now: boardNow, refresh: refresh, feedback: feedback,
      // One press on a button of the section, for a place of the frame. It answers
      // with what Marshal said, or with null after saying why it was not done.
      press: function (button, place, action, fields) { return here(button) ? pressPlace(button, place, action, fields) : Promise.resolve(null); },
      // A file of Marshal for the browser to keep; it answers with why there is none.
      save: function (path, name) {
        return boardFetch(path, {cache: "no-store", credentials: "omit", headers: auth()}).then(function (r) {
          if (!r.ok || /json/.test(r.headers.get("Content-Type") || "")) return r.json().then(d => d?.text || "This could not be read.");
          var told = /filename="?([^";]+)"?/.exec(r.headers.get("Content-Disposition") || "");
          return r.blob().then(function (blob) {
            var link = document.createElement("a"), address = URL.createObjectURL(blob);
            link.href = address;
            link.download = told ? told[1] : name;
            document.body.append(link);
            link.click();
            link.remove();
            setTimeout(() => URL.revokeObjectURL(address), 10000);
            return "";
          });
        }).catch(() => "Marshal is not answering.");
      },
      send: function (path, file) { return providerFetch(path, "application/octet-stream", file); },
      frame: function () { return frame; },
      capabilities: function () { return (frame?.settingsActions?.capabilities || []).filter(c => c.token); },
      workRequest: newWorkRequest, settingRequest: newSettingRequest, teamPayload: teamPayload,
      act: function (body, button) { return here(button) ? doNow(body, button) : Promise.resolve(); },
      preview: function (body, button, notify) { if (here(button)) return previewSetting(body, button, null, notify || previewNotRefreshed); },
      openAccepted: function (cap, button) { if (here(button)) return openAccepted(cap, button, here); },
      show: goSection
    };
  }

  function updateSection(f) {
    var id = sectionOpen, slot = $("console-section");
    if (section) {
      section.update(f, {now: boardNow(), offline: !!downAt});
      if (commandPreview?.anchor === slot &&
          (!slot.contains(commandPreview.trigger) || !commandCapability(commandPreview.body)?.token)) {
        closeCommandPreview();
        feedback("bad", "This action changed. Look it over and preview it again.");
      }
      return;
    }
    if (!slot.hidden) return;
    slot.hidden = false;
    slot.scrollTop = 0;
    loadSection(id, "");
  }

  function loadSection(id, again) {
    var slot = $("console-section"), mine = ++sectionAsked;
    var wait = navModule.arriving(slot, id, function () { loadSection(id, "?again=" + sectionAsked); });
    var ready = sectionModules[id] ? Promise.resolve(sectionModules[id]) :
      Promise.all([import("/console-" + (id === "reviews" ? "tasks" : id) + ".js" + again), sectionStyle(id)]).then(x => x[0]);
    ready.then(function (module) {
      if (mine !== sectionAsked || sectionOpen !== id) return;
      if (!module.mountConsoleView) throw new Error("no view");
      sectionModules[id] = module;
      slot.replaceChildren();
      section = module.mountConsoleView(slot, sectionBoard(id, slot));
      if (frame) updateSection(frame);
      if (sectionDetail) openDetail(id, sectionDetail);
    }).catch(function (error) {
      if (mine !== sectionAsked || sectionOpen !== id) return;
      if (section) { console.error(error); return; }
      wait.missing();
    });
  }

  // openDetail shows one thing of a section that has just opened.
  var sectionDetail = "";
  function openDetail(id, detail) {
    sectionDetail = "";
    if (!detail) return;
    if (id === "architecture") { consoleArchitecture?.deepLink("#arch-" + encodeURIComponent(detail)); return; }
    var view = id === "limits" || id === "host" ? consoleHealth : id === "logs" ? consoleLogs : section;
    if (view) view.open?.(detail);
    else sectionDetail = detail;
  }

  // goSection opens a section of the Console, from the rail, a link or a view.
  function goSection(id, detail) {
    var locked = frame?.places?.[id];
    if (locked?.locked) { feedback("wait soon", locked.says); return; }
    if (consoleSections.indexOf(id) < 0) return;
    if (id === consoleViewNow()) { viewAsked = null; openDetail(id, detail); updateConsoleNav(frame); return; }
    if (consoleArchitecture && (!architectureOffline || id === "chat")) {
      viewAsked = null;
      if (!architectureOffline) rememberConsoleView(id);
      goConsoleView(id);
      openDetail(id, detail);
    } else if (!downAt) {
      openConsoleView(id, function () {});
      if (viewAsked) viewAsked.detail = detail;
      else openDetail(id, detail);
    }
  }

  // The pages of the earlier Board and the sections that took their place.
  function sectionOf(hash) {
    if (hash === "#home") return "chat";
    if (hash.indexOf("#arch-") === 0) return "architecture/" + hash.slice(6);
    var m = /^#(work|architecture|memory|team|activity|settings)(?:\/(.*))?$/.exec(hash);
    if (!m) return !hash || /^#console(?:\/|$)/.test(hash) ? "" : "chat";
    if (m[1] === "work") return "tasks" + (m[2] ? "/" + m[2] : "");
    if (m[1] === "settings" && /^report(?:\/|$)/.test(m[2] || "")) return m[2];
    return m[1];
  }
  // Nothing in the Console leads to a page of the earlier look: an address of
  // one is turned to its section before the page reads it.
  function rehome() {
    var to = sectionOf(location.hash);
    if (!to) return;
    try { history.replaceState(null, "", "#console/" + to); } catch (e) { /* The address opens as it is. */ }
  }

  // The owner's choice in Settings of how the sections stand: "menu" opens
  // them from the M, "icons" keeps a rail of them in sight. This browser keeps
  // it, as it keeps the theme. A phone always has the menu.
  var sectionsForm = {
    now: "",
    current: function () {
      if (!this.now) {
        try { this.now = localStorage.getItem("marshal-board-sections"); } catch (e) { /* The menu. */ }
        if (this.now !== "icons") this.now = "menu";
      }
      return this.now;
    },
    choose: function (form) {
      this.now = form === "icons" ? "icons" : "menu";
      if (!keepLook("navigation", this.now)) try { localStorage.setItem("marshal-board-sections", this.now); } catch (e) { /* Keep the choice for this page. */ }
      if (consoleNav) consoleNav.layout();
    }
  };

  function updateConsoleNav(f) {
    var root = $("console-nav");
    if (!root) return;
    if (!navModule) {
      if (!navLoading) navLoading = import("/console-nav.js").then(function (module) {
        navModule = module;
        updateConsoleNav(frame);
      }).catch(function () { navLoading = null; });
      return;
    }
    if (!consoleNav) {
      var phone = window.matchMedia("(max-width:719px)");
      consoleNav = navModule.mountConsoleNav(root, {open: goSection, sheet: () => phone.matches || sectionsForm.current() === "menu",
        tools: conversationTools, menu: $("console-menu")});
    }
    var current = viewAsked?.step ? viewAsked.name : consoleViewNow();
    consoleNav.update(f, {current: current, offline: !!downAt});
    var now = consoleViewNow();
    keepAddress(now);
    if (now === navView) return;
    navModule.arrive(["console-chat", "console-composer", "console-map", "console-health", "console-logs", "console-section"].map($), navView, now);
    navView = now;
  }

  // doNow carries out the action of the button that was pressed, with no
  // second question. The server still binds it to what the page shows.
  function doNow(body, button) {
    if (sessionStorage.getItem(settingSubmitted)) {
      feedback("wait", "Checking the previous action…");
      return recoverSetting();
    }
    closeCommandPreview();
    if (button) button.disabled = true;
    feedback("wait", "Sending the action…");
    return settingPost(Object.assign({}, body, {preview: true})).then(function (preview) {
      body.confirmation = preview.confirmation;
      return refresh(); // The preview spent the token; the next frame brings another.
    }).then(function () {
      rememberSetting(body);
      sessionStorage.setItem(settingSubmitted, body.requestId);
      return settingPost(body).then(receipt => Promise.resolve(showSettingReceipt(body, receipt)).then(() => receipt), function (e) {
        return e.code === "not_started" ? settingNotStarted(body, e.message) : recoverSetting(e.message);
      });
    }).catch(function (e) {
      feedback("bad", e.message, e.commandFailureSequence);
    }).finally(function () { if (button) button.disabled = false; });
  }

  // A preview that could not get a fresh frame ends without its own message.
  function previewNotRefreshed(state) {
    if (state === "refused" && $("feedback").className === "feedback wait") {
      feedback("bad", "Could not refresh this action. Preview it again when connected.");
    }
  }

  function focusConsoleHeading() {
    $("console-lead").focus();
  }

  // Right after a step the frame can still name the owner while its own words
  // say that nothing waits. That is no card, heading or sign of waiting.
  function withoutEmptyAttention(f) {
    if (f) f = attentionModule?.attentionFrame?.(f) || f;
    var c = f && f.console, kind = c && c.attention && c.attention.kind, n = f && f.nowLine || {}, words;
    if (kind === "owner" || kind === "chat") words = kind === "chat" && n.chatPrompt || n.fromYou || (f.waiting && f.waiting.label);
    else if (kind === "inbox" && !(f.inbox && f.inbox.open && f.inbox.open.length)) words = f.inbox && ((f.inbox.lines || [])[0] || f.inbox.next);
    else return f;
    // Without words, a link to a task still has its review to show.
    if (words ? !/^nothing\.?$/i.test(words.trim()) : c.attention.taskId) return f;
    return Object.assign({}, f, {console: Object.assign({}, c, {attention: undefined})});
  }

  function updateConsoleAttention(f) {
    f = withoutEmptyAttention(f);
    var slot = $("console-attention");
    if (!slot || !token || conversationClosed) return;
    if (!f || !$("offline").hidden) {
      if (consoleAttention) {
        closeAttentionPreview();
        consoleAttention.update(null);
      }
      return;
    }
    if (!consoleAttention && !f.console) {
      if (slot.textContent) slot.textContent = "";
      return;
    }
    if (!attentionModule) {
      if (!attentionLoading) {
        attentionLoading = import("/console-attention-adapter.js").then(function (module) {
          attentionModule = module;
          if (frame && !conversationClosed) renderConsole(frame);
          updateConsoleAttention(frame);
        }, function () {
          attentionFailed = true;
          updateConsoleAttention(frame);
        });
      }
      if (attentionFailed) {
        setText("console-attention", f.console.attention ? "Could not load this card. Reload the page to try again." : "");
      }
      return;
    }

    // Use the conversation's launch binding. A token refresh keeps the thread.
    var project = f.settingsActions?.projectId;
    var chat = composerCapabilities(f).find(function (c) {
      return c.op === "run/chat.send" && c.token && c.attemptId && c.runId && c.runId === c.target.id;
    });
    var launch = chat && JSON.stringify([chat.runId, chat.attemptId]);
    if (consoleAttention && (attentionProject !== project || attentionOwner !== !!f.act ||
        (launch && attentionLaunch && launch !== attentionLaunch))) disposeConsoleAttention();
    if (!consoleAttention) {
      attentionProject = project;
      attentionOwner = !!f.act;
      consoleAttention = attentionModule.mountConsoleAttention(slot, {
        send: postBoardStatus, refresh, evGet, cardButtons,
        compose: function () {
          var box = $("console-composer").querySelector("textarea");
          if (!box || box.disabled || $("console-composer").hidden) return false;
          box.focus();
          return true;
        },
        newWorkRequest, previewSetting, settingReceipt,
        message: () => $("feedback").textContent,
        failure: () => $("command-failure").textContent
      });
    }
    if (launch) attentionLaunch = launch;
    // Confirm refreshes the Board before submitting. Even an unchanged
    // capability must not carry that confirmation onto a replacement card.
    var previewCard = commandPreview?.anchor === slot && slot.querySelector(".ca-card");
    consoleAttention.update(f);
    if (previewCard && !previewCard.isConnected) closeAttentionPreview();
  }

  // consoleLead is the Console's heading: one sentence on what waits on the
  // owner, or else on what Marshal does.
  var attentionLeads = {decision: "One decision waits on you.", pause: "The run is paused and waits on you.",
    chat: "One question waits on you.", approval: "One approval waits on you.",
    inbox: "One request waits on you.", owner: "The next step is yours."};
  var decisionLeads = {architecture: "The architecture waits on you.", delivery: "The result waits on you.",
    plan: "The plan waits on you.", requirements: "The requirements wait on you.", ask: "One question waits on you."};
  var workingLeads = {REVIEWING: "Marshal is reviewing.", MERGING: "Marshal is merging.", STARTING: "Marshal is starting.",
    DELIVERING: "Marshal is delivering the result.", "FINAL CHECK": "Marshal is running the final check."};
  var runLeads = {planning: "Marshal is planning.", working: "Marshal is working.", paused: "The run is paused.",
    "limit-paused": "A limit has paused the run.", blocked: "The run is blocked.", failed: "The run failed.",
    cancelled: "The run was cancelled.", "not-delivered": "Closed without delivery.",
    "done-checked": "Done and checked.", "done-unchecked": "Done, not checked."};
  const settingUp = f => f?.decision?.kind === "adapter" && !f.decision.choices?.length;
  function consoleLead(f) {
    if (!f) return "Marshal Console";
    if (!$("offline").hidden) return token ? "Showing the last known state." : "This page is signed out.";
    var c = f.console || {}, state = String(f.top.state || "");
    var current = attentionModule?.attentionLead?.(f);
    if (current) return current;
    // "What next?" after a run asks nothing about it: the heading keeps the result.
    var next = c.attention?.kind === "decision" && f.decision?.kind === "next" && runLeads[c.run];
    if (c.attention && !next) {
      var lead = c.attention.kind === "decision" && f.decision && decisionLeads[f.decision.kind] ||
        attentionLeads[c.attention.kind] || "Something waits on you.";
      if (c.attention.kind === "decision" && settingUp(f) && !c.attention.remaining) return "Marshal is setting up an adapter.";
      // "One" would contradict the count on the card.
      return c.attention.remaining > 0 && /^One /.test(lead) ? "More than one thing waits on you." : lead;
    }
    var queued = f.conversation?.queue || [];
    if (queued.some(function (m) { return m.state === "uncertain" && !m.fromMarshal; })) return "One message waits for your answer.";
    if (queued.some(function (m) { return m.state === "refused" && !m.fromMarshal; })) return "A message was refused.";
    if (c.mode === "manual" && (c.status?.thermalGuard || f.system?.thermalGuard) &&
        (c.run === "ready" || c.run === "working")) return "The host is warm.";
    // The run's own state still says MERGING while the next task builds.
    var rows = f.tasks || [];
    var merged = state === "MERGING" && rows.some(function (t) { return t.state === "building"; }) &&
      !rows.some(function (t) { return t.note === "merging"; });
    if (c.run === "working" && workingLeads[state] && !merged) return workingLeads[state];
    var notRun = /^done-/.test(c.run) && /check not run: .+/.exec(String(f.nowLine.work || ""));
    if (notRun) return "Done. " + sentence(notRun[0]);
    // A review of every task is not the final check of the result.
    if (c.run === "done-unchecked" && (f.plan?.stages || []).some(function (s) { return s.name === "review" && s.state === "done"; }))
      return "Done and reviewed, no final check.";
    // A reply that waits for a limit does not work.
    if (c.run === "working" && (f.thread?.turns || []).at(-1)?.waits) return "Marshal is waiting.";
    if (runLeads[c.run]) return runLeads[c.run];
    if (replying(f)) return "Marshal is replying.";
    if (f.conversation?.limit && queued.some(function (m) { return m.state === "intent" && !m.held; })) return "The limit is used up.";
    // "needs-you" without a card: what waited was just answered.
    if (c.run === "ready" || c.run === "needs-you" || /^ready$/i.test(state)) {
      // The same that stands under it with its buttons, and in the memory.
      var elsewhere = f.waits || [], asks = elsewhere.filter(w => w.blocks).length, more = elsewhere.length;
      if (asks) return asks === 1 ? "One question waits in another place." : asks + " questions wait in other places.";
      var proposed = Math.max(elsewhere.filter(w => w.place === "memory").length, (f.places?.memory?.waiting || []).length);
      if (proposed && proposed >= more) return (proposed === 1 ? "One memory waits" : proposed + " memories wait") + " for your word.";
      return !more ? "Nothing waits on you." : more === 1 ? "One thing waits for your word." : more + " things wait for your word.";
    }
    return state ? sentence(state.toLowerCase()) : "Marshal Console";
  }

  // consoleWhy says under the heading why work stands still, when the server
  // knows it.
  function consoleWhy(f) {
    var n = f.nowLine || {}, run = f.console && f.console.run;
    if (f.chat && f.chat.stage === "provider error" && f.chat.error) return "Planning cannot go on: " + sentence(f.chat.error);
    if (run === "not-delivered" && n.notDelivered) return sentence(n.notDelivered) + (n.deliveryBranch ? " " + n.deliveryBranch + " was not changed." : "");
    if (n.stallWaiting) return sentence(n.stallWaiting);
    return "";
  }

  // An empty conversation begins in the middle of the page. With the first
  // message the box travels to its place at the foot.
  var beginnings = ["Read this project and explain it", "Find the weakest part and fix it", "Plan the next feature with me"];
  // Only the box moves when the page begins.
  function consoleStart(on, f) {
    var shell = $("console-shell"), box = $("console-composer"), starts = $("console-starts");
    if (!starts || !shell.toggleAttribute) return;
    var steps = planningOffered(f);
    if (on && changed("console-starts", ["begin"].concat(steps.map(stepBinding)))) {
      clear(starts);
      consoleBeginnings(starts, box);
      steps.forEach(function (step) { starts.append(stepButton(step)); });
    }
    show("console-starts", on);
    if (on === shell.hasAttribute("data-start")) return;
    var from = box.getBoundingClientRect().top;
    shell.toggleAttribute("data-start", on);
    var way = from - box.getBoundingClientRect().top;
    if (!on && way && !document.hidden && box.animate && window.matchMedia("(prefers-reduced-motion: no-preference)").matches)
      box.animate([{transform: "translateY(" + way + "px)"}, {transform: "none"}], {duration: 460, easing: "cubic-bezier(.25,1,.5,1)"});
  }
  // The steps of planning in Manual that can be taken now. Each is one press.
  var planningSteps = [["manual/use-plan", "Use the approved plan"], ["manual/approve", "Approve plan"],
    ["manual/tasks.import", "Import the prepared tasks"], ["manual/tasks", "Prepare tasks"],
    ["manual/plan", "Draft requirements and design"], ["manual/goal", "Save as the goal"]];
  function planningOffered(f) {
    var caps = f && !downAt && f.act && f.console?.mode === "manual" && f.settingsActions?.capabilities || [];
    return planningSteps.flatMap(function (step) {
      var c = caps.find(function (c) { return c.op === step[0] && c.token; });
      return c ? [{cap: c, label: step[1]}] : [];
    });
  }
  // A proposed change of the goal can be denied in every mode, also while a
  // card waits. It asks first.
  function denialOffered(f) {
    var c = f && !downAt && f.act && f.settingsActions?.capabilities?.find(function (c) { return c.op === "run/amend.deny" && c.token; });
    return c ? [{cap: c, label: "Deny the proposed change"}] : [];
  }
  function stepBinding(step) { return [step.cap.op, step.cap.target.id, step.cap.runId, step.cap.revision, step.cap.attemptId]; }
  function stepButton(step) {
    var b = el("button", "console-step", step.label);
    b.type = "button";
    b.onclick = function (event) { if (!(event?.detail > 1)) takeStep(step, b); };
    return b;
  }
  // The words in the message box become the goal. Without words the box waits
  // for them.
  function takeStep(step, button) {
    var binding = JSON.stringify(stepBinding(step));
    var now = planningOffered(frame).concat(denialOffered(frame)).find(function (s) { return JSON.stringify(stepBinding(s)) === binding; });
    if (!now) return feedback("bad", "This step is not offered any more.");
    if (step.cap.op === "run/amend.deny") return previewSetting(newWorkRequest(now.cap, {}), button);
    if (step.cap.op !== "manual/goal") return sendCommandNow(newWorkRequest(now.cap, {}), button);
    if ($("console-composer").hidden) goSection("chat");
    var input = $("console-composer").querySelector(".cc-input"), text = input ? input.value.trim() : "";
    if (!text) {
      feedback("wait", "Write the goal in the message box first.");
      if (input) input.focus();
      return;
    }
    return sendCommandNow(newWorkRequest(now.cap, {text: text}), button, function () {
      if (input.value.trim() !== text) return;
      input.value = "";
      input.dispatchEvent(new Event("input", {bubbles: true}));
    });
  }
  // Under the message box, while no card waits and the page does not begin.
  function consoleSteps(f, starting) {
    var row = $("console-steps");
    if (!row) return;
    var steps = starting || !f || f.console?.attention || replying(f) ? [] : planningOffered(f);
    if (!starting) steps = steps.concat(denialOffered(f));
    show("console-steps", !!steps.length);
    if (!changed("console-steps", steps.map(stepBinding))) return;
    clear(row);
    steps.forEach(function (step) { row.appendChild(stepButton(step)); });
  }

  function consoleBeginnings(starts, box) {
    beginnings.forEach(function (words) {
      var b = el("button", "", words);
      b.type = "button";
      b.onclick = function () {
        var input = box.querySelector(".cc-input");
        if (!input || input.readOnly) return;
        input.value = words;
        input.dispatchEvent(new Event("input", {bubbles: true}));
        box.querySelector(".cc-submit").click();
        input.focus({preventScroll: true});
      };
      starts.append(b);
    });
  }

  // An order that Marshal carried out itself can stand below the answer that is
  // still written.
  function replying(f) {
    var turn = (f && f.thread && f.thread.turns || []).filter(function (t) { return t.engine !== "Marshal"; }).slice(-1)[0];
    return !!turn && [turn, turn.second].some(one => one && (one.state === "running" || one.state === "streaming"));
  }

  // consoleTitle is the browser tab's: what waits, else whether Marshal works.
  function consoleTitle(f) {
    if (!$("offline").hidden) return "Disconnected · Marshal";
    var c = f && f.console || {}, left = c.attention && c.attention.remaining;
    if (settingUp(f) && !left) return "Working · Marshal";
    if (c.attention && !c.quietResult) return (left > 0 ? left + 1 + " need you" : left === 0 ? "1 needs you" : "Needs you") + " · Marshal";
    var others = (f && f.waits || []).filter(w => w.blocks).length;
    if (others) return (others === 1 ? "1 needs you" : others + " need you") + " · Marshal";
    return (c.run === "planning" || c.run === "working" || replying(f) ?
      "Working · " : "") + "Marshal";
  }

  function renderPlanner(f) {
    var slot = $("console-planner");
    if (!slot) return false;
    var choices = f && !downAt ? teamCapabilities(f).filter(function (c) { return plannerAction(c); }) : [];
    // Nothing to choose and nothing drawn: there is nothing to do.
    if (!choices.length && !slot.firstChild) return false;
    slot.hidden = !choices.length;
    if (!changed("console-planner", [pending, f?.settingsActions?.projectId, choices.map(c => [c.op, c.target.id, c.attemptId])])) return !!choices.length;
    slot.replaceChildren();
    if (!choices.length) return false;
    var note = el("span", "", / and go on$/.test(choices[0].values[0]) ?
      "This engine was never checked. The check makes one model call." : choices[0].op === "team/provider.check" ?
      "Check for a working model with one model call. Then press Enter to send." : "Which engine is your Marshal?");
    slot.append(note);
    choices.forEach(function (c) {
      var pick = button("ghost", c.values[0], async function () {
        var body = newWorkRequest(c, teamPayload(c));
        slot.querySelectorAll("button").forEach(b => b.disabled = true);
        note.textContent = "Checking…";
        try {
          var preview = await settingPost({...body, preview: true});
          if (!preview.confirmation || !slot.contains(pick)) return;
          body.confirmation = preview.confirmation;
          await refresh();
          if (!slot.contains(pick)) return;
          if (sessionStorage.getItem(settingSubmitted)) return recoverSetting();
          rememberSetting(body);
          sessionStorage.setItem(settingSubmitted, body.requestId);
          var receipt = await settingPost(body);
          note.textContent = receiptMessage(receipt);
          await showSettingReceipt(body, receipt);
        } catch (e) {
          note.textContent = e.message;
          if (e.code === "not_started") return settingNotStarted(body, e.message);
          if (savedSetting()?.requestId === body.requestId) return recoverSetting(e.message);
        } finally {
          if (slot.contains(pick)) slot.querySelectorAll("button").forEach(b => b.disabled = false);
        }
      });
      slot.append(pick);
    });
    return true;
  }

  // Sentences of Marshal that belong to no reply. They stand here until they are
  // closed, then in no window any more.
  function drawNotices(f) {
    var told = f && f.notices || [], box = $("console-notice");
    if (!f || !changed("console-notice", told)) return;
    box.querySelector("span").textContent = told.join(" ");
    box.querySelector("button").onclick = function () {
      box.hidden = true;
      conversationPost({request: conversationRequestID(), action: "noticed", value: String(told.length)}).then(refresh, function () { feedback("bad", "Marshal is not answering."); });
    };
    box.hidden = !told.length;
  }

  // Those that stand by themselves, with a list or a button of their own.
  function drawTold(f) {
    var told = f && f.told || [];
    if (!f || !changed("console-told", told)) return;
    $("console-told").replaceChildren(...told.map(function (one) {
      var box = el("div", "return-note"), words = el("div", "told-words"), shut = el("button", "", "Dismiss");
      box.setAttribute("role", "status");
      words.append(el("span", "", one.text));
      if (one.lines.length) {
        var list = el("ul");
        list.append(...one.lines.map(function (line) { return el("li", "", line); }));
        words.append(list);
      }
      box.append(words);
      if (one.look) {
        var look = el("button", "", one.look.button);
        look.type = "button";
        look.onclick = function () { goSection(one.look.section, one.look.detail); };
        box.append(look);
      }
      shut.type = "button";
      shut.setAttribute("aria-label", "Dismiss: " + one.text);
      shut.onclick = function () {
        box.hidden = true;
        conversationPost({request: conversationRequestID(), action: "close-told", value: one.number}).then(refresh, function () { box.hidden = false; feedback("bad", "Marshal is not answering."); });
      };
      box.append(shut);
      return box;
    }));
  }

  function renderConsole(f) {
    var offline = $("offline");
    var calm = withoutEmptyAttention(f), lead = consoleLead(calm);
    document.title = consoleTitle(calm);
    var project = f && f.top.project;
    var empty = f && offline.hidden && f.screen === "ready" && !f.top.run && !f.top.inbox &&
      !f.decision && !f.paused && !f.lastRun && !f.nowLine.chatPrompt && !f.nowLine.chatStartup &&
      !f.nowLine.chatQueued && !(f.marshalSays && f.marshalSays.text);
    var display = consoleDisplay(f);
    updateConsoleStatus(f);
    updateRunsButton(f);
    updateFirst(f);
    updateAbout(f);
    updateNews(f);
    followLook(f);
    updateConsoleConversation(offline.hidden ? f : null);
    updateConsoleArchitecture(f, display);
    updateConsoleNav(f);
    drawNotices(f);
    drawTold(f);
    var choosing = renderPlanner(f);
    if (choosing && document.activeElement === $("console-lead")) focusConsoleHeading();
    // The card that asks for the engine keeps the page's heading above it.
    show("console-lead", !choosing || !!f.console?.attention);
    var starting = !choosing && !!empty && !calm.console?.attention && !replying(f) && !(f.thread && f.thread.turns && f.thread.turns.length) &&
      consoleViewNow() === "chat";
    consoleStart(starting, f);
    drawDots(starting);
    consoleSteps(calm, starting || !!choosing);
    var why = choosing || !f || !offline.hidden ? "" : consoleWhy(f);
    setText("console-why", why);
    show("console-why", !!why);
    if (starting) lead = "What should Marshal build?";
    waitsPage = {lead: $("console-lead").hidden ? "" : lead, talking: !!f?.thread?.turns?.length, card: !!f?.console?.attention};
    updateWaits(f);
    if (!changed("console", [lead, project, offline.hidden, offline.textContent])) return;
    setText("console-lead", lead);
    setText("console-project", project);
    setText("console-offline", offline.hidden ? "" : lostWords());
    show("console-offline", !offline.hidden);
  }

  $("command-failure").addEventListener("click", dismissCommandFailure);
  $("command-failure").addEventListener("keydown", function (e) {
    if (e.key === "Enter" || e.key === " " || e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      dismissCommandFailure();
    }
  });
  document.addEventListener("input", function (e) {
    if (e.target.matches("input, textarea") || e.target.isContentEditable) dismissCommandFailure();
  }, true);

  // ---- Memory ------------------------------------------------------------------
  var memState = { category: "", view: "active", q: "", entries: [], next: "", counts: null, selected: "", record: null, shown: false, seq: 0, recordSeq: 0, timer: null };
  function memBytes(text) { return new TextEncoder().encode(String(text || "")).length; }
  function memSummary(body) {
    var p = body.payload || {}, what = body.op.replace("memory/", "");
    var rec = memState.record && memState.record.id === p.key ? memState.record : null;
    var parts = [cap(what) + " " + p.key + (rec ? " (" + rec.title + ")" : "")];
    if (p.category) parts.push("as " + p.category);
    if (p.title) parts.push("title: " + p.title);
    if (p.body) parts.push(plural(memBytes(p.body), "byte") + " of text");
    if (p.reason) parts.push("reason: " + p.reason);
    return parts.join(" · ");
  }
  // ---- end Memory --------------------------------------------------------------

  // ---- Settings ------------------------------------------------------------------
  var PROVIDER_NAMES = { codex: "Codex", claude: "Claude", agy: "Antigravity", antigravity: "Antigravity", opencode: "OpenCode" };
  function providerSetting(p, kind) {
    var name = PROVIDER_NAMES[p];
    if (kind === "enabled") return { g: "providers", label: "Use " + name, help: "Whether Marshal gives new work to " + name + ". Running workers finish first.", opts: { on: ["On", "Marshal may give work to " + name + "."], off: ["Off", "No new work goes to " + name + "."] } };
    return { g: "providers", label: name + " workers at once", help: "The most simultaneous " + name + " workers. 0 uses the default limit." };
  }
  var ADAPTER_UPDATES = { registry: ["Follow the ACP registry"], tested: ["Stay on the version tested with this Marshal"] };
  var SETTING_META = {
    "review-provider": { g: "review", label: "Review provider", help: "Which provider reviews task hand-ins. Changes apply to the next review.",
      opts: { any: ["Any provider", "Use a strong model on an enabled, signed-in provider with room."], codex: ["Codex"], claude: ["Claude"], opencode: ["OpenCode", "Use a strong model offered by the connected provider."], agy: ["Antigravity", "Use a strong Gemini or Claude model."], antigravity: ["Antigravity", "Use a strong Gemini or Claude model."] } },
    "control": { g: "mode", label: "Control", help: "How Marshal controls the work of a run.", opts: { free: ["Free"], strict: ["Strict"] } },
    "acceptance-mode": { g: "mode", label: "Who accepts finished work", help: "Who signs off a finished task before it counts as done.",
      opts: { marshal: ["Marshal", "Marshal accepts finished tasks."], "marshal-then-user": ["Marshal, then you", "Marshal accepts, then you confirm."], user: ["You", "You accept every task."] } },
    "final-provider": { g: "review", label: "Final verifier", help: "Which provider family makes the last independent check.",
      opts: { any: ["Any provider", "Prefers a family other than the one that wrote the code."], codex: ["Codex", "Always verify with Codex."], claude: ["Claude", "Always verify with Claude."], opencode: ["OpenCode", "Always verify with OpenCode."], agy: ["Antigravity", "Always verify with Antigravity."], antigravity: ["Antigravity", "Always verify with Antigravity."] } },
    "cross-review": { g: "review", label: "Cross-review", help: "Another model reviews each hand-in. Architecture verdicts stay required either way.",
      opts: { required: ["Required", "Every hand-in is reviewed."], off: ["Off", "Hand-ins are not cross-reviewed; the omission is recorded."] } },
    "design-review": { g: "review", label: "Design review", help: "An independent critique of the draft plan before it is approved.",
      opts: { "on-demand": ["On request", "Only when you or the plan ask for it."], required: ["Always", "Every draft gets a fresh-session critique."], off: ["Off", "No design critique."] } },
    "architecture-conformance": { g: "architecture", label: "Architecture check at delivery", help: "Compares each hand-in and merge with the accepted architecture.",
      opts: { enforce: ["Enforce", "Findings can block delivery."], warn: ["Warn", "Findings are recorded; delivery goes on."], off: ["Off", "Skip the check when the plan allows it."] } },
    "rework-limit": { g: "limits", label: "Rework attempts per task", help: "How often a task goes back to its worker after review.", zero: "No rework" },
    // The model and its effort are one choice: one row, two fields, saved together or not at all.
    "marshal-choice": { g: "providers", pair: true, label: "The Marshal's own model and effort", help: "Changes apply at the next start of the Marshal chat. The open chat keeps its model and effort. Not the workers' choice. Both are checked together against what that provider offers when you apply them." },
    "codex-home": { g: "providers", label: "Codex account", help: "Which Codex account new Codex work uses.", opts: { start: ["The one Marshal started with"] } },
    "claude-chat-services": { g: "providers", label: "Your Claude services in the Marshal chat" },
    "claude-adapter": { g: "providers", label: "Claude Code over its ACP adapter" },
    "claude-adapter-updates": { g: "providers", label: "Claude Code adapter updates", opts: ADAPTER_UPDATES },
    "claude-adapter-version": { g: "providers", label: "Claude Code adapter" },
    "codex-adapter": { g: "providers", label: "Codex over its ACP adapter" },
    "codex-adapter-updates": { g: "providers", label: "Codex adapter updates", opts: ADAPTER_UPDATES },
    "codex-adapter-version": { g: "providers", label: "Codex adapter" },
    "global-cap": { g: "providers", label: "Workers at once, in total", help: "The most workers running together across providers. 0 uses the default limit." },
    "failover-order": { g: "advanced", label: "Provider failover order", help: "The order Marshal tries providers for new work and quota failovers." },
    "worker-stall-minutes": { g: "advanced", label: "Stalled-worker watchdog", help: "Minutes of silence before a worker counts as stalled. 0 or off turns it off; blank restores 15.", zero: "Off" },
    "infra-retry-limit": { g: "advanced", label: "Infrastructure retries", help: "How often Marshal retries a task after an infrastructure failure.", zero: "Unlimited" },
    "infra-failover-streak": { g: "advanced", label: "Failures before a provider rests", help: "Consecutive failures before a provider is set aside.", zero: "Off" },
    "infra-cooldown-seconds": { g: "advanced", label: "Provider rest time", help: "Seconds a provider rests after a failure streak.", zero: "Off" },
    "role-turn-timeout": { g: "advanced", label: "Role turn timeout", help: "Time allowed for a Marshal turn, or for a Manual review, integration or final check." },
    "manual-build-minutes": { g: "advanced", label: "Manual build timeout" },
    "verification-timeout-seconds": { g: "advanced", label: "Verification time limit", help: "How long repository verification may run.", zero: "Unlimited" }
  };
  ["codex", "claude", "agy", "antigravity", "opencode"].forEach(function (p) {
    SETTING_META[p + "-enabled"] = providerSetting(p, "enabled");
    SETTING_META[p + "-limit"] = providerSetting(p, "limit");
    // The model and its effort are one choice: one row, two fields, saved together or not at all.
    var pn = PROVIDER_NAMES[p];
    SETTING_META[p + "-worker-choice"] = { g: "providers", pair: true, label: pn + " workers: model and effort", help: "The model and reasoning effort new " + pn + " tasks start with. Both are checked together against what the installed CLI offers when you apply them." };
  });
  // One half of a pair in words: none is the provider's own, empty or default the usual one.
  function pairWord(v) { return v === "none" ? "the provider's own" : (!v || v === "default") ? "default" : v; }
  // "<model> <effort>" in words.
  function pairWords(value) {
    var h = String(value).split(/\s+/);
    return pairWord(h[0]) + " · effort " + pairWord(h[1]);
  }
  // A worker's model and effort (and the Marshal's own) arrive as two rows. The page shows each pair as one
  // row whose value is "<model> <effort>", so one change saves both or neither. The configured value, the
  // effective value and the next value are each joined from their own halves: a Marshal row keeps the text
  // of what really applies ("provider default"), and a locked row keeps the value it shows.
  function mergeChoiceRows(rows) {
    var pairs = {}, out = [];
    rows.forEach(function (row) {
      var w = /^(codex|claude|agy|antigravity|opencode)-worker-(model|effort)$/.exec(row.key);
      var id = w ? w[1] + "-worker-choice" : (row.key === "marshal-model" || row.key === "marshal-effort") ? "marshal-choice" : "";
      if (!id) { out.push(row); return; }
      var p = pairs[id];
      if (!p) { p = pairs[id] = { id: id }; out.push({ pairOf: p }); }
      p[/model$/.test(row.key) ? "model" : "effort"] = row;
    });
    return out.reduce(function (acc, r) {
      if (!r.pairOf) { acc.push(r); return acc; }
      var p = r.pairOf, m = p.model, e = p.effort;
      if (!m || !e) { [m, e].forEach(function (x) { if (x) acc.push(x); }); return acc; }
      // The editable text: "default" stands for an empty half, so it always splits in two.
      var half = function (v) { return v === "" || v === undefined || v === null ? "default" : String(v); };
      // The shown text: what applies, from each half's own effective and next value.
      var shown = function (a, b) { return pairWord(half(a)) + " · effort " + pairWord(half(b)); };
      var pick = function (row, key) { return row[key] !== undefined && row[key] !== "" ? row[key] : row.effective !== undefined ? row.effective : row.value; };
      acc.push({ key: p.id, value: half(m.value) + " " + half(e.value), effective: shown(pick(m, "effective"), pick(e, "effective")), next: shown(pick(m, "next"), pick(e, "next")),
        effectiveWords: true, applies: m.applies, pick: m.pick && e.pick ? m.pick + " " + e.pick : "", pickReason: [m.pickReason, e.pickReason].filter(Boolean).join(" "), lockedReason: m.lockedReason || e.lockedReason || "", source: m.source, help: "", units: "", scope: m.scope,
        advanced: !!(m.advanced || e.advanced), ownerOnly: false });
      return acc;
    }, []);
  }
  function settingMeta(row) {
    var m = SETTING_META[row.key] || { g: "advanced", label: cap(String(row.key).replace(/[-_]+/g, " ")), help: row.help || "" };
    // The catalogue marks the quiet rows (stall window, provider limits, global
    // cap, failover order, provider enablement) Advanced; an edition-fixed row
    // stays under "Fixed in this build".
    if (row.advanced) m = Object.assign({}, m, { g: "advanced" });
    if (row.scope === "build") m = Object.assign({}, m, { g: "build" });
    return m;
  }
  function settingLockText(row, serverReason) {
    if (/^launch environment( · |$)/.test(row.source || "")) return "Set by the launch configuration. Change it there and restart Marshal.";
    if (row.key === "role-turn-timeout") return "Set by MARSHAL_ROLE_TURN_TIMEOUT before launch. For builds, use Manual build timeout in Settings.";
    if (row.applies === "between goals") return "This changes between goals. Finish or close the current goal first.";
    var reason = String(serverReason || "").trim();
    if (reason) return reason.charAt(0).toUpperCase() + reason.slice(1) + (/[.!?]$/.test(reason) ? "" : ".");
    return "Read only here.";
  }

  // ---- Report a problem: the form -------------------------------------------
  function problemPost(path, body) {
    var h = auth();
    h["Content-Type"] = "application/json";
    return boardFetch(path, { method: "POST", headers: h, body: JSON.stringify(body), cache: "no-store", credentials: "omit" }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (d) { return { ok: r.ok, code: r.status, d: d || {} }; });
    });
  }

  var settingStorage = "marshal-board-setting-request";
  var consoleStatus;
  var settingSubmitted = settingStorage + "-submitted";
  var interruptedStorage = settingStorage + "-interrupted";
  var settingReceiptTimer = null;
  var commandPreview = null, submittedComposer = null, interrupted = null;
  function newWorkRequest(capability, payload) {
    var body = newSettingRequest(capability, "");
    body.runId = capability.runId; body.attemptId = capability.attemptId; body.payload = payload;
    return body;
  }
  var composerOps = {"run/chat.send": "Message the Marshal", "run/plan.comment": "Comment on the plan", "run/architecture.comment": "Comment on the architecture", "run/goal.intake": "Add goal details", "run/goal.amend.propose": "Propose a goal change"};
  function composerCapabilities(f) {
    return ((f.settingsActions || {}).capabilities || []).filter(function (c) { return c.target.kind === "run" && composerOps[c.op]; });
  }
  function openComposer() {
    $("console-composer").querySelector("textarea")?.focus();
  }
  function teamCapabilities(f) {
    return ((f.settingsActions || {}).capabilities || []).filter(function (c) { return c.target.kind === "team"; });
  }
  function plannerAction(c) {
    return c.op === "team/provider.choose" || c.op === "team/provider.check";
  }
  function teamPayload(c, value) {
    if (c.op === "team/telemetry.choose" || c.op === "team/crash-reports.choose" || c.op === "team/architecture.sync") return {value: value};
    return c.op.indexOf("team/provider.") === 0 ? {provider: c.target.id} : {};
  }
  function openAccepted(c, view, active) {
    var body = newWorkRequest(c, {});
    view.disabled = true;
    return settingPost(Object.assign({}, body, {preview: true})).then(function (preview) {
      if (active && !active(view)) return;
      body.confirmation = preview.confirmation;
      return refresh().then(function () {
        if (active && !active(view)) return;
        return settingPost(body).then(function (receipt) { return showSettingReceipt(body, receipt); });
      });
    }).catch(function (e) {
      feedback("bad", e.message);
    }).finally(function () { view.disabled = false; });
  }
  function commandPanel(body) { return $("run-confirm"); }
  function settingCapability(f, key) {
    return ((f.settingsActions || {}).capabilities || []).find(function (c) { return c.target.id === key && c.target.kind !== "task" && c.target.kind !== "lane" && c.target.kind !== "run" && c.target.kind !== "team" && c.target.kind !== "memory"; });
  }
  function newSettingRequest(cap, value) {
    var bytes = new Uint8Array(16); crypto.getRandomValues(bytes);
    var id = Array.from(bytes).map(function (b) { return b.toString(16).padStart(2, "0"); }).join("");
    return {action: "cmd", requestId: id, target: cap.target, op: cap.op, projectId: frame.settingsActions.projectId,
      revision: cap.revision, attemptId: cap.attemptId, payload: {key: cap.target.id, value: value}};
  }
  // memDraft is the whole memory request (title, body, reason) of this page.
  // Browser storage keeps only its identity, revision and digest: the
  // owner's draft never leaves the page before the server sees it.
  var memDraft = null;
  function rememberSetting(body) {
    var saved = Object.assign({}, body); delete saved.token; delete saved.preview;
    if (saved.target && saved.target.kind === "memory") {
      memDraft = saved;
      var p = saved.payload || {};
      saved = Object.assign({}, saved, {payload: {key: p.key, memoryRevision: p.memoryRevision, memoryDigest: p.memoryDigest}});
    }
    sessionStorage.setItem(settingStorage, JSON.stringify(saved));
  }
  function settingPost(body, token) {
    var cap = token ? {token: token} : commandCapability(body);
    if (!cap) return Promise.reject(new Error("This action is not offered any more. Look at the page and choose again."));
    var headers = auth(); headers["Content-Type"] = "application/json";
    return boardFetch("/api/act", {method: "POST", headers: headers, credentials: "omit", cache: "no-store",
      body: JSON.stringify(Object.assign({}, body, {token: cap.token}))}).then(function (r) {
      return r.json().then(function (result) {
        if (!r.ok) {
          var error = new Error(result.text || "The change was refused.");
          error.answered = true;
          error.commandFailureSequence = result.commandFailureSequence;
          error.code = result.code;
          if (error.commandFailureSequence) feedback("bad", error.message, error.commandFailureSequence);
          throw error;
        }
        return result;
      });
    });
  }
  function commandCapability(body) {
    var settings = frame && frame.settingsActions;
    if (!settings || settings.projectId !== body.projectId) return;
    return (settings.capabilities || []).find(function (c) {
      return c.op === body.op && c.target.kind === body.target.kind && c.target.id === body.target.id &&
        c.revision === body.revision && (c.runId || "") === (body.runId || "") &&
        (c.attemptId || "") === (body.attemptId || "") && (c.approvalId || "") === (body.payload.approvalId || "");
    });
  }
  function settingReceipt(body) {
    var opts = {headers: auth(), credentials: "omit", cache: "no-store"};
    if (typeof AbortSignal !== "undefined" && AbortSignal.timeout) opts.signal = AbortSignal.timeout(5000);
    return boardFetch("/api/act/receipts/" + body.requestId, opts).then(function (r) {
      if (r.status === 204 || r.status === 404) return null;
      if (!r.ok) {
        var error = new Error("Could not check this request.");
        error.status = r.status;
        throw error;
      }
      return r.json();
    });
  }
  function savedSetting() {
    try { return JSON.parse(sessionStorage.getItem(settingStorage)); } catch (e) { return null; }
  }
  function interruptedReceipts() {
    if (interrupted === null) {
      try { interrupted = JSON.parse(sessionStorage.getItem(interruptedStorage)) || []; } catch (e) { interrupted = []; }
    }
    return interrupted;
  }
  function saveInterruptedReceipt(body, r) {
    interrupted = interruptedReceipts().filter(function (entry) {
      return entry.requestId !== body.requestId || entry.projectId !== body.projectId;
    });
    interrupted.push({requestId: body.requestId, projectId: body.projectId, status: r.status, result: r.result});
    try { sessionStorage.setItem(interruptedStorage, JSON.stringify(interrupted)); } catch (e) { /* Keep the receipt on this page. */ }
    renderInterruptedReceipts();
  }
  function receiptMessage(r) {
    var labels = {applied: "Done.", refused: "The action was refused.", interrupted: "The action stopped before its outcome was known.",
      queued: "Waiting to start…", applying: "Working on it…"};
    return r.result || labels[r.status] || "The outcome is unavailable.";
  }
  function renderInterruptedReceipts() {
    var settings = frame && frame.settingsActions;
    var receipts = interruptedReceipts().filter(function (entry) { return settings && entry.projectId === settings.projectId; });
    if (!changed("interrupted-receipts", receipts)) return;
    var list = clear($("command-receipts"));
    receipts.forEach(function (entry) {
      var row = el("div", "command-confirm");
      row.appendChild(el("p", "", receiptMessage(entry)));
      if (entry.status !== "applied" && entry.status !== "refused") {
        var check = el("button", "", "Check previous outcome"); check.type = "button";
        check.onclick = function () {
          check.disabled = true;
          return settingReceipt(entry).then(function (r) {
            if (r) saveInterruptedReceipt(entry, r);
            else feedback("bad", "The previous outcome is still unavailable.");
          }).catch(function () {
            feedback("bad", "Could not check the previous outcome. Try again when connected.");
          }).finally(function () { check.disabled = false; });
        };
        row.appendChild(check);
      }
      list.appendChild(row);
    });
  }
  function forgetSetting() {
    clearTimeout(settingReceiptTimer);
    sessionStorage.removeItem(settingSubmitted);
    sessionStorage.removeItem(settingStorage);
    clear($("command-recovery"));
  }
  // followManualRequest follows a Manual step the owner said in the chat box
  // to its own receipt, as a button's receipt is followed: its answer is
  // shown, and the architecture's opens the review.
  var followedRequest = "";
  function followManualRequest(id) {
    if (!/^[0-9a-f]{32}$/.test(id || "") || id === followedRequest) return;
    followedRequest = id;
    var tries = 0;
    (function poll() {
      settingReceipt({requestId: id}).then(function (inner) {
        if (inner && inner.status !== "queued" && inner.status !== "applying") {
          feedback(inner.status === "applied" ? "ok" : "bad", receiptMessage(inner));
          if (inner.code === "manual-architecture-ready" && inner.status === "applied") location.hash = architectureAddress();
          return refresh();
        }
        if (++tries < 900) setTimeout(poll, 1000);
      }).catch(function () { if (++tries < 900) setTimeout(poll, 2000); });
    })();
  }
  function followSentenceEffects(r) {
    ((r && r.effects) || []).forEach(function (e) {
      var m = /^manual-request:([0-9a-f]{32})$/.exec(e);
      if (m) followManualRequest(m[1]);
    });
  }
  var buildReceiptWaiting = false;
  function showSettingReceipt(body, r) {
    var waiting = r.status === "queued" || r.status === "applying";
    if (consoleStatus && body.target.id === "console-display") consoleStatus.receipt(body, r);
    if (r.status === "interrupted") saveInterruptedReceipt(body, r);
    feedback(r.code === "queued_for_chat" ? "wait" : r.status === "applied" ? "ok" : waiting ? "wait" : "bad", receiptMessage(r));
    buildReceiptWaiting = waiting && (body.op === "manual/build" || body.op === "manual/build.skip-tests" || body.op === "manual/build.from-scratch");
    if (buildReceiptWaiting && frame && frame.top.workers) feedback("", "");
    if (r.code === "queued_for_chat") showQueuedChatFeedback(frame, true);
    var saved = savedSetting();
    if (saved && saved.requestId === body.requestId) {
      clearTimeout(settingReceiptTimer);
      // The server now knows this request. Retrying its preview is obsolete.
      clear($("command-recovery"));
      if (waiting) scheduleSettingReceipt(true);
      else forgetSetting();
    }
    // The conversation is open now: why it did not open before is no news.
    if (r.status === "applied" && /^team\/chat\.(?:new|retry)$/.test(body.op)) dismissCommandFailure();
    if (r.status === "applied" && plannerAction(body) && conversationProject === body.projectId) {
      if (body.op === "team/provider.check" && $("command-failure").textContent.startsWith("Not sent. Check your engine")) {
        dismissCommandFailure();
      }
      if (!document.activeElement || $("console-planner").contains(document.activeElement) || document.activeElement === document.body) {
        $("console-composer").querySelector("textarea")?.focus();
      }
    }
    if (r.status === "applied" && body.op === "run/chat.send" && body.payload) {
      // After a reload the confirmed message can still be the saved draft.
      if (conversation) conversation.delivered(body.projectId, body.payload.text);
      else if (consoleDraft(body.projectId).trim() === body.payload.text) consoleDraft(body.projectId, "");
    }
    if (!waiting && submittedComposer && submittedComposer.requestId === body.requestId) {
      if (r.status === "applied") submittedComposer.clearDraft();
      submittedComposer = null;
    }
    if (r.code === "manual-architecture-ready" && r.status === "applied") location.hash = architectureAddress();
    if (r.status === "applied") followSentenceEffects(r);
    return refresh();
  }
  function commandQuestion(body) {
    if (body.op === "settings/set" && body.target.id === "console-display") {
      return "Save this Console layout?";
    }
    var p = body.payload, id = body.target.id, capability = commandCapability(body);
    var task = "task " + (capability && capability.taskId || id);
    var buildWorker = capability && capability.worker ? " with " + capability.worker : "";
    var questions = {
      "task/retry": "Retry " + task + " in a fresh session",
      "task/retry.debug": "Retry " + task + " in a fresh session with diagnostics",
      "task/reassign": "Reassign " + task + " to " + p.provider,
      "task/model.set": "Move " + task + " to " + p.provider,
      "task/skip": "Skip " + task + " and require a revised plan",
      "task/accept": "Accept " + task,
      "task/return": "Return " + task + " for rework",
      "task/approve-task": "Approve " + task,
      "lane/restart": "Restart worker " + id,
      "run/stop": "Stop running work and keep its worktrees, branches and hand-ins", "run/resume": "Continue work stopped here",
      "run/close": "Approve delivery for this run",
      "run/amend.deny": "Deny the proposed change",
      "run/chat.send": "Send this message to the Marshal",
      "run/plan.comment": "Send this comment on the plan",
      "run/architecture.comment": "Send this comment on the architecture",
      "run/goal.intake": frame.decision?.kind === "delivery" ? "Send these changes to the Marshal" : "Send these goal details to the Marshal",
      "run/goal.amend.propose": "Propose this change to the goal",
      "manual/goal": "Save this goal", "manual/plan": "Draft requirements and design",
      "manual/architecture": "Open an architecture review", "manual/tasks": "Prepare tasks for the goal",
      "manual/tasks.import": "Import the published tasks", "manual/approve": "Approve the plan",
      "manual/use-plan": "Use the approved plan for this run",
      "manual/build": "Build " + task + buildWorker, "manual/build.skip-tests": "Build " + task + buildWorker + " without tests",
      "manual/build.from-scratch": "Build " + task + buildWorker + " from scratch",
      "manual/review": "Review " + task, "manual/accept-unreviewed": "Accept " + task + " without review",
      "manual/merge": frame.manualMergeAction ? "For " + task + ", " + frame.manualMergeAction : "Integrate " + task,
      "manual/drop": "Drop " + task + " from this run and keep its branch", "manual/check": "Run the final check", "manual/close": "Deliver the run",
      "team/provider.verify": "Recheck " + id, "team/provider.route-around": "Move pending tasks away from " + id,
      "team/provider.signin.start": "Show the command that signs in to " + id,
      "team/session.import.request": "Request access to this earlier session",
      "team/chat.retry": "Open the conversation again", "team/chat.new": "Begin a new conversation",
      "team/architecture.open": "Show the accepted architecture map",
      "team/architecture.sync": p.value === "allow" ? "Draft an architecture revision that allows the new dependencies" :
        "Draft an architecture revision for review",
      "team/telemetry.choose": p.value === "keep" ? "Keep usage counts on" : "Turn usage counts off",
      "team/crash-reports.choose": p.value === "always" ? "Send anonymous crash reports automatically" :
        p.value === "never" ? "Never send crash reports" : "Ask at the next crash before sending a crash report",
      "architecture/note.add": "Save this note on " + id,
      "architecture/finding.status": "Mark this finding " + p.value,
      "settings/set": id === "marshal-choice-restart" ? "Save " + pairWords(p.value) + " and restart the Marshal chat now" :
        SETTING_META[id] && SETTING_META[id].pair ? "Set " + SETTING_META[id].label + " to " + pairWords(p.value) :
        "Set " + id.replace(/-/g, " ") + " to " + (p.value === "" && (id === "marshal-model" || id === "marshal-effort") ? "the default" : p.value),
    };
    if (body.op === "manual/merge" && capability && capability.warning) {
      return sentence(capability.warning) + " " + questions[body.op] + "?";
    }
    if (body.op === "settings/set" && body.confirmation && body.confirmation.provider) {
      return questions[body.op] + " for the Marshal on " + body.confirmation.provider + "?";
    }
    if (body.op === "manual/build" || body.op === "manual/build.skip-tests") {
      var rebuild = ((frame.settingsActions || {}).capabilities || []).some(function (c) {
        return c.op === "manual/build.from-scratch" && c.runId === body.runId && capability && c.taskId === capability.taskId;
      });
      if (rebuild) return questions[body.op] + "? Marshal carries forward the prior work. The worker brief lists any conflicted files, and hand-in stages resolved files.";
    }
    var question = (body.target.kind === "memory" ? memSummary(body) : questions[body.op] || "Apply this change") + "?";
    if (body.op === "settings/set" && id === "review-provider") {
      return "Set the provider for the next hand-in review to " + p.value + "?";
    }
    if ((body.op === "team/crash-reports.choose" || (body.op === "settings/set" && id === "crash-reports")) && p.value === "always") {
      var row = ((frame.settings || {}).rows || []).find(function (r) { return r.key === "crash-reports"; });
      return question + " " + (row && row.help || "See crash-reports in Settings for what will be sent.");
    }
    return question;
  }
  // keepProgress leaves "Preparing confirmation…" for a caller that still has
  // to say why the preview ended.
  function closeCommandPreview(keepProgress) {
    if (commandPreview && commandPreview.notify) commandPreview.notify("closed");
    if (commandPreview && commandPreview.panel) commandPreview.panel.remove();
    else if (commandPreview && !keepProgress) clearPreviewProgress();
    commandPreview = null;
  }
  function clearPreviewProgress() {
    if ($("feedback")?.textContent === "Preparing confirmation…") feedback("", "");
  }
  function placeCommandPreview(preview) {
    if (preview.trigger && preview.trigger.isConnected) preview.trigger.after(preview.panel);
    else if (preview.anchor && preview.anchor.isConnected) preview.anchor.after(preview.panel);
    else commandPanel(preview.body).appendChild(preview.panel);
  }
  function checkCommandPreview() {
    var preview = commandPreview;
    if (!preview) return;
    if (preview.panel && frame && frame.settingsActions &&
        (frame.settingsActions.projectId !== preview.body.projectId ||
         (Array.isArray(frame.settingsActions.capabilities) && !commandCapability(preview.body)))) {
      closeCommandPreview();
      feedback("bad", "This action changed. Look it over and preview it again.");
    } else if (preview.panel && !preview.panel.isConnected) {
      placeCommandPreview(preview);
    }
  }
  // A press must never end without a word: the page can let a preview go while
  // it is still being prepared.
  function previewLost(preview) {
    if (commandPreview || preview.notify ||
        $("feedback")?.textContent) return;
    feedback("bad", "This action changed. Look it over and preview it again.");
  }
  function previewSetting(body, trigger, clearDraft, notify) {
    var unresolved = sessionStorage.getItem(settingSubmitted);
    if (unresolved && unresolved !== body.requestId) {
      if (notify) notify("unresolved");
      feedback("wait", "Checking the previous action…");
      return recoverSetting();
    }
    closeCommandPreview();
    var preview = {body: body, notify: notify, trigger: trigger, anchor: trigger && trigger.parentElement.closest("[id]")};
    feedback("wait", "Preparing confirmation…");
    commandPreview = preview;
    // A newly generated request ID has never been submitted.
    var prior = unresolved === body.requestId ? settingReceipt(body) : Promise.resolve(null);
    return prior.then(function (receipt) {
      if (commandPreview !== preview) return;
      if (receipt) { closeCommandPreview(); return showSettingReceipt(body, receipt); }
      var beforePreview = frame;
      return refresh().then(function () {
        if (commandPreview !== preview) return previewLost(preview);
        if (notify && frame === beforePreview) {
          closeCommandPreview(true);
          notify("refused");
          clearPreviewProgress();
          return;
        }
        return settingPost(Object.assign({}, body, {preview: true, confirmation: undefined})).then(function (r) {
          if (commandPreview !== preview) return previewLost(preview);
          body.confirmation = r.confirmation;
          var panel = preview.panel = el("div", "command-confirm");
          panel.appendChild(el("p", "", commandQuestion(body)));
          if (body.payload.text) panel.appendChild(el("p", "command-text", body.payload.text));
          if (body.payload.reason && body.target.kind !== "memory") panel.appendChild(el("p", "command-text", body.payload.reason));
          var confirm = el("button", "primary", "Confirm"), cancel = el("button", "", "Cancel");
          confirm.type = cancel.type = "button";
          panel.appendChild(confirm); panel.appendChild(cancel);
          placeCommandPreview(preview);
          if (notify) notify("confirm");
          feedback("", "");
          confirm.focus();
          cancel.onclick = function () {
            if (commandPreview !== preview) return;
            closeCommandPreview();
            // The page may have drawn the button anew while the question was open.
            var back = !trigger || trigger.isConnected ? trigger : preview.anchor && preview.anchor.isConnected &&
              Array.from(preview.anchor.querySelectorAll("button")).find(function (b) { return b.textContent === trigger.textContent && !b.disabled; });
            if (back) back.focus();
            else if (trigger) focusConsoleHeading();
          };
          confirm.onclick = function () {
            if (commandPreview !== preview) return;
            confirm.disabled = true;
            feedback("wait", "Sending the action…");
            var beforeConfirm = frame;
            return refresh().then(function () {
              checkCommandPreview();
              if (commandPreview !== preview) return;
              if (notify && frame === beforeConfirm) {
                closeCommandPreview();
                notify("refused");
                return;
              }
              try {
                rememberSetting(body);
                sessionStorage.setItem(settingSubmitted, body.requestId);
              } catch (e) {
                confirm.disabled = false;
                if (notify) notify("storage");
                feedback("bad", "Browser storage is unavailable. Enable it before confirming.");
                return;
              }
              if (clearDraft) submittedComposer = {requestId: body.requestId, clearDraft: clearDraft};
              if (notify) notify("submitted", body.requestId);
              closeCommandPreview();
              return settingPost(body).then(function (receipt) {
                return showSettingReceipt(body, receipt);
              }).catch(function (e) {
                // An earlier try of the same request can still be on its way.
                if (e.code === "not_started" && unresolved !== body.requestId) return settingNotStarted(body, e.message);
                return recoverSetting(e.message, false, e.answered && unresolved !== body.requestId);
              });
            });
          };
        });
      });
    }).catch(function (e) {
      if (commandPreview !== preview) return;
      closeCommandPreview();
      if (notify) notify("refused");
      feedback("bad", e.message, e.commandFailureSequence);
    });
  }
  // A choice that needs no second question: one press previews the
  // request and sends it. A lost answer is followed as after Confirm.
  function sendCommandNow(body, trigger, applied) {
    var unresolved = sessionStorage.getItem(settingSubmitted);
    if (unresolved && unresolved !== body.requestId) {
      feedback("wait", "Checking the previous action…");
      return recoverSetting();
    }
    closeCommandPreview();
    trigger.disabled = true;
    var submitted = false;
    return refresh().then(function () {
      return settingPost(Object.assign({}, body, {preview: true, confirmation: undefined}));
    }).then(function (preview) {
      body.confirmation = preview.confirmation;
      return refresh(); // The preview spent the token; the next frame brings another.
    }).then(function () {
      try {
        rememberSetting(body);
        sessionStorage.setItem(settingSubmitted, body.requestId);
      } catch (e) { throw new Error("Browser storage is unavailable. Enable it before changing anything here."); }
      submitted = true;
      return settingPost(body);
    }).then(function (receipt) {
      if (receipt.status === "applied" && applied) applied(receipt);
      return Promise.resolve(showSettingReceipt(body, receipt)).then(() => receipt);
    }).catch(function (e) {
      if (submitted && e.code !== "not_started") return recoverSetting(e.message, false, e.answered && unresolved !== body.requestId);
      if (submitted) forgetSetting();
      feedback("bad", e.message, e.commandFailureSequence);
    }).finally(function () { trigger.disabled = false; });
  }
  function scheduleSettingReceipt(admitted) {
    clearTimeout(settingReceiptTimer);
    settingReceiptTimer = setTimeout(function () { return recoverSetting("", admitted); }, 1000);
  }
  function recoveryPanel() {
    // The recovery question supersedes this command's progress, but leave
    // concurrent chat feedback and a newer preview alone.
    var line = $("feedback");
    if (line.parentNode?.id === "console-feedback" && line.className === "feedback wait" &&
        !pending && !queuedChatFeedback && !commandPreview) feedback("", "");
    return clear($("command-recovery"));
  }
  // The Board refused a confirmation before it started anything. Its outcome is
  // known, so other actions go on, and this one can be previewed again.
  function settingNotStarted(body, reason) {
    var saved = savedSetting();
    if (!saved || saved.requestId !== body.requestId) return;
    forgetSetting();
    if (submittedComposer && submittedComposer.requestId === body.requestId) submittedComposer = null;
    if (consoleStatus) consoleStatus.receipt(body, {requestId: body.requestId, status: "refused", result: reason});
    if ($("feedback").textContent === "Sending the action…") feedback("", "");
    var panel = recoveryPanel();
    panel.appendChild(el("p", "", "Not done. " + reason));
    var again = el("button", "", "Preview again"), drop = el("button", "", "Dismiss");
    again.type = drop.type = "button";
    again.onclick = function () { previewSetting(body, again); };
    drop.onclick = function () {
      if (commandPreview && commandPreview.trigger === again) closeCommandPreview();
      clear($("command-recovery"));
    };
    panel.appendChild(again); panel.appendChild(drop);
  }
  // answered: the server refused the request itself, so without a receipt
  // nothing was done and nothing is open.
  function recoverSetting(error, admitted, answered) {
    var body = savedSetting();
    if (!body) return;
    if (body.target && body.target.kind === "memory") body = memDraft && memDraft.requestId === body.requestId ? memDraft : Object.assign(body, {draftLost: true});
    return settingReceipt(body).then(function (r) {
      var current = savedSetting();
      if (!current || current.requestId !== body.requestId) return;
      if (r) {
        // A restored request has no in-memory draft callback to refresh the map.
        if (r.status === "applied" && r.requestId === body.requestId && body.op &&
            (body.op.indexOf("architecture/") === 0 || body.op === "team/architecture.sync") &&
            (!submittedComposer || submittedComposer.requestId !== body.requestId) &&
            consoleArchitecture && body.projectId === architectureProject) consoleArchitecture.reload();
        return showSettingReceipt(body, r);
      }
      if (admitted) { scheduleSettingReceipt(true); return; }
      if (answered) {
        forgetSetting();
        if (submittedComposer && submittedComposer.requestId === body.requestId) submittedComposer = null;
        if (consoleStatus) consoleStatus.receipt(body, {requestId: body.requestId, status: "refused", result: error});
        feedback("bad", error);
        return;
      }
      if (consoleStatus) consoleStatus.uncertain(body);
      if (body.draftLost) {
        // The server never saw it and the draft stayed in the closed page.
        forgetSetting();
        feedback("bad", "A previous memory change was never applied; open the record and make it again.");
        return;
      }
      var panel = recoveryPanel();
      panel.appendChild(el("p", "", error || "There is no outcome yet for the previous action."));
      var button = el("button", "", "Preview previous action"); button.type = "button";
      button.onclick = function () { previewSetting(body, button); };
      panel.appendChild(button);
    }).catch(function (e) {
      var current = savedSetting();
      if (!current || current.requestId !== body.requestId) return;
      if (consoleStatus) consoleStatus.uncertain(body);
      if (e.status !== 401 && e.status !== 409) {
        feedback("wait", "Checking the previous action’s outcome…");
        scheduleSettingReceipt(admitted);
        return;
      }
      var panel = recoveryPanel();
      panel.appendChild(el("p", "", "The previous outcome is unknown."));
      var check = el("button", "", "Check previous outcome"); check.type = "button";
      check.onclick = function () { recoverSetting(); };
      panel.appendChild(check);
    });
  }

  // ---- render ------------------------------------------------------------------
  var settingsRecovered = false;
  function postBoardStatus(body) {
    var headers = auth(); headers["Content-Type"] = "application/json";
    return boardFetch("/api/act", {method: "POST", headers: headers, credentials: "omit", cache: "no-store",
      body: JSON.stringify(body)});
  }

  function reportCardRefusal(reason) {
    feedback("bad", reason);
  }

  // byItself: the owner did nothing that this drawing answers, so it can wait
  // for the end of a press.
  function render(f, byItself) {
    if (!f) return;
    if (byItself && pressing) { frameWaits = true; return; }
    window.consoleNames?.learnModels(Object.values(f.settings?.engines || {}).flatMap(e => e.model?.options || []), f.conversation?.facts?.model?.options || []);
    var panel = commandPreview?.panel;
    var focused = panel && panel.contains(document.activeElement) && document.activeElement;
    renderCommandFailure(f);
    if (!settingsRecovered) { settingsRecovered = true; recoverSetting(); }
    renderConsole(f);
    renderInterruptedReceipts();
    checkCommandPreview();
    updateConsoleAttention(f);
    if (focused && commandPreview?.panel === panel && focused.isConnected &&
        document.activeElement !== focused && !focused.disabled) focused.focus();
    if (queuedChatFeedback) showQueuedChatFeedback(f);
    if (buildReceiptWaiting && f.top.workers && $("feedback").textContent === receiptMessage({status: "applying"})) feedback("", "");
  }

  // A view draws its buttons anew with each frame. A button that is replaced
  // between the press and the release gets no click, and the press is lost
  // without a word. So a frame that comes in between is drawn after it.
  var pressing = false, frameWaits = false, pressTimer;
  function endPress() {
    clearTimeout(pressTimer);
    pressing = false;
    if (!frameWaits) return;
    frameWaits = false;
    if (frame && token && !downAt) render(frame);
  }
  function watchPresses() {
    document.addEventListener("pointerdown", function (event) {
      if (!event.target.closest?.("button")) return;
      clearTimeout(pressTimer);
      pressing = true;
      // A button that is held down does not stop the page.
      pressTimer = setTimeout(endPress, 1000);
    }, true);
    // The click comes right after the release, a little later on a touch screen.
    // What it does must find the page free to draw.
    document.addEventListener("pointerup", function () {
      if (!pressing) return;
      clearTimeout(pressTimer);
      pressTimer = setTimeout(endPress, 50);
    }, true);
    document.addEventListener("click", function () {
      if (!pressing) return;
      pressing = false;
      clearTimeout(pressTimer);
      pressTimer = setTimeout(endPress, 0);
    }, true);
    document.addEventListener("pointercancel", endPress, true);
    window.addEventListener("blur", endPress);
  }

  function showQueuedChatFeedback(f, justSent) {
    if (!justSent && f && f.nowLine && f.nowLine.chatQueued === false) {
      if (queuedChatFeedback) feedback("", "");
      return;
    }
    var now = f && f.nowLine;
    var prompt = now && now.chatPrompt;
    var label = prompt ? "Queued until the chat is ready. " + prompt :
      "Message queued. Activity shows when the chat takes it.";
    if (!prompt && now && now.chatStartup) label += " " + now.chatStartup;
    if ($("feedback").textContent !== label) feedback("wait", label);
    queuedChatFeedback = true;
  }

  // Both streamed command outcomes and direct request failures use this
  // status. Progress messages and frame refreshes leave it in place.
  var boardFailureSequence = 0, boardFailureText = "", requestFailureText = "", failedOver = null;
  function renderCommandFailure(f) {
    if (f && f.commandFailureSequence > boardFailureSequence) {
      boardFailureSequence = f.commandFailureSequence;
      boardFailureText = f.commandFailure || "";
      requestFailureText = "";
    } else if (f && f.commandFailureSequence === boardFailureSequence && !f.commandFailure) {
      boardFailureText = "";
    }
    var text = requestFailureText || boardFailureText;
    // A chat that could not open is no news once another one is open.
    if (!/chat could not (?:open|start)/i.test(text)) failedOver = null;
    else if (failedOver === null) failedOver = f?.conversation?.id || "";
    else if (f?.conversation?.id && f.conversation.id !== failedOver) {
      text = requestFailureText = boardFailureText = "";
      failedOver = null;
    }
    var line = $("command-failure");
    if (line.textContent !== text) line.textContent = text;
    line.hidden = !text;
  }

  // Why a press did not work is no news after the next one that does, or in
  // another place.
  function forgetFailure() {
    if (!requestFailureText) return;
    requestFailureText = "";
    renderCommandFailure(frame);
  }

  var dismissingFailure = 0;
  function dismissCommandFailure() {
    requestFailureText = "";
    renderCommandFailure(frame);
    if (!boardFailureText || dismissingFailure === boardFailureSequence) return;
    var sequence = boardFailureSequence;
    dismissingFailure = sequence;
    postBoardStatus({action: "dismiss-command-failure", commandFailureSequence: sequence}).then(function (r) {
      if (r.ok) return refresh();
    }).catch(function () {}).finally(function () {
      if (dismissingFailure === sequence) dismissingFailure = 0;
    });
  }

  // A confirmation fades after four seconds, a sentence to read after twelve.
  // Failures stay until typing, dismissal, another failure or a press that works.
  function feedback(kind, text, failureSequence) {
    queuedChatFeedback = false;
    var fb = $("feedback");
    if (fb.fadeTimer) { clearTimeout(fb.fadeTimer); fb.fadeTimer = null; }
    if (kind === "bad") {
      // An HTTP response and a live frame can report the same failure in
      // either order. Treat them as one so a dismissal applies to both.
      if (failureSequence) {
        renderCommandFailure({commandFailureSequence: failureSequence, commandFailure: text});
      } else {
        if (!frame || text !== frame.commandFailure) requestFailureText = text;
        renderCommandFailure(frame);
      }
      kind = text = "";
    }
    fb.hidden = !text;
    fb.className = "feedback " + kind;
    fb.textContent = text || "";
    if (text && (!kind || kind === "ok" || kind === "wait soon")) {
      fb.fadeTimer = setTimeout(function () {
        fb.fadeTimer = null;
        if (fb.textContent !== text || fb.className !== "feedback " + kind) return;
        if (!fb.animate || window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
          feedback("", "");
          return;
        }
        var fade = fb.animate({opacity: [1, 0]}, 120);
        fade.onfinish = function () {
          if (fb.textContent === text && fb.className === "feedback " + kind && !fb.fadeTimer) feedback("", "");
        };
      }, kind ? 4000 : 12000);
    }
  }

  // refresh reads the frame now, so the next click has a fresh token.
  function refresh() {
    return boardFetch("/api/board", { headers: auth(), cache: "no-store", credentials: "omit" }).then(function (r) {
      if (!r.ok) return null;
      return r.text().then(function (data) { onFrame(data, true); });
    }).catch(function () { return null; });
  }

  // act sends one action for the card the page shows, with its token.
  function act(body, label) {
    if (pending) return Promise.resolve();
    if (!frame || !frame.act) { feedback("bad", "Not connected to Marshal yet."); return Promise.resolve(); }
    var binding = cardBinding(frame);
    if (body.card && (body.choice === "pause/continue" ? binding.card !== body.card : !sameCardBinding(frame, body))) {
      reportCardRefusal(cardChanged);
      return refresh().then(function () { return false; });
    }
    var name = body.action === "say" ? "say" : body.action === "decide" ? "choice:" + body.choice + "/" + body.value : body.key;
    var tok = frame.act.tokens[name];
    if (!tok) { reportCardRefusal("Refused: that button is not on the page now."); return Promise.resolve(); }
    body.card = binding.card;
    body.token = tok;
    pending = true;
    render(frame);
    feedback("wait", (body.action === "say" ? "Sending…" : label + "…"));
    var h = auth();
    h["Content-Type"] = "application/json";
    return boardFetch("/api/act", { method: "POST", headers: h, body: JSON.stringify(body), cache: "no-store", credentials: "omit" })
      .then(function (r) {
        return r.json().catch(function () { return { status: "refused", text: "The Board answered " + r.status + "." }; }).then(function (res) {
          return { code: r.status, res: res || {} };
        });
      })
      .then(function (x) {
        var res = x.res, text = res.text || "";
        if (x.code === 401) { feedback("bad", "Refused: this page is signed out."); return false; }
        if (x.code === 409) {
          feedback("bad", text || "Refused: the page changed meanwhile. Look at it and choose again.", res.commandFailureSequence);
          return false;
        }
        if (x.code !== 200 || res.status === "refused") {
          feedback("bad", text || "The Board answered " + x.code + ".", res.commandFailureSequence);
          return false;
        }
        if (res.confirm && body.action === "decide" && !sameCardBinding(frame, binding)) { reportCardRefusal(cardChanged); return false; }
        var word = res.status === "sent" ? "Sent" : res.status === "queued" ? "Queued" : res.status === "started" ? "Started" : "Done";
        // The conversation itself shows a message that left and an answer that
        // was given. A word like "Done" would speak of work that only begins.
        feedback(text ? "ok" : "", !text ? "" : text.indexOf(word) === 0 ? text : word + ": " + text);
        if (body.action === "say" && res.status === "queued") showQueuedChatFeedback(frame, true);
        if (body.action === "say" && res.request) followManualRequest(res.request);
        if (body.action === "decide" && body.choice === "architecture.open") location.hash = architectureAddress();
        return true;
      })
      .catch(function () { feedback("bad", "Not sent: Marshal is not answering."); return false; })
      .then(function (ok) {
        return refresh().then(function () {
          pending = false;
          render(frame);
          return ok;
        });
      });
  }

  function architectureAddress() { return "#console/architecture"; }

  function tick() {
    if (retryTimer !== null) paintRetry();
    var now = new Date(boardNow());
    if (consoleStatus) consoleStatus.tick(now);
    // Connected renders already advance the pane through update(frame).
    if (downAt && consoleHealth && !document.hidden) consoleHealth.tick(now.getTime());
    // An idle Board sends no frame while nothing changes: draw the last
    // one again, so what reads the time ("2m ago") moves as it did.
    if (frame && token && !downAt) render(frame, true);
  }

  // fadeNotices softens the alert of a lost connection. Its hidden attribute is
  // the page's connection flag and changes at once: the alert fades as it comes,
  // and a picture of it, which nobody can reach, as it goes. The Console's copy
  // moves only together with the alert, so opening the Console never does.
  function fadeNotices() {
    if (typeof MutationObserver === "undefined") return;
    var alert = $("offline"), copy = $("console-offline"), pictures = new Map();
    var observer = new MutationObserver(function (records) {
      var before = new Map();
      records.forEach(function (r) { if (!before.has(r.target)) before.set(r.target, r.oldValue === null); });
      var turned = function (e) { return before.has(e) && before.get(e) === e.hidden; };
      if (!turned(alert)) return;
      [alert, copy].filter(turned).forEach(function (e) {
        if (pictures.has(e)) pictures.get(e).remove();
        pictures.delete(e);
        if (document.hidden || typeof e.animate !== "function" || !e.parentNode.getClientRects().length) return;
        var time = { duration: calmMotion() ? 150 : 180, easing: "ease-out" };
        if (!e.hidden) { e.animate({ opacity: [0, 1] }, time); return; }
        var picture = e.cloneNode(true);
        picture.hidden = false;
        ["id", "role"].forEach(function (name) { picture.removeAttribute(name); });
        picture.setAttribute("aria-hidden", "true");
        picture.classList.add("notice-ghost");
        picture.inert = true;
        pictures.set(e, picture);
        e.after(picture);
        picture.animate({ opacity: [1, 0] }, Object.assign({ fill: "forwards" }, time)).onfinish = function () { picture.remove(); };
      });
    });
    [alert, copy].forEach(function (e) {
      if (e) observer.observe(e, { attributes: true, attributeFilter: ["hidden"], attributeOldValue: true });
    });
  }

  var retrying = false; // the stream ended, and the page tries again by itself
  function live(state) {
    if (state === "down") {
      updateConsoleAttention(null);
      renderConsole(frame);
    }
    document.body.classList.toggle("is-expired", state === "down" && !token);
  }

  var retryAt = 0, offlineMessage = "";
  function retrySeconds() { return Math.max(1, Math.ceil((retryAt - performance.now()) / 1000)); }
  function paintRetry() {
    var waiting = !!token && retryTimer !== null;
    var text = offlineMessage + (waiting ? " Retrying in " + retrySeconds() + "s." : " Reconnecting…");
    $("console-retry-now").hidden = !waiting;
    if ($("offline").textContent !== text) $("offline").textContent = text;
    var words = lostWords();
    if ($("console-offline").textContent !== words) $("console-offline").textContent = words;
  }
  // The Console says a lost connection in one line and tries again by itself.
  // Only when that cannot help does it say what to do.
  function lostWords() {
    if (!token || !retrying) return offlineMessage;
    return "Connection lost. " + (retryTimer !== null ? "Trying again in " + retrySeconds() + " s." : "Trying again…");
  }

  function cancelRetry() {
    clearTimeout(retryTimer);
    retryTimer = null;
    $("console-retry-now").hidden = true;
  }

  function retryNow() {
    if (token && retryTimer !== null) connect();
  }

  // Without a session there is one way back: the button; without a key for it,
  // a new link of Marshal, which has to be started for that when it is closed.
  function disconnected(why, gone, answered) {
    if (!downAt) downAt = performance.now();
    var o = $("offline");
    o.hidden = false;
    var canOpen = !token && !gone && !!againKey();
    $("console-again").hidden = !canOpen;
    if (!token) offlineMessage = why + (canOpen ? "" : answered ? otherWay : " If Marshal is running, press “Open in browser” in its terminal window. If not, start it in this folder.");
    else offlineMessage = "Disconnected from Marshal. " + why + (lastOK ? " What you see is from " + pad(lastOK.getHours()) + ":" + pad(lastOK.getMinutes()) + ":" + pad(lastOK.getSeconds()) + "." : "");
    if (retryTimer !== null) paintRetry();
    else o.textContent = offlineMessage;
    live("down");
    // Nothing is being sent any more, and whether it arrived is not known yet.
    if ($("feedback")?.textContent === "Sending the action…") {
      feedback("wait", "The connection was lost while the action was sent. Marshal's answer is asked for as soon as it is back.");
    }
  }

  function onFrame(data, fromRefresh) {
    // A late action refresh cannot restore a dropped event stream.
    if (!token || (fromRefresh && retrying)) return;
    var f;
    try { f = JSON.parse(data); } catch (e) { return; }
    if (!f || f.v !== 1) { disconnected("This page is older than Marshal. Reload it."); return; }
    retrying = false;
    frame = f; frameAt = performance.now(); lastOK = new Date(); retry = 0; downAt = 0;
    $("offline").hidden = true;
    live("live");
    render(f, true);

    // Only accepted frames advance the visit, never clock or vitals redraws.
    if (returnModule) updateReturn();
    else if (!returnLoading) {
      returnLoading = import("/console-return.js").then(function (view) {
        returnModule = view;
        updateReturn();
      }).catch(function () { /* The Board works without notices. */ });
    }
  }

  var returnModule, returnLoading;
  function updateReturn() {
    if (!token || downAt || !frame) return;
    try { returnModule.update(withoutEmptyAttention(frame)); }
    catch (e) { /* Optional notices must not interrupt the stream. */ }
  }

  // onBlock reads one Server-Sent Event: "event:" and "data:" lines; a
  // line starting with ":" is a heartbeat.
  function onBlock(block) {
    var event = "message", data = [];
    block.split("\n").forEach(function (line) {
      if (line.indexOf("event:") === 0) event = line.slice(6).trim();
      else if (line.indexOf("data:") === 0) data.push(line.slice(5).replace(/^ /, ""));
    });
    if (frame && token) lastOK = new Date();
    if (event === "rest") rest();
    else if (event === "board" && data.length) onFrame(data.join("\n"));
    else if (event === "vitals" && data.length) onVitals(data.join("\n"));
  }

  // onVitals reads the host gauges the Board sends apart from its frames,
  // at most every 5 s: they replace the frame's own, and the page draws
  // them where it draws those. The frame's time (frameAt) stays.
  function onVitals(data) {
    if (!token || !frame) return;
    var v;
    try { v = JSON.parse(data); } catch (e) { return; }
    if (!v || typeof v !== "object") return;
    var s = {}, old = frame.system || {};
    Object.keys(old).forEach(function (k) { s[k] = old[k]; });
    ["cpuPct", "memPct", "diskPct", "tempC"].forEach(function (k) { if (typeof v[k] === "number") s[k] = v[k]; });
    // The bytes in use; an event without them says that they are not known.
    s.memory = v.memory; s.disk = v.disk;
    frame.system = s;
    render(frame, true);
  }

  // A browser has only a few connections for all pages of one address, and each page
  // keeps one for its stream. When many are open, Marshal asks the ones that nobody sees
  // to give theirs back; such a page connects again when it is looked at.
  var leaveStream = null, resting = false;
  function rest() {
    if (!document.hidden || !leaveStream) return;
    resting = true;
    leaveStream();
  }
  function wake() {
    if (document.hidden || !resting) return;
    resting = false;
    if (token) connect();
  }

  // nothingMore resolves with false after what has arrived already was read. A timer would
  // do so late on a page that nobody sees.
  function nothingMore() {
    if (typeof MessageChannel !== "function") return function () { return Promise.resolve(false); };
    var channel = new MessageChannel(), told = null;
    channel.port1.onmessage = function () { told(false); };
    return function () {
      return new Promise(function (resolve) { told = resolve; channel.port2.postMessage(0); });
    };
  }

  // connect reads /api/events with fetch, since EventSource cannot send the
  // bearer header, and reconnects with backoff when the stream ends.
  function connect() {
    cancelRetry();
    if (retrying && token) paintRetry();
    if (!token) { disconnected("This page is not signed in."); return; }
    live("wait");
    var ctrl = typeof AbortController === "function" ? new AbortController() : null;
    var watchdog = null, ended = false;
    function armWatch() {
      // Heartbeats come every 15 s: a stream silent for 45 s is dead.
      clearTimeout(watchdog);
      watchdog = setTimeout(function () { if (ctrl) ctrl.abort(); }, 45000);
    }
    function again(why) {
      if (ended) return;
      ended = true;
      clearTimeout(watchdog);
      if (!token) return;
      // It is back in a moment when it only starts anew.
      var wait = startsAnew() && retry < 30 ? 1 : Math.min(30, Math.pow(2, retry)); retry++; retrying = true;
      retryAt = performance.now() + wait * 1000;
      retryTimer = setTimeout(connect, wait * 1000);
      disconnected(why);
    }
    leaveStream = ctrl && function () {
      ended = true;
      leaveStream = null;
      clearTimeout(watchdog);
      ctrl.abort();
    };
    var opts = { headers: auth(), cache: "no-store", credentials: "omit" };
    if (ctrl) opts.signal = ctrl.signal;
    boardFetch("/api/events", opts).then(function (r) {
      if (r.status === 401) {
        ended = true;
        return;
      }
      if (!r.ok || !r.body) { again("The Board answered " + r.status + "."); return; }
      var reader = r.body.getReader(), dec = new TextDecoder(), buf = "";
      armWatch();
      // Each frame has everything in it. When a page draws more slowly than frames come,
      // it leaves out those that a newer one has overtaken, and never falls behind.
      var newest = null, quiet = nothingMore();
      function draw() {
        var block = newest;
        newest = null;
        if (block !== null) onBlock(block);
      }
      function take(res) {
        if (res.done) { draw(); again("The Board closed the connection."); return; }
        armWatch();
        buf += dec.decode(res.value, { stream: true }).replace(/\r\n?/g, "\n");
        var i;
        while ((i = buf.indexOf("\n\n")) >= 0) {
          var block = buf.slice(0, i);
          buf = buf.slice(i + 2);
          if (/^event: board$/m.test(block)) newest = block;
          else onBlock(block);
        }
        var next = reader.read();
        return (newest === null ? Promise.resolve(true) : Promise.race([next.then(function () { return true; }), quiet()])).then(function (more) {
          if (!more) draw();
          if (!token) {
            ended = true;
            clearTimeout(watchdog);
            return reader.cancel();
          }
          return next.then(take);
        });
      }
      return reader.read().then(take);
    }).catch(function () {
      again("Marshal is not answering.");
    });
  }

  // ---- run details: a read, never an action ------------------------------
  // Everything below is drawn with textContent; the ids are opaque and are
  // sent back as the server gave them.
  function evGet(path) {
    return boardFetch(path, { headers: auth(), cache: "no-store", credentials: "omit" }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (d) { return { ok: r.ok, code: r.status, d: d || {} }; });
    });
  }
  document.addEventListener("DOMContentLoaded", function () {
    setupTheme();
    // Nothing endless moves on a page nobody sees.
    var markAway = function () {
      if (document.hidden) document.documentElement.dataset.away = "";
      else delete document.documentElement.dataset.away;
    };
    markAway();
    document.addEventListener("visibilitychange", markAway);
    document.addEventListener("visibilitychange", wake);
    fadeNotices();
    $("console-retry-now").onclick = retryNow;
    $("console-again").onclick = openAgain;
    setupFeedback();
    $("console-open-runs")?.addEventListener("click", function () { if (!downAt) goSection("tasks"); });
    // A link to what the address names already opens it once more.
    document.addEventListener("click", function (event) {
      var link = event.target.closest?.("a[href^='#console/']");
      if (!link || event.defaultPrevented || event.button || event.metaKey || event.ctrlKey || link.getAttribute("href") !== location.hash) return;
      event.preventDefault();
      applyRoute(true);
    });
    // Ctrl K opens Functions from every section. The message box has it itself.
    document.addEventListener("keydown", function (event) {
      if (!(event.ctrlKey || event.metaKey) || event.shiftKey || event.altKey || event.key.toLowerCase() !== "k" || event.repeat ||
          event.defaultPrevented || event.isComposing || document.querySelector("dialog[open]")) return;
      var open = $("console-composer").querySelector(".cc-functions");
      if (!open || open.hidden || !$("offline").hidden) return;
      event.preventDefault();
      if ($("console-composer").hidden) {
        showConsoleView("chat");
        renderConsole(frame);
      }
      open.click();
    });
    watchPresses();
    setupConsoleMenu();
    rehome();
    applyRoute(false);
    // A reload keeps the view that an address opened.
    try {
      if (!viewAsked && history.state?.asked) viewAsked = {name: history.state.consoleView, fromLink: true};
    } catch (e) { /* the conversation is shown */ }
    window.addEventListener("pagehide", function (event) {
      if (event.persisted) return;
      conversationClosed = true;
        disposeConsoleAttention();
      disposeConsoleArchitecture();
      disposeConsoleConversation();
    });
    // Back and Forward name the view first; another page of the Board is drawn
    // by the change of the address that follows.
    window.addEventListener("popstate", function (event) {
      // An address from elsewhere has no state: it names the section itself.
      if (!event.state) rehome();
      consoleViewBack = event.state?.consoleView || readRoute().view || "chat";
      consoleAskedBack = !!event.state?.asked;
      returnConsoleView();
    });
    window.addEventListener("hashchange", function () { rehome(); applyRoute(true); returnConsoleView(); });
    tick();
    setInterval(tick, 1000);
    spendLink(function () {
      connect();
    });
  });
})();
