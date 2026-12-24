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
  var reviewHandoff = linkSecret && location.hash.indexOf("#architecture/r=") === 0 ? location.hash : "";
  if (linkSecret) {
    // Marshal's own link to the architecture opens the Console's view of it.
    try { history.replaceState(null, "", "/" + (reviewHandoff || location.hash === "#architecture" ? "#console/architecture" : location.hash)); } catch (e) { /* keep going */ }
  } else {
    try { token = sessionStorage.getItem(tokenKey); } catch (e) { token = null; }
  }
  function auth() { return { "Authorization": "Bearer " + token }; }

  var newLinkMessage = "To get a new link, choose “open the Web Board” under Functions in Marshal’s own window.";

  function loseSession() {
    token = null;
    if (commandPreview) {
      closeCommandPreview();
      feedback("", "");
    }
    disposeConsoleFirst();
    disposeConsoleAuto();
    disposeConsoleRuns();
    disposeConsoleAttention();
    disposeConsoleConversation();
    disposeConsoleArchitecture();
    arvHanded = "";
    cancelRetry();
    try { sessionStorage.removeItem(tokenKey); } catch (e) { /* in memory only */ }
    disconnected("This session has expired.");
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
    var handoff = reviewHandoff;
    reviewHandoff = "";
    fetch("/api/session", { method: "POST", headers: { "Authorization": "Bearer " + opened }, cache: "no-store", credentials: "omit" })
      .then(function (r) {
        return r.json().catch(function () { return null; }).then(function (d) { return { ok: r.ok, d: d || {} }; });
      })
      .then(function (x) {
        if (x.ok && x.d.session) {
          token = x.d.session;
          try { sessionStorage.setItem(tokenKey, token); } catch (e) { /* in memory only */ }
          // The demo returns its fixed link secret without spending it.
          if (token !== opened) arvHanded = decodeReviewHandoff(handoff);
          next();
          return;
        }
        disconnected(x.d.text || "This link could not be opened.");
      })
      .catch(function () { disconnected("Marshal is not answering."); });
  }

  var docsURL = "https://marshal.blackhat.uz/docs/";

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
  // The Console's sections. The last four are modules of their own: see
  // "the Console's sections" below.
  var consoleSections = ["chat", "architecture", "logs", "tasks", "reviews", "limits", "host", "settings",
    "memory", "team", "activity", "report"];
  var ownSections = consoleSections.slice(8);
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
      post: function (body) {
        return boardFetch("/api/conversation", {
          method: "POST", cache: "no-store", credentials: "omit", body: JSON.stringify(body),
          headers: Object.assign({ "Content-Type": "application/json" }, auth())
        }).then(function (r) { return r.json(); });
      },
      id: conversationRequestID,
      again: conversationPause,
      begin: function () {
        var cap = frame && frame.act && teamCapabilities(frame).find(function (c) { return c.op === "team/chat.new" && c.token; });
        return cap && function () { return doNow(newWorkRequest(cap, {})); };
      },
      redraw: function () { if ($("offline").hidden && frame) updateConsoleConversation(frame); }
    });
    // What waits is next to the box it was written in.
    $("console-composer").prepend(document.querySelector(".console-delivery"));
    return consoleDelivery.update(f);
  }

  // The provider's commands, pickers and pictures, for the same conversations.
  var providerLoading;
  function loadConsoleProvider() {
    if (typeof createConsoleProvider === "function" || providerLoading) return;
    providerLoading = loadConversationScript("/console-provider.js").then(function () {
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
    picture: function (id, request, file) {
      return providerFetch("/api/conversation/picture?" + new URLSearchParams({ conversation: id, request: request }), file.type, file);
    },
    id: conversationRequestID,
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
  // An unsent note in Auto stays the same way, for the goal it was written for.
  function autoNote(project, key, text) {
    var name = project + "-auto";
    if (text !== undefined) return consoleDraft(name, text && JSON.stringify([key, text]));
    try {
      var kept = JSON.parse(consoleDraft(name) || "[]");
      return kept[0] === key ? kept[1] : "";
    } catch (e) { return ""; }
  }
  function autoNoteSent(project, text) {
    try {
      if (JSON.parse(consoleDraft(project + "-auto") || "[]")[1] === text) consoleDraft(project + "-auto", "");
    } catch (e) { /* Nothing of ours is kept there. */ }
  }
  // sayFromConsole is Home's own message box for a Console without a chat
  // launch to bind to. The Board's answer is the composer's.
  function sayFromConsole(text) {
    var max = frame && frame.act ? frame.act.sayMax : 0, step = followedRequest;
    if (max && text.length > max) return Promise.resolve({message: "Too long: at most " + max + " characters."});
    if (pending) return Promise.resolve({message: "Wait for the previous action to finish."});
    return act({action: "say", text: text}, "Send").then(function (ok) {
      if (ok) return {accepted: true, replies: followedRequest === step, message: $("feedback").textContent || "Sent."};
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

  // Preserve the live frame when the browser supports state-preserving moves.
  function moveReview(parent, before) {
    var panel = $("ar-review");
    if (parent.moveBefore) parent.moveBefore(panel, before);
    else parent.insertBefore(panel, before);
    // The frame may keep running through the move: tell it where it is now.
    arvConsole = parent !== $("console-parked");
    arvTheme($("ar-review-frame"));
    arvRenderAccept();
    arvTellMirror(arvAccept);
  }
  // Elsewhere a move loads an open review again, so there the Console takes the
  // panel only when its own Architecture view is opened.
  function takeReview() {
    var host = consoleArchitecture && consoleArchitecture.reviewHost;
    if (host && $("ar-review").parentNode !== host && (host.moveBefore || architectureOpen)) moveReview(host, null);
  }

  // The optional views by their place in architectureModules. One that did not
  // load is asked for again after a pause, under a new address: a browser may
  // remember the failure of the old one.
  var optionalViews = {
    2: again => Promise.all([import("/console-logs.js" + again), import("/console-logs-adapter.js" + again)]),
    3: again => import("/console-tasks-adapter.js" + again),
    4: again => import("/console-health-adapter.js" + again),
    5: again => import("/console-settings-adapter.js" + again)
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
  var consoleTasks, taskView = "";
  var consoleHealth, healthFrame, healthSystem, healthView = "";
  var consoleSettings, settingsOpen = false;

  function closeHealthPreview() {
    if (commandPreview?.anchor === $("console-health")) {
      closeCommandPreview();
      feedback("", "");
    }
  }

  function showConsoleView(current) {
    var open = current === "architecture", logs = current === "logs";
    var tasks = current === "tasks" || current === "reviews" ? current : "";
    var health = current === "limits" || current === "host" ? current : "";
    var settings = current === "settings", own = ownSections.indexOf(current) >= 0 ? current : "";
    if (architectureOpen === open && logsOpen === logs && taskView === tasks && healthView === health &&
        settingsOpen === settings && sectionOpen === own) return;
    leaveSection();
    sectionOpen = own;
    if (consoleSettings) {
      consoleSettings.dispose();
      consoleSettings = null;
      $("console-settings").hidden = true;
    }
    settingsOpen = settings;
    if (consoleHealth) {
      closeHealthPreview();
      consoleHealth.dispose();
      consoleHealth = healthFrame = null;
      $("console-health").hidden = true;
    }
    healthView = health;
    if (consoleTasks) {
      if (commandPreview?.anchor === $("console-tasks")) {
        closeCommandPreview();
        feedback("", "");
      }
      consoleTasks.dispose();
      consoleTasks = null;
      $("console-tasks").hidden = true;
    }
    if (architectureOpen) {
      closeCommandPreview();
      if (arvFullOn) arvFull(false);
    }
    if (open || logs || tasks || health || settings || own) closeAutoPreview();
    taskView = tasks;
    architectureOpen = open;
    if (open) takeReview();
    logsOpen = logs;
    $("console-chat").hidden = $("console-composer").hidden = open || logs || !!tasks || !!health || settings || !!own;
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
    // A link can come before the review it is for. The waiting card, with its
    // reason and its buttons, is in the conversation.
    if (asked.fromLink && name === "architecture" && f.decision && f.decision.kind === "architecture" && !f.review && !arvHanded) return;
    var module = {logs: 2, tasks: 3, reviews: 3, limits: 4, host: 4, settings: 5}[name];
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
    if ($("ar-review").parentNode === consoleArchitecture.reviewHost) moveReview($("console-parked"), null);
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
      var sources = [$("console-attention"), $("console-auto"), $("console-auto-dock"), $("console-composer")].filter(Boolean);
      var echoes = new WeakMap();
      function reconcile() {
        var failure = $("command-failure").textContent;
        var messages = new Set([failure, $("feedback").textContent]);
        // An interrupted receipt can also be the dismissible failure.
        host.querySelectorAll("#command-receipts p, #command-recovery > p").forEach(function (line) {
          line.toggleAttribute("data-console-repeat", !!failure && line.textContent === failure);
          messages.add(line.textContent);
        });
        sources.forEach(function (source) {
          source.querySelectorAll(".ca-status, .ca-outcome, .auto-feedback, .cf-status, .cc-feedback, .console-functions > [role=status]").forEach(function (line) {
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
    if (arvFullOn) arvFull(false);
    if (!frame) document.title = "Marshal";
    if (frame) render(frame);
    else renderConsole(null);
    if (focus) focusConsoleHeading();
  }

  // ---- the frame's words ---------------------------------------------------

  function webHint(text) {
    return String(text || "")
      .replace(/No engine is your Marshal yet\. Marshal takes[^;]*; `?\/marshal model <name>`? chooses one yourself\./g, "No engine is your Marshal yet. Choose one in Settings, under The Marshal.")
      .replace(/(?:Choose your planner: )?run `?\/provider use <name>`?\.?/gi, "No engine is your Marshal yet. Choose one in Settings, under The Marshal.")
      .replace(/`?(\/provider use) <name>`?/gi, "$1 and a provider name")
      .replace(/\bMARSHAL cannot check it from here: type \/provider check (\S+?)[,.]? then retry the task\./gi, "MARSHAL could not check it. Retry the task and it is checked again.");
  }

  // merged counts the task rows when the frame has them, else the plan's.
  function merged(f) { return f.tasks.length ? f.tasks.filter(function (t) { return t.state === "merged"; }).length : f.plan.done; }

  // ---- owner actions -----------------------------------------------------
  // Keys that only change the terminal's own screen are not offered here:
  // c copies to the terminal's clipboard, 7 opens a terminal view, e is
  // the terminal's own, q quits the terminal Board, esc steps the card aside.
  var terminalOnly = { "c": 1, "7": 1, "e": 1, "q": 1, "esc": 1 };
  function cardButtons(f) {
    var d = f.decision, p = f.paused, keys = d ? d.actions : p ? p.actions : [];
    if (d && d.choices && d.choices.length) {
      // Every typed choice the card offers, each by its own id: a key
      // means only what its choice says.
      return d.choices.filter(function (c) { return c.id !== "architecture.accept-without-diagram"; }).map(function (c) { return { key: c.key, label: c.label, local: !!c.local, choice: c }; });
    }
    var out = [], choices = d && (d.kind === "ask" || d.kind === "guard");
    keys.forEach(function (k) {
      if (terminalOnly[k.key] && !choices || p && p.kind !== "safety" && p.kind !== "rework" && k.key === "x") return;
      if (d && d.kind === "inbox" && k.key === "⏎") return; // details: the terminal's inspector
      out.push({ key: k.key, label: cap(k.label), local: k.key === "k" && !choices && !!d && (d.kind === "architecture" || d.kind === "plan") });
    });
    if (p && !p.amendedPlanReady && /accept(ed)? architecture|match the accepted architecture/i.test(p.cause || "")) {
      out.unshift({ label: "Open Architecture", section: "architecture" });
    }
    return out;
  }
  // decide sends a typed choice of the card on screen, bound to the revision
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
      reportCardRefusal("stale-card", cardChanged);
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
      arvTheme($("ar-review-frame"));
    }
    system.addEventListener("change", apply);
    function choose() {
      apply();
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
      dialog.append(el("h2", "", "Theme"), el("p", "", "Point at one to try it. A click keeps it in this browser."));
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
    consoleTheme = openTheme;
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
        },
        mode: function (anchor) { return openConsoleChoice("modeButton", anchor); }
      });
      updateConsoleStatus(frame);
    }).catch(function () {
      setText("console-offline", "Could not load the status line. Reload this page.");
      show("console-offline", true);
    });
  }

  // The status line opens the choices the Functions list has. They live
  // beside the composer, so another view gives way to the conversation.
  var consoleFunctions;
  function openConsoleChoice(name, anchor) {
    var button = consoleFunctions && consoleFunctions.functions && consoleFunctions.functions[name];
    if (!button || button.hidden || !$("offline").hidden) return false;
    if ($("console-composer").hidden) {
      showConsoleView("chat");
      renderConsole(frame);
    }
    // The dialog returns focus here when it closes.
    anchor.focus();
    button.click();
    return true;
  }

  function closeConsoleMenu(focus) {
    if (consoleNav) consoleNav.close(focus);
  }

  function setupConsoleHints() {
    var shell = $("console-shell"), target, timer, tip, last = -Infinity;
    if (!shell || !shell.addEventListener) return;
    function hide() {
      clearTimeout(timer);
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
        var name = button.getAttribute("aria-label") || button.textContent.trim();
        var keys = button.dataset.hint || button.getAttribute("aria-keyshortcuts") || "Enter";
        if (!name) return;
        tip = el("div", "console-hint", name + (keys ? " · " + keys : ""));
        tip.setAttribute("aria-hidden", "true");
        var host = button.closest("dialog") || shell;
        host.insertBefore(tip, host.lastElementChild);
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

  function setupConsoleMenu() {
    setupConsoleHints();
    var menu = $("console-menu"), look = $("console-look");
    if (!menu) return;
    if (look && consoleTheme) {
      look.hidden = false;
      look.onclick = function () { consoleTheme.set(document.documentElement.dataset.theme === "light" ? "dark" : "light"); };
    }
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

  // Advanced is part of the shared Console preference, so the terminal and
  // every open Board follow one switch. The server decides; the switch shows
  // only what a frame reports.
  var advancedRevision;
  function consolePreferenceAction(f) {
    var settings = f && f.settingsActions;
    if (!token || !settings || !settings.console || !settings.console.preference) return;
    return (settings.capabilities || []).find(function (c) {
      return c.op === "settings/set" && c.target.kind === "setting" && c.target.id === "console-display" && c.token;
    });
  }

  // A Board without settings has nothing to save the choice in. Its viewer
  // turns Advanced on for this page alone.
  var advancedHere = false;
  function hasNoSettings(f) { return !!(token && f && !f.settingsActions); }
  function consoleDisplay(f) {
    return hasNoSettings(f) ? {preference: {advanced: advancedHere}} : f && f.settingsActions && f.settingsActions.console;
  }

  function updateConsoleAdvanced(f) {
    var button = $("console-advanced"), connected = $("offline").hidden;
    var capability = consolePreferenceAction(f), display = capability && f.settingsActions.console;
    // The edit carries the preference's own revision, which can move while
    // the action's revision stays.
    if (commandPreview?.trigger === button && (!connected || !capability || display.revision !== advancedRevision)) {
      closeCommandPreview();
      if (connected) feedback("bad", "This action changed. Look it over and preview it again.");
      else feedback("", "");
    }
    button.hidden = !capability && !hasNoSettings(f);
    button.disabled = !connected;
    if (hasNoSettings(f)) display = consoleDisplay(f);
    button.setAttribute("aria-checked", String(!!display && display.preference.advanced === true));
  }

  function toggleConsoleAdvanced() {
    var button = $("console-advanced"), capability = consolePreferenceAction(frame);
    if (hasNoSettings(frame) && !button.disabled) {
      advancedHere = !advancedHere;
      renderConsole(frame);
      return;
    }
    if (!capability || button.disabled) return;
    var display = frame.settingsActions.console, preference = display.preference;
    advancedRevision = display.revision;
    var value = JSON.stringify({revision: display.revision, preference: {...preference, advanced: !preference.advanced}});
    return previewSetting(newSettingRequest(capability, value), button, null, function (state) {
      if (state === "submitted") button.focus();
      previewNotRefreshed(state);
    });
  }

  // These classic scripts only declare factories. Load them once, then use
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

  var consoleRuns, runsModule, runsLoading, runsScope;
  function disposeConsoleRuns() {
    if (!consoleRuns) return;
    var button = $("console-open-runs");
    var focused = consoleRuns.dispose() || document.activeElement === button;
    consoleRuns = null;
    button.hidden = true;
    if (focused) focusConsoleHeading();
  }

  function updateConsoleRuns(f) {
    var host = $("console-runs"), button = $("console-open-runs");
    if (!host || !button || !token || conversationClosed) return;
    var mode = f?.top.workMode?.toLowerCase();
    if (f?.top.chooseWorkMode || (mode !== "manual" && mode !== "auto")) {
      disposeConsoleRuns();
      return;
    }
    if (downAt) {
      if (consoleRuns) {
        consoleRuns.update(f, {downAt});
        // Cancel a pending scope lookup, keeping an already open sheet readable.
        if (button.getAttribute("aria-expanded") !== "true") {
          consoleRuns.close();
          button.setAttribute("aria-disabled", "true");
        }
      }
      return;
    }
    if (!runsModule) {
      if (!runsLoading) {
        runsLoading = import("/console-runs-adapter.js").then(async function (module) {
          await loadConversationScript("/console-runs.js");
          runsModule = module;
          updateConsoleRuns(frame);
        }).catch(function () {
          if (token && !conversationClosed) {
            feedback("bad", "Could not load the task details. Reload this page.");
          }
        });
      }
      return;
    }
    var scope = JSON.stringify([f.settingsActions?.projectId, f.top.project, !!f.act, mode]);
    if (consoleRuns && scope !== runsScope) disposeConsoleRuns();
    if (!consoleRuns) {
      runsScope = scope;
      // Task navigation stays in the sheet. A Work hash would exit Console.
      consoleRuns = runsModule.mountConsoleRunsAdapter(host, {
        createConsoleRuns, evGet,
        closed: function () {
          if (downAt) button.setAttribute("aria-disabled", "true");
        }
      });
      button.textContent = mode === "manual" ? "Runs" : "Tasks";
      button.hidden = false;
    }
    button.removeAttribute("aria-disabled");
    var inside = host.contains(document.activeElement);
    consoleRuns.update(f, {downAt});
    if (inside && button.getAttribute("aria-expanded") === "false") button.focus();
  }

  // What a setting is now, in the words of its choices.
  function settingNow(row, meta) {
    var value = String(row.effectiveWords || row.effective || row.value || "").trim();
    if (/,/.test(value) || !value) return "";
    return meta.opts && meta.opts[value] ? meta.opts[value][0] : value.length > 28 ? "" : cap(value);
  }

  function consoleTools(f) {
    var items = [];
    if (consoleTheme) items.push(["Theme", "Follow system, light or dark", consoleTheme]);
    var edit = $("console-edit-status");
    if (edit && !edit.hidden && !edit.disabled) items.push(["Status line", "Arrange items", function () {
      $("console-nav").querySelector(".cn-opener")?.focus();
      edit.click();
    }]);
    var runs = $("console-open-runs");
    if (runs && !runs.hidden && !runs.disabled) items.push([runs.textContent, "Open panel", () => runs.click()]);
    var diff = Array.from($("console-attention")?.querySelectorAll("button") || []).find(button =>
      button.textContent === "Open diff" && !button.disabled && button.getClientRects().length);
    if (diff) items.push(["Open diff", "Review changes", function () {
      if (!downAt && diff.isConnected && !diff.disabled && diff.getClientRects().length) diff.click();
    }]);
    for (const tool of conversationTools) {
      if (tool.ready()) items.push([tool.name, tool.id === "find" ? "In the messages on this page" : "Open an earlier one or begin a new one", tool.run]);
    }
    var advanced = consoleArchitecture && !architectureOffline && consoleDisplay(f)?.preference?.advanced;
    function openSetting(key, name) {
      openConsoleView("settings", function () {
        var button = key && Array.from($("console-settings").querySelectorAll("button")).find(b => b.dataset.focus === "row-" + key);
        if (button) { button.focus(); button.click(); return; }
        if (!key) {
          $("console-views").querySelector('[aria-current="page"]')?.focus();
          return;
        }
        // A row under another name is looked for as the owner would.
        var find = $("console-settings").querySelector("input");
        if (!find) return;
        find.value = name || key;
        find.oninput();
        find.focus();
      });
    }
    if (consoleNav) for (const section of navModule.sections) {
      if (section.id !== consoleViewNow()) items.push([section.name, section.says, () => goSection(section.id)]);
    }
    else items.push(["Settings", "All settings", () => openSetting("")]);
    if (advanced && !consoleNav) items.push(["Backdrop", "Show dots", () => openSetting("console-display")]);
    var advancedButton = $("console-advanced");
    if (advancedButton && !consoleNav && !advancedButton.hidden && !advancedButton.disabled) {
      items.push(["Advanced", "Show more views", function () {
        closeConsoleMenu();
        advancedButton.focus();
      }]);
    }
    for (const row of mergeChoiceRows(f.settings?.rows || [])) {
      if (row.key === "console-display") continue;
      const meta = settingMeta(row);
      var aliases = row.effectiveWords ? row.key.replace(/choice$/, "model") + " " + row.key.replace(/choice$/, "effort") : "";
      items.push([meta.label, settingNow(row, meta), () => openSetting(row.key, meta.label), [row.key, aliases, meta.help, row.help].join(" ")]);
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
        adapter = createConsoleFunctionsAdapter({
          newWorkRequest, newSettingRequest, previewSetting, sendNow: sendCommandNow,
          message: () => $("feedback").textContent,
          failure: () => $("command-failure").textContent
        });
        adapter.mount(slot, composer);
        consoleFunctions = adapter;
      },
      update: function (f, state) {
        // Reconcile this preview before the adapter reads its panel and feedback.
        if (!f) closePreview();
        else if (commandPreview && commandPreview.anchor === slot) checkCommandPreview();
        // Only a reconciled chat receipt dismisses the sheet.
        var send = state.send;
        if (send) state.send = async function (text) {
          var runs = consoleRuns;
          var result = await send(text);
          if (result?.accepted) runs?.sent();
          return result;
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
        if (consoleFunctions === adapter) consoleFunctions = null;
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
        var scripts = loadChat ? ["/console-marks.js", "/console-particles.js", "/console-living.js", "/console-level.js", "/console-thread-turn.js", "/console-thread.js", "/console-composer.js", "/console-conversation.js"] : [];
        // The names of engines and models, for the scripts that import nothing.
        if (loadChat) import("/console-engines.js").then(function (module) {
          window.consoleNames = module;
          if ($("offline").hidden && frame) updateConsoleConversation(frame);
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
      conversation = mountConsoleConversation($("console-thread"), dock, {
        composer: withFunctions ? consoleFunctionsHook(slot) : null,
        composerCapabilities, newWorkRequest, commandCapability, refresh,
        settingPost, settingReceipt, settingSubmitted, rememberSetting, savedSetting,
        forgetSetting, saveInterruptedReceipt, receiptMessage, draft: consoleDraft, say: sayFromConsole, provider: providerFunctions
      });
    }
    if (f.conversation) loadConsoleProvider();
    conversation.update(withDelivery(f));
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
        (settingsOpen && $("console-settings").contains(document.activeElement)) ||
        (taskView && $("console-tasks").contains(document.activeElement));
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
        $("console-chat").hidden = architectureOpen || logsOpen || !!taskView || !!healthView || settingsOpen || !!sectionOpen;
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
          optionalViews[3]("").catch(() => null),
          optionalViews[4]("").catch(() => null),
          optionalViews[5]("").catch(() => null)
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
    if (viewsCame && consoleArchitecture && !architectureOpen && !logsOpen && !taskView && !healthView && !settingsOpen && !sectionOpen &&
        !nav.contains(document.activeElement)) disposeConsoleArchitecture();
    if (!consoleArchitecture) {
      viewsCame = false;
      architectureProject = project;
      architectureOwner = !!f.act;
      var logs = architectureModules[2];
      if (logs) consoleLogs = logs[1].mountConsoleLogsView({logs: $("console-logs"), nav}, logs[0]);
      var instance = architectureModules[1].mountConsoleArchitecture({nav: nav, map: map}, architectureModules[0], {
        get: evGet, newSettingRequest,
        // One press, and the open review's Accept.
        newWorkRequest, sendNow: sendCommandNow, review: {accept: arvPressAccept, unblock: arvPressUnblock},
        previewSetting: function (body, button, applied) {
          if (active(button)) return previewSetting(body, button, applied);
        },
        openAccepted: function (cap, button) {
          if (active(button)) return openAccepted(cap, button, active);
        },
        open: {
          chat: () => switchView("chat"),
          architecture: () => switchView("architecture"),
          logs: consoleLogs && (() => switchView("logs")),
          tasks: architectureModules[3] && (() => switchView("tasks")),
          reviews: architectureModules[3] && (() => switchView("reviews")),
          limits: architectureModules[4] && (() => switchView("limits")),
          host: architectureModules[4] && (() => switchView("host")),
          settings: architectureModules[5] && (() => switchView("settings"))
        }
      });
      function active(button) {
        return instance === consoleArchitecture && architectureOpen && !architectureOffline && map.contains(button);
      }
      function switchView(current) {
        if (instance !== consoleArchitecture || architectureOffline) return;
        rememberConsoleView(current);
        goConsoleView(current);
      }
      consoleArchitecture = instance;
      takeReview();
    }
    nav.hidden = false;
    if (architectureOffline) {
      architectureOffline = false;
      $("console-chat").hidden = architectureOpen || logsOpen || !!taskView || !!healthView || settingsOpen || !!sectionOpen;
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
    return architectureOpen ? "architecture" : logsOpen ? "logs" : settingsOpen ? "settings" : taskView || healthView || sectionOpen || "chat";
  }
  function goConsoleView(current) {
    var returnFocus = (taskView && $("console-tasks").contains(document.activeElement)) ||
      (healthView && $("console-health").contains(document.activeElement)) ||
      (settingsOpen && $("console-settings").contains(document.activeElement));
    showConsoleView(current);
    renderConsole(frame);
    renderReview(frame);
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
    var advanced = viewHere || (hasNoSettings(f) ? advancedHere : undefined);
    consoleArchitecture.update(f, {current, advanced, accept: arvAccept && Object.assign({}, arvAccept, {pending: arvAcceptPending})});
    consoleLogs?.update(f, {current, advanced});
    if (healthView && !architectureOffline) updateConsoleHealth(f);
    if (settingsOpen) updateConsoleSettings(f);
    if (sectionOpen) updateSection(f);
    if (!taskView) return;
    var slot = $("console-tasks");
    if (!consoleTasks) {
      slot.hidden = false;
      slot.scrollTop = 0;
      consoleTasks = architectureModules[3].mountConsoleTasks(slot, taskView, {
        evGet,
        // Every action of a task is one press.
        press(cap, payload, button) {
          if (!slot.contains(button) || architectureOffline) return;
          return doNow(cap.op === "settings/set" ? newSettingRequest(cap, payload.value) : newWorkRequest(cap, payload), button);
        },
        // What can be begun while there are no tasks.
        steps: () => planningOffered(frame).map(function (step) {
          var goal = step.cap.op === "manual/goal";
          return {key: JSON.stringify(stepBinding(step)), label: goal ? "Write the goal" : step.label,
            run: button => goal ? (goSection("chat"), $("console-composer").querySelector(".cc-input")?.focus()) : takeStep(step, button)};
        }),
        renderDiff(id, box) {
          var status = box.appendChild(el("p", "muted"));
          status.setAttribute("role", "status");
          evMore("Show the diff", id, box, drawDiffFiles, text => { status.textContent = text; });
        }
      });
    }
    // Without a connection the tasks stay to be read, and offer nothing.
    consoleTasks.update(architectureOffline ? Object.assign({}, f, {act: null}) : f);
    // A review-provider setting can outlive the task that offered it.
    if (commandPreview?.anchor === slot &&
        (!slot.contains(commandPreview.trigger) || !commandCapability(commandPreview.body)?.token)) {
      closeCommandPreview();
      feedback("bad", "This action changed. Look it over and preview it again.");
    }
  }

  function updateConsoleHealth(f) {
    var slot = $("console-health");
    if (!consoleHealth) {
      slot.hidden = false;
      slot.scrollTop = 0;
      var pane = architectureModules[4].mountConsoleHealth(slot, healthView, f.act ? {
        // Every action of an engine is one press.
        act(cap, button) {
          if (pane !== consoleHealth || architectureOffline || !slot.contains(button)) return;
          return doNow(newWorkRequest(cap, teamPayload(cap)), button);
        },
        answered: () => feedback("", ""), // The view shows this answer in its own row.
        postBoardStatus(body) {
          if (pane !== consoleHealth || architectureOffline) return;
          return postBoardStatus(body);
        }
      } : {});
      consoleHealth = pane;
    }
    // Skip hidden clock renders without delaying a new authority frame or
    // dating a gauge reading later than it arrived.
    if (document.hidden && f === healthFrame && f.system === healthSystem) return;
    healthFrame = f;
    healthSystem = f.system;
    var caps = f.settingsActions?.capabilities;
    if (healthView === "limits" && caps?.some(c => !c.token)) {
      f = {...f, settingsActions: {...f.settingsActions, capabilities: caps.filter(c => c.token)}};
    }
    consoleHealth.update(f, boardNow());
    if (commandPreview?.anchor === slot &&
        (!slot.contains(commandPreview.trigger) || !commandCapability(commandPreview.body)?.token)) {
      closeCommandPreview();
      feedback("bad", "This action changed. Look it over and preview it again.");
    }
  }

  // Every frame reaches the pane, in a hidden tab too: a change looks up its
  // renewed authority in the frame that refresh() has just drawn.
  function updateConsoleSettings(f) {
    if (!consoleSettings) {
      var slot = $("console-settings");
      slot.hidden = false;
      slot.scrollTop = 0;
      consoleSettings = architectureModules[5].mountConsoleSettingsAdapter(slot, {
        post: settingPost, receipt: settingReceipt, refresh: refresh, receiptMessage: receiptMessage,
        remember: function (body) {
          var submitted = sessionStorage.getItem(settingSubmitted);
          if (submitted && submitted !== body.requestId) throw new Error("An earlier action is still unresolved. Finish it above the message box first.");
          rememberSetting(body); sessionStorage.setItem(settingSubmitted, body.requestId);
        },
        forget: function (body) {
          var saved = null;
          try { saved = JSON.parse(sessionStorage.getItem(settingStorage)); } catch (e) { saved = null; }
          if (saved && saved.requestId === body.requestId) forgetSetting();
        },
        interrupted: saveInterruptedReceipt, saved: savedSetting, mergeChoiceRows: mergeChoiceRows, settingMeta: settingMeta, lockText: settingLockText, docsURL: docsURL,
        sections: sectionsForm,
        choose: (cap, value, button) => doNow(newWorkRequest(cap, teamPayload(cap, value)), button) // The two choices of what Marshal may send.
      });
    }
    consoleSettings.update(f);
  }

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
  //   openAccepted(cap, button), refreshLimits(), refresh(), feedback(kind, text)
  //   frame(), now(), show(section, detail), docsURL
  var consoleNav, navModule, navLoading, navView = "chat";
  var sectionOpen = "", section = null, sectionModules = {}, sectionAsked = 0;

  function leaveSection() {
    var slot = $("console-section");
    sectionAsked++;
    if (!sectionOpen) return;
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
    var href = "console-" + id + ".css";
    if (document.querySelector('link[href$="' + href + '"]')) return Promise.resolve();
    return new Promise(function (done) {
      var sheet = document.createElement("link");
      sheet.rel = "stylesheet";
      sheet.href = href;
      sheet.onload = sheet.onerror = done;
      document.head.appendChild(sheet);
    });
  }

  function sectionBoard(id, slot) {
    var mine = sectionAsked;
    function here(button) { return mine === sectionAsked && sectionOpen === id && !downAt && (!button || slot.contains(button)); }
    return {
      get: evGet, post: problemPost, docsURL: docsURL, now: boardNow, refresh: refresh, feedback: feedback,
      frame: function () { return frame; },
      capabilities: function () { return (frame?.settingsActions?.capabilities || []).filter(c => c.token); },
      workRequest: newWorkRequest, settingRequest: newSettingRequest, teamPayload: teamPayload,
      act: function (body, button) { return here(button) ? doNow(body, button) : Promise.resolve(); },
      preview: function (body, button, notify) { if (here(button)) return previewSetting(body, button, null, notify || previewNotRefreshed); },
      openAccepted: function (cap, button) { if (here(button)) return openAccepted(cap, button, here); },
      refreshLimits: function () { return refreshLimits(); },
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
      Promise.all([import("/console-" + id + ".js" + again), sectionStyle(id)]).then(x => x[0]);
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
    var view = id === "tasks" || id === "reviews" ? consoleTasks : id === "settings" ? consoleSettings :
      id === "limits" || id === "host" ? consoleHealth : id === "logs" ? consoleLogs : section;
    if (view) view.open?.(detail);
    else sectionDetail = detail;
  }

  // goSection opens a section of the Console, from the rail, a link or a view.
  function goSection(id, detail) {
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
      try { localStorage.setItem("marshal-board-sections", this.now); } catch (e) { /* Keep the choice for this page. */ }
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
    navModule.arrive(["console-chat", "console-composer", "console-map", "console-tasks", "console-health", "console-settings",
      "console-logs", "console-section"].map($), navView, now);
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

  var consoleFirst, firstModule, firstLoading, firstWritable, firstBusy, firstSent;
  var firstAction = "first-use/recheck";

  function focusConsoleHeading() {
    var slot = $("console-first");
    var heading = consoleFirst && !slot.hidden && slot.querySelector("h2");
    var auto = consoleAuto && $("console-auto").querySelector("h2");
    (heading || auto || $("console-lead")).focus();
  }

  function disposeConsoleFirst() {
    if (consoleFirst) consoleFirst.dispose();
    consoleFirst = null;
  }

  function firstToken(f) {
    var act = f && f.act;
    return act && act.card && act.tokens && act.tokens[firstAction];
  }

  async function recheckConsoleFirst() {
    var key = firstToken(frame);
    if (!key || !token || downAt || architectureOpen || logsOpen || taskView || healthView || settingsOpen ||
        $("console-first").hidden || firstBusy || key === firstSent) throw new Error();
    firstBusy = true;
    firstSent = key;
    try {
      var headers = auth();
      headers["Content-Type"] = "application/json";
      var response = await boardFetch("/api/act", {
        method: "POST", headers, credentials: "omit", cache: "no-store",
        body: JSON.stringify({action: firstAction, card: frame.act.card, token: key})
      });
      var result = response.status === 409 ? {status: "stale"} : await response.json();
      var done = response.ok && result.status === "done";
      if (token && !downAt && !conversationClosed && (done || result.status === "stale")) {
        await refresh();
      }
      if (!done) throw new Error();
    } finally {
      firstBusy = false;
    }
  }

  function updateConsoleFirst(f) {
    var slot = $("console-first");
    if (!slot || !token || conversationClosed) return false;
    if (!firstModule) {
      if (!firstLoading && f && f.firstUse && !downAt) {
        firstLoading = import("/console-first-adapter.js").then(function (module) {
          firstModule = module;
          if (token && !conversationClosed) {
            renderConsole(frame);
            updateConsoleAttention(frame);
          }
        }, function () {
          if (token && !downAt && !conversationClosed) {
            setText("console-offline", "Could not load what is installed. Reload this page.");
            show("console-offline", true);
          }
        });
      }
      return false;
    }
    // The adapter captures its optional callback at mount. Token rotation
    // alone keeps the same card and reads the new binding at click time.
    var writable = !!firstToken(f);
    if (consoleFirst && writable !== firstWritable) disposeConsoleFirst();
    if (!consoleFirst) {
      firstWritable = writable;
      consoleFirst = firstModule.mountConsoleFirstAdapter(slot, {
        recheck: writable ? recheckConsoleFirst : undefined,
        signIn: function () { goSection("limits"); },
        refresh: function () {
          if (!frame || conversationClosed) return;
          renderConsole(frame);
          updateConsoleAttention(frame);
        },
        leaveFocus: function () {
          if (!architectureOpen && !logsOpen && !taskView && !healthView && !settingsOpen && !conversationClosed) {
            show("console-lead", true);
            focusConsoleHeading();
          }
        }
      });
    }
    var active = !architectureOpen && !logsOpen && !taskView && !healthView && !settingsOpen && !f?.thread?.turns?.length;
    return consoleFirst.update(f, {active, downAt});
  }

  var consoleAuto, autoModule, autoLoading, autoProject, autoOwner;
  function autoPreview() {
    var anchor = commandPreview?.anchor;
    return anchor && (anchor === $("console-auto") || anchor === $("console-auto-dock"));
  }
  function closeAutoPreview() {
    if (autoPreview()) {
      closeCommandPreview();
      feedback("", "");
    }
  }

  function disposeConsoleAuto() {
    if (!consoleAuto) return;
    closeAutoPreview();
    if (consoleAuto.dispose()) focusConsoleHeading();
    consoleAuto = null;
  }

  function updateConsoleAuto(f) {
    var slot = $("console-auto");
    if (!slot || !token || conversationClosed) return;
    var project = f?.settingsActions?.projectId;
    var active = f?.console?.mode === "auto" && f.console.run && f.console.run !== "ready" && !f.top?.chooseWorkMode;
    if (!active || (consoleAuto && (autoProject !== project || autoOwner !== !!f.act))) {
      disposeConsoleAuto();
      if (!active) return;
    }
    if (!autoModule) {
      if (!autoLoading) {
        autoLoading = import("/console-auto-adapter.js").then(function (module) {
          autoModule = module;
          updateConsoleAuto(frame);
        }, function () {
          if (token && !conversationClosed && frame?.console?.mode === "auto") {
            feedback("bad", "Could not load Auto progress. Reload the page to try again.");
          }
        });
      }
      return;
    }
    if (!consoleAuto) {
      autoProject = project;
      autoOwner = !!f.act;
      consoleAuto = autoModule.mountConsoleAutoAdapter(slot, {
        newWorkRequest, newSettingRequest, decide, runPausedCard, feedback,
        draft: (key, text) => autoNote(project, key, text),
        previewSetting: function (body, trigger, clearDraft) {
          var runs = consoleRuns, sent = clearDraft && function () {
            clearDraft();
            runs?.sent();
          };
          // A message goes at once; every other command is asked about first.
          return body.op === "run/chat.send" ? sendCommandNow(body, trigger, sent) : previewSetting(body, trigger, sent);
        },
        act: async function (body, label) {
          var runs = consoleRuns;
          var accepted = await act(body, label);
          if (accepted && body.action === "say") runs?.sent();
          return accepted;
        },
        navigate: h => { location.hash = h; }, reviewHanded: () => !!arvHanded
      });
    }
    if (downAt) closeAutoPreview();
    // A frame may withdraw the action while its preview reply is in flight,
    // before checkCommandPreview has a panel to reconcile.
    if (autoPreview() && !commandCapability(commandPreview.body)?.token) {
      closeCommandPreview();
      feedback("bad", "This action changed. Look it over and preview it again.");
    }
    var current = withoutEmptyAttention(f);
    consoleAuto.update(current, {downAt, pending});

    // Attention owns the live question, its keys and its confirmation.
    // Offline it withdraws, leaving Auto's read-only details in place.
    var kind = current.console.attention?.kind;
    if (!downAt && $("console-attention") && (kind === "decision" || kind === "pause")) {
      var card = slot.querySelector(".auto-card");
      if (card && !card.hidden) {
        card.hidden = true;
        card.replaceChildren();
      }
      if (kind === "pause") {
        var controls = slot.querySelector(".auto-actions");
        if (controls?.firstChild) controls.replaceChildren();
      }
    }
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

  // The engine card already says what this notice says. Where the card is not
  // on screen the notice stays.
  function setupShown(f) {
    var slot = $("console-first");
    return !!(slot && !slot.hidden && f?.inbox?.setup && f.console?.attention?.kind === "inbox");
  }

  function updateConsoleAttention(f) {
    f = withoutEmptyAttention(f);
    var slot = $("console-attention");
    if (!slot || !token || conversationClosed) return;
    if (setupShown(f)) f = null;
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
          if (frame && !conversationClosed) {
            renderConsole(frame);
            updateConsoleAuto(frame);
          }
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
    if (!$("offline").hidden) return token || !lastOK ? "Showing the last known state." : "This link has expired.";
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
    if (runLeads[c.run]) return runLeads[c.run];
    if (replying(f)) return "Marshal is replying.";
    if (f.conversation?.limit && queued.some(function (m) { return m.state === "intent" && !m.held; })) return "The limit is used up.";
    // "needs-you" without a card: what waited was just answered.
    if (c.run === "ready" || c.run === "needs-you" || /^ready$/i.test(state)) return "Nothing waits on you.";
    return state ? sentence(state.toLowerCase()) : "Marshal Console";
  }

  // consoleWhy says under the heading why work stands still, when the server
  // knows it.
  function consoleWhy(f) {
    var n = f.nowLine || {}, run = f.console && f.console.run;
    if (f.chat && f.chat.stage === "provider error" && f.chat.error) return "Planning cannot go on: " + sentence(webHint(f.chat.error));
    if (run === "not-delivered" && n.notDelivered) return sentence(n.notDelivered) + (n.deliveryBranch ? " " + n.deliveryBranch + " was not changed." : "");
    if (n.stallWaiting) return sentence(n.stallWaiting);
    return "";
  }

  // An empty conversation begins in the middle of the page. With the first
  // message the box travels to its place at the foot.
  var beginnings = ["Read this project and explain it", "Find the weakest part and fix it", "Plan the next feature with me"];
  // A new project is asked for its work mode here, before anything is sent.
  function consoleModes(starts, choice, locked) {
    var values = choice.values.slice();
    if (locked && !values.includes("auto")) values.push("auto");
    values.forEach(function (value) {
      var b = el("button", ""), closed = value === "auto" && locked;
      b.type = "button";
      b.append(el("b", "", cap(value)), " · ", closed ? "Soon" : value === "auto" ? "the Marshal guides the run" : "you start each step");
      if (closed) {
        b.setAttribute("aria-disabled", "true");
        b.onclick = function () { feedback("wait", locked); };
      } else b.onclick = function () { sendCommandNow(newSettingRequest(choice, value), b); };
      starts.append(b);
    });
  }
  // The work mode is asked for beside a card as well: only the box moves when
  // the page begins.
  function consoleStart(on, f, asks) {
    var shell = $("console-shell"), box = $("console-composer"), starts = $("console-starts");
    if (!starts || !shell.toggleAttribute) return;
    var choice = (on || asks) && f.top.chooseWorkMode && settingCapability(f, "work-mode");
    var steps = choice ? [] : planningOffered(f), offers = on || !!choice;
    if (offers && changed("console-starts", choice ? [choice.revision, choice.values, f.top.autoLocked] : ["begin"].concat(steps.map(stepBinding)))) {
      clear(starts).setAttribute("aria-label", choice ? "Work mode" : "Ways to begin");
      if (choice) consoleModes(starts, choice, f.top.autoLocked);
      else {
        consoleBeginnings(starts, box);
        steps.forEach(function (step) { starts.append(stepButton(step)); });
      }
    }
    show("console-starts", offers);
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
    var steps = starting || !f || f.console?.attention || setupShown(f) || replying(f) ? [] : planningOffered(f);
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
    return !!turn && (turn.state === "running" || turn.state === "streaming");
  }

  // consoleTitle is the browser tab's: what waits, else whether Marshal works.
  function consoleTitle(f) {
    if (!$("offline").hidden) return "Disconnected · Marshal";
    var c = f && f.console || {}, left = c.attention && c.attention.remaining;
    if (settingUp(f) && !left) return "Working · Marshal";
    if (c.attention && !c.quietResult) return (left > 0 ? left + 1 + " need you" : left === 0 ? "1 needs you" : "Needs you") + " · Marshal";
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

  // A sentence about the project that is told once. It stays on this page until
  // it is dismissed; the server hears that it was shown and does not send it
  // again.
  var noticeTold = "";
  function projectNotice(f) {
    var n = f && f.act && f.projectNotice, box = $("console-notice");
    if (!box || !n || !n.id || n.id === noticeTold || document.hidden || $("console-chat").hidden || !$("offline").hidden) return;
    noticeTold = n.id;
    box.querySelector("span").textContent = n.text;
    box.querySelector("button").onclick = function () { box.hidden = true; };
    box.hidden = false;
    var headers = auth();
    headers["Content-Type"] = "application/json";
    boardFetch("/api/act", {method: "POST", headers: headers, credentials: "omit", cache: "no-store",
      body: JSON.stringify({action: "ack-project-notice", value: n.id})}).catch(function () { /* It is told once more after a reload. */ });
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
    updateConsoleAdvanced(f);
    updateConsoleStatus(f);
    updateConsoleRuns(f);
    updateConsoleConversation(offline.hidden ? f : null);
    updateConsoleArchitecture(f, display);
    updateConsoleNav(f);
    projectNotice(f);
    var choosing = renderPlanner(f);
    var first = updateConsoleFirst(choosing ? null : f) || choosing;
    if (first && document.activeElement === $("console-lead")) focusConsoleHeading();
    // The card that asks for the engine keeps the page's heading above it.
    show("console-lead", !first || choosing && !!f.console?.attention);
    var starting = !first && !!empty && !calm.console?.attention && !replying(f) && !(f.thread && f.thread.turns && f.thread.turns.length) &&
      consoleViewNow() === "chat";
    consoleStart(starting, f, !!f && offline.hidden && !!f.top.chooseWorkMode && !choosing && consoleViewNow() === "chat");
    consoleSteps(calm, starting || !!first);
    var why = first || !f || !offline.hidden ? "" : consoleWhy(f);
    setText("console-why", why);
    show("console-why", !!why);
    if (starting) lead = f.top.chooseWorkMode ? "How do you want to work?" : "What should Marshal build?";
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

  // ---- Architecture review frame -----------------------------------------------
  var reviewAddress = /^http:\/\/127\.0\.0\.1:(\d{2,5})\/\?token=[0-9a-f]{64}$/;
  var arvKey = "", arvAsking = null, arvHanded = "", arvRetry = null;
  var arvAccept = null, arvAcceptPending = false;

  function arvRenderAccept() {
    var button = $("ar-review-accept");
    var status = $("ar-review-accept-status");
    if (!button || !status) return;
    var unblock = $("ar-review-unblock");
    // In the Console the review's own row holds Accept and what stops it.
    button.hidden = !arvAccept || arvAccept.accepted || arvConsole;
    status.hidden = arvConsole && !!arvAccept;
    button.disabled = !arvAccept || arvAccept.blocked || arvAcceptPending;
    button.textContent = arvAccept ? "Accept revision " + arvAccept.revision : "";
    status.textContent = !arvAccept ? "" : arvAccept.accepted ? "Architecture accepted." :
      arvAcceptPending ? "Accepting revision " + arvAccept.revision + "…" : arvAccept.reason;
    unblock.hidden = button.hidden || !arvAccept.blocked || !arvAccept.fixLabel;
    unblock.textContent = unblock.hidden ? "" : arvAccept.fixLabel;
    unblock.onclick = function (event) { if (!unblock.hidden) arvPressUnblock(event); };
    button.onclick = function (event) { if (!button.disabled && !button.hidden) arvPressAccept(event); };
    // The Console's own map shows the same Accept.
    if (arvConsole && architectureOpen && consoleArchitecture && frame) updateConsoleViews(frame, consoleViewNow());
  }
  function arvPressUnblock(event) {
    var review = $("ar-review-frame");
    if (!event.isTrusted || !review || !arvAccept || !arvAccept.blocked || !arvAccept.fixLabel) return;
    review.contentWindow.postMessage({
      type: "marshal-board-review-unblock",
      version: arvAccept.version,
      digest: arvAccept.digest,
      reason: arvAccept.reason
    }, review.reviewOrigin);
    review.focus();
  }
  function arvPressAccept(event) {
    var review = $("ar-review-frame");
    if (!event.isTrusted || !review || !arvAccept || arvAccept.blocked || arvAccept.accepted || arvAcceptPending) return;
    arvAcceptPending = true;
    arvRenderAccept();
    review.contentWindow.postMessage({
      type: "marshal-board-review-accept",
      version: arvAccept.version,
      digest: arvAccept.digest
    }, review.reviewOrigin);
  }

  // Set by moveReview: the review stands in the Console's Architecture view.
  var arvConsole = false;

  // The frame hides its own Accept only while the Board shows one it can press.
  function arvTellMirror(shown) {
    var review = $("ar-review-frame"), mirror = $("ar-review-accept");
    if (!review || !review.contentWindow || !shown) return;
    review.contentWindow.postMessage({
      type: "marshal-board-review-accept-visible",
      version: shown.version, digest: shown.digest,
      visible: !!mirror && !mirror.hidden && !mirror.disabled,
      mirror: !arvConsole
    }, review.reviewOrigin);
  }

  function validReviewAddress(url) {
    var match = typeof url === "string" && reviewAddress.exec(url);
    return match && match[0] === url && Number(match[1]) >= 1 && Number(match[1]) <= 65535;
  }

  function decodeReviewHandoff(hash) {
    var match = /^#architecture\/r=([A-Za-z0-9_-]+)$/.exec(hash);
    if (!match) return "";
    try {
      var url = atob(match[1].replace(/-/g, "+").replace(/_/g, "/"));
      if (validReviewAddress(url)) return url;
    } catch (e) { /* malformed fragment */ }
    return "";
  }

  function arvTheme(frameEl) {
    if (!frameEl || !frameEl.contentWindow) return;
    frameEl.contentWindow.postMessage({ type: "marshal-board-theme", theme: document.documentElement.dataset.theme, look: arvConsole ? "console" : "board" }, frameEl.reviewOrigin);
  }

  // Full screen: the review frame is never moved or reloaded; a class widens its
  // viewport over the sidebar and header, so zoom, selection and typed text stay.
  var arvFullOn = false, fullApiUsed = false;
  function arvFullTell(frameEl) {
    if (frameEl && frameEl.contentWindow) frameEl.contentWindow.postMessage({ type: "marshal-board-review-fullscreen-state", on: arvFullOn }, frameEl.reviewOrigin);
  }
  function arvFull(on) {
    var viewport = $("ar-review-viewport"), frameEl = $("ar-review-frame");
    if (on && !architectureOpen) {
      arvFullTell(frameEl);
      return;
    }
    on = !!on && !!frameEl;
    if (on === arvFullOn) return;
    arvFullOn = on;
    // The frame is told first, so it can note its zoom and centre at the old size.
    arvFullTell(frameEl);
    var launcher = $("ar-review-full"), exit = $("ar-review-exit-full");
    var active = document.activeElement;
    viewport.classList.toggle("full", on);
    document.body.classList.toggle("ar-full", on);
    if (on && viewport.requestFullscreen && !document.fullscreenElement) viewport.requestFullscreen().catch(function () { /* The fixed layout already fills the window. */ });
    if (!on && document.fullscreenElement && document.exitFullscreen) document.exitFullscreen().catch(function () { /* Already out. */ });
    if (on && active === launcher) exit.focus({ preventScroll: true });
    else if (!on && active === exit) (launcher.getClientRects().length ? launcher : frameEl || launcher).focus({ preventScroll: true });
    else if (on && frameEl && frameEl.contentWindow) frameEl.contentWindow.focus();
  }
  document.addEventListener("fullscreenchange", function () {
    // A native request can complete after the user has already left the review.
    if (!arvFullOn && document.fullscreenElement && document.fullscreenElement === $("ar-review-viewport") && document.exitFullscreen) {
      document.exitFullscreen().catch(function () { /* Already out. */ });
      return;
    }
    if (document.fullscreenElement) { fullApiUsed = true; return; }
    if (fullApiUsed) { fullApiUsed = false; arvFull(false); }
  });

  window.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && arvFullOn && !e.defaultPrevented) {
      e.preventDefault();
      arvFull(false);
      return;
    }
  });

  window.addEventListener("message", function (event) {
    var review = $("ar-review-frame"), data = event.data;
    if (!review || event.source !== review.contentWindow || event.origin !== review.reviewOrigin || !data) return;
    if (data.type === "marshal-board-review-accept-state") {
      if (!Number.isSafeInteger(data.revision) || data.revision < 1 ||
          !Number.isSafeInteger(data.version) || typeof data.digest !== "string" || typeof data.reason !== "string") return;
      arvAccept = data.available ? data : null;
      arvAcceptPending = data.pending === true;
      arvRenderAccept();
      arvTellMirror(data);
      return;
    }
    if (data.type === "marshal-board-review-fullscreen") {
      arvFull(data.on === true);
      return;
    }
    if (data.type !== "marshal-board-review-height" || !Number.isFinite(data.height)) return;
    var viewport = $("ar-review-viewport");
    if (data.height > 0) viewport.style.setProperty("--review-height", Math.max(300, Math.min(1100, data.height + 2)) + "px");
    else viewport.style.removeProperty("--review-height");
  });

  // The rules of the architecture under review, listed on the Accept screen:
  // each is marked confirmed (it restates a memory record you confirmed, and
  // binds), binding (the architecture's own rule; it restates no confirmed
  // record) or suggested (it restates a memory record you have not confirmed,
  // and does not bind until you confirm it).
  var arvRulesBox = null;
  function arvRules(rules) {
    var box = arvRulesBox;
    var list = Array.isArray(rules) ? rules.filter(function (r) { return r && r.text; }) : [];
    if (!box) {
      if (!list.length) return;
      // Built here, under the review's note and above its frame.
      box = arvRulesBox = el("details", "ar-review-rules");
      var note = $("ar-review-note");
      note.parentNode.insertBefore(box, note.nextSibling);
    }
    clear(box);
    box.hidden = !list.length;
    if (!list.length) return;
    var suggested = list.filter(function (r) { return r.status === "suggested"; }).length;
    var confirmed = list.filter(function (r) { return r.status === "confirmed"; }).length;
    var binding = list.length - suggested - confirmed;
    var counts = [];
    if (confirmed) counts.push(confirmed + " confirmed");
    if (binding) counts.push(binding + " binding");
    if (suggested) counts.push(suggested + " suggested (not confirmed)");
    box.appendChild(el("summary", "", "Rules of this architecture: " + counts.join(", ")));
    // A suggested rule needs the owner's eye before Accept: show the list.
    box.open = suggested > 0;
    var ul = el("ul", "plain");
    list.forEach(function (r) {
      var isSuggested = r.status === "suggested";
      var li = el("li");
      // Only a rule that restates a record you confirmed is "Confirmed".
      var isConfirmed = r.status === "confirmed";
      li.appendChild(el("strong", isSuggested ? "tone-warn" : isConfirmed ? "tone-ok" : "", isSuggested ? "Suggested (not confirmed)" : isConfirmed ? "Confirmed" : "Binding"));
      li.appendChild(document.createTextNode(" " + r.text));
      if (isSuggested) li.appendChild(el("small", "muted", " It does not bind until you confirm its memory record in Memory."));
      ul.appendChild(li);
    });
    box.appendChild(ul);
  }

  function arvShow(url, note) {
    var viewport = $("ar-review-viewport");
    var old = $("ar-review-frame");
    arvAccept = null;
    arvAcceptPending = false;
    arvRenderAccept();
    // The rules belong to the review that was shown: a new one lists its own.
    arvRules(null);
    if (!url) arvFull(false);
    if (old) old.remove();
    viewport.style?.removeProperty?.("--review-height");
    show("ar-review-without", false);
    show("ar-review-viewport", !!url);
    show("ar-review-full", !!url);
    show("ar-review-skip", !!url);
    show("ar-review-loading", !!url);
    if (url) {
      // A fresh frame gives each navigation its own load event.
      var frameEl = $("ar-review-template").content.firstElementChild.cloneNode();
      frameEl.reviewOrigin = url.slice(0, url.indexOf("/?"));
      frameEl.setAttribute("data-loading", "");
      frameEl.addEventListener("load", function () {
        if (frameEl.parentNode !== viewport) return;
        frameEl.removeAttribute("data-loading");
        show("ar-review-loading", false);
        arvTheme(frameEl);
        arvFullTell(frameEl);
      }, { once: true });
      frameEl.setAttribute("src", url + "&layout=classic&boardOrigin=" + encodeURIComponent(location.origin));
      viewport.appendChild(frameEl);
    }
    show("ar-review", !!url);
    setText("ar-review-note", note || "");
    $("ar-review-note").className = note === "Review, comment and accept here." ? "muted plain" : "muted";
    // Keep the Accept control and its status in view above the diagram.
    var panel = $("ar-review");
    if (url && panel.scrollIntoView) panel.scrollIntoView({ block: "start" });
  }

  function viewingArchitecture() {
    return architectureOpen;
  }

  function renderReview(f) {
    clearTimeout(arvRetry);
    if (downAt) return;
    var r = f.review;
    if (r) arvHanded = "";
    var key = r ? r.key : arvHanded ? "handed" : "";
    var looking = viewingArchitecture();
    if (arvAsking && arvAsking.key !== key) arvAsking = null;
    if (key === arvKey) {
      // The shown revision can be withdrawn while it is open: say so live.
      if (key && f.architecture && f.architecture.withdrawn) setText("ar-review-note", f.architecture.withdrawn);
      return;
    }
    if (arvKey) {
      arvKey = "";
      arvShow("", "");
      var waits = f.decision && f.decision.kind === "architecture" ||
        f.architecture && f.architecture.revision && !f.architecture.accepted && !f.architecture.ownerAccepted && !f.architecture.withdrawn;
      if (!key) feedback("ok", waits ? "The diagram is closed for now. The proposal still waits for your Accept." : "The architecture review closed.");
    }
    if (!key || !looking || arvAsking) return;
    if (key === "handed") {
      arvKey = key;
      arvShow(arvHanded, "Review, comment and accept here.");
      return;
    }
    var request = { key: key };
    arvAsking = request;
    evGet("/api/architecture/review").then(function (x) {
      // The Board may have announced a different review during the request.
      if (arvAsking !== request || !viewingArchitecture()) return;
      if (!x.ok || !x.d || x.d.key !== key || !validReviewAddress(x.d.url)) return;
      arvKey = key;
      var gone = frame && frame.architecture && frame.architecture.withdrawn;
      arvShow(x.d.url, x.d.readOnly ? "The accepted architecture, read only." : gone ? gone : "Review, comment and accept here.");
      arvRules(x.d.rules);
    }).catch(function () { /* Retry the lookup while the review is announced. */ }).finally(function () {
      if (arvAsking !== request) return;
      arvAsking = null;
      if (arvKey !== key && viewingArchitecture()) {
        arvRetry = setTimeout(function () {
          refresh().then(function () { renderReview(frame); });
        }, 1000);
      }
    });
  }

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
  var PROVIDER_NAMES = { codex: "Codex", claude: "Claude", agy: "Antigravity (agy)", opencode: "OpenCode" };
  function providerSetting(p, kind) {
    var name = PROVIDER_NAMES[p];
    if (kind === "enabled") return { g: "providers", label: "Use " + name, help: "Whether Marshal gives new work to " + name + ". Running workers finish first.", opts: { on: ["On", "Marshal may give work to " + name + "."], off: ["Off", "No new work goes to " + name + "."] } };
    return { g: "providers", label: name + " workers at once", help: "The most simultaneous " + name + " workers. 0 uses the default limit." };
  }
  var ADAPTER_UPDATES = { registry: ["Follow the ACP registry"], tested: ["Stay on the version tested with this Marshal"] };
  var SETTING_META = {
    "review-provider": { g: "review", label: "Review provider", help: "Which provider reviews task hand-ins. Changes apply to the next review.",
      opts: { any: ["Any provider", "Use a strong model on an enabled, signed-in provider with room."], codex: ["Codex"], claude: ["Claude"], opencode: ["OpenCode", "Use a strong model offered by the connected provider."], agy: ["Antigravity (agy)", "Use a strong Gemini or Claude model."] } },
    "work-mode": { g: "mode", label: "Work mode", help: "Who moves a goal from stage to stage. It changes only between goals.",
      opts: { auto: ["Auto", "Marshal follows the pipeline by itself."], manual: ["Manual", "Each stage waits for your command."] } },
    "control": { g: "mode", label: "Control", help: "How Marshal controls the work of a run.", opts: { free: ["Free"], strict: ["Strict"] } },
    "acceptance-mode": { g: "mode", label: "Who accepts finished work", help: "Who signs off a finished task before it counts as done.",
      opts: { marshal: ["Marshal", "Marshal accepts finished tasks."], "marshal-then-user": ["Marshal, then you", "Marshal accepts, then you confirm."], user: ["You", "You accept every task."] } },
    "final-provider": { g: "review", label: "Final verifier", help: "Which provider family makes the last independent check.",
      opts: { any: ["Any provider", "Prefers a family other than the one that wrote the code."], codex: ["Codex", "Always verify with Codex."], claude: ["Claude", "Always verify with Claude."], opencode: ["OpenCode", "Always verify with OpenCode."], agy: ["Antigravity (agy)", "Always verify with Antigravity."] } },
    "cross-review": { g: "review", label: "Cross-review", help: "Another model reviews each hand-in. Architecture verdicts stay required either way.",
      opts: { required: ["Required", "Every hand-in is reviewed."], off: ["Off", "Hand-ins are not cross-reviewed; the omission is recorded."] } },
    "design-review": { g: "review", label: "Design review", help: "An independent critique of the draft plan before it is approved.",
      opts: { "on-demand": ["On request", "Only when you or the plan ask for it."], required: ["Always", "Every draft gets a fresh-session critique."], off: ["Off", "No design critique."] } },
    "architecture-conformance": { g: "architecture", label: "Architecture check at delivery", help: "Compares each hand-in and merge with the accepted architecture.",
      opts: { enforce: ["Enforce", "Findings can block delivery."], warn: ["Warn", "Findings are recorded; delivery goes on."], off: ["Off", "Skip the check when the plan allows it."] } },
    "rework-limit": { g: "limits", label: "Rework attempts per task", help: "How often a task goes back to its worker after review.", zero: "No rework" },
    // The model and its effort are one choice: one row, two fields, saved together or not at all.
    "marshal-choice": { g: "providers", pair: true, label: "The Marshal's own model and effort", help: "Changes apply at the next start of the Marshal chat. The open chat keeps its model and effort. Not the workers' choice. Both are checked together against what that provider offers when you apply them; type default for the usual one. In the terminal: /marshal settings marshal-model and marshal-effort." },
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
  ["codex", "claude", "agy", "opencode"].forEach(function (p) {
    SETTING_META[p + "-enabled"] = providerSetting(p, "enabled");
    SETTING_META[p + "-limit"] = providerSetting(p, "limit");
    // The model and its effort are one choice: one row, two fields, saved together or not at all
    // (terminal: /model <provider> <model> <effort>).
    var pn = PROVIDER_NAMES[p];
    SETTING_META[p + "-worker-choice"] = { g: "providers", pair: true, label: pn + " workers: model and effort", help: "The model and reasoning effort new " + pn + " tasks start with. Both are checked together against what the installed CLI offers when you apply them. Type none for the provider's own, or default for the built-in choice." };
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
      var w = /^(codex|claude|agy|opencode)-worker-(model|effort)$/.exec(row.key);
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
    // With Auto locked there is no other mode to choose between goals either.
    if (row.key === "work-mode" && frame && frame.top && frame.top.autoLocked) return frame.top.autoLocked;
    if (row.key === "work-mode" || row.applies === "between goals") return "Work mode changes between goals. Finish or close the current goal first.";
    var reason = String(serverReason || "").trim();
    if (/choose the work mode first/i.test(reason)) return frame && frame.top && frame.top.autoLocked ? "Choose Manual before changing this setting." : "Choose Auto or Manual before changing this setting.";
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
      autoNoteSent(body.projectId, body.payload.text);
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
      var saved = frame.settingsActions?.console?.preference, next;
      try { next = JSON.parse(body.payload.value).preference; } catch (e) { /* The server refuses a damaged edit. */ }
      if (saved && next && next.advanced !== saved.advanced) return "Turn Advanced " + (next.advanced ? "on" : "off") + " in the Console?";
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
    if ((preview.trigger && preview.trigger === $("console-advanced")) ||
        (preview.anchor && preview.anchor === $("console-auto-dock"))) {
      $("console-feedback").appendChild(preview.panel);
    } else if (preview.anchor && preview.anchor === $("console-auto") && preview.anchor.isConnected) {
      // Auto draws its buttons anew with each frame. Beside one of them the
      // question would jump away under the owner's pointer.
      preview.anchor.after(preview.panel);
    } else if (preview.trigger && preview.trigger.isConnected) preview.trigger.after(preview.panel);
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
                return recoverSetting(e.message);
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
      if (submitted && e.code !== "not_started") return recoverSetting(e.message);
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
  function recoverSetting(error, admitted) {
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
  // refreshLimits asks the providers for an explicit limits read: Codex's
  // app-server, which runs at most every five minutes per Codex home however
  // often this is pressed. The new figures arrive with a later frame.
  function postBoardStatus(body) {
    var headers = auth(); headers["Content-Type"] = "application/json";
    return boardFetch("/api/act", {method: "POST", headers: headers, credentials: "omit", cache: "no-store",
      body: JSON.stringify(body)});
  }

  function reportCardRefusal(choice, reason) {
    return postBoardStatus({action: "report-card-refusal", choice: choice}).then(function (r) {
      return r.json();
    }).then(function (res) {
      feedback("bad", res.commandFailureSequence ? res.text : reason, res.commandFailureSequence);
    }).catch(function () { feedback("bad", reason); });
  }

  function refreshLimits() {
    return postBoardStatus({action: "refresh-limits"}).then(function (r) {
      return r.json().then(function (res) {
        var text = res.text || (r.ok ? "Limits refresh requested." : "The refresh was refused.");
        if (!r.ok) feedback("bad", text, res.commandFailureSequence);
      });
    }).catch(function () { /* The next frame tells what is known. */ });
  }

  // byItself: the owner did nothing that this drawing answers, so it can wait
  // for the end of a press.
  function render(f, byItself) {
    if (!f) return;
    if (byItself && pressing) { frameWaits = true; return; }
    var panel = commandPreview?.panel;
    var focused = panel && panel.contains(document.activeElement) && document.activeElement;
    renderCommandFailure(f);
    if (!settingsRecovered) { settingsRecovered = true; recoverSetting(); }
    renderReview(f);
    renderConsole(f);
    renderInterruptedReceipts();
    updateConsoleAuto(f);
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

  // A confirmation fades after four seconds. Failures stay until typing,
  // dismissal or another failure.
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
    if (text && kind === "ok") {
      fb.fadeTimer = setTimeout(function () {
        fb.fadeTimer = null;
        if (fb.textContent !== text || fb.className !== "feedback ok") return;
        if (!fb.animate || window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
          feedback("", "");
          return;
        }
        var fade = fb.animate({opacity: [1, 0]}, 120);
        fade.onfinish = function () {
          if (fb.textContent === text && fb.className === "feedback ok" && !fb.fadeTimer) feedback("", "");
        };
      }, 4000);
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
      reportCardRefusal("stale-card", cardChanged);
      return refresh().then(function () { return false; });
    }
    var name = body.action === "say" ? "say" : body.action === "decide" ? "choice:" + body.choice + "/" + body.value : body.key;
    var tok = frame.act.tokens[name];
    if (!tok) { reportCardRefusal("missing-button", "Refused: that button is not on the page now."); return Promise.resolve(); }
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
        if (x.code === 401) { feedback("bad", "Refused: this link has expired. " + newLinkMessage); return false; }
        if (x.code === 409) {
          feedback("bad", text || "Refused: the page changed meanwhile. Look at it and choose again.", res.commandFailureSequence);
          return false;
        }
        if (x.code !== 200 || res.status === "refused") {
          feedback("bad", text || "The Board answered " + x.code + ".", res.commandFailureSequence);
          return false;
        }
        if (res.confirm && body.action === "decide" && !sameCardBinding(frame, binding)) { reportCardRefusal("stale-card", cardChanged); return false; }
        var word = res.status === "sent" ? "Sent" : res.status === "queued" ? "Queued" : res.status === "started" ? "Started" : "Done";
        feedback("ok", !text ? word + "." : text.indexOf(word) === 0 ? text : word + ": " + text);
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
      updateConsoleAuto(frame);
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
    if (!token) return lastOK ? newLinkMessage : offlineMessage;
    if (!retrying) return offlineMessage;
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

  function disconnected(why) {
    if (!downAt) downAt = performance.now();
    arvKey = "";
    arvAsking = null;
    clearTimeout(arvRetry);
    arvShow("", "");
    var o = $("offline");
    o.hidden = false;
    if (why.indexOf(newLinkMessage) === -1) why += " " + newLinkMessage;
    offlineMessage = "Disconnected from Marshal. " + why + (lastOK ? " What you see is from " + pad(lastOK.getHours()) + ":" + pad(lastOK.getMinutes()) + ":" + pad(lastOK.getSeconds()) + "." : "");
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
    if (event === "board" && data.length) onFrame(data.join("\n"));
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

  // connect reads /api/events with fetch, since EventSource cannot send the
  // bearer header, and reconnects with backoff when the stream ends.
  function connect() {
    cancelRetry();
    if (retrying && token) paintRetry();
    if (!token) { disconnected("Open the link that Marshal gave you."); return; }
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
      var wait = Math.min(30, Math.pow(2, retry)); retry++; retrying = true;
      retryAt = performance.now() + wait * 1000;
      retryTimer = setTimeout(connect, wait * 1000);
      disconnected(why);
    }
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
      function pump() {
        return reader.read().then(function (res) {
          if (res.done) { again("The Board closed the connection."); return; }
          armWatch();
          buf += dec.decode(res.value, { stream: true }).replace(/\r\n?/g, "\n");
          var i;
          while ((i = buf.indexOf("\n\n")) >= 0) {
            onBlock(buf.slice(0, i));
            buf = buf.slice(i + 2);
          }
          if (!token) {
            ended = true;
            clearTimeout(watchdog);
            return reader.cancel();
          }
          return pump();
        });
      }
      return pump();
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
  function drawDiffLines(pre, text) {
    clear(pre);
    var lines = text.split("\n"), inHunk = false;
    lines.forEach(function (line, i) {
      if (line.indexOf("diff --git ") === 0) inHunk = false;
      var hunkHeader = line.indexOf("@@") === 0;
      if (hunkHeader) inHunk = true;
      var cls = hunkHeader || (!inHunk && /^(diff --git |index |--- |\+\+\+ )/.test(line)) ? "diff-meta" :
        line[0] === "+" ? "diff-added" : line[0] === "-" ? "diff-removed" : "";
      pre.appendChild(el("span", cls, line + (i < lines.length - 1 ? "\n" : "")));
    });
  }
  // drawDiffFiles shows one page of a diff, one file at a time.
  function drawDiffFiles(d, into, status) {
    if (d.note) into.appendChild(el("p", "muted", d.note));
    if (d.text) {
      var box = into.appendChild(el("div", "dr-diff"));
      var files = d.text.split(/\n(?=diff --git )/);
      if (files.length > 1) {
        var pick = box.appendChild(el("select"));
        pick.setAttribute("aria-label", "Changed file");
        files.forEach(function (file, i) {
          var name = /^diff --git .* b\/(.+)/.exec(file);
          var option = pick.appendChild(el("option", "", name ? name[1] : "File " + (i + 1)));
          option.value = String(i);
        });
        pick.value = "0";
        pick.onchange = function () { show(files[pick.value]); };
      }
      var pre = box.appendChild(el("pre", "dr-diff-text"));
      pre.setAttribute("tabindex", "0");
      pre.setAttribute("aria-label", "Reviewed diff");
      var all = box.appendChild(el("button", "ghost", "Show all"));
      all.type = "button";
      show(files[0]);
    }
    if (d.next) evMore("Next files", d.next, into, drawDiffFiles, status);
    function show(text) {
      var preview = text.slice(0, 16000).split("\n", 400).join("\n");
      drawDiffLines(pre, preview);
      pre.scrollTop = 0;
      all.hidden = preview.length === text.length;
      all.onclick = function () {
        drawDiffLines(pre, text);
        all.hidden = true;
        pre.focus();
      };
    }
  }
  function evMore(label, id, into, draw, status) {
    var b = el("button", null, label);
    b.type = "button";
    b.addEventListener("click", function () {
      b.disabled = true;
      evGet("/api/details/page?id=" + encodeURIComponent(id)).then(function (x) {
        if (!x.ok) { status(x.d.text || "That page is out of date; show the details again."); b.disabled = false; return; }
        b.remove();
        status("");
        draw(x.d, into, status);
      }).catch(function () { status("The Board is not answering."); b.disabled = false; });
    });
    into.appendChild(b);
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
    fadeNotices();
    $("console-retry-now").onclick = retryNow;
    setupFeedback();
    var runsButton = $("console-open-runs");
    runsButton?.addEventListener("click", function (event) {
      if (!consoleRuns) return;
      if (runsButton.getAttribute("aria-expanded") === "true") consoleRuns.close();
      else if (!downAt) consoleRuns.open(runsButton, {keyboard: event.detail === 0});
    });
    // The panel gives its room back when the press is over: closing on the way
    // down would move the pressed button from under the pointer.
    document.addEventListener("click", function (event) { if (event.detail) consoleRuns?.outside(event.target); }, true);
    document.addEventListener("keydown", function (event) {
      if (event.key === "Escape" && !event.defaultPrevented && !event.isComposing && consoleRuns?.escape()) {
        event.preventDefault();
      }
    });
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
    $("console-advanced").onclick = toggleConsoleAdvanced;
    rehome();
    applyRoute(false);
    // A reload keeps the view that an address opened.
    try {
      if (!viewAsked && history.state?.asked) viewAsked = {name: history.state.consoleView, fromLink: true};
    } catch (e) { /* the conversation is shown */ }
    window.addEventListener("pagehide", function (event) {
      if (event.persisted) return;
      conversationClosed = true;
      disposeConsoleFirst();
      disposeConsoleAuto();
      disposeConsoleRuns();
      disposeConsoleAttention();
      disposeConsoleArchitecture();
      disposeConsoleConversation();
    });
    // Back and Forward name the view first; another page of the Board is drawn
    // by the change of the address that follows.
    window.addEventListener("popstate", function (event) {
      // A typed address has no state: it names the section itself.
      if (!event.state) rehome();
      consoleViewBack = event.state?.consoleView || readRoute().view || "chat";
      consoleAskedBack = !!event.state?.asked;
      returnConsoleView();
    });
    window.addEventListener("hashchange", function () { rehome(); applyRoute(true); returnConsoleView(); });
    tick();
    setInterval(tick, 1000);
    $("ar-review-full").onclick = function () { arvFull(true); };
    $("ar-review-exit-full").onclick = function () { arvFull(false); };
    $("ar-review-skip").onclick = function () {
      var now = $("console-map").querySelector(".ca-panel");
      now.setAttribute("tabindex", "-1");
      now.focus({ preventScroll: true });
      now.scrollIntoView({ block: "center" });
    };
    spendLink(function () {
      connect();
    });
  });
})();
