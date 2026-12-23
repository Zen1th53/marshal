// Marshal Web Board: the owner's interface to the Board, in sections (Home,
// Work, Architecture, Memory, Team, Activity, Settings) behind hash routes, so Back
// and deep links (#work/<task>) work. When the Board waits for the owner, the
// card with its buttons is at the top of Home and the "From you" pill links
// to it; a click presses that button on the Board (POST /api/act with the
// frame's one-use token). Every value from the frame is written with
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

  var newLinkMessage = "To open the page again, choose “open the Web Board” under Functions in Marshal’s own window.";

  function loseSession() {
    token = null;
    if (route.name === "console" && commandPreview) {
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
        var used = x.d.code === "link-already-used";
        disconnected(x.d.text || "This Board link could not be opened.",
          used ? "link already used" : "");
      })
      .catch(function () { disconnected("Marshal is not answering."); });
  }

  var docsURL = "https://marshal.blackhat.uz/docs/";

  // asksOwner: the Marshal asked the owner something in its chat and waits
  // (the Board's From-you line says so: nowLine.chatAsked).
  function asksOwner(f) {
    return !!(f.nowLine && f.nowLine.chatAsked);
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
  function toneClass(t) { return t ? "tone-" + t : ""; }
  function chip(node, text, tone) {
    node.textContent = text || "";
    node.className = "chip" + (tone ? " " + toneClass(tone) : "");
  }
  function pad(n) { return n < 10 ? "0" + n : "" + n; }
  function parse(iso) { if (!iso) return null; var d = new Date(iso); return isNaN(d) ? null : d; }
  function hm(iso) { var d = parse(iso); return d ? pad(d.getHours()) + ":" + pad(d.getMinutes()) : ""; }
  var months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
  var days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
  // when is a time of day, with the date when it is not today.
  function when(iso) {
    var d = parse(iso);
    if (!d) return "";
    var n = new Date();
    var today = d.getFullYear() === n.getFullYear() && d.getMonth() === n.getMonth() && d.getDate() === n.getDate();
    return (today ? "" : days[d.getDay()] + " " + d.getDate() + " " + months[d.getMonth()] + " ") + pad(d.getHours()) + ":" + pad(d.getMinutes());
  }
  function dur(s) {
    if (s === undefined || s === null || s < 0) return "–";
    s = Math.floor(s);
    if (s < 60) return s + "s";
    var m = Math.floor(s / 60);
    if (m < 60) return m + "m";
    if (m < 48 * 60) return Math.floor(m / 60) + "h " + pad(m % 60) + "m";
    return Math.floor(m / 1440) + "d";
  }
  function ago(iso) {
    var d = parse(iso);
    if (!d) return "";
    var s = (Date.now() - d.getTime()) / 1000;
    return s < 30 ? "just now" : dur(s) + " ago";
  }
  function compact(n) {
    if (!n) return "0";
    if (n >= 1e6) return (n / 1e6).toFixed(1).replace(/\.0$/, "") + "M";
    if (n >= 1e3) return Math.round(n / 1e3) + "k";
    return String(n);
  }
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
  function since() { return frame ? ((downAt || performance.now()) - frameAt) / 1000 : 0; }
  function setBar(b, pct, tone) {
    var known = pct !== undefined && pct !== null && pct >= 0;
    var v = known ? Math.max(0, Math.min(100, pct)) : 0;
    b.firstElementChild.style.width = v + "%";
    b.className = "bar" + (tone ? " " + toneClass(tone) : "");
    if (known) { b.setAttribute("aria-valuenow", String(v)); b.removeAttribute("aria-valuetext"); }
    else { b.removeAttribute("aria-valuenow"); b.setAttribute("aria-valuetext", "unknown"); }
  }
  function newBar(label, pct, tone) {
    var b = el("div", "bar");
    b.setAttribute("role", "progressbar");
    b.setAttribute("aria-label", label);
    b.setAttribute("aria-valuemin", "0"); b.setAttribute("aria-valuemax", "100");
    b.appendChild(el("span"));
    setBar(b, pct, tone);
    return b;
  }
  function leftTone(p) { return p < 0 ? "" : p <= 15 ? "bad" : p <= 35 ? "warn" : "ok"; }
  function link(href, text, cls) { var a = el("a", cls, text); a.href = href; return a; }
  function kv(dl, name, value, cls) {
    if (value === undefined || value === null || value === "") return;
    dl.appendChild(el("dt", "", name));
    var dd = el("dd", cls || "");
    if (value instanceof Node) dd.appendChild(value); else dd.textContent = String(value);
    dl.appendChild(dd);
  }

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
  var sections = ["home", "work", "architecture", "memory", "team", "activity", "settings"];
  var route = { name: "home", task: "" };
  // The Console's sections. The last four are modules of their own: see
  // "the Console's sections" below.
  var consoleSections = ["chat", "architecture", "logs", "tasks", "reviews", "limits", "host", "settings",
    "memory", "team", "activity", "report"];
  var ownSections = consoleSections.slice(8);
  function readRoute() {
    if (!location.hash || location.hash === "#console") return { name: "console", task: "" };
    // Every section of the Console has an address, and a thing in it another:
    // #console/tasks/T02.
    var asked = /^#console\/([a-z]+)(?:\/(.*))?$/.exec(location.hash);
    if (asked && consoleSections.indexOf(asked[1]) >= 0) {
      var detail = "";
      try { detail = decodeURIComponent(asked[2] || ""); } catch (_) { /* The section opens without it. */ }
      return { name: "console", task: "", view: asked[1], detail: detail };
    }
    // A task of an earlier run is run/task. Its own slash is escaped in the
    // address, so split first and decode the rest once.
    var h = location.hash.replace(/^#/, ""), cut = h.indexOf("/"), first, rest;
    try {
      first = decodeURIComponent(cut < 0 ? h : h.slice(0, cut));
      rest = cut < 0 ? "" : decodeURIComponent(h.slice(cut + 1));
    } catch (_) { return { name: "home", task: "" }; }
    var name = first.indexOf("arch-") === 0 ? "architecture" : sections.indexOf(first) >= 0 ? first : "home";
    return { name: name, task: name === "work" ? rest : "" };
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
      if (frame?.conversation?.id !== id || route.name !== "console") return;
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
    arvConsole = parent !== $("s-architecture");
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
    if ($("ar-review").parentNode === consoleArchitecture.reviewHost) moveReview($("s-architecture"), $("ar-open").nextSibling);
    consoleArchitecture.dispose();
    consoleArchitecture = null;
    architectureOffline = false;
    $("console-map").hidden = true;
  }

  // Move the live nodes only at route boundaries. Keep them outside the
  // replaceable chat and map trees, including during receipt recovery.
  var feedbackHomes, feedbackObserver;
  function routeFeedback(active) {
    if (active === !!feedbackHomes) return;
    if (!active) {
      if (feedbackObserver) feedbackObserver.disconnect();
      // Adjacent siblings can themselves be moving back to the Board.
      feedbackHomes.reverse().forEach(function (home) {
        home.parent.insertBefore(home.node, home.next);
      });
      feedbackHomes = feedbackObserver = null;
      return;
    }
    var host = $("console-feedback");
    if (!host || !host.parentNode) return;
    var nodes = ["command-failure", "run-confirm", "feedback", "command-recovery", "command-receipts"].map($);
    feedbackHomes = nodes.map(node => ({node, parent: node.parentNode, next: node.nextSibling}));
    nodes.forEach(node => host.appendChild(node));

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
      feedbackObserver = new MutationObserver(reconcile);
      sources.concat(host).forEach(function (source) {
        feedbackObserver.observe(source, {childList: true, subtree: true});
      });
      reconcile();
    }
  }

  function consoleRecovery() {
    // The adapters only need a link back to Home on older shells.
    return feedbackHomes ? "" : $("command-recovery").querySelector("p")?.textContent || "";
  }

  function applyRoute(focus) {
    route = readRoute();
    var inConsole = route.name === "console";
    viewAsked = null;
    if (route.view) {
      // The conversation is on screen already when no other section is open.
      if (route.view !== "chat" || consoleArchitecture) viewAsked = {name: route.view, focus: focus, fromLink: !focus, detail: route.detail};
      consoleViewBack = undefined;
      // The address is the Console's again, so that the same button works twice.
      // That of one task or one part stays: it can be kept and shared.
      try { history.replaceState({consoleView: route.view, asked: true}, "", route.detail ? location.hash : "#console"); } catch (e) { /* the address stays */ }
    }
    if (!inConsole) {
      // Retire a pending preview before its source disposes the trigger.
      if (feedbackHomes && commandPreview) checkCommandPreview();
      disposeConsoleAuto();
      disposeConsoleRuns();
      disposeConsoleAttention();
      if (consoleFirst) consoleFirst.update(frame, {active: false, downAt});
      disposeConsoleConversation();
      disposeConsoleArchitecture();
      if (typeof consoleStatus !== "undefined" && consoleStatus) consoleStatus.dismiss();
    }
    if (inConsole && arvFullOn) arvFull(false);
    routeFeedback(inConsole);
    $("board-shell").hidden = inConsole;
    $("console-shell").hidden = !inConsole;
    if (!frame) document.title = "Marshal Board";
    if (inConsole && !frame) renderConsole(null);
    if (route.name !== "team") teamLimitsAsked = false;
    sections.forEach(function (s) { $("s-" + s).hidden = s !== route.name; });
    Array.prototype.forEach.call(document.querySelectorAll("a.nav"), function (a) {
      if (a.dataset.route === route.name) a.setAttribute("aria-current", "page"); else a.removeAttribute("aria-current");
    });
    var titles = { console: "Console", home: "Home", work: "Work", architecture: "Architecture", memory: "Memory", team: "Team", activity: "Activity", settings: "Settings" };
    titleRoute = titles[route.name];
    if (frame) render(frame);
    if (focus) {
      if (inConsole) {
        focusConsoleHeading();
      } else if (route.task && !$("drawer").hidden) {
        // The task's details, wherever the layout put them.
        $("dr-title").setAttribute("tabindex", "-1");
        $("dr-title").focus({ preventScroll: true });
        $("drawer").scrollIntoView({ block: "start" });
      } else {
        $("main").focus({ preventScroll: true });
        window.scrollTo(0, 0);
      }
    }
  }
  var titleRoute = "Home";

  // ---- the frame's words ---------------------------------------------------
  // Raw ids (decision-<hex>, long hex ids) mean nothing to the owner: a
  // "Marshal decision requested" line becomes what the Marshal asked for.
  var hexID = /\b(?:decision-)?[0-9a-f]{12,}\b/gi;
  function plainText(text) {
    text = String(text || "");
    var m = /^Marshal decision requested:\s*decision-[0-9a-z]+\s*(\S*)\s*(.*)$/i.exec(text.split("\n")[0]);
    if (m) {
      var kind = (m[1] || "a decision").replace(/[-_]/g, " ");
      var obj = (m[2] || "").replace(/\b[A-Z]+(?:-[A-Z]+)*-[0-9a-f]{8,}\b/g, "").replace(hexID, "").trim();
      return "The Marshal asked for " + kind + (obj ? " (" + obj + ")" : "");
    }
    return webHint(text).replace(/\bdecision-[0-9a-f]{6,}\b/gi, "a decision").replace(hexID, "…");
  }

  function webHint(text) {
    return String(text || "")
      .replace(/No engine is your Marshal yet\. Marshal takes[^;]*; `?\/marshal model <name>`? chooses one yourself\./g, "No engine is your Marshal yet. Choose one in Settings, under The Marshal.")
      .replace(/(?:Choose your planner: )?run `?\/provider use <name>`?\.?/gi, "No engine is your Marshal yet. Choose one in Settings, under The Marshal.")
      .replace(/`?(\/provider use) <name>`?/gi, "$1 and a provider name")
      .replace(/\bMARSHAL cannot check it from here: type \/provider check (\S+?)[,.]? then retry the task\./gi, "MARSHAL could not check it. Retry the task and it is checked again.");
  }

  var taskTone = { merged: "ok", review: "vio", building: "info", waiting: "", cancelled: "muted", dropped: "muted" };
  function rework(t) { if (t.returns != null) return t.returns; var m = /^rework (\d+)/.exec(t.note || ""); return m ? +m[1] : 0; }
  // A worker in words: its provider and number ("claude · worker 1"). The raw
  // lane name stays in the task drawer.
  function laneWords(name, provider) {
    var m = /^(.+)-(\d+)$/.exec(name || "");
    return m ? m[1] + " · worker " + m[2] : name || provider || "";
  }
  function modelEffortWords(model, effort) {
    return [model, effort && effort + " effort"].filter(Boolean).join(" · ");
  }
  function workerLabel(t, l) {
    var lane = l && l.lane;
    var provider = lane ? laneWords(lane.name, lane.provider || t.writer) : t.writer;
    return [provider, modelEffortWords(t.model || (lane && lane.model), t.effort || (lane && lane.effort))].filter(Boolean).join(" · ");
  }
  function laneFor(f, id) {
    for (var i = 0; i < f.lanes.items.length; i++) {
      var x = f.lanes.items[i];
      if (!x.reviewing && (x.task === id || x.task.indexOf(id + " ") === 0)) return { lane: x, i: i };
    }
    return null;
  }
  function reviewLaneFor(f, id) {
    for (var i = 0; i < f.lanes.items.length; i++) {
      var x = f.lanes.items[i];
      if (x.reviewing && new RegExp("\\b" + id + "\\b").test(x.task)) return { lane: x, i: i };
    }
    return null;
  }
  // Sent back is history. A task can also be building again.
  function matchesFilter(t, key) {
    if (key === "all") return true;
    if (key === "sentback") return rework(t) > 0;
    if (key === "other") return !["building", "review", "waiting", "merged", "cancelled", "dropped"].includes(t.state);
    return t.state === key;
  }
  function taskCounts(f) {
    var counts = {};
    filters.forEach(function (x) {
      counts[x[0]] = f.tasks.filter(function (t) { return matchesFilter(t, x[0]); }).length;
    });
    return counts;
  }
  // activeCounts is the one count Home and Work show: the task rows, or the
  // header's lane counts for a frame that carries no rows.
  function activeCounts(f) {
    if (f.tasks && f.tasks.length) return taskCounts(f);
    return { building: f.top.workers || 0, review: f.top.reviewing || 0, sentback: 0 };
  }
  function workCountWords(counts) {
    return counts.building + " building · " + counts.review + " reviewing";
  }
  // workSentence is the terminal's work sentence with its active part
  // rebuilt from the same counts. Keep interrupted, queued and stuck
  // counts and whole-run summaries (all merged, delivered, last run).
  function workSentence(text, counts) {
    text = String(text || "");
    var runs = /^(Current run · )(.+)( · \d+ of \d+ merged in other runs \(\d+\))$/.exec(text);
    if (runs) return runs[1] + workSentence(runs[2], counts) + runs[3];
    var parts = text ? text.split(" · ") : [];
    var lanes = /^\d+ building$/.test(parts[0] || "") && /^\d+ reviewing$/.test(parts[1] || "");
    var rest = lanes ? parts.slice(2) : parts;
    var extras = rest.length > 0 && rest.every(function (x) { return /^\d+ (interrupted|queued|stuck)$/.test(x); });
    if (!lanes && !extras && text !== "none running") return text;
    var out = counts.building || counts.review ? [workCountWords(counts)] : [];
    out = out.concat(extras ? rest : []);
    return out.length ? out.join(" · ") : "none running";
  }
  // stateChips is a task's state in plain words, one chip per state: "sent
  // back 1×" and "building" are two marks, not one.
  function manualWait(w, task) {
    if (!w || !frame) return "";
    var caps = (frame.settingsActions || {}).capabilities || [];
    var m = /^\/marshal (build|review|merge) (.+)$/.exec(w.inspect || "");
    if (!m || m[2] !== task || !caps.some(function (c) { return c.op === "manual/" + m[1] && c.taskId === task; })) return "";
    if (m[1] === "merge" && frame.manualMergeAction) return sentence(frame.manualMergeAction);
    var action = {build: "Build", review: "Review", merge: "Integrate"}[m[1]];
    return "Choose " + action + " " + task;
  }

  function stateChips(t) {
    var out = el("span", "st");
    var n = rework(t);
    function add(word, tone) { out.appendChild(el("span", "chip " + toneClass(tone), word)); }
    switch (t.state) {
      case "building":
        if (n) add("sent back " + n + "×", "warn");
        add("building" + (t.wait ? " · " + t.wait : ""), t.wait ? "warn" : /stuck/.test(t.note || "") ? "bad" : "info");
        break;
      case "merged": add(t.note || "merged", "ok"); break;
      case "review": add(t.note === "merging" ? "accepted, merging" : "in review", "vio"); break;
      case "waiting": if (t.reviewWait) { add(t.reviewWait.description, "warn"); break; }
        if (t.waiting && t.waiting.source === "hand-in review") { add(t.waiting.label, "warn"); break; }
        if (t.note === "does not compile · your call") { add(t.note, "bad"); break; }
        add(t.waiting ? manualWait(t.waiting, t.id) || pageTurn(t.waiting.label) : t.note ? t.note : "waiting", /stuck/.test(t.note || "") ? "bad" : ""); break;
      default: add(t.state || "–", /stuck/.test(t.note || "") ? "bad" : taskTone[t.state]);
    }
    if (t.check) add(t.check, "warn");
    return out;
  }
  // taskElapsed is the running time of a building task; the clock fills it.
  function taskElapsed(f, t) {
    var s = el("span", "muted el");
    var l = t.state === "building" ? laneFor(f, t.id) : null;
    if (l) s.dataset.lane = l.i;
    return s;
  }
  // stateWords is the chips with the running time after them (the drawer).
  function stateWords(f, t) {
    var out = stateChips(t);
    var s = taskElapsed(f, t);
    if (s.dataset.lane !== undefined) { out.appendChild(document.createTextNode(" ")); out.appendChild(s); }
    return out;
  }
  // finished: the Board says DONE, or every task is merged or cancelled
  // and none is active.
  function taskStateCount(f, state) { return f.tasks.filter(function (t) { return t.state === state; }).length; }
  function endedTaskWords(f) {
    var cancelled = taskStateCount(f, "cancelled"), dropped = taskStateCount(f, "dropped");
    return [cancelled ? cancelled + " cancelled" : "", dropped ? dropped + " dropped" : ""].filter(Boolean).join(", ");
  }
  // merged counts the task rows when the frame has them, else the plan's.
  function merged(f) { return f.tasks.length ? f.tasks.filter(function (t) { return t.state === "merged"; }).length : f.plan.done; }
  function completionWord(f) {
    return f.tasks.some(function (t) { return t.state === "merged" && t.note; }) ? "complete" : "merged";
  }
  function finished(f) {
    if (f.top.state === "DONE") return true;
    return f.plan.total > 0 && f.plan.done + taskStateCount(f, "cancelled") + taskStateCount(f, "dropped") >= f.plan.total && f.plan.active === 0;
  }
  // phase is what kind of moment this is, for the empty states.
  function phase(f) {
    if (f.paused) return "paused";
    if (f.lastRun) return "finished";
    if (f.top.finalization) return "run";
    if (f.screen === "ready" || (!f.top.run && f.screen !== "planning" && f.screen !== "decision" && !f.plan.stages.length)) return "norun";
    if (f.screen === "planning" || (f.screen === "decision" && !f.top.run)) return "planning";
    if (finished(f)) return "finished";
    return "run";
  }
  function emptyBox(id, title, text) {
    var box = clear($(id));
    box.appendChild(el("b", "", title));
    box.appendChild(el("span", "", text));
    box.hidden = false;
  }

  // ---- owner actions -----------------------------------------------------
  // Keys that only change the terminal's own screen are not offered here:
  // c copies to the terminal's clipboard, 7 opens a terminal view, e is
  // the terminal's own, q quits the terminal Board, esc steps the card aside.
  var terminalOnly = { "c": 1, "7": 1, "e": 1, "q": 1, "esc": 1 };
  function fromYouCard(d) {
    return d && d.choices && d.choices.length &&
      /^(from-you\.decide|setting-raise\.decide|delivery\.show)$/.test(d.choices[0].id);
  }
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
      memState.view = $("mem-view").value = "candidate";
      location.hash = "#memory";
      return Promise.resolve();
    }
    var body = Object.assign({ action: "decide", choice: c.id, value: c.value || "" }, cardBinding(shown));
    Object.keys(extra || {}).forEach(function (k) { body[k] = extra[k]; });
    return act(body, label || c.label);
  }
  document.addEventListener("keydown", function (event) {
    if (event.defaultPrevented || event.repeat || event.metaKey || event.ctrlKey || event.altKey || event.shiftKey ||
        (event.target && (event.target.isContentEditable || /^(INPUT|TEXTAREA|SELECT|BUTTON|A)$/.test(event.target.tagName)))) return;
    if (location.hash !== "#home") return;
    if (!frame || pending || $("card").hidden || !$("card").getClientRects().length) return;
    var d = frame.decision;
    if (confirmStep && confirmStep.pauseLabel) {
      event.preventDefault();
      if (event.key === "y") return;
      if (event.key === "Enter") { confirmPausedCard(confirmStep); return; }
      confirmStep = null;
      render(frame);
      return;
    }
    if (confirmStep) return;
    if (!d && frame.paused && frame.act && event.key === "y") {
      var action = frame.paused.actions.find(function (k) { return k.key === "y"; });
      if (!action || !frame.act.tokens["choice:pause/continue/"]) return;
      event.preventDefault();
      // The terminal allows 400 ms for typing to settle and 250 ms for confirmation.
      confirmStep = {binding: cardBinding(frame), pauseLabel: cap(action.label),
        prompt: "Wait a moment, then press Enter to " + action.label + ". Esc cancels.", readyAt: performance.now() + 650};
      render(frame);
      return;
    }
    if (!d) return;
    var choice;
    if (d.kind === "ask") {
      choice = d.choices.find(function (c) { return c.key === event.key; });
    } else if (fromYouCard(d)) {
      var index = event.key === "Enter" || event.key === "y" ? 0 : event.key === "n" ? 1 : -1;
      choice = d.choices[index];
    }
    if (!choice) return;
    event.preventDefault();
    decide(choice);
  });
  var editing = null;
  function screenKey(f, key) {
    if (key !== "r" || f.decision || f.paused || !f.act || !f.act.tokens[key]) return null;
    if (!workCapabilities(f, retryTaskID(f)).some(function (c) { return c.op === "task/retry"; })) return null;
    for (var i = 0; i < f.keys.length; i++) if (f.keys[i].key === key) return f.keys[i];
    return null;
  }
  // retryTask is the task the screen's Retry would start again, or "".
  function retryTask(f) {
    var k = screenKey(f, "r");
    return k ? retryTaskID(f) : "";
  }
  function retryTaskID(f) {
    var k = (f.keys || []).find(function (k) { return k.key === "r"; });
    var m = k && /^retry\s+(\S+)/i.exec(k.label);
    return m ? m[1] : "";
  }

  var armedSafetyStop = null, confirmStep = null, pending = false;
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

  function pauseText(text) {
    return String(text || "").replace(/\bpress y and confirm with Enter\b/gi, function (hint) {
      var action = "use the paused card’s main button";
      return hint.charAt(0) === "P" ? cap(action) : action;
    });
  }

  function renderCard(f) {
    var card = $("card"), d = f.decision, p = f.paused;
    var cardID = f.act ? f.act.card : "";
    if (confirmStep && !sameCardBinding(f, confirmStep.binding)) {
      confirmStep = null;
      reportCardRefusal("stale-card", cardChanged);
    }
    if (!changed("card", [cardID, !!f.act, d, p, pending, confirmStep, armedSafetyStop, !!editing, f.inbox.inspecting])) return;
    if (!d && !p) { card.hidden = true; confirmStep = null; return; }
    card.hidden = false;
    var answerPending = d && d.answerPending;
    card.querySelector(".lbl").textContent = answerPending ? "Marshal chat" : f.inbox.inspecting ? "Inbox decision" : "From you";
    card.className = "card" + (p && !d ? " paused" : "");
    clear($("card-nodes")); clear($("card-lines")); clear($("card-tasks"));
    var more = false;
    var kinds = { ask: "the Marshal’s question", architecture: "the architecture", inbox: "a permission request", plan: "the plan" };
    setText("card-who", answerPending || fromYouCard(d) ? "" : d && d.kind === "ask" ? "Needs you · Choose an answer below." : d ? "What is decided: " + (kinds[d.kind] || (d.kind ? d.kind.replace(/[-_]/g, " ") : "this card")) + " · decided by: you, never the Marshal" :
      "What is decided: how the run goes on · decided by: you");
    if (d) {
      setText("card-title", d.title);
      $("card-self").hidden = !d.selfApproval;
      setText("card-self", d.selfApproval);
      setText("card-summary", d.summary);
      setText("card-will", fromYouCard(d) ? d.changedNote : d.corner || "");
      setText("card-changed", d.changedNote);
      d.nodes.forEach(function (n) {
        var li = el("li", n.changed ? "changed" : "", n.name);
        if (n.sub) li.appendChild(el("small", "", n.sub));
        if (n.changed) li.appendChild(el("small", "tone-info", "changed by this goal"));
        $("card-nodes").appendChild(li);
      });
      d.lines.forEach(function (l) {
        $("card-lines").appendChild(el("dt", "", l.label || l.key || ""));
        var dd = el("dd", toneClass(l.tone), l.text);
        if (l.note) dd.appendChild(el("span", "muted", " · " + l.note));
        $("card-lines").appendChild(dd);
      });
      renderPlanPreview(d);
      setText("card-extra", "");
      more = !!(!fromYouCard(d) && (d.changedNote || d.nodes.length || d.lines.length));
    } else {
      setText("card-title", p.title);
      $("card-self").hidden = true;
      var cause = p.kind === "lane_admission" ? p.cause : pauseText(p.cause);
      setText("card-summary", [modelChoiceNotice(cause), p.resets].filter(Boolean).join(" · "));
      var recovery = pauseText(p.will).split("\n")[0];
      setText("card-will", /^[a-z]/.test(recovery) ? recovery.charAt(0).toUpperCase() + recovery.slice(1) : recovery);
      setText("card-changed", "");
      p.tasks.forEach(function (t) {
        var li = el("li");
        li.appendChild(el("b", "", t.title));
        li.appendChild(el("span", "muted", " · " + [t.progress, t.kept].filter(Boolean).join(" · ")));
        $("card-tasks").appendChild(li);
      });
      setText("card-extra", [pauseText(p.will).split("\n").slice(1).join(" "), p.room, p.run].filter(Boolean).join(" · "));
      more = !!(p.tasks.length || p.room || p.run);
    }
    $("d-card").hidden = !more;
    renderButtons(f);
  }

  // renderButtons draws the primary and the secondary buttons, or the
  // confirmation the Board waits for after a first press.
  function renderButtons(f) {
    var prim = $("primary"), sec = clear($("secondary")), typed = $("confirm-text");
    var fresh = prim.cloneNode(false);
    prim.parentNode.replaceChild(fresh, prim);
    prim = fresh;
    prim.className = "primary";
    prim.disabled = pending || !f.act;
    var step = confirmStep;
    show("card-confirm-prompt", !!step);
    setText("card-confirm-prompt", step && step.prompt);
    if (step) {
      prim.hidden = false;
      prim.textContent = "Confirm";
      typed.hidden = !step.text;
      prim.addEventListener("click", function () {
        if (confirmStep !== step) return;
        if (step.pauseLabel) return confirmPausedCard(step);
        if (step.choice === "pause/drop-task") {
          if (!sameCardBinding(frame, step.binding)) { reportCardRefusal("stale-card", cardChanged); return; }
          return act({ action: "decide", choice: step.choice, value: "", cardRevision: step.binding.card, confirmed: true }, "Drop task");
        }
        var text = step.text ? typed.value.trim() : "";
        if (step.text && !step.textOptional && !text) { feedback("bad", "Type what is asked for first."); typed.focus(); return; }
        return act(Object.assign({action: "decide", choice: step.choice, value: step.value, confirmed: true, text: text}, step.binding), "Confirm");
      });
      sec.appendChild(button("linkbtn", "Cancel", function () {
        if (confirmStep !== step) return;
        confirmStep = null;
        if (frame.act && frame.act.tokens["choice:card/dismiss/"]) {
          return act(Object.assign({action: "decide", choice: "card/dismiss", value: ""}, step.binding), "Cancel");
        }
        render(frame);
      }));
      return;
    }
    typed.hidden = true;
    typed.value = "";
    var bs = cardButtons(f);
    var d = f.decision, p = f.paused, cardID = f.act ? f.act.card : "";
    if (d && !fromYouCard(d) && !d.summary && !d.lines.length && !d.nodes.length && !d.corner) {
      // The frame does not carry what this decision rests on: it is not
      // offered here.
      prim.hidden = true;
      sec.appendChild(el("span", "tone-warn", "Decide this in the terminal Board: this page does not have the facts it rests on."));
      return;
    }
    if (!bs.length) { prim.hidden = true; return; }
    if (editing && d && d.kind === "requirements") { renderEdit(d, prim, sec); return; }
    prim.hidden = false;
    bs.forEach(function (b, i) {
      var safetyStop = p && p.kind === "safety" && b.key === "x";
      var reworkStop = p && p.kind === "rework" && b.key === "x";
      var confirmStop = (safetyStop || reworkStop) && armedSafetyStop === cardID;
      var label = safetyStop ? (confirmStop ? "Confirm stop at safety limit" : "Stop at safety limit") : reworkStop && confirmStop ? "Confirm stop" : b.label;
      var go = function () {
        if (b.section) { location.hash = "#" + b.section; return; }
        if (b.choice && b.choice.id === "architecture.open" && ((f.review && !f.review.readOnly) || arvHanded)) {
          location.hash = "#architecture";
          return;
        }
        if (b.choice && b.choice.id === "next.details") { location.hash = "#work"; return; }
        if (b.local) { location.hash = "#home"; openComposer(d && d.kind === "architecture" ? "run/architecture.comment" : d && d.kind === "plan" ? "run/plan.comment" : "run/chat.send"); feedback("wait", "Write what to change in \"Tell the Marshal\" and press Send."); return; }
        if (b.choice && b.choice.id === "requirements.edit") { editing = { line: "", text: "" }; sigs.card = ""; render(frame); return; }
        if (b.choice) { armedSafetyStop = null; decide(b.choice, null, null, f); return; }
        if (p && p.kind === "rework" && b.key === "t") { openComposer(); return; }
        if ((safetyStop || reworkStop) && !confirmStop) {
          armedSafetyStop = cardID;
          render(frame);
          setTimeout(function () {
            if (armedSafetyStop === cardID) { armedSafetyStop = null; render(frame); }
          }, 6000);
          return;
        }
        armedSafetyStop = null;
        var op = safetyStop || reworkStop ? "pause/stop" : /^[1-4]$/.test(b.key) ? "pause/check-" + b.key : {y: "pause/continue", "⏎": "pause/continue", w: "pause/wait", d: "pause/details", n: "pause/accept-na", k: "pause/drop-task", b: "pause/keep"}[b.key];
        if (!f.paused || !op) { feedback("bad", "Refresh the page and choose a named action."); return; }
        if (op === "pause/drop-task") {
          confirmStep = { choice: op, value: "", binding: cardBinding(f), prompt: label + "?" };
          render(frame);
          return;
        }
        if (op === "pause/continue") return runPausedCard(f, label);
        act({ action: "decide", choice: op, value: "", cardRevision: f.act.card, confirmed: !!confirmStop }, label);
      };
      if (i === 0) {
        prim.textContent = label;
        prim.addEventListener("click", go);
      } else {
        sec.appendChild(button("linkbtn", label, go));
      }
    });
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
        feedback("wait", f.paused.kind === "plan_check_fix" ? "Describe the check correction in “Tell the Marshal” and press Send." : "Write what to change in “Tell the Marshal” and press Send.");
      }
      return ok;
    });
  }

  function confirmPausedCard(step) {
    confirmStep = null;
    if (!sameCardBinding(frame, step.binding)) {
      reportCardRefusal("stale-card", cardChanged);
    } else if (performance.now() >= step.readyAt) {
      return runPausedCard(frame, step.pauseLabel);
    } else {
      reportCardRefusal("confirmation-too-soon", "Press y, then Enter a moment later.");
    }
    render(frame);
  }

  // renderEdit is the requirements card's line edit: the line and its new
  // text, sent as one typed choice bound to the card's revision.
  function renderEdit(d, prim, sec) {
    var c = null;
    d.choices.forEach(function (x) { if (x.id === "requirements.edit") c = x; });
    var pick = el("select"), text = el("input");
    pick.setAttribute("aria-label", "Line to edit");
    text.setAttribute("aria-label", "New text");
    text.maxLength = 200;
    var editableLines = d.lines.filter(function (l) { return !!l.key; });
    editableLines.forEach(function (l) {
      var option = el("option", "", l.key + " · " + (l.label || ""));
      option.value = l.key;
      pick.appendChild(option);
    });
    pick.onchange = function () {
      var line = editableLines[pick.selectedIndex];
      text.value = line && line.text !== "—" ? line.text : "";
    };
    pick.onchange();
    sec.appendChild(pick); sec.appendChild(text);
    prim.hidden = false;
    prim.textContent = "Send the edit";
    prim.addEventListener("click", function () {
      if (!c) return;
      if (!text.value.trim()) { feedback("bad", "Write the line's new text first."); text.focus(); return; }
      decide(c, { line: pick.value, text: text.value.trim() }, "Edit line " + pick.value);
    });
    sec.appendChild(button("linkbtn", "Cancel", function () { editing = null; sigs.card = ""; render(frame); }));
  }
  // renderPlan draws the drafted plan the card approves: each task with its
  // exact checks. The plan approval is a From-you card, so the plan it binds
  // is always listed above its Approve button.
  function renderPlanPreview(d) {
    if (!d.plan || !fromYouCard(d)) return;
    var box = $("card-lines");
    box.appendChild(el("dt", "", "plan"));
    box.appendChild(el("dd", "muted", d.plan.id + " · version " + d.plan.version + " · " + d.plan.tasks.length + " tasks"));
    d.plan.tasks.forEach(function (t) {
      box.appendChild(el("dt", "", t.id));
      var dd = el("dd", "", t.title);
      if (t.dependsOn.length) dd.appendChild(el("div", "muted", "after " + t.dependsOn.join(", ")));
      if (t.files.length) dd.appendChild(el("div", "muted", "files " + t.files.join(", ")));
      t.criteria.forEach(function (x) { dd.appendChild(el("div", "", "done when " + x)); });
      t.checks.forEach(function (x) { dd.appendChild(el("code", "", x)); });
      box.appendChild(dd);
    });
  }

  // ---- header and nav ------------------------------------------------------
  // The Board and Console share one saved choice for this browser.
  var consoleTheme;
  function themeButtons() {
    var out = [];
    ["system", "light", "dark"].forEach(function (c) {
      var b = $("theme-set-" + c); if (b) out.push({ choice: c, button: b });
    });
    return out;
  }
  function setupTheme() {
    var setting = { value: "system" }, system = window.matchMedia("(prefers-color-scheme: light)");
    var saved;
    try { saved = localStorage.getItem("marshal-board-theme"); } catch (e) { /* Follow the system. */ }
    setting.value = saved === "dark" || saved === "light" ? saved : "system";
    var preview, transition;
    function apply() {
      var value = preview || setting.value;
      document.documentElement.dataset.theme = value === "system" ? (system.matches ? "light" : "dark") : value;
      themeButtons().forEach(function (x) { x.button.setAttribute("aria-pressed", String(setting.value === x.choice)); });
      arvTheme($("ar-review-frame"));
    }
    system.addEventListener("change", apply);
    var toggle = $("limits-toggle");
    toggle.addEventListener("click", function () {
      var open = toggle.getAttribute("aria-expanded") !== "true";
      toggle.setAttribute("aria-expanded", String(open));
      document.querySelector("header.top").classList.toggle("limits-open", open);
    });
    function choose() {
      apply();
      try { localStorage.setItem("marshal-board-theme", setting.value); } catch (e) { /* Keep the choice for this page. */ }
    }
    themeButtons().forEach(function (x) {
      x.button.addEventListener("click", function () { setting.value = x.choice; choose(); });
    });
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
      themeButtons().forEach(function (entry) {
        var b = el("button", "", entry.button.textContent);
        b.type = "button";
        b.setAttribute("aria-pressed", String(entry.choice === setting.value));
        if (entry.choice === setting.value) current = b;
        b.onfocus = function () { tryTheme(entry.choice); };
        // A theme transition can fire pointerenter under a stationary mouse.
        // Only actual movement should replace the keyboard preview.
        b.onpointermove = function (event) {
          if (event.pointerType === "mouse") b.focus({preventScroll: true});
        };
        b.onclick = function () { finish(entry.choice); };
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

  function runLabel(run) {
    var created = /^RUN-(\d{13})\d{6}$/.exec(run || "");
    return created ? "Run from " + new Date(Number(created[1])).toLocaleString([], {
      month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23"
    }) : run || "";
  }

  function pageTurn(text) {
    return (text || "").replace(/the next step is yours: \/marshal plan, \/marshal architecture or \/marshal tasks/g, "Choose the next step above")
      .replace(/ \(y, or tell the Marshal\)/g, "");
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
        preview: function (cap, value, trigger, notify) {
          var body = newSettingRequest(cap, value);
          return previewSetting(body, trigger, null, notify);
        },
        // One press saves. The answer resolves with the receipt.
        save: function (cap, value) {
          var body = newSettingRequest(cap, value);
          return {id: body.requestId, done: sendCommandNow(body, {})};
        },
        cancel: function () {
          if (commandPreview && commandPreview.notify) closeCommandPreview();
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
      if (route.name === "console") updateConsoleStatus(frame);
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
    var menu = $("console-menu"), more = $("console-more");
    if (!menu || menu.hidden) return;
    menu.hidden = true;
    more.setAttribute("aria-expanded", "false");
    if (focus) more.focus();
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
        tip.style.top = (box.top > size.height + 10 ? box.top - size.height - 6 : box.bottom + 6) + "px";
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
    var menu = $("console-menu"), more = $("console-more"), theme;
    if (!menu || !more) return;
    var look = $("console-look");
    if (look && consoleTheme) {
      look.hidden = false;
      look.onclick = function () { consoleTheme.set(document.documentElement.dataset.theme === "light" ? "dark" : "light"); };
    }
    more.addEventListener("click", function () {
      if (!menu.hidden) { closeConsoleMenu(); return; }
      if (consoleTheme && !theme && menu.appendChild) {
        theme = el("button", "", "Theme");
        theme.type = "button";
        theme.setAttribute("aria-haspopup", "dialog");
        theme.onclick = consoleTheme;
        menu.appendChild(theme);
      }
      menu.hidden = false;
      more.setAttribute("aria-expanded", "true");
    });
    document.addEventListener("pointerdown", function (event) {
      // The status line editor opens from here and returns here.
      if (menu.hidden || menu.contains(event.target) || more.contains(event.target) ||
          event.target.closest?.("dialog")) return;
      closeConsoleMenu();
    });
    window.addEventListener("hashchange", function () { closeConsoleMenu(); });
    document.addEventListener("keydown", function (event) {
      if (event.key !== "Escape" || event.defaultPrevented || event.isComposing || menu.hidden ||
          document.querySelector("dialog[open]")) return;
      event.preventDefault();
      closeConsoleMenu(true);
    });
  }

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
    if (!host || !button || !token || conversationClosed || route.name !== "console") return;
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
          if (token && !conversationClosed && route.name === "console") {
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
      if ($("console-menu").hidden) $("console-more").click();
      edit.focus();
      edit.click();
    }]);
    var runs = $("console-open-runs");
    if (runs && !runs.hidden && !runs.disabled) items.push([runs.textContent, "Open panel", () => runs.click()]);
    var diff = Array.from($("console-attention")?.querySelectorAll("button") || []).find(button =>
      button.textContent === "Open diff" && !button.disabled && button.getClientRects().length);
    if (diff) items.push(["Open diff", "Review changes", function () {
      if (!downAt && diff.isConnected && !diff.disabled && diff.getClientRects().length) diff.click();
    }]);
    var find = $("console-thread").querySelector(".ct-query");
    if (find && !find.closest("[hidden]")) items.push(["Find in conversation", "In the messages on this page", () => find.focus()]);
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
          failure: () => $("command-failure").textContent,
          recovery: consoleRecovery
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
    if (conversationClosed || route.name !== "console" || !token) return;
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
            if (!conversationClosed && route.name === "console" && token && $("offline").hidden) {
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
        composerCapabilities, newWorkRequest, commandCapability, commandQuestion, refresh,
        settingPost, settingReceipt, settingSubmitted, rememberSetting, savedSetting,
        forgetSetting, saveInterruptedReceipt, receiptMessage, draft: consoleDraft, say: sayFromConsole, provider: providerFunctions
      });
    }
    if (f.conversation) loadConsoleProvider();
    conversation.update(withDelivery(f));
  }

  function updateConsoleArchitecture(f, display) {
    if (conversationClosed || route.name !== "console" || !token) return;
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
            if (!conversationClosed && token && route.name === "console") {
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
  // A view the owner opens is a step in the browser's history, so that Back
  // returns to the view before it. The address stays the Console's.
  function rememberConsoleView(current) {
    if (current === consoleViewNow()) return;
    try { history.pushState(viewHere ? {consoleView: current, asked: true} : {consoleView: current}, "", "#console"); } catch (e) { /* Back then leaves the Console. */ }
  }
  var consoleViewBack, consoleAskedBack;
  function returnConsoleView() {
    // The address changes after this when Back comes from another page.
    if (readRoute().name !== route.name) return;
    var current = consoleViewBack;
    consoleViewBack = undefined;
    if (current === undefined || route.name !== "console" || !frame ||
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
          if (submitted && submitted !== body.requestId) throw new Error("An earlier action is still unresolved. Open All settings to finish it.");
          rememberSetting(body); sessionStorage.setItem(settingSubmitted, body.requestId);
        },
        forget: function (body) {
          var saved = null;
          try { saved = JSON.parse(sessionStorage.getItem(settingStorage)); } catch (e) { saved = null; }
          if (saved && saved.requestId === body.requestId) forgetSetting();
        },
        interrupted: saveInterruptedReceipt, saved: savedSetting, mergeChoiceRows: mergeChoiceRows, settingMeta: settingMeta, lockText: settingLockText, docsURL: docsURL,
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
      refreshLimits: function () { return refreshLimits(false); },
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
    if (consoleSections.indexOf(id) < 0 || route.name !== "console") return;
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
    if (!m) return hash && readRoute().name === "home" ? "chat" : "";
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

  function updateConsoleNav(f) {
    var root = $("console-nav");
    if (!root || route.name !== "console") return;
    if (!navModule) {
      if (!navLoading) navLoading = import("/console-nav.js").then(function (module) {
        navModule = module;
        if (route.name === "console") updateConsoleNav(frame);
        else if (sectionOf(location.hash)) { rehome(); applyRoute(false); }
      }).catch(function () { navLoading = null; });
      return;
    }
    if (!consoleNav) {
      var phone = window.matchMedia("(max-width:719px)"), slim = window.matchMedia("(max-width:1179px)");
      // The other way to the sections, to compare: ?sections=icons keeps them in sight
      var icons = new URLSearchParams(location.search).get("sections") === "icons";
      consoleNav = navModule.mountConsoleNav(root, {open: goSection, sheet: () => !icons || phone.matches, narrow: () => true});
    }
    var current = viewAsked?.step ? viewAsked.name : consoleViewNow();
    consoleNav.update(f, {current: current, offline: !!downAt});
    var now = consoleViewNow();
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

  function previewTask(body, button) {
    if (!consoleTasks || !$("console-tasks").contains(button)) return;
    return previewSetting(body, button, null, previewNotRefreshed);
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
    if (!key || !token || downAt || route.name !== "console" || architectureOpen || logsOpen || taskView || healthView || settingsOpen ||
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
          if (route.name === "console" && token && !conversationClosed) {
            renderConsole(frame);
            updateConsoleAttention(frame);
          }
        }, function () {
          if (route.name === "console" && token && !downAt && !conversationClosed) {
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
          if (route.name !== "console" || !frame || conversationClosed) return;
          renderConsole(frame);
          updateConsoleAttention(frame);
        },
        leaveFocus: function () {
          if (route.name === "console" && !architectureOpen && !logsOpen && !taskView && !healthView && !settingsOpen && !conversationClosed) {
            show("console-lead", true);
            focusConsoleHeading();
          }
        }
      });
    }
    var active = route.name === "console" && !architectureOpen && !logsOpen && !taskView && !healthView && !settingsOpen && !f?.thread?.turns?.length;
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
    if (!slot || !token || conversationClosed || route.name !== "console") return;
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
          if (token && !conversationClosed && route.name === "console" && frame?.console?.mode === "auto") {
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
          var runs = consoleRuns;
          return previewSetting(body, trigger, clearDraft && function () {
            clearDraft();
            runs?.sent();
          });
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
    if (!slot || !token || conversationClosed || route.name !== "console") return;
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
          if (route.name === "console" && frame && !conversationClosed) {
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
        failure: () => $("command-failure").textContent,
        recovery: consoleRecovery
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
  function consoleStart(on, f) {
    var shell = $("console-shell"), box = $("console-composer"), starts = $("console-starts");
    if (!starts || !shell.toggleAttribute) return;
    var choice = on && f.top.chooseWorkMode && settingCapability(f, "work-mode");
    var steps = choice ? [] : planningOffered(f);
    if (on && changed("console-starts", choice ? [choice.revision, choice.values, f.top.autoLocked] : ["begin"].concat(steps.map(stepBinding)))) {
      clear(starts).setAttribute("aria-label", choice ? "Work mode" : "Ways to begin");
      if (choice) consoleModes(starts, choice, f.top.autoLocked);
      else {
        consoleBeginnings(starts, box);
        steps.forEach(function (step) { starts.append(stepButton(step)); });
      }
    }
    if (on === shell.hasAttribute("data-start")) return;
    var from = box.getBoundingClientRect().top;
    shell.toggleAttribute("data-start", on);
    show("console-starts", on);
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
    var now = planningOffered(frame).find(function (s) { return JSON.stringify(stepBinding(s)) === binding; });
    if (!now) return feedback("bad", "This step is not offered any more.");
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
    var note = el("span", "", choices[0].op === "team/provider.check" ?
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
    consoleStart(starting, f);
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

  function renderTop(f) {
    if (route.name === "console") renderConsole(f);
    var t = f.top;
    setText("t-version", t.version);
    setText("provider-home-notice", t.providerHomeNotice);
    show("provider-home-notice", !!t.providerHomeNotice);
    var mode = t.chooseWorkMode ? "choose mode" : t.workMode ? cap(t.workMode) : "";
    setText("t-project", (t.project || "–") + (mode ? " · " + mode : ""));
    setText("t-run", t.run ? "· " + runLabel(t.run) : "");
    chip($("t-state"), t.state || "–", t.stateTone);
    if (route.name !== "console") document.title = titleRoute + " · " + (t.state ? t.state + " · " : "") + (t.project || "Marshal") + " · Marshal Board";
    var n = f.nowLine, pill = $("you-pill");
    var asked = asksOwner(f);
    var needs = !n.fromYouOK;
    var you = pageTurn(n.fromYou === n.verificationNext ? "" : n.fromYou) || "nothing";
    setText("you", you);
    pill.className = "pill" + (needs ? " act" : "");
    var rt = retryTask(f);
    pill.setAttribute("href", n.fromYouArchitecture ? "#architecture" : needs || f.decision || f.paused ? "#home" : rt ? "#work/" + rt : "#home");
    pill.title = you;
    pill.setAttribute("aria-label", "From you: " + you + (needs || asked ? " (needs you)" : ""));
    // A dot (with words for a screen reader) where the owner must act.
    var dots = { home: !!(f.decision || f.paused || n.chatPrompt) || asked, work: !!rt,
      architecture: !!(n.architecturePending || n.fromYouArchitecture),
      team: f.ready.checks.some(function (c) { return c.mark !== "ok" && c.tag === "action"; }) };
    ["home", "work", "architecture", "team", "activity"].forEach(function (s) {
      $("n-" + s).querySelector(".dot").hidden = !dots[s];
    });
    setText("n-work-count", f.plan.total ? f.plan.done + "/" + f.plan.total : "");
    if (f.plan.total) $("n-work").setAttribute("aria-label", "Work, " + f.plan.done + " of " + f.plan.total + " " + completionWord(f) + (dots.work ? " (needs you)" : ""));
    else $("n-work").removeAttribute("aria-label");
  }

  // ownerWaitingWords says what the run waits for when it waits for the owner:
  // the same facts the header's "From you" pill reads.
  function ownerWaitingWords(f) {
    var n = f.nowLine || {};
    if (f.decision && f.decision.kind === "provider-homes" && !f.inbox.inspecting) return "";
    if (asksOwner(f)) return "The Marshal asked you a question on Home.";
    if (n.fromYouOK === false && n.fromYou) return "The run waits for you: " + sentence(pageTurn(n.fromYou)).replace(/[.]+$/, "") + ".";
    return "";
  }
  function planningBlocked(f, id) {
    if (!f.chat || f.chat.stage !== "provider error") return false;
    emptyBox(id, "Planning blocked", webHint(f.chat.error) + " MARSHAL checks a provider by itself when a plan first uses it; sign in to the planner if needed, then send the goal again.");
    return true;
  }

  // ---- Home ------------------------------------------------------------------
  function heroSentence(f, n) {
    if (n.chatPrompt) return n.chatPrompt;
    if (n.chatStartup) return n.chatStartup;
    if (f.decision && f.decision.kind === "provider-homes") return f.decision.title;
    // Marshal itself asks these, and nothing waits for the answer.
    if (f.decision && ["old-workers", "crash", "imported-memories"].includes(f.decision.kind)) return sentence(f.decision.title);
    if (f.decision) return "The Marshal is waiting on you: " + sentence(f.decision.title);
    if (n.stallWaiting) return sentence(n.stallWaiting);
    if (f.paused) return "The run waits for your choice." + (n.work ? " Work: " + sentence(n.work) : "");
    if (n.notDelivered) return "Closed · not delivered. " + n.notDelivered + " Tell the Marshal a new goal below.";
    if (f.lastRun) return n.work + ". Tell the Marshal a new goal below.";
    var ph = phase(f);
    if (ph === "finished") return "Finished: " + plural(merged(f), "task") + " " + completionWord(f) + (endedTaskWords(f) ? ", " + endedTaskWords(f) + "." : ".");
    var parts = [];
    if (n.marshal) parts.push("The Marshal: " + pageTurn(n.marshal));
    if (n.work) parts.push("Work: " + n.work);
    return parts.length ? parts.map(sentence).join(" ") : "Connected to the Board.";
  }
  function lockIcon() {
    var ns = "http://www.w3.org/2000/svg", svg = document.createElementNS(ns, "svg"), path = document.createElementNS(ns, "path");
    svg.setAttribute("class", "lock-icon");
    svg.setAttribute("viewBox", "0 0 16 16"); svg.setAttribute("aria-hidden", "true"); svg.setAttribute("focusable", "false");
    path.setAttribute("d", "M3.5 7.5h9v6h-9zM5.5 7.5V5a2.5 2.5 0 0 1 5 0v2.5");
    svg.appendChild(path);
    return svg;
  }
  // While Auto is locked its choice stays in sight, and a click only says why.
  function lockedAutoChoice(modes, sentence) {
    var button = el("button", "ghost mode-locked"), name = el("b"), said = el("p", "mode-locked-said");
    button.type = "button";
    button.setAttribute("aria-disabled", "true");
    name.appendChild(lockIcon());
    name.appendChild(document.createTextNode("Auto"));
    name.appendChild(el("span", "mode-soon", "Soon"));
    button.appendChild(name);
    button.appendChild(el("span", "muted", "The Marshal guides the run."));
    said.setAttribute("role", "status");
    button.onclick = function () { said.textContent = sentence; };
    modes.appendChild(button);
    modes.appendChild(said);
  }

  function renderCommandWaits(id, f) {
    var lines = f.commandWaits || [];
    if (!changed(id, lines)) return;
    var list = clear($(id));
    lines.forEach(function (line) { list.appendChild(el("li", "", line)); });
    show(id, lines.length > 0);
  }
  function renderHome(f) {
    var counts = activeCounts(f);
    var workCounts = workCountWords(counts);
    // The terminal sentence counts live lanes. Both Web pages count the
    // task rows, so its active part is rebuilt from them.
    var now = Object.assign({}, f.nowLine, { work: workSentence(f.nowLine.work, counts) });
    renderCommandWaits("home-command-waits", f);
    renderReviewWaits(f);
    setText("now", heroSentence(f, now));
    setText("earlier-runs", f.nowLine.earlierRuns);
    show("earlier-runs", !!f.nowLine.earlierRuns);
    var choice = f.top.chooseWorkMode && settingCapability(f, "work-mode");
    if (changed("choose-work-mode", choice && [choice.revision, choice.values, f.top.autoLocked])) {
      var modes = clear($("work-mode-options"));
      show("choose-work-mode", !!choice);
      if (choice) {
        choice.values.forEach(function (mode) {
          var button = el("button", "ghost");
          button.type = "button";
          button.appendChild(el("b", "", cap(mode)));
          button.appendChild(el("span", "muted", mode === "auto" ? "The Marshal guides the run." : "You start each step."));
          button.onclick = function () { previewSetting(newSettingRequest(choice, mode), button); };
          modes.appendChild(button);
        });
        if (f.top.autoLocked) lockedAutoChoice(modes, f.top.autoLocked);
      }
    }
    var ph = phase(f), p = f.plan, nums = clear($("nums"));
    renderFacts(f, ph, now, workCounts);
    var bits = [];
    var lead = clear($("prog-lead"));
    if (p.total) { lead.appendChild(el("b", "", String(p.done))); lead.appendChild(document.createTextNode(" of " + p.total + " " + completionWord(f))); }
    // The terminal header's counts: hand-ins built and waiting, and those whose check failed.
    if (f.top.built) bits.push([String(f.top.built), f.top.failed ? " built" : " built · waiting for you"]);
    if (f.top.failed) bits.push([String(f.top.failed), (f.top.failed > 1 ? " failed their check" : " failed its check") + " · your call"]);
    if (p.waiting) bits.push([String(p.waiting), " waiting"]);
    if (ph === "run" || ph === "paused" || counts.building || counts.review) {
      bits.push([String(counts.building), " building"], [String(counts.review), " reviewing"]);
    }
    if (p.mergedPerHr) bits.push([String(p.mergedPerHr), " merged per hour"]);
    // Sent back counts tasks, as the Work filter does, not return events.
    if (counts.sentback) bits.push([String(counts.sentback), " sent back"]);
    if (p.etaSec > 0) bits.push(["≈ " + dur(p.etaSec), " to go"]);
    bits.forEach(function (b, i) {
      if (i) nums.appendChild(document.createTextNode(" · "));
      nums.appendChild(el("b", "", b[0]));
      nums.appendChild(document.createTextNode(b[1]));
    });
    show("home-bar-row", p.total > 0);
    if (p.total) setBar($("home-bar"), Math.round(100 * p.done / p.total), "ok");
    // The run controls live in this panel, so it also shows for them.
    show("home-progress", p.total > 0 || !$("run-controls").hidden);

    $("home-empty").hidden = true;
    var n = f.nowLine || {};
    var blocked = !n.chatPrompt && !f.decision && planningBlocked(f, "home-empty");
    if (n.chatPrompt) emptyBox("home-empty", "Terminal chat needs you", n.chatPrompt);
    else if (!blocked && !f.decision && !f.paused && !n.fromYouOK && n.fromYou && (ph === "planning" || f.top.state === "YOUR TURN" && !f.top.run)) {
      emptyBox("home-empty", "Your turn", pageTurn(n.fromYou));
    }
    else if (!blocked && ph === "norun" && !f.decision) firstRun(f);
    else if (!blocked && ph === "planning" && !f.decision) emptyBox("home-empty", "The Marshal is planning", "Tasks appear in Work once the plan is ready. Its steps are in Activity.");
    else if (!blocked && ph === "finished") {
      var ended = endedTaskWords(f);
      if (f.nowLine.notDelivered) {
        emptyBox("home-empty", "Closed · not delivered", f.nowLine.notDelivered + (f.nowLine.deliveryBranch ? " " + f.nowLine.deliveryBranch + " was not changed." : "") +
          " What next? Tell the Marshal below.");
      } else if (f.nowLine.manualDelivered) {
        var next = f.nowLine.verificationNext;
        if (next) emptyBox("home-empty", "Delivery", next);
        else emptyBox("home-empty", "Delivered", f.nowLine.work + ".");
      } else emptyBox("home-empty", "Finished" + (f.top.run ? ": " + runLabel(f.top.run) : ""),
        plural(f.tasks.length ? f.tasks.filter(function (t) { return t.state === "merged"; }).length : p.done, "task") + " " + completionWord(f) + (ended ? ", " + ended : ", none failed") +
        ". What next? Tell the Marshal below; the run's own branch and its final review are in the terminal Board.");
    }
    // The first-run controls stay beside whatever the box above says (planning
    // blocked, a terminal prompt, planning, finished) until each is answered.
    // The terminal shows them under the same condition (firstRunOpen).
    if (f.top.chooseWorkMode || (f.ready.telemetryAsk && !f.top.run)) firstRunSetup(f);
    renderSummary(f, ph);
    renderSays(f);
    show("evidence", ph !== "norun" || (f.system && f.system.mcpFailed) || (f.marshalSays && f.marshalSays.text));
    renderLatest(f, ph);
  }
  function reviewTaskCapability(f, t, op) {
    return ((f.settingsActions || {}).capabilities || []).find(function (c) {
      return c.op === op && c.runId === t.reviewWait.runId && c.taskId === t.id;
    });
  }
  function reviewMergeCapability(f, t) { return reviewTaskCapability(f, t, "manual/merge"); }
  function reviewAgainCapability(f, t) { return t.reviewWait.again && reviewTaskCapability(f, t, "manual/review"); }
  function renderReviewWaitActions(f, t, box, preview) {
    var wait = t.reviewWait;
    if (wait.historical) return;
    var setting = settingCapability(f, "review-provider");
    if (wait.again) {
      var again = reviewAgainCapability(f, t);
      if (again) {
        var review = el("button", "ghost", "Review again");
        review.type = "button";
        review.onclick = function () { (preview || previewSetting)(newWorkRequest(again, {}), review); };
        box.appendChild(review);
      } else {
        box.appendChild(el("span", "muted", "Review it again: /marshal review " + t.id));
      }
    } else if (!wait.providers || !wait.providers.length) {
      box.appendChild(el("span", "muted", "No other enabled review provider has room."));
    } else if (setting) {
      wait.providers.forEach(function (provider) {
        var button = el("button", "ghost", "Switch to " + provider);
        button.type = "button";
        button.onclick = function () { (preview || previewSetting)(newSettingRequest(setting, provider), button); };
        box.appendChild(button);
      });
    }
    if (wait.merge) {
      var merge = reviewMergeCapability(f, t);
      if (merge) {
        var button = el("button", "ghost", "Merge without a review");
        button.type = "button";
        button.onclick = function () { (preview || previewSetting)(newWorkRequest(merge, {}), button); };
        box.appendChild(button);
      } else {
        box.appendChild(el("span", "muted", "Merge without a review: /marshal merge " + t.id));
      }
    }
  }
  function modelChoiceNotice(reason) {
    return reason.indexOf("No strong model for ") >= 0 ? "Model choice · " + reason : reason;
  }
  function renderReviewWaits(f) {
    var tasks = f.tasks.filter(function (t) { return t.reviewWait || t.reviewQueued; });
    var setting = settingCapability(f, "review-provider");
    var signature = tasks.map(function (t) {
      var merge = t.reviewWait && reviewMergeCapability(f, t);
      var again = t.reviewWait && reviewAgainCapability(f, t);
      return [t.id, t.reviewQueued, t.reviewWait, merge && merge.revision, again && again.revision];
    });
    if (!changed("home-review-waits", [signature, setting && setting.revision])) return;
    var box = clear($("home-review-waits"));
    box.hidden = !tasks.length;
    tasks.forEach(function (t) {
      if (t.reviewQueued) box.appendChild(el("p", "", t.id + " · queued for a review slot"));
      if (!t.reviewWait) return;
      box.appendChild(el("p", "", t.id + " " + modelChoiceNotice(t.reviewWait.description)));
      if (t.reviewWait.historical) return;
      var actions = el("div", "acts");
      renderReviewWaitActions(f, t, actions);
      box.appendChild(actions);
    });
  }
  // renderFacts is the headline as two labelled facts: what the Marshal does
  // and what the work does. #now keeps the same words as one sentence for a
  // screen reader.
  function renderFacts(f, ph, n, workCounts) {
    show("home-facts", !!(n.marshal || n.work || n.stallWaiting));
    // A newer release is one quiet line; installing stays typed in the terminal.
    var upd = (f.system || {}).updateAvailable || "";
    setText("home-update", upd ? "MARSHAL " + upd + " is available · /update install in the terminal" : "");
    show("home-update", !!upd);
    if (!changed("facts", [n.marshal, n.work, n.stallWaiting, workCounts, ph])) return;
    function split(text) {
      text = String(text || "");
      var i = text.indexOf(" · ");
      return i < 0 ? [text, ""] : [text.slice(0, i), text.slice(i + 3)];
    }
    var m = split(pageTurn(n.marshal)), w = split(n.work);
    setText("fact-marshal", m[0]); setText("fact-marshal-sub", m[1]);
    setText("fact-work", n.stallWaiting || w[0]);
    setText("fact-work-sub", n.stallWaiting ? "" : w[1] || (ph === "run" ? workCounts : ""));
  }
  // placeSays puts the conversation first on Home while the Marshal waits
  // for an answer (the needs-you card), and below the progress otherwise, so
  // the page order and the reading order stay the same.
  var saysAsking = null;
  function placeSays(asks) {
    var box = $("conversation"), anchor = $(asks ? "inbox" : "sum-cards");
    box.className = "panel" + (asks ? " ask" : "");
    if (saysAsking === asks || !box.parentNode || !anchor) { saysAsking = asks; return; }
    saysAsking = asks;
    var had = document.activeElement;
    box.parentNode.insertBefore(box, anchor);
    if (had && box.contains && box.contains(had)) had.focus();
  }
  function appendSaysInline(box, text) {
    var spans = /`([^`\n]+)`|\*\*([^*\n]+)\*\*/g, match, start = 0;
    while ((match = spans.exec(text))) {
      box.appendChild(document.createTextNode(text.slice(start, match.index)));
      if (match[1] !== undefined) {
        box.appendChild(el("code", "", match[1]));
      } else {
        var strong = el("strong");
        appendSaysInline(strong, match[2]);
        box.appendChild(strong);
      }
      start = spans.lastIndex;
    }
    box.appendChild(document.createTextNode(text.slice(start)));
  }
  function renderSaysBody(box, text) {
    clear(box);
    if (!text) return;
    var list, listTag, paragraph = [];
    function flushParagraph() {
      if (!paragraph.length) return;
      var p = el("p");
      appendSaysInline(p, paragraph.join("\n"));
      box.appendChild(p);
      paragraph = [];
    }
    text.split(/\r?\n/).forEach(function (line) {
      var item = /^ {0,3}(?:([-+*])|(\d{1,9})\.)[ \t]+(.+)$/.exec(line);
      if (!item) {
        list = null;
        if (line.trim()) paragraph.push(line);
        else flushParagraph();
        return;
      }
      flushParagraph();
      var tag = item[1] ? "ul" : "ol";
      if (!list || listTag !== tag) {
        list = el(tag);
        if (tag === "ol") list.start = Number(item[2]);
        listTag = tag;
        box.appendChild(list);
      }
      var li = el("li");
      appendSaysInline(li, item[3]);
      list.appendChild(li);
    });
    flushParagraph();
  }
  // The last chat turn appears above the box that answers it.
  function renderSays(f) {
    var m = f.marshalSays || {}, asks = asksOwner(f);
    var has = !!m.text;
    show("marshal-says", has || asks);
    placeSays(asks);
    if (!changed("says", [m, asks, String((f.top || {}).workMode || "")])) return;
    // While the Marshal waits, its last paragraph that asks something is the
    // card's headline and the rest is the context under it.
    var text = has ? m.text : "", title = "The Marshal says", titleCls = "lbl";
    if (asks && has) {
      var paras = text.split(/\n\s*\n/), q = -1;
      paras.forEach(function (p, i) { if (/\?\s*$/.test(p.trim())) q = i; });
      if (q >= 0) { title = paras[q].trim(); titleCls = "q"; paras.splice(q, 1); text = paras.join("\n\n").trim(); }
    }
    var say = $("say-text");
    var manualSay = String((f.top || {}).workMode || "").toLowerCase() === "manual";
    say.placeholder = asks ? "Reply to the Marshal…" : manualSay ? (f.manualMergeAction ? say.dataset.manualHint : say.dataset.governedHint) : "Write a message…";
    var heading = clear($("says-title"));
    appendSaysInline(heading, title);
    heading.className = titleCls;
    show("says-label", asks);
    renderSaysBody($("says-text"), text);
    var meta = [];
    if (m.at) meta.push("said " + when(m.at));
    if (asks) meta.push("Reply in “Tell the Marshal” below.");
    else if (m.answered) meta.push("answered");
    setText("says-meta", meta.join(" · "));
    $("says-meta").className = asks ? "tone-warn" : "muted";
    show("says-more", !!m.truncated);
  }
  // firstRun is the empty Home before any run: where the goal goes. The
  // first-run controls (providers, usage counts) are added by firstRunSetup.
  function firstRun(f) {
    var box = clear($("home-empty"));
    box.hidden = false;
    box.appendChild(el("b", "", "No run yet"));
    var manualGoal = ((f.settingsActions || {}).capabilities || []).some(function (c) { return c.op === "manual/goal"; });
    box.appendChild(el("p", "", manualGoal ? "Describe the goal above and choose Save goal." : "Describe the goal in “Tell the Marshal” on Home."));
  }
  // firstRunSetup adds the first-run screen to #home-empty without clearing
  // what is there: each provider's sign-in state with how to sign in or
  // install (the words the terminal prints, from the same field), and the
  // usage counts question while it is open. Auto or Manual is the
  // #choose-work-mode panel above. Nothing is sent before the answer. The
  // planner is chosen by Marshal; /marshal model changes it later.
  function firstRunSetup(f) {
    var box = $("home-empty");
    if (box.hidden) { clear(box); box.hidden = false; }
    var rows = f.workers || [];
    if (rows.length) {
      box.appendChild(el("p", "empty-sub", "Your providers"));
      var ul = el("ul", "plain");
      rows.forEach(function (w) {
        var li = el("li");
        li.appendChild(el("b", "", w.provider + ": "));
        li.appendChild(document.createTextNode(webHint(w.firstRun || (w.installed ? (w.signedIn ? "signed in" : "checked when a plan first uses it") : "not installed"))));
        ul.appendChild(li);
      });
      box.appendChild(ul);
    }
    if (!f.ready.telemetryAsk) return;
    box.appendChild(el("p", "empty-sub", "Usage counts"));
    box.appendChild(el("p", "", "Anonymous usage counts are on. Nothing is sent until you answer."));
    var ask = teamCapabilities(f).filter(function (c) { return c.op === "team/telemetry.choose"; })[0];
    if (!ask) return;
    var acts = el("div", "acts");
    acts.appendChild(teamButton(ask, "Keep usage counts on", "keep"));
    acts.appendChild(teamButton(ask, "Turn them off", "off"));
    box.appendChild(acts);
  }
  function renderSummary(f, ph) {
    var ul = $("sum-cards");
    var on = (ph === "run" || ph === "paused") && f.tasks.length > 0;
    var building = f.tasks.filter(function (t) { return matchesFilter(t, "building"); });
    // Returned once and since built, merged or dropped needs no rework.
    var back = f.tasks.filter(function (t) {
      return rework(t) > 0 && (t.state === "building" || t.state === "waiting" && !/^(built|accepted)$/.test(t.note || ""));
    });
    var warn = f.workers.filter(function (w) { return w.reason || w.tagTone === "bad" || w.tagTone === "warn"; });
    if (!changed("summary", [on, building.map(function (t) { return t.id; }), back.map(function (t) { return t.id; }),
      warn.map(function (w) { return [w.provider, w.reason, w.tag]; }), f.lanes.items.length])) return;
    clear(ul);
    ul.hidden = !on;
    if (!on) return;
    function card(href, label, big, sub, cls) {
      var li = el("li"), a = link(href, "", cls);
      a.appendChild(el("span", "lbl", label));
      a.appendChild(el("span", "big", big));
      a.appendChild(el("span", "sub", sub));
      li.appendChild(a);
      ul.appendChild(li);
    }
    var ids = function (ts) { return ts.slice(0, 3).map(function (t) { return t.id; }).join(", ") + (ts.length > 3 ? " and " + (ts.length - 3) + " more" : ""); };
    card("#work", "Building now", String(building.length), building.length ? ids(building) + " · " + plural(f.lanes.items.length, "worker") + " busy" : "nothing is being built");
    card(back.length ? "#work/" + back[0].id : "#work", "Sent back", String(back.length), back.length ? ids(back) + " need rework" : "no task was sent back", back.length ? "warn" : "");
    card("#team", "Team warning", warn.length ? String(warn.length) : "none",
      warn.length ? warn[0].provider + ": " + webHint(warn[0].reason || warn[0].tag) : "every provider is fine", warn.length ? "warn" : "");
  }
  function meaningful(e) { return e.tone !== "muted"; }
  // Activity kinds in plain words, each with a small icon; an unknown kind
  // keeps its own word.
  var eventKinds = {
    merge: ["Merged", "M5 12l4 4 10-10"],
    refused: ["Refused merge", "M12 3l10 18H2zM12 9v5M12 17v1"],
    review_note: ["Review note", "M5 4h14v16H5zM8 9h8M8 13h8"],
    review_returned: ["Returned review", "M9 5l-5 5 5 5M4 10h11a5 5 0 0 1 0 10h-2"],
    lane_admission: ["Lane admission", "M12 3l10 18H2zM12 9v5M12 17v1"],
    review: ["Review", "M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12zM12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6z"],
    "chat-order": ["Chat order", "M4 6h16v10H9l-5 4zM8 10h8M8 13h4"],
    plan: ["Plan", "M4 6h16M4 12h16M4 18h10"],
    arch: ["Architecture", "M3 3h7v6H3zM14 3h7v6h-7zM8.5 15h7v6h-7zM6.5 9v3h11V9M12 12v3"],
    memory: ["Memory", "M5 6c0-1.7 3.1-3 7-3s7 1.3 7 3-3.1 3-7 3-7-1.3-7-3zM5 6v12c0 1.7 3.1 3 7 3s7-1.3 7-3V6"],
    error: ["Problem", "M12 3l10 18H2zM12 10v5M12 18v.01"],
    signal: ["Warning", "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM12 8v5M12 16v.01"],
    note: ["Note", "M5 4h14v16H5zM8 9h8M8 13h8"],
    request: ["Request", "M4 5h16v11H9l-5 4z"],
    you: ["You", "M12 5a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM5 20c0-4 3-6 7-6s7 2 7 6"]
  };
  function kindWords(kind) { return (eventKinds[kind] || [cap(kind || "note")])[0]; }
  function kindChip(kind, tone) {
    var info = eventKinds[kind], out = el("span", "kind " + toneClass(tone));
    var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 24 24"); svg.setAttribute("aria-hidden", "true"); svg.setAttribute("focusable", "false");
    if (info) { var p = document.createElementNS("http://www.w3.org/2000/svg", "path"); p.setAttribute("d", info[1]); svg.appendChild(p); }
    out.appendChild(svg);
    out.appendChild(el("span", "kn", kindWords(kind)));
    return out;
  }
  function eventRow(e) {
    var li = el("li");
    li.appendChild(el("time", "", hm(e.at)));
    li.appendChild(kindChip(e.kind, e.tone));
    var raw = e.text || "";
    var exact = e.kind === "refused" || e.kind === "review_returned" || e.kind === "review_note" || e.kind === "chat-order" ||
      (e.kind === "error" && raw.startsWith("Why the Marshal didn't start: "));
    var text = exact ? raw : plainText(raw);
    if (e.kind === "lane_admission" && e.detail) {
      var detail = el("details", "text");
      detail.appendChild(el("summary", "", text));
      detail.appendChild(el("div", "admission-detail", e.detail));
      li.appendChild(detail);
    } else if (e.kind === "chat-order" && text.indexOf("\n") !== -1) {
      var report = el("div", "text");
      text.split("\n").forEach(function (line) { report.appendChild(el("div", "", line)); });
      li.appendChild(report);
    } else {
      li.appendChild(el("span", "text", text));
    }
    li.appendChild(el("span", "count", e.count > 1 ? "×" + e.count + (e.last ? " · last " + hm(e.last) : "") : ""));
    return li;
  }
  // dayName groups Activity by calendar day: Today, Yesterday, then the date.
  function dayName(iso) {
    var d = parse(iso);
    if (!d) return "Earlier";
    var n = new Date(), start = function (x) { return new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime(); };
    var diff = Math.round((start(n) - start(d)) / 86400000);
    return diff === 0 ? "Today" : diff === 1 ? "Yesterday" : days[d.getDay()] + " " + d.getDate() + " " + months[d.getMonth()];
  }
  function renderLatest(f, ph) {
    var list = f.activity.filter(meaningful).slice(0, 3);
    show("home-latest", ph !== "norun" || list.length > 0);
    if (!changed("latest", list)) return;
    var ol = clear($("latest"));
    list.forEach(function (e) { ol.appendChild(eventRow(e)); });
    show("latest-empty", list.length === 0);
  }

  // ---- Work ------------------------------------------------------------------
  var filter = "all";
  var filters = [["all", "All"], ["building", "Building"], ["review", "In review"], ["sentback", "Sent back"], ["waiting", "Waiting"], ["merged", "Merged"], ["cancelled", "Cancelled"], ["dropped", "Dropped"], ["other", "Other"]];
  function focusHomeAction() {
    setTimeout(function () {
      var p = $("primary");
      if (!$("card").hidden && !p.hidden) p.focus();
    }, 0);
  }
  function renderWork(f) {
    renderCommandWaits("work-command-waits", f);
    var p = f.plan, ph = phase(f);
    var summary = f.lastRun ? f.nowLine.work + " · read-only" : p.total ? p.done + " of " + p.total + " " + completionWord(f) + (p.title ? " · " + p.title : "") : p.title;
    if (String((f.top || {}).workMode || "").toLowerCase() === "manual") {
      var names = {claude: "Claude Code", codex: "Codex", opencode: "OpenCode", agy: "Antigravity"};
      var workers = new Set(f.tasks.filter(function (t) {
        return t.writer && t.state !== "dropped" && t.state !== "cancelled";
      }).map(function (t) { return names[t.writer] || t.writer; }));
      if (workers.size) summary = [summary, "Task workers · " + Array.from(workers).join(", ")].filter(Boolean).join(" · ");
    }
    setText("work-sum", summary);
    if (changed("stages", p.stages)) {
      var ol = clear($("stages"));
      p.stages.forEach(function (s) {
        var st = s.state || "todo";
        var name = s.name === "merge" ? "deliver" : s.name;
        var li = el("li", st, (st === "done" ? "✓ " : st === "skipped" ? "– " : st === "current" ? "▸ " : "○ ") + name + (s.note ? " " + s.note : ""));
        li.setAttribute("aria-label", name + ": " + (st === "current" ? "now" : st) + (s.note ? ", " + s.note : ""));
        if (st === "current") li.setAttribute("aria-current", "step");
        ol.appendChild(li);
      });
    }
    // Merged tasks are on the run's integration branch, not in the project's
    // own branch, until the run delivers itself.
    var undelivered = ph !== "finished" && !f.lastRun && !f.nowLine.manualDelivered && f.tasks.some(function (t) { return t.state === "merged"; });
    setText("work-merged-note", undelivered ? mergedNote(f) : "");
    if (undelivered && (f.top.finalization === "delivery_ready" || f.paused && f.paused.kind === "final_check")) {
      var decision = link("#home", "Review delivery decision");
      decision.addEventListener("click", focusHomeAction);
      $("work-merged-note").appendChild(document.createTextNode(" "));
      $("work-merged-note").appendChild(decision);
    }
    show("work-merged-note", undelivered);
    var none = f.tasks.length === 0;
    $("work-empty").hidden = true;
    if (none && !planningBlocked(f, "work-empty")) {
      var waiting = ownerWaitingWords(f);
      if (ph === "planning" && waiting) emptyBox("work-empty", "Waiting for you", waiting + " The plan's tasks appear here after that.");
      else if (ph === "planning") emptyBox("work-empty", "Planning", "The Marshal is writing the plan; its tasks appear here when it is ready.");
      else if (ph === "norun") emptyBox("work-empty", "No run yet", "Tell the Marshal what to build on Home; the plan and its tasks show up here.");
      else if (ph === "paused") emptyBox("work-empty", "Paused", "The run waits for your choice on Home. Its task list is not sent with this card.");
      else emptyBox("work-empty", "No tasks yet", "The run has no tasks on the Board yet.");
    }
    show("work-body", !none);
    renderFilters(f);
    renderTasks(f);
    renderDrawer(f);
    renderPlan(f);
    renderLanes(f);
  }
  // What happens to merged work in the run's mode.
  function mergedNote(f) {
    var target = f.nowLine.deliveryBranch || "your branch";
    var manual = String(f.top.workMode || "").toLowerCase() === "manual";
    var next = manual ? "It is delivered to " + target + " when the run's last task is merged." :
      "Delivery to " + target + " waits for the run's final check.";
    if (f.paused && f.paused.kind === "final_check") next = "The final check needs your attention.";
    if (f.top.finalization === "delivery_ready") {
      var refused = f.decision && String(f.decision.changedNote || "").startsWith("Deliver anyway");
      var skipped = f.decision && String(f.decision.changedNote || "").includes("Some integrated tests were not run.");
      var notRun = f.decision && /Check not run: .+/.exec(String(f.decision.changedNote || ""));
      next = (refused ? "The final check refused this result. " : notRun ? notRun[0] + " " : skipped ? "Some integrated tests were not run. " : "The final check passed. ") + "Confirm delivery to " + target + " on Home.";
    }
    if (f.top.finalization === "delivering") next = "Delivery to " + target + " is in progress.";
    return "Merged work sits on this run's integration branch. " + next;
  }
  function renderFilters(f) {
    var counts = taskCounts(f);
    if (filter === "other" && !counts.other) filter = "all";
    if (!changed("filters", [counts, filter])) return;
    var box = clear($("filters"));
    filters.forEach(function (x) {
      if (x[0] === "other" && !counts.other) return;
      var b = el("button", "", x[1]);
      b.type = "button";
      b.setAttribute("aria-pressed", String(filter === x[0]));
      b.appendChild(el("span", "n", String(counts[x[0]])));
      b.addEventListener("click", function () { filter = x[0]; render(frame); });
      box.appendChild(b);
    });
  }
  function renderTasks(f) {
    var rows = f.tasks.filter(function (t) { return matchesFilter(t, filter); });
    var lanes = f.lanes.items.map(function (x) { return [x.name, x.provider, x.model, x.effort, x.task, x.step, x.reviewing]; });
    if (!changed("tasks", [rows, lanes, route.task])) return;
    var tb = clear($("task-rows"));
    rows.forEach(function (t) {
      var tr = el("tr", route.task === t.id ? "sel" : "");
      var td = el("td", "t-main");
      var a = link("#work/" + encodeURIComponent(t.id), t.title || t.id, "t-title");
      if (route.task === t.id) a.setAttribute("aria-current", "true");
      a.setAttribute("aria-label", t.title + " (" + t.id + "), open details");
      td.appendChild(a);
      var l = laneFor(f, t.id), who = workerLabel(t, l);
      td.appendChild(el("span", "t-id", t.id));
      if (who) td.appendChild(el("span", "t-who", "by " + who));
      tr.appendChild(td);
      tr.appendChild(el("td", "muted", who ? "by " + who : "Not assigned yet"));
      var st = el("td", "t-state");
      st.appendChild(stateWords(f, t));
      tr.appendChild(st);
      tb.appendChild(tr);
    });
    show("task-none", rows.length === 0);
    tickLanes();
  }
  function renderDrawer(f) {
    var id = route.name === "work" ? route.task : "";
    var t = null;
    f.tasks.forEach(function (x) { if (x.id === id) t = x; });
    var pt = null;
    if (!t && id && f.paused) f.paused.tasks.forEach(function (x) { if (x.title.indexOf(id + " ") === 0 || x.title === id) pt = x; });
    var dr = $("drawer");
    var caps = id ? workCapabilities(f, id) : [];
    var runCap = caps.find(function (c) { return c.runId; });
    renderDrawerEvidence(id, f.top.run, t || pt, runCap && runCap.runId);
    if (!id) { dr.hidden = true; sigs.drawer = ""; return; }
    var l = t ? laneFor(f, t.id) : null, rl = t ? reviewLaneFor(f, t.id) : null;
    var reviewSetting = t && t.reviewWait && settingCapability(f, "review-provider");
    var reviewMerge = t && t.reviewWait && reviewMergeCapability(f, t);
    var reviewAgain = t && t.reviewWait && reviewAgainCapability(f, t);
    if (!changed("drawer", [id, t, pt, l && [l.lane.name, l.lane.model, l.lane.effort, l.lane.step, l.lane.process, l.lane.note, l.lane.signal.state], rl && rl.lane.name, pending, f.act && f.act.card, !!f.paused, caps, reviewSetting && reviewSetting.revision, reviewMerge && reviewMerge.revision, reviewAgain && reviewAgain.revision])) return;
    dr.hidden = false;
    var facts = clear($("dr-facts")), acts = clear($("dr-acts"));
    setText("dr-note", "");
    setText("dr-id", id);
    show("dr-worker", false);
    if (!t && !pt) {
      setText("dr-title", id);
      setText("dr-id", "");
      clear($("dr-state")).textContent = "This task is not on the Board now.";
      renderWorkControls(f, id, acts);
      return;
    }
    if (pt) {
      setText("dr-title", pt.title);
      setText("dr-id", "");
      chip(clear($("dr-state")).appendChild(el("span")), "paused", "bad");
      kv(facts, "Progress", pt.progress);
      kv(facts, "Kept", pt.kept);
      setText("dr-note", "The choice for this task is on Home, in the paused card.");
      acts.appendChild(link("#home", "Go to the paused card"));
      renderWorkControls(f, id, acts);
      return;
    }
    setText("dr-title", t.title);
    var stBox = clear($("dr-state"));
    stBox.appendChild(stateWords(f, t));
    kv(facts, "Worker", workerLabel(t, l) ? "by " + workerLabel(t, l) : "not assigned yet");
    if (l) kv(facts, "Lane", [l.lane.name, modelEffortWords(l.lane.model, l.lane.effort)].filter(Boolean).join(" · "), "mono");
    kv(facts, "Reviewer", [t.reviewer, rl && "reviewing now on " + rl.lane.name].filter(Boolean).join(" · "));
    if (l) {
      kv(facts, "Step", l.lane.step);
      if (l.lane.process) kv(facts, "Worker process", l.lane.process + (l.lane.turn ? " · turn " + l.lane.turn.replace("_", " ") : ""));
      var run = el("span", "el"); run.dataset.lane = l.i; kv(facts, "Running for", run);
      var sig = el("span", "sig"); sig.dataset.lane = l.i; kv(facts, "Last signal", sig);
    }
    (t.manualAttempts || []).forEach(function (a) {
      var start = new Date(a.started).toLocaleString();
      var detail = a.phase + (a.outcome ? " · " + a.outcome : "");
      if (a.stage !== "review" || (a.deadline && !a.deadline.startsWith("0001-"))) {
        detail += " · started " + start + " · deadline " + new Date(a.deadline).toLocaleString();
      }
      kv(facts, "Manual " + a.stage, detail);
    });
    var n = rework(t);
    kv(facts, "Attempt", n ? "attempt " + (n + 1) + ": the reviewer sent it back " + plural(n, "time") : t.starts > 1 ? "a worker was started " + plural(t.starts, "time") :
      t.state === "building" || t.state === "review" ? "first attempt" : "");
    kv(facts, "Files", t.files);
    // What the worker side says now, as its own block under the review.
    var wnote = clear($("dr-worker-body")), said = [];
    if (l && l.lane.note) said.push(["Liveness", l.lane.note]);
    if (t.note && !n) said.push(["Note", t.note]);
    said.forEach(function (x) {
      var p = el("p"); p.appendChild(el("b", "", x[0] + ": ")); p.appendChild(document.createTextNode(x[1])); wnote.appendChild(p);
    });
    show("dr-worker", said.length > 0);
    if (t.reviewWait) {
      kv(facts, "Review request", t.reviewWait.description);
      renderReviewWaitActions(f, t, acts);
    }
    else if (t.waiting) kv(facts, "Waits", (manualWait(t.waiting, t.id) || waitText(t.waiting)) + " (" + (t.waiting.code === "unknown" ? "cause unknown, from " : "from ") + t.waiting.source + ")");
    renderWorkControls(f, t.id, acts);
    tickLanes();
  }
  function renderPlan(f) {
    var p = f.plan;
    show("w-plan", !!(p.title || p.accepted || p.total));
    setText("pl-title", p.title);
    setText("pl-accepted", p.accepted ? cap(p.accepted) : "");
    var stats = [];
    if (p.mergedPerHr) stats.push(p.mergedPerHr + " merged per hour");
    var sentback = activeCounts(f).sentback;
    if (sentback) stats.push(sentback + " sent back");
    if (p.tokensKnown || p.tokens) stats.push(compact(p.tokens) + " tokens used");
    if (p.etaSec > 0) stats.push("≈ " + dur(p.etaSec) + " to go");
    setText("pl-stats", stats.join(" · "));
    if (changed("spark", p.throughput)) spark(p.throughput);
  }
  function spark(values) {
    var svg = $("pl-spark"), ns = "http://www.w3.org/2000/svg";
    clear(svg);
    var empty = !values || values.length < 2 || !values.some(function (v) { return v > 0; });
    show("pl-spark-empty", empty);
    show("pl-spark-fig", !empty);
    if (empty) return;
    var max = Math.max.apply(null, values.concat([1])), w = 120, h = 28, step = w / (values.length - 1);
    var pts = values.map(function (v, i) { return (i * step).toFixed(1) + "," + (h - 2 - (v / max) * (h - 4)).toFixed(1); });
    var area = document.createElementNS(ns, "polygon");
    area.setAttribute("class", "area");
    area.setAttribute("points", "0," + h + " " + pts.join(" ") + " " + w + "," + h);
    var line = document.createElementNS(ns, "polyline");
    line.setAttribute("points", pts.join(" "));
    svg.appendChild(area); svg.appendChild(line);
    svg.setAttribute("aria-label", "Merges per 5 minutes, oldest first: " + values.join(", "));
  }
  function renderLanes(f) {
    var l = f.lanes;
    show("w-lanes", l.items.length > 0 || !!f.top.run);
    // With no lane, say what is going on in the task counts Home shows too:
    // a review in progress is work, so "no worker is running" would be wrong.
    var counts = activeCounts(f);
    setText("la-empty", counts.building > 0 ? workCountWords(counts) :
      counts.review > 0 ? "No worker is building · " + counts.review + " reviewing" : "No worker is running.");
    if (!changed("lanes", l.items.map(function (x) { return [x.name, x.model, x.effort, x.provider, x.task, x.step, x.reviewing, x.selected, x.process, x.turn, x.note, x.signal, x.waiting]; }))) { tickLanes(); return; }
    var tb = clear($("la-rows"));
    l.items.forEach(function (x, i) {
      var tr = el("tr");
      tr.dataset.lane = i;
      var who = el("td", "", laneWords(x.name, x.provider));
      who.title = x.name;
      tr.appendChild(who);
      tr.appendChild(el("td", "muted", modelEffortWords(x.model, x.effort) || x.provider));
      var doing = el("td", x.reviewing ? "tone-vio" : ""), m = /^(T\d+)\s+(.*)$/.exec(x.task || "");
      if (m) { doing.appendChild(document.createTextNode(m[2] + " ")); doing.appendChild(el("span", "t-id", m[1])); }
      else doing.textContent = x.task;
      tr.appendChild(doing);
      tr.appendChild(el("td", "", x.waiting ? x.step + " · " + waitText(x.waiting) : x.note ? x.step + " · " + x.note : x.step));
      var e = el("td", "num el"); e.dataset.lane = i; tr.appendChild(e);
      var s = el("td", "num sig"); s.dataset.lane = i; tr.appendChild(s);
      tb.appendChild(tr);
    });
    show("la-empty", l.items.length === 0);
    $("la-rows").closest(".tablewrap").hidden = l.items.length === 0;
    tickLanes();
  }
  // ---- liveness: pure helpers, read by testdata/liveness.cjs
  // signalView is a lane's last signal as the page says it, add seconds
  // after the frame came. Stale, unverifiable and exited are the server's
  // judgement only; unverifiable reads "cannot verify", never exited. The
  // local clock only turns a known signal amber after 60 s of quiet.
  function signalView(x, add) {
    var s = x.signal || {};
    switch (s.state) {
      case "stale": return { text: s.label || "no heartbeat: cannot verify the worker", tone: "bad" };
      case "unverifiable": return { text: /^cannot verify/.test(s.label || "") ? s.label : "cannot verify" + (s.label ? ": " + s.label : ""), tone: "warn" };
      case "exited": return { text: s.label || "the worker exited", tone: "muted" };
      case "live": case "quiet": break;
      default: return { text: s.label || "–", tone: "" };
    }
    if (!s.at) return { text: "–", tone: "" };
    var sec = x.lastSignalSec + add, quiet = s.state === "quiet" || sec > 60;
    return { text: dur(sec) + " ago" + (quiet ? " · quiet" : ""), tone: quiet ? "warn" : "" };
  }
  // waitText is a wait in one line: its label and where to look.
  function waitText(w) {
    if (!w) return "";
    var t = w.label || (w.code === "unknown" ? "waits, cause unknown" : w.code);
    if (w.retryAt) t += " · retry " + hm(w.retryAt);
    if (w.inspect) t += " · see " + w.inspect;
    return t;
  }
  // approvalAge is an approval's age and time left, add seconds after a
  // frame made at nowIso.
  function approvalAge(a, nowIso, add) {
    var age = (a.ageSec || 0) + add, out = "waiting " + dur(age);
    if (a.status !== "requested") return out + " · " + a.status + ", cannot be answered";
    var exp = parse(a.expiresAt), now = parse(nowIso);
    if (exp && now) {
      var left = (exp - now) / 1000 - add;
      out += left > 0 ? " · expires in " + dur(left) : " · expired, cannot be answered";
    }
    return out;
  }
  // ---- end liveness

  // tickLanes moves every running clock on the page by the time since the
  // frame came.
  function tickLanes() {
    if (!frame) return;
    var add = since();
    Array.prototype.forEach.call(document.querySelectorAll("[data-lane]"), function (n) {
      var x = frame.lanes.items[+n.dataset.lane];
      if (!x) return;
      var sv = signalView(x, add);
      if (n.tagName === "TR") { n.classList.toggle("stale", sv.tone === "bad"); n.classList.toggle("quiet", sv.tone === "warn"); return; }
      if (n.classList.contains("el")) n.textContent = dur(x.elapsedSec + add);
      else if (n.classList.contains("sig")) { n.textContent = sv.text; n.className = n.className.replace(/ ?tone-\w+/g, "") + (sv.tone ? " " + toneClass(sv.tone) : ""); }
    });
    Array.prototype.forEach.call(document.querySelectorAll("[data-approval-age]"), function (n) {
      var a = null;
      (frame.approvals || []).forEach(function (x) { if (x.id === n.dataset.approvalAge) a = x; });
      if (a) n.textContent = approvalAge(a, frame.now, add);
    });
  }

  // renderInbox draws what waits for the owner: the run's wait, the inbox
  // lines and the approvals. Approvals are keyed by id and updated in
  // place, so a focused button or its age survives a new frame.
  function renderInbox(f) {
    var ib = f.inbox || { lines: [] }, aps = f.approvals || [];
    show("inbox", ib.lines.length > 0 || aps.length > 0 || !!f.waiting || !!ib.next);
    setText("ib-count", (ib.count || 0) + aps.filter(function (a) { return a.status === "requested"; }).length || "");
    var rw = $("run-wait");
    rw.hidden = !f.waiting;
    rw.textContent = f.waiting ? "The run waits: " + waitText(f.waiting) : "";
    if (changed("inbox", [ib.lines, ib.next, ib.open, ib.inspecting, cardBinding(f), pending])) {
      var ul = clear($("ib-lines"));
      if (ib.inspecting) {
        var back = el("li");
        back.appendChild(button("linkbtn", "Back to From you", function () {
          return act(Object.assign(cardBinding(f), {action: "decide", choice: "card/primary", value: ""}), "From you");
        }));
        ul.appendChild(back);
      }
      ib.lines.forEach(function (l, i) {
        var li = el("li"), id = ib.open && ib.open[i];
        if (id && f.act && f.act.tokens["choice:card/open/" + id]) {
          li.appendChild(button("linkbtn", l, function () {
            location.hash = "#home";
            return act(Object.assign(cardBinding(f), {action: "decide", choice: "card/open", value: id}), l);
          }));
        } else li.textContent = l;
        ul.appendChild(li);
      });
      setText("ib-next", ib.next ? "Next ask: " + ib.next : "");
    }
    // Rows that left go first, so the rows that stay are not moved and
    // keep their focus.
    var box = $("ib-approvals"), have = {}, ids = {};
    aps.forEach(function (a) { ids[a.id] = true; });
    Array.prototype.slice.call(box.children).forEach(function (n) {
      if (ids[n.dataset.id]) have[n.dataset.id] = n; else box.removeChild(n);
    });
    aps.forEach(function (a, i) {
      var li = have[a.id];
      if (!li) {
        li = el("li", "approval");
        li.dataset.id = a.id;
        li.appendChild(el("b", "ap-title"));
        li.appendChild(el("span", "muted ap-age")).dataset.approvalAge = a.id;
        li.appendChild(el("p", "ap-wait"));
        li.appendChild(el("p", "muted ap-reason"));
      }
      if (box.children[i] !== li) box.insertBefore(li, box.children[i] || null);
      li.querySelector(".ap-title").textContent = (a.taskId ? a.taskId + ": " : "") + "approval · " + (a.awaiting === "owner" ? "From you" : "the Marshal answers") + " ";
      li.querySelector(".ap-wait").textContent = a.waiting ? waitText(a.waiting) : "";
      li.querySelector(".ap-reason").textContent = a.reason || "";
    });
  }

  // ---- Accepted architecture workspace ----------------------------------------
  var awShown = false, awRequest = 0;
  var awMode = "technical", awLogicView = "";
  var awSnapshot = null, awPopup = null, awReturnFocus = null, awSeverity = "", awOnly = false, awKind = "", awStatus = "", awSearch = "";
  // Zoom per drawing survives a redraw; the selection lights one element and its links.
  var awZoom = {}, awSelected = null, AW_MIN = 0.25, AW_MAX = 4;
  function awSVG(tag, attrs, text) {
    var n = document.createElementNS("http://www.w3.org/2000/svg", tag);
    Object.keys(attrs || {}).forEach(function (k) { n.setAttribute(k, attrs[k]); });
    if (text !== undefined) n.textContent = text;
    return n;
  }
  function awClose() {
    if (awPopup) awPopup.remove();
    awPopup = null;
    if (awReturnFocus) awReturnFocus.focus();
    awReturnFocus = null;
  }
  function awFiltered(items) {
    var severity = awSeverity;
    return (items || []).filter(function (f) { return (!severity || f.severity === severity) && (!awStatus || f.status === awStatus) && (!awSearch || [f.title, f.evidence, f.source].join(" ").toLowerCase().includes(awSearch)); });
  }
  function awItems(id) {
    var seen = new Set();
    return awKind === "functions" ? [] : awFiltered((awSnapshot.findings[id] || []).concat(awSnapshot.areas[id] || [])).filter(function (f) {
      var key = JSON.stringify(f); if (seen.has(key)) return false; seen.add(key); return true;
    });
  }
  function awFunctions(id) {
    if (awKind === "problems" || awOnly || awSeverity) return [];
    return ((awSnapshot.functions || {})[id] || []).filter(function (f) {
      return (!awStatus || f.status === awStatus) && (!awSearch || [f.title, f.id, id].join(" ").toLowerCase().includes(awSearch));
    });
  }
  function awDeepLink() {
    if (!awSnapshot || typeof location === "undefined" || !location.hash.startsWith("#arch-")) return;
    var id; try { id = decodeURIComponent(location.hash.slice(6)); } catch (_) { return; }
    var element = awSnapshot.records && (awSnapshot.records.elements || {})[id];
    if (element && element.tombstone) return;
    var key = element ? element.key.replace(/^area:/, "") : id;
    var logic = awSnapshot.logic;
    if (logic && logic.kinds[key]) {
      awMode = "logic"; $("aw-mode").value = awMode;
      awLogicView = Object.keys(logic.layouts).find(function (view) { var l=logic.layouts[view]; return (l.nodes || []).concat(l.edges || []).some(function (e) {return e.id === key;}); }) || "";
      awDraw();
    }
    var target = Array.from($("aw-views").querySelectorAll("[data-arch-key]")).find(function (n) {return n.getAttribute("data-arch-key") === key;});
    if (target) {
      if (target.ownerSVGElement && Object.hasOwn(awSnapshot.connections || {}, key)) awSelect(target.ownerSVGElement, key, false);
      target.scrollIntoView({block:"nearest",inline:"nearest"});
      target.onclick({stopPropagation:function(){}});
    }
  }
  function awToggle(n, name, on) { if (n.classList) n.classList.toggle(name, !!on); }
  function awEdgeVisibility() {
    awToggle($("aw-views"), "aw-filter-edges", awMode !== "logic" && !$("aw-all-edges").checked);
  }
  // The element's neighbours: a connection lights its two ends, a part or a
  // step lights its connections or transitions and their other ends.
  function awLinks(id) {
    var lit = Object.create(null), pairs = Object.create(null);
    Object.keys(awSnapshot.connections || {}).forEach(function (k) { var c = awSnapshot.connections[k]; pairs[k] = [c.from, c.to]; });
    var ends = (awSnapshot.logic || {}).ends || {};
    Object.keys(ends).forEach(function (k) { pairs[k] = ends[k]; });
    lit[id] = true;
    if (pairs[id]) { lit[pairs[id][0]] = lit[pairs[id][1]] = true; }
    else Object.keys(pairs).forEach(function (k) { if (pairs[k][0] === id || pairs[k][1] === id) { lit[k] = lit[pairs[k][0]] = lit[pairs[k][1]] = true; } });
    return {lit: lit, pairs: pairs};
  }
  function awUnselect() {
    if (!awSelected) return;
    var svg = awSelected.svg; awSelected = null;
    awToggle(svg, "aw-focusing", false);
    if (svg.querySelectorAll) Array.prototype.forEach.call(svg.querySelectorAll("[data-arch-key],[data-arch-edge]"), function (n) { awToggle(n, "aw-lit", false); awToggle(n, "aw-chosen", false); });
  }
  function awSelect(svg, id, isArea) {
    awUnselect();
    if (!svg || !svg.querySelectorAll) return;
    awSelected = {svg: svg, id: id};
    var lit = !isArea || Object.hasOwn(awSnapshot.parts || {}, id) ? awLinks(id).lit : {};
    lit[id] = true;
    awToggle(svg, "aw-focusing", !isArea);
    Array.prototype.forEach.call(svg.querySelectorAll("[data-arch-key],[data-arch-edge]"), function (n) {
      var key = n.getAttribute("data-arch-key") || n.getAttribute("data-arch-edge");
      awToggle(n, "aw-lit", !!lit[key]); awToggle(n, "aw-chosen", key === id);
    });
  }
  // Name, kind, purpose, files and dependencies of the selected element.
  function awDetails(id, isArea) {
    var rows = [], logic = awSnapshot.logic || {}, part = (awSnapshot.parts || {})[id], connection = (awSnapshot.connections || {})[id];
    var name = function (x) { return (logic.labels || {})[x] || x; };
    var kind = (logic.kinds || {})[id] || (part && part.kind) || (connection ? "connection" : isArea ? "area" : "");
    if (kind) rows.push(["Kind", kind]);
    if ((logic.actors || {})[id]) rows.push(["Lane", logic.actors[id]]);
    // A compiled architecture says where each statement comes from: Marshal
    // extracted it from the code, or a model (or the owner) stated it.
    var compiled = !!(part && part.compiled);
    if (part && part.purpose) rows.push([compiled ? "Purpose · stated by a model" : "Purpose", part.purpose]);
    if (connection) {
      rows.push(["From", connection.from], ["To", connection.to]);
      var said = [connection.carries, connection.protocol].filter(Boolean).join(" · ");
      if (connection.origin === "extracted") rows.push(["Extracted from code", connection.imports ? "imports " + connection.imports : "an import"]);
      if (connection.origin === "planned") rows.push(["Planned", "stated as planned; the code does not have this use yet"]);
      if (said) rows.push([connection.stated ? "Stated by a model" : "Carries", said]);
      if (connection.access) rows.push(["Access", connection.access]);
    } else if ((logic.ends || {})[id]) {
      rows.push(["From", name(logic.ends[id][0])], ["To", name(logic.ends[id][1])]);
    } else if (!isArea) {
      var pairs = awLinks(id).pairs, uses = [], usedBy = [], planned = [], stated = [];
      Object.keys(pairs).forEach(function (k) {
        var origin = ((awSnapshot.connections || {})[k] || {}).origin;
        if (pairs[k][0] === id) (compiled && origin === "planned" ? planned : compiled && origin === "stated" ? stated : uses).push(name(pairs[k][1]));
        if (pairs[k][1] === id) usedBy.push(name(pairs[k][0]));
      });
      if (uses.length || usedBy.length || part) { rows.push([compiled ? "Depends on · extracted from code" : "Depends on", uses.join(", ") || "none"], ["Used by", usedBy.join(", ") || "none"]); }
      if (planned.length) rows.push(["Planned uses", planned.join(", ")]);
      if (stated.length) rows.push(["Connects to · stated by a model", stated.join(", ")]);
      if (compiled && part.source_files) rows.push(["Source files · extracted from code", String(part.source_files)]);
    }
    if (part && part.files && part.files.length) rows.push(["Files", part.files.slice(0, 20).join(", ") + (part.files.length > 20 ? " +" + (part.files.length - 20) + " more" : "")]);
    return rows;
  }
  function awOpen(svg, anchor, id, items, position, isArea) {
    awClose(); awReturnFocus = anchor; awSelect(svg, id, isArea);
    var logic = awSnapshot.logic || {};
    var transitionLabel = awMode === "logic" && logic.sources && logic.kinds[id] === "transition" && logic.labels[id];
    var bounds = svg.getBoundingClientRect(), visible = svg.parentNode.getBoundingClientRect();
    var point = (position || anchor).getBoundingClientRect();
    var left = Math.max(0, Math.max(0, visible.left) - bounds.left), top = Math.max(0, Math.max(0, visible.top) - bounds.top);
    var right = Math.min(window.innerWidth, visible.right) - bounds.left;
    var rightRoom = right - (point.right - bounds.left) - 12;
    var leftRoom = point.left - bounds.left - left - 12;
    var flip = rightRoom < 360 && leftRoom >= rightRoom;
    var useVisibleWidth = window.innerWidth <= 600 || (transitionLabel && Math.max(leftRoom, rightRoom) < 360);
    var width = Math.max(1, Math.min(360, right - left - 8, flip ? leftRoom : rightRoom));
    if (useVisibleWidth) { width = Math.max(1, Math.min(360, right - left - 8)); }
    var visibleHeight = Math.max(1, Math.min(window.innerHeight, visible.bottom) - Math.max(0, visible.top));
    var height = Math.min(260, Math.max(1, visibleHeight - 12));
    var x = Math.max(left + 4, Math.min((flip ? point.left - width - 8 : point.right + 8) - bounds.left, right - width - 4));
    if (useVisibleWidth) x = left + 4;
    awPopup = awSVG("foreignObject", {x:x,y:0,width:width,height:height,class:"aw-popup"});
    var box = document.createElement("div"); box.className = "aw-popover"; box.setAttribute("role", "dialog"); box.setAttribute("aria-label", id || awSnapshot.title);
    var close = document.createElement("button"); close.textContent = "×"; close.setAttribute("aria-label", "Close findings"); close.onclick = awClose; box.appendChild(close);
    var heading = document.createElement("h3"); heading.textContent = id || awSnapshot.title; box.appendChild(heading);
    var details = awDetails(id, isArea);
    if (details.length) {
      var facts = document.createElement("dl"); facts.className = "aw-details";
      details.forEach(function (row) { var dt = document.createElement("dt"), dd = document.createElement("dd"); dt.textContent = row[0]; appendSaysInline(dd, row[1]); facts.appendChild(dt); facts.appendChild(dd); });
      box.appendChild(facts);
    }
    if (transitionLabel) {
      var transition = document.createElement("p"); transition.textContent = transitionLabel; box.appendChild(transition);
    }
    if (awMode === "hybrid" && !(((awSnapshot.logic || {}).links || {})[id] || []).length && !isArea) {
      var unknown=document.createElement("p"); unknown.textContent="Lifecycle coverage unknown for this component."; box.appendChild(unknown);
    }
    var records = awSnapshot.records;
    var element = records && Object.values(records.elements || {}).find(function (e) { return !e.tombstone && (isArea ? (e.key === "area:" + id || (e.kind === "area" && e.key === id)) : e.key === id); });
    if (awSnapshot.members && Object.prototype.hasOwnProperty.call(awSnapshot.members, id)) {
      var members = document.createElement("p"); members.textContent = "Explicit members: " + awSnapshot.members[id].join(", "); box.appendChild(members);
    }
    if (element && typeof location !== "undefined") {
      var link = document.createElement("a"); link.textContent = "Link to this element"; link.href = "#arch-" + encodeURIComponent(element.id); box.appendChild(link);
    }
    if (element) {
      Object.values(records.notes || {}).filter(function (n) {return n.anchor === element.id;}).forEach(function (n) {
        var note = document.createElement("p"); note.textContent = "Owner note: " + n.text; box.appendChild(note);
      });
      if (!awSnapshot.read_only) {
      var input = document.createElement("textarea"); input.setAttribute("aria-label", "Owner note"); input.maxLength = 8000; box.appendChild(input);
      var save = document.createElement("button"); save.textContent = "Preview owner note"; box.appendChild(save);
      save.onclick = function () {
        var cap = ((frame.settingsActions || {}).capabilities || []).find(function (c) { return c.op === "architecture/note.add" && c.target.id === element.id; });
        if (!cap || cap.revision !== records.revision) {feedback("bad", "Refresh architecture before adding a note."); return;}
        var body = newSettingRequest(cap, ""); body.payload = {text: input.value}; previewSetting(body, save);
      };
      }
    }
    if (!items.length) { var empty = document.createElement("p"); empty.textContent = "No findings for this filter."; box.appendChild(empty); }
    var list = document.createElement("div"); list.className = "aw-finding-list"; box.appendChild(list);
    items.forEach(function (f) {
      var article = document.createElement("article"), title = document.createElement("strong"), detail = document.createElement("p");
      title.textContent = f.title; detail.textContent = [f.evidence || "No file evidence", f.source].join(" · ");
      var severity = document.createElement("span"), status = document.createElement("span");
      severity.className = "aw-severity aw-" + (f.severity === "error" ? "error" : f.severity === "warning" ? "warning" : "info"); severity.textContent = f.severity;
      status.className = "aw-status"; status.textContent = f.stale ? "stale · " + f.status : f.status; status.setAttribute("data-status", f.stale ? "stale" : f.status);
      if (f.stale) detail.textContent += " · " + f.stale_reason;
      if (!awSnapshot.read_only && f.id && typeof frame !== "undefined") {
        var statusCap = ((frame.settingsActions || {}).capabilities || []).find(function (c) { return c.op === "architecture/finding.status" && c.target.id === f.id; });
        if (statusCap) {
          var choose = document.createElement("select"); choose.setAttribute("aria-label", "Finding lifecycle");
          ["open", "planned", "fixing", "fixed", "verified"].forEach(function (s) { var option = document.createElement("option"); option.value=s; option.textContent=s; choose.appendChild(option); }); choose.value=f.status;
          var evidence = document.createElement("input"); evidence.placeholder="Closure evidence"; evidence.setAttribute("aria-label", "Closure evidence");
          var update = document.createElement("button"); update.textContent="Preview status";
          update.onclick=function () { var body=newSettingRequest(statusCap, ""); body.payload={value:choose.value,text:evidence.value}; previewSetting(body, update); };
          article.appendChild(choose); article.appendChild(evidence); article.appendChild(update);
        }
      }
      article.appendChild(title); article.appendChild(document.createElement("br")); article.appendChild(severity); article.appendChild(status); article.appendChild(detail); list.appendChild(article);
    });
    awFunctions(id).forEach(function (f) {
      var row = document.createElement("p"); row.textContent = f.title + " · " + f.status; row.className = "aw-function aw-function-" + f.status; box.appendChild(row);
    });
    awPopup.appendChild(box); svg.appendChild(awPopup);
    height = Math.min(height, box.scrollHeight + 4);
    var y = Math.max(top + 4, Math.min(point.top - bounds.top, top + visibleHeight - height - 4));
    awPopup.setAttribute("y", y); awPopup.setAttribute("height", height);
    box.style.height = height + "px";
    box.setAttribute("data-side", flip ? "left" : "right");
    box.style.setProperty("--pointer-y", Math.max(12, Math.min(height - 12, point.top + Math.min(24, point.height / 2) - bounds.top - y)) + "px");
    var scale = svg.awScale || 1;
    if (scale !== 1) {
      // The popover keeps its natural size at any zoom.
      awPopup.setAttribute("x", x / scale); awPopup.setAttribute("y", y / scale); awPopup.setAttribute("width", width / scale); awPopup.setAttribute("height", height / scale);
      box.style.width = width + "px"; box.style.transformOrigin = "0 0"; box.style.transform = "scale(" + (1 / scale) + ")";
    }
    close.focus();
  }
  function awConnectionLabel(id, fallback) {
    var edge = (awSnapshot.connections || {})[id];
    return edge && [edge.carries || edge.imports, edge.protocol, edge.access].filter(Boolean).join(" · ") || fallback;
  }
  function awTarget(svg, id, x, y, width, height, label, edge, header, zone) {
    var fullLabel = edge ? awConnectionLabel(id, label) : label;
    var items = awItems(id), group = awSVG("g", {tabindex:0,role:"button","aria-label":fullLabel + ": " + items.length + " findings",class:"aw-target" + (edge ? " aw-pill" : zone ? " aw-zone" : "")});
    group.setAttribute("data-arch-key", id);
    group.setAttribute("pointer-events", "bounding-box");
    if (zone) group.setAttribute("data-zone", zone);
    group.appendChild(awSVG("title", {}, fullLabel));
    group.appendChild(awSVG("rect", {x:x,y:y,width:width,height:height,rx:edge ? 6 : zone ? 14 : 9,class:edge ? "aw-edge-pill" : zone ? "aw-plane" : "aw-block"}));
    if (zone) group.appendChild(awSVG("rect", {x:x+1,y:y+1,width:Math.min(width-2,label.length*8+20),height:30,rx:6,class:"aw-tag"}));
    var isLogic = !!(((awSnapshot.logic || {}).kinds || {})[id]);
    if (isLogic && !edge) {
      var words=label.split(" "), line="", lines=[];
      words.forEach(function (word) { if ((line+" "+word).length>24 && line) {lines.push(line);line=word;} else line+=(line ? " " : "")+word; }); if(line)lines.push(line);
      lines.forEach(function (text,i) {group.appendChild(awSVG("text",{x:x+38,y:y+22+i*18,class:"aw-label"},text));});
    } else {
    group.appendChild(awSVG("text", {x:x+(edge || header || zone ? 10 : 38),y:y+(edge ? 18 : 22),class:"aw-label"}, label));
    }
    if (!edge && !header && !zone) {
      group.appendChild(awSVG("rect", {x:x+12,y:y+10,width:16,height:16,rx:3,class:"aw-icon"}));
      group.appendChild(awSVG("path", {d:"M"+(x+16)+","+(y+15)+"h8m-8,5h5",class:"aw-icon"}));
      group.appendChild(awSVG("text", {x:x+38,y:y+(isLogic ? height-10 : 40),class:"aw-subtitle"}, ((awSnapshot.logic || {}).kinds || {})[id] || "component · " + id));
    }
    if (items.length) {
      var severity = items.some(function (f) {return f.severity === "error";}) ? "error" : items.some(function (f) {return f.severity === "warning";}) ? "warning" : "info";
      var badgeX = edge ? width / 2 : header || zone ? Math.min(width - 24, label.length * 8 + 40) : width - 18;
      var badgeY = y + (edge ? height + 18 : 17);
      var marker = awSVG("g", {class:"aw-marker-group aw-"+severity});
      marker.appendChild(awSVG("circle", {cx:x+badgeX,cy:badgeY,r:11,class:"aw-marker"}));
      marker.appendChild(awSVG("text", {x:x+badgeX,y:badgeY+5,class:"aw-badge"}, "!"));
      marker.appendChild(awSVG("circle", {cx:x+badgeX+10,cy:badgeY-9,r:7,class:"aw-count"}));
      marker.appendChild(awSVG("text", {x:x+badgeX+10,y:badgeY-6,class:"aw-count-text"}, items.length));
      group.appendChild(marker);
    }
    var functions = awFunctions(id);
    if (functions.length && !edge) {
      var rank = ["works", "unknown", "partial", "stub", "dead"];
      var worst = functions.reduce(function (status, f) { return rank.indexOf(f.status) > rank.indexOf(status) ? f.status : status; }, "works");
      var dot = awSVG("circle", {cx:x+width-18,cy:y+height-16,r:6,class:"aw-function-dot aw-function-"+worst});
      dot.appendChild(awSVG("title", {}, functions.length + " functions · " + worst)); group.appendChild(dot);
      group.setAttribute("aria-label", label + ": " + items.length + " findings, " + functions.length + " functions, " + worst);
    }
    group.onclick = function (event) {
      event.stopPropagation();
      var links = ((awSnapshot.logic || {}).links || {})[id];
      var markerClick = event.target && event.target.getAttribute && /aw-marker|aw-badge|aw-count/.test(event.target.getAttribute("class") || "");
      if (awMode === "hybrid" && !edge && !header && !markerClick) {
        if (links && links.length) { awLogicView=links[0]; awMode="logic"; $("aw-mode").value="logic"; awDraw(); return; }
      }
      var position = (header || zone) && items.length ? group.children[group.children.length-1] : group;
      if (event.target && event.target.getAttribute && /aw-marker|aw-badge|aw-count/.test(event.target.getAttribute("class") || "")) position = event.target;
      awOpen(svg.ownerSVGElement || svg, group, id, items, position, header || !!zone);
    };
    group.onkeydown = function (event) {if(event.key === "Enter" || event.key === " ") {event.preventDefault(); group.onclick(event);}};
    var memberMatch = awSearch && [label, id].concat((awSnapshot.members || {})[id] || []).join(" ").toLowerCase().includes(awSearch);
    if ((!awOnly || items.length) && (!awSearch || items.length || functions.length || memberMatch)) svg.appendChild(group);
  }
  // ---- Diagram viewport: the scroll box scrolls natively; the drawing scales
  // through its width and height over a fixed viewBox, so text stays crisp.
  // Wheel scrolls, Shift+wheel scrolls sideways, Ctrl or Cmd+wheel zooms about
  // the cursor (25% to 400%; Fit may go lower); drag or one finger pans, two
  // fingers pinch; arrows pan, + and - zoom, 0 fits, 1 is 100%.
  function awViewport(scroll, svg, key, width, height, label) {
    var d = {scroll: scroll, svg: svg, key: key, w: width, h: height, s: 1};
    svg.setAttribute("viewBox", "0 0 " + width + " " + height);
    scroll.setAttribute("tabindex", "0"); scroll.setAttribute("role", "group");
    scroll.setAttribute("aria-label", label + " diagram: drag to pan, arrow keys scroll, plus and minus zoom, 0 fits");
    var bar = document.createElement("div"); bar.className = "aw-zoombar"; bar.setAttribute("role", "toolbar"); bar.setAttribute("aria-label", "Zoom " + label);
    var level = document.createElement("span"); level.className = "aw-zoom-level"; level.setAttribute("aria-live", "polite");
    var tool = function (text, name, action) {
      var b = document.createElement("button"); b.type = "button"; b.textContent = text; b.setAttribute("aria-label", name); b.title = name;
      b.onclick = function (event) { if (event && event.stopPropagation) event.stopPropagation(); action(); }; return b;
    };
    bar.appendChild(tool("\u2212", "Zoom out (-)", function () { awZoomBy(d, 1 / 1.25); }));
    bar.appendChild(level);
    bar.appendChild(tool("+", "Zoom in (+)", function () { awZoomBy(d, 1.25); }));
    bar.appendChild(tool("Fit", "Fit to view (0)", function () { awFit(d); }));
    bar.appendChild(tool("100%", "Actual size (1)", function () { awScale(d, 1); }));
    scroll.appendChild(bar);
    d.level = level;
    awScale(d, awZoom[key] || 1);
    var pointers = {}, count = 0, pan = null, pinch = null, dragged = false;
    var at = function (event) { var r = scroll.getBoundingClientRect(); return {x: event.clientX - r.left, y: event.clientY - r.top}; };
    scroll.addEventListener("wheel", function (event) {
      var unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? 400 : 1;
      if (event.ctrlKey || event.metaKey) {
        event.preventDefault(); var p = at(event);
        awZoomBy(d, Math.exp(-Math.max(-50, Math.min(50, event.deltaY * unit)) * 0.01), p.x, p.y);
      } else if (event.shiftKey && !event.deltaX && event.deltaY && scroll.scrollWidth > scroll.clientWidth) {
        event.preventDefault(); scroll.scrollLeft += event.deltaY * unit;
      }
    }, {passive: false});
    scroll.addEventListener("pointerdown", function (event) {
      if (event.pointerType === "mouse" && event.button !== 0) return;
      if (event.target && event.target.closest && event.target.closest(".aw-zoombar, .aw-popup")) return;
      var p = at(event);
      if (event.target === scroll && (p.x > scroll.clientWidth || p.y > scroll.clientHeight)) return;
      if (!pointers[event.pointerId]) count++;
      pointers[event.pointerId] = p;
      if (count === 1) { dragged = false; pan = {id: event.pointerId, x: p.x, y: p.y, moved: false}; }
      else if (count === 2) {
        var ids = Object.keys(pointers), a = pointers[ids[0]], b = pointers[ids[1]];
        pinch = {dist: Math.hypot(a.x - b.x, a.y - b.y) || 1, s: d.s, mid: {x: (a.x + b.x) / 2, y: (a.y + b.y) / 2}}; pan = null; dragged = true;
        if (scroll.setPointerCapture) scroll.setPointerCapture(event.pointerId);
      }
    });
    scroll.addEventListener("pointermove", function (event) {
      if (!pointers[event.pointerId]) return;
      var p = at(event); pointers[event.pointerId] = p;
      if (pinch && count === 2) {
        var ids = Object.keys(pointers), a = pointers[ids[0]], b = pointers[ids[1]], mid = {x: (a.x + b.x) / 2, y: (a.y + b.y) / 2};
        awScale(d, awClamp(pinch.s * Math.hypot(a.x - b.x, a.y - b.y) / pinch.dist, pinch.s), mid.x, mid.y);
        scroll.scrollLeft -= mid.x - pinch.mid.x; scroll.scrollTop -= mid.y - pinch.mid.y; pinch.mid = mid; return;
      }
      if (!pan || pan.id !== event.pointerId) return;
      var dx = p.x - pan.x, dy = p.y - pan.y;
      if (!pan.moved) {
        if (Math.hypot(dx, dy) < 4) return;
        pan.moved = dragged = true; awToggle(scroll, "aw-panning", true); awClose();
        if (scroll.setPointerCapture) scroll.setPointerCapture(event.pointerId);
      }
      // Past the drawing's edge a finger keeps scrolling the page.
      var left = scroll.scrollLeft, top = scroll.scrollTop;
      scroll.scrollLeft = left - dx; scroll.scrollTop = top - dy;
      var restY = (top - dy) - scroll.scrollTop;
      if (event.pointerType === "touch" && Math.abs(restY) >= 1 && window.scrollBy) window.scrollBy(0, restY);
      pan.x = p.x; pan.y = p.y;
    });
    var up = function (event) {
      if (!pointers[event.pointerId]) return;
      delete pointers[event.pointerId]; count--;
      if (count < 2) pinch = null;
      if (count === 1) { var id = Object.keys(pointers)[0]; pan = {id: Number(id), x: pointers[id].x, y: pointers[id].y, moved: true}; }
      else if (count === 0) pan = null;
      awToggle(scroll, "aw-panning", false);
      if (dragged && count === 0) setTimeout(function () { dragged = false; }, 0);
    };
    scroll.addEventListener("pointerup", up); scroll.addEventListener("pointercancel", up);
    // The click that ends a drag selects nothing.
    scroll.addEventListener("click", function (event) { if (dragged) { event.stopPropagation(); event.preventDefault(); } }, true);
    scroll.addEventListener("keydown", function (event) {
      var tag = event.target && event.target.tagName;
      if (/^(INPUT|TEXTAREA|SELECT|BUTTON|A)$/i.test(tag || "") || event.ctrlKey || event.metaKey || event.altKey) return;
      var step = {ArrowLeft: [-60, 0], ArrowRight: [60, 0], ArrowUp: [0, -60], ArrowDown: [0, 60]}[event.key];
      if (step) { scroll.scrollLeft += step[0]; scroll.scrollTop += step[1]; }
      else if (event.key === "+" || event.key === "=") awZoomBy(d, 1.25);
      else if (event.key === "-" || event.key === "_") awZoomBy(d, 1 / 1.25);
      else if (event.key === "0") awFit(d);
      else if (event.key === "1") awScale(d, 1);
      else return;
      event.preventDefault();
    });
    return d;
  }
  function awClamp(next, current) { return Math.min(AW_MAX, Math.max(Math.min(AW_MIN, current), next)); }
  function awZoomBy(d, factor, x, y) { awScale(d, awClamp(d.s * factor, d.s), x, y); }
  function awFit(d) {
    var views = $("aw-views"), roomW = (views.clientWidth || d.w) - 2, roomH = (window.innerHeight || 800) * 0.7 - 2;
    awScale(d, Math.max(0.05, Math.min(1, roomW / d.w, roomH / d.h)));
  }
  // x and y are the point that stays put, in pixels inside the scroll box.
  function awScale(d, next, x, y) {
    var scroll = d.scroll, before = d.s;
    if (x === undefined) { x = (scroll.clientWidth || 0) / 2; y = (scroll.clientHeight || 0) / 2; }
    var left = ((scroll.scrollLeft || 0) + x) * next / before - x, top = ((scroll.scrollTop || 0) + y) * next / before - y;
    d.s = next; d.svg.awScale = next; awZoom[d.key] = next;
    d.svg.setAttribute("width", d.w * next); d.svg.setAttribute("height", d.h * next);
    scroll.scrollLeft = Math.max(0, left); scroll.scrollTop = Math.max(0, top);
    d.level.textContent = Math.round(next * 100) + "%";
    if (next !== before && awPopup && d.svg.contains && d.svg.contains(awPopup)) awClose();
  }
  // The offer of a generated revision: what Marshal can write from the code
  // with no model, and the one decision that stays the owner's. It forces
  // nothing: the revision is reviewed and accepted like any other.
  var awSyncCap = null;
  function awRevisionText(o) {
    var n = function (count, one, many) { return count + " " + (count === 1 ? one : many); };
    var does = [o.unused ? "drops " + n(o.unused, "dependency", "dependencies") + " no import uses any more" : "",
      o.emptied ? "removes " + n(o.emptied, "part", "parts") + " with no source file left" : "",
      o.unowned ? "adds parts for " + n(o.unowned, "source file", "source files") + " no part owns" : "",
      o.anchors ? "marks " + n(o.anchors, "cited place that is gone", "cited places that are gone") + " for review" : ""].filter(Boolean);
    var text = o.adoption ? "This architecture was accepted before Marshal held architectures to exact ownership. Marshal can write the revision that holds it to the exact rules, from the code and with no model." :
      "The code moved on from the accepted architecture. Marshal can write the next revision from the code, with no model: it keeps the grouping, names and texts" + (does.length ? " and " + does.join(", ") : "") + ".";
    if (o.new_uses) text += " " + n(o.new_uses, "use of another part is", "uses of another part are") + " not allowed by the accepted architecture. That is your decision, not Marshal's: allow " + (o.new_uses === 1 ? "it" : "them") + " in the revision if the code needs them.";
    return text + " You review the revision before any Accept; nothing changes until then.";
  }
  function awRevision() {
    var o = awSnapshot && awSnapshot.drift && awSnapshot.drift.revision, acts = $("aw-revision-acts");
    $("aw-revision-offer").hidden = !o; acts.replaceChildren();
    $("aw-revision-text").textContent = o ? awRevisionText(o) : "";
    if (!o || !awSyncCap) return;
    var review = teamButton(awSyncCap, o.new_uses ? "List the new uses" : "Review generated revision", "review");
    if (!$("ar-acts").firstChild) review.className = "primary";
    acts.appendChild(review);
    if (o.new_uses) {
      acts.appendChild(teamButton(awSyncCap, "Allow them and review generated revision", "allow"));
    }
  }
  function awDraw() {
    awClose(); awUnselect(); var into = $("aw-views"); into.replaceChildren();
    // The live drift badge: DRIFTED, PARTIAL or PENDING, never "verified".
    var drift = $("aw-drift"), driftState = awSnapshot && awSnapshot.drift;
    drift.hidden = !driftState; drift.textContent = driftState ? driftState.state + " · " + driftState.reason : "";
    drift.setAttribute("data-state", driftState ? driftState.state : "");
    // Three figures beside the state, so a coarse grouping is seen for
    // what it is: one huge part, or parts that never meet, check little.
    var grouping = $("aw-grouping"), g = driftState && driftState.grouping, unused = driftState && driftState.sync || 0;
    grouping.hidden = !g && !unused;
    grouping.textContent = (g ? [g.parts + (g.parts === 1 ? " part" : " parts"), "largest part" + (g.largest_part ? " (" + g.largest_part + ")" : "") + " holds " + g.largest_share + "% of the source files",
      g.directory_uses ? g.crossing_share + "% of uses between directories cross a part boundary" : "no use between directories was read",
      g.structure_only ? "structure only: no part is described yet" : ""] : []).concat(
      unused ? [unused + (unused === 1 ? " accepted dependency is" : " accepted dependencies are") + " no longer used by the code (not a failure)"] : []).filter(Boolean).join(" · ");
    grouping.setAttribute("data-coarse", g && (g.parts < 2 || g.largest_share >= 50) ? "true" : "false");
    awRevision();
    var evidencePanel = $("aw-evidence"); evidencePanel.replaceChildren();
    $("aw-evidence-panel").hidden = !awSnapshot;
    awHelpSync();
    if (!awSnapshot) return;
    $("aw-toolbar").hidden = false;
    show("aw-access-legend", awMode !== "logic" && Object.values(awSnapshot.connections || {}).some(function (edge) { return edge.access; }));
    $("aw-notice").textContent = awSnapshot.notice;
    if (awSnapshot.baseline) { var baseline = document.createElement("p"); baseline.textContent = "Baseline: " + awSnapshot.baseline.commit + " · dirty digest " + awSnapshot.baseline.dirty_digest + " · build tags " + (awSnapshot.baseline.build_tags || []).join(", "); evidencePanel.appendChild(baseline); }
    (awSnapshot.coverage || []).forEach(function (c) { var p = document.createElement("p"); p.textContent = "Coverage: " + c.scope + " · " + c.status; evidencePanel.appendChild(p); });
    (awSnapshot.evidence_refs || []).forEach(function (e) { var p = document.createElement("p"); p.textContent = "Evidence: " + e.source + " · " + e.digest; evidencePanel.appendChild(p); });
    var logic = awSnapshot.logic || {layouts:{}};
    var logicNames = Object.keys(logic.layouts || {}).sort();
    var chooser = $("aw-logic-view"); chooser.replaceChildren();
    logicNames.forEach(function (name) {var option=document.createElement("option");option.value=name;option.textContent=name;chooser.appendChild(option);});
    if (logicNames.indexOf(awLogicView)<0) awLogicView=logicNames[0] || "";
    chooser.value=awLogicView;
    $("aw-lifecycle").hidden = awMode !== "logic" || !logicNames.length;
    $("aw-edge-options").hidden = awMode === "logic";
    awEdgeVisibility();
    if (awMode === "logic") $("aw-notice").textContent = (logic.sources || {})[awLogicView] || logic.source || "Behavior coverage unknown.";
    if (awMode === "hybrid") $("aw-notice").textContent = (awSnapshot.notice || "") + " · Select a block to open its lifecycle; select a marker for findings.";
    var layouts = awMode === "logic" ? logic.layouts : awSnapshot.layouts;
    Object.keys(layouts || {}).sort().filter(function (view) {return awMode !== "logic" || view === awLogicView;}).forEach(function (view) {
      var zoneNames = ["owner", "ctrl", "exec", "rev", "state", "ext"];
      var areaIDs = Object.keys(awSnapshot.members || {}).filter(function (id) {return id;}).sort();
      var layout = layouts[view], scroll = document.createElement("div"); scroll.className = "aw-scroll";
      var canvasWidth = Math.max(420,layout.width);
      var declaredLogic = awMode === "logic" && logic.sources;
      var svg = awSVG("svg", {width:canvasWidth,height:layout.height+60, "aria-label":view});
      var defs = awSVG("defs");
      [false,true].forEach(function (problem) {
        var marker = awSVG("marker", {id:"aw-arrow-"+view+(problem ? "-problem" : ""),viewBox:"0 0 10 10",refX:9,refY:5,markerWidth:7,markerHeight:7,orient:"auto-start-reverse"});
        marker.appendChild(awSVG("path", {d:"M0 0L10 5L0 10Z",class:"aw-arrow"+(problem ? " aw-problem" : "")})); defs.appendChild(marker);
      });
      // View names come from the codec; the area id is the nodes' contract parent.
      var area = view.indexOf("sub:") === 0 ? view.slice(4) : "";
      awTarget(svg, area, 0, 0, Math.max(420,layout.width), area ? layout.height+60 : 36, area ? "Area: " + area : (awSnapshot.title || "Accepted architecture"), false, true, area ? zoneNames[Math.max(0,areaIDs.indexOf(area)) % 6] : null);
      var drawing = awSVG("g", {transform:"translate(0 50)"}); svg.appendChild(drawing);
      var labels = [], taken = (layout.nodes || []).map(function (n) { return {x:n.x-2, y:n.y-2, w:n.width+4, h:n.height+4}; });
      (layout.edges || []).forEach(function (e) {
        var items = awItems(e.id); if (awOnly && !items.length) return;
        var path = awSVG("polyline", {points:e.points.map(function(p){return p.join(",");}).join(" "),class:"aw-edge"+(items.length ? " aw-problem" : ""),"marker-end":"url(#aw-arrow-"+view+(items.length ? "-problem" : "")+")"});
        var fullLabel = awConnectionLabel(e.id, e.caption || e.id);
        path.appendChild(awSVG("title", {}, fullLabel));
        path.setAttribute("tabindex","0");path.setAttribute("role","button");path.setAttribute("aria-label",fullLabel);path.setAttribute("data-arch-edge",e.id);
        path.onclick=function(event){event.stopPropagation();awOpen(svg,path,e.id,items);};path.onkeydown=function(event){if(event.key==="Enter")path.onclick(event);}; drawing.appendChild(path);
        // Center on the longest routed segment at natural text size.
        var segment = null, length = -1;
        e.points.slice(1).forEach(function (p, i) {
          var a = e.points[i], size = Math.hypot(p[0]-a[0], p[1]-a[1]);
          if (size > length) { length = size; segment = [a,p]; }
        });
        if (segment) {
          var label = e.caption || e.id, width = label.length * 8 + 20;
          var x = (segment[0][0]+segment[1][0])/2, y = (segment[0][1]+segment[1][1])/2;
          if (awMode === "logic" && e.label_at) { x=e.label_at[0]; y=e.label_at[1]; }
          var left = x-width/2;
          if (declaredLogic) {
            left = Math.max(8,left);
            canvasWidth = Math.max(canvasWidth,left+width+8);
          }
          if (awMode === "logic") {
            // Logic pills step off steps and earlier pills, so labels do not overlap.
            var hit = function (top) { return taken.some(function (r) { return left < r.x + r.w && r.x < left + width && top < r.y + r.h && r.y < top + 26; }); };
            var shift = 0; [0, -30, 30, -60, 60].some(function (step) { shift = step; return !hit(y - 13 + step); });
            y += shift; taken.push({x:left, y:y-13, w:width, h:26});
          }
          var pillY = y;
          labels.push(function () { awTarget(drawing,e.id,left,pillY-13,width,26,label,true); });
        }
      });
      if (awMode === "logic" && logic.actors) {
        var actors={}; (layout.nodes || []).forEach(function(n) {var actor=logic.actors[n.id];if(actor)actors[actor]=Math.min(actors[actor]===undefined ? n.y : actors[actor],n.y);});
        Object.keys(actors).sort().forEach(function(actor,i) {
          var y=actors[actor]-35;
          var lane=awSVG("g",{class:"aw-zone","data-zone":zoneNames[i%6]});
          lane.appendChild(awSVG("rect",{x:16,y:y,width:layout.width-32,height:180,rx:14,class:"aw-plane"}));
          lane.appendChild(awSVG("text",{x:30,y:y+22,class:"aw-label"},actor));
          drawing.appendChild(lane);
        });
      }
      (layout.nodes || []).forEach(function (n) {awTarget(drawing,n.id,n.x,n.y,n.width,n.height,n.title || ((awSnapshot.logic || {}).labels || {})[n.id] || n.id,false,false, areaIDs.indexOf(n.id) >= 0 ? zoneNames[areaIDs.indexOf(n.id)%6] : null);});
      // Keep captions above blocks even when a narrow gap cannot contain the pill.
      labels.forEach(function (draw) { draw(); });
      svg.setAttribute("width",canvasWidth);
      svg.appendChild(defs);
      scroll.appendChild(svg); into.appendChild(scroll);
      awViewport(scroll, svg, awMode + ":" + view, canvasWidth, layout.height+60, view);
    });
    Object.keys(awSnapshot.members || {}).sort().forEach(function (id) {
      var area = document.createElement("button"); area.setAttribute("data-arch-key", id); area.textContent = "Area: " + (id || "Whole contract");
      area.onclick = function () {
        var svg = into.querySelector("svg"); if (svg) awOpen(svg, area, id, awItems(id), null, true);
      }; into.appendChild(area);
    });
  }
  var awHasAccepted = false, awAcceptedMap = false;
  function awLoad() {
    var selector = $("aw-revision"), selected = selector.value, request = ++awRequest;
    awSnapshot = null;
    show("aw-access-legend", false);
    awDraw();
    $("aw-notice").textContent = "Reading architecture…";
    var query = selected ? "?kind=" + encodeURIComponent(selected.split(":")[0]) + "&revision=" + encodeURIComponent(selected.split(":")[1]) : "";
    evGet("/api/architecture" + query).then(function (r) {
      if (request !== awRequest) return;
      if (r.code === 401) { $("aw-notice").textContent = "This Board session expired. Open a new Board link."; return; }
      if (r.code === 204 && !selected) {
        $("aw-toolbar").hidden = true;
        $("aw-notice").textContent = awAcceptedMap ? "Use Show the accepted architecture map above to view the accepted revision." :
          awHasAccepted ? "The accepted revision is named below. Its diagram cannot be shown right now." :
          "No project-wide architecture contract has been accepted yet.";
        return;
      }
      if (!r.ok || typeof r.d.notice !== "string") { $("aw-notice").textContent = "Could not load the architecture."; return; }
      awSnapshot = r.d;
      selector.replaceChildren();
      var current = document.createElement("option"); current.value = ""; current.textContent = "Current workspace"; selector.appendChild(current);
      (r.d.history || []).forEach(function (rev) { var option = document.createElement("option"); option.value = rev.kind + ":" + rev.revision; option.textContent = rev.kind + ", rev " + rev.revision; selector.appendChild(option); });
      selector.value = selected; awDraw(); awDeepLink();
    }).catch(function () {
      if (request === awRequest) $("aw-notice").textContent = "Could not load the architecture.";
    });
  }
  ["all", "problems", "functions"].forEach(function (kind, i, kinds) {
    $("aw-kind-" + kind).onclick = function () {
      awKind = kind === "all" ? "" : kind;
      kinds.forEach(function (k) { $("aw-kind-" + k).setAttribute("aria-pressed", String(k === kind)); });
      awDraw();
    };
  });
  $("aw-status").onchange = function () { awStatus = this.value; awDraw(); };
  $("aw-search").oninput = function () { awSearch = this.value.toLowerCase().trim(); awDraw(); };
  window.addEventListener("hashchange", function () { setTimeout(awDeepLink, 0); });
  $("aw-mode").onchange = function () { awMode=this.value; awDraw(); };
  $("aw-logic-view").onchange = function () { awLogicView=this.value; awDraw(); };
  $("aw-edge-options").onclick = function (event) { event.stopPropagation(); };
  $("aw-all-edges").onchange = awEdgeVisibility;
  $("aw-load").onclick = awLoad;
  $("team-refresh-limits").onclick = function () { refreshLimits(true); };
  $("aw-revision").onchange = awLoad;
  ["", "error", "warning", "info"].forEach(function (severity) {
    var chip = $("aw-severity-" + (severity || "all"));
    chip.onclick = function () {
      awSeverity = severity;
      ["", "error", "warning", "info"].forEach(function (s) { $("aw-severity-" + (s || "all")).setAttribute("aria-pressed", String(s === severity)); });
      awDraw();
    };
  });
  $("aw-only").onclick = function () { awOnly = !awOnly; this.setAttribute("aria-pressed", String(awOnly)); awDraw(); };
  window.addEventListener("resize", awClose);
  // An error in the message line stays until it is dismissed.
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
  $("aw-views").addEventListener("scroll", function (event) {
    if (!awPopup || !awPopup.contains(event.target)) awClose();
  }, true);
  document.addEventListener("keydown", function (event) {if (event.key === "Escape") { awClose(); awUnselect(); }});
  // A click outside every element and the popover clears the selection.
  document.addEventListener("click", function (event) {if (awPopup && awPopup.contains(event.target)) return; awClose(); awUnselect();});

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
    if (on && route.name === "console" && !architectureOpen) {
      arvFullTell(frameEl);
      return;
    }
    on = !!on && !!frameEl;
    if (on === arvFullOn) return;
    arvFullOn = on;
    // The frame is told first, so it can note its zoom and centre at the old size;
    // the window then widens a moment later and the map follows.
    arvFullTell(frameEl);
    function applyFull() {
      var now = arvFullOn;
      var launcher = $("ar-review-full"), exit = $("ar-review-exit-full");
      var active = document.activeElement;
      viewport.classList.toggle("full", now);
      document.body.classList.toggle("ar-full", now);
      if (now && viewport.requestFullscreen && !document.fullscreenElement) viewport.requestFullscreen().catch(function () { /* The fixed layout already fills the window. */ });
      if (!now && document.fullscreenElement && document.exitFullscreen) document.exitFullscreen().catch(function () { /* Already out. */ });
      if (now && active === launcher) exit.focus({ preventScroll: true });
      else if (!now && active === exit) (launcher.getClientRects().length ? launcher : frameEl || launcher).focus({ preventScroll: true });
      else if (now && frameEl && frameEl.contentWindow) frameEl.contentWindow.focus();
    }
    if (route.name === "console") applyFull();
    else setTimeout(applyFull, 50);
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
    var tag = (e.target && e.target.tagName) || "";
    if (e.key.toLowerCase() !== "f" || e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented || /^(INPUT|TEXTAREA|SELECT)$/.test(tag) || (e.target && e.target.isContentEditable)) return;
    if (route.name === "console" || $("ar-review").hidden || !$("ar-review-frame")) return;
    e.preventDefault();
    arvFull(!arvFullOn);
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

  // The "?" help serves the diagram and the open review alike.
  function awHelpSync() {
    var shown = !!awSnapshot || !$("ar-review").hidden;
    $("aw-help-btn").hidden = !shown;
    if (!shown) { $("aw-help").hidden = true; $("aw-help-btn").setAttribute("aria-expanded", "false"); }
  }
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
    awHelpSync();
    setText("ar-review-note", note || "");
    $("ar-review-note").className = note === "Review, comment and accept here." ? "muted plain" : "muted";
    // Keep the Accept control and its status in view above the diagram.
    var panel = $("ar-review");
    if (url && panel.scrollIntoView) panel.scrollIntoView({ block: "start" });
  }

  function viewingArchitecture() {
    return route.name === "architecture" || (route.name === "console" && architectureOpen);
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

  // ---- Architecture ------------------------------------------------------------
  function renderArchitecture(f) {
    if (route.name !== "architecture") { awShown = false; return; }
    var d = f.decision && f.decision.kind === "architecture" ? f.decision : null;
    var review = f.architecture;
    var accepted = teamCapabilities(f).find(function (c) { return c.op === "team/architecture.open"; });
    awHasAccepted = !!(accepted || review && review.accepted);
    awAcceptedMap = !!accepted;
    var draft = ((f.settingsActions || {}).capabilities || []).find(function (c) { return c.op === "manual/architecture"; });
    var revision = accepted ? [accepted.revision, accepted.attemptId] : null;
    // Proposals do not invalidate a read of the accepted workspace.
    var projectChanged = changed("arch-workspace-project", f.top.project);
    var capabilityChanged = changed("arch-workspace-capability", revision);
    var acceptedChanged = review && review.accepted && changed("arch-workspace-accepted", [f.top.project, review.revision]);
    if (!awShown || projectChanged || ((capabilityChanged || acceptedChanged) && !$("aw-revision").value)) awLoad();
    awShown = true;
    var rev = review && review.revision;
    if (d && !review) {
      var m = /rev(?:ision)?\s*(\d+)/i.exec(d.title || "");
      if (m) rev = m[1];
    }
    if (!rev && accepted && !d) rev = accepted.revision;
    var arch = f.plan.stages.find(function (s) { return s.name === "arch"; });
    var progress = arch && /^(Drafting|Applying the Accept for) revision \d+/.test(arch.note || "") ? arch.note : "";
    if (!rev && progress) rev = /revision (\d+)/.exec(progress)[1];
    var pendingReq = (f.requests || []).filter(function (r) { return r.answer === "pending"; }).length + ((review && review.requests) || 0);
    var openChoice = d && (d.choices || []).find(function (c) { return c.id === "architecture.open"; });
    var canOpen = !!(openChoice && f.act && f.act.tokens["choice:architecture.open/" + (openChoice.value || "")]);
    var hasReview = !!(f.review || arvHanded);
    var reviewReady = arch && arch.reviewReady && !(review && (review.accepted || review.ownerAccepted));
    if (reviewReady && (!review || !review.revision)) {
      var readyRevision = /^rev (\d+)/.exec(arch.note || "");
      if (readyRevision) rev = readyRevision[1];
    }
    var showOpen = canOpen && !hasReview;
    var failure = !hasReview && d && d.lines.find(function (line) { return line.label === "Review unavailable"; });
    var fallback = failure && (d.choices || []).find(function (c) { return c.id === "architecture.accept-without-diagram"; });
    var canFallback = !!(fallback && f.act && f.act.tokens["choice:" + fallback.id + "/"]);
    if (!changed("arch", [d, review, rev, progress, reviewReady, !!accepted, draft && [draft.target, draft.revision, draft.attemptId], pendingReq, showOpen, canFallback, pending, f.screen, f.review, hasReview])) return;
    var dl = clear($("ar-facts"));
    kv(dl, "Revision", rev ? "revision " + rev : "—");
    var status = review && review.withdrawn && !d ? review.withdrawn :
      d && /^Review and Accept revision \d+/.test(d.title || "") ? d.title :
      review && review.ownerAccepted ? (progress || "Accepted by you. Applying the project contract.") :
      reviewReady ? "The architecture is ready for you to accept." :
      progress && !d ? progress :
      review && review.accepted ? "Accepted" :
      d || review ? "Proposed. Waiting for your Accept." :
      accepted ? "Accepted" : "No architecture review yet";
    kv(dl, "State", status, (d || reviewReady) && !(review && review.accepted) ? "tone-warn" : "");
    if (d) {
      kv(dl, "Proposal", [d.summary, d.changedNote].filter(Boolean).join(" · "));
      var acceptNext = d.lines.find(function (line) { return line.label === "After Accept"; });
      if (acceptNext) kv(dl, acceptNext.label, acceptNext.text);
    }
    kv(dl, "Open requests to the Marshal", String(pendingReq));
    var acts = clear($("ar-acts"));
    if (!hasReview) {
      show("ar-review", !!failure);
      show("ar-review-loading", false);
      show("ar-review-viewport", false);
      show("ar-review-full", false);
      show("ar-review-skip", false);
      var accept = $("ar-review-accept");
      accept.hidden = !failure;
      accept.disabled = true;
      accept.textContent = failure ? "Accept revision " + rev : "";
      setText("ar-review-accept-status", failure ? failure.text : "");
      var without = $("ar-review-without");
      without.hidden = !fallback;
      without.disabled = !canFallback || !!pending;
      without.onclick = function (event) {
        if (!event.isTrusted || without.disabled || without.hidden) return;
        decide(fallback, null, fallback.label, f);
      };
    }
    if (showOpen) {
      acts.appendChild(button("primary", "Show the review here", function () { decide(openChoice, null, "Show the review here"); }));
    } else if (draft && !awHasAccepted && !hasReview) {
      var draftButton = button("primary", review ? "Open architecture review" : "Draft the architecture from the code", function () {
        previewSetting(newWorkRequest(draft, {}), draftButton);
      });
      acts.appendChild(draftButton);
    }
    setText("ar-note", failure || hasReview || awHasAccepted || draft ? "" : reviewReady && !showOpen ? "Use Open architecture review to continue reviewing this revision." :
      d ? "The review opens in this section. Accept happens in it." :
      "When the Marshal proposes a revision, its review opens in this section.");
    if (changed("arch-open", showOpen)) awRevision();
    var parts = d ? d.nodes : [];
    show("ar-parts", parts.length > 0);
    var ol = clear($("ar-nodes"));
    parts.forEach(function (n) {
      var li = el("li", n.changed ? "changed" : "", n.name);
      if (n.sub) li.appendChild(el("small", "", n.sub));
      if (n.changed) li.appendChild(el("small", "tone-info", "changed by this goal"));
      ol.appendChild(li);
    });
    var links = d && d.links ? d.links : [];
    links.forEach(function (k) {
      if (!parts[k.from] || !parts[k.to]) return;
      ol.appendChild(el("li", "link" + (k.changed ? " changed" : ""), parts[k.from].name + (k.both ? " ⇄ " : " → ") + parts[k.to].name + (k.changed ? " (changed)" : "")));
    });
  }

  // ---- Team ------------------------------------------------------------------
  // A window is named by its length in plain units: 5h, weekly, 30d; never a count of minutes.
  function humaneWindow(label) {
    var w = String(label || ""), m = /^(\d+)m$/.exec(w);
    if (m) {
      var n = +m[1];
      w = n === 10080 ? "weekly" : n >= 1440 && n % 1440 === 0 ? n / 1440 + "d" : n >= 60 && n % 60 === 0 ? n / 60 + "h" : w;
    }
    return w === "wk" ? "weekly" : w;
  }
  var windowName = { "5h": "5-hour window", "weekly": "Weekly window", "30d": "30-day window" };
  function windowTitle(label) {
    var w = humaneWindow(label), m = /^(\d+)([hd])$/.exec(w);
    return windowName[w] || (m ? m[1] + "-" + (m[2] === "h" ? "hour" : "day") + " window" : w);
  }
  var windowRank = { "5h": 1, weekly: 2, "30d": 3 };
  // headerWords is one provider's windows on one line: "5h 58% · weekly 71% left".
  function headerWords(main, best, now) {
    var rows = (main.rows || []).filter(function (r) {
      return !r.otherModel && limitPercent(r, now) >= 0;
    });
    var family = best.row.family || "";
    var same = rows.filter(function (r) { return (r.family || "") === family; });
    var byWindow = {};
    same.forEach(function (r) {
      var w = humaneWindow(r.window);
      if (!w) return;
      if (!byWindow[w] || limitPercent(r, now) < limitPercent(byWindow[w], now)) byWindow[w] = r;
    });
    var names = Object.keys(byWindow).sort(function (a, b) { return (windowRank[a] || 9) - (windowRank[b] || 9) || (a < b ? -1 : 1); });
    if (!names.length) return limitLabel(best.row) + " " + percentLeftText(best.pct);
    var text = names.map(function (w) { return w + " " + percentLeftText(limitPercent(byWindow[w], now)).replace(" left", ""); }).join(" · ") + " left";
    return (family ? family + " · " : "") + text;
  }
  function agyHeaderWords(quota, now) {
    var groups = new Map();
    (quota.rows || []).forEach(function (row) {
      if (!row.family || !row.window) return;
      var name = humaneWindow(row.window), windows = groups.get(row.family) || new Map();
      var pct = limitPercent(row, now), previous = windows.get(name);
      if (!previous || pct >= 0 && (previous.pct < 0 || pct < previous.pct)) {
        windows.set(name, { pct: pct, source: row.source });
      }
      groups.set(row.family, windows);
    });
    return Array.from(groups, function (entry) {
      var names = Array.from(entry[1].keys()).sort(function (a, b) {
        return (windowRank[a] || 9) - (windowRank[b] || 9) || a.localeCompare(b);
      });
      return entry[0] + " · " + names.map(function (name) {
        var reading = entry[1].get(name);
        return name + " " + (reading.pct >= 0 ? percentLeftText(reading.pct) :
          reading.source === "disabled" ? "disabled" : "unknown");
      }).join(" · ");
    }).join(" | ");
  }
  var teamLimitClocks = [], headerLimitClocks = [];
  function unknownLimit(quota) {
    var row = (quota.rows || []).find(function (r) { return r.source && limitPercent(r) < 0; });
    return row ? row.source : quota.provider === "opencode" ? "limits not reported" : "Limits unknown";
  }

  function limitPercent(row, now) {
    var left = row.exactLeft == null ? row.percentLeft : row.exactLeft;
    return left >= 0 && limitExpired(row, now) ? 100 : left;
  }
  function percentLeftText(pct) {
    if (pct > 0 && pct < 0.05) return "<0.1% left";
    return (pct < 10 && !Number.isInteger(pct) ? pct.toFixed(1) : Math.floor(pct)) + "% left";
  }
  function humaneLabel(label) {
    return String(label || "").replace(/\b(\d+)m\b/g, function (all, n) { var h = humaneWindow(all); return h === all ? all : windowTitle(h); });
  }
  function limitLabel(row) {
    return humaneLabel(row.label) || [row.family, windowTitle(row.window)].filter(Boolean).join(" · ") || "Usage window";
  }
  function limitCountdown(seconds) {
    var days = Math.floor(seconds / 86400), hours = Math.floor(seconds / 3600) % 24;
    var minutes = Math.floor(seconds / 60) % 60, left = seconds % 60;
    return (days ? days + "d " : "") + (days || hours ? hours + "h " : "") +
      (days || hours || minutes ? minutes + "m " : "") + left + "s";
  }
  // Match the terminal strip's rounded time to reset.
  function resetIn(seconds) {
    if (Math.round(seconds) < 60) return Math.max(1, Math.round(seconds)) + "s";
    if (Math.round(seconds / 60) < 60) return Math.round(seconds / 60) + "m";
    if (Math.round(seconds / 3600) < 24) return Math.round(seconds / 3600) + "h";
    return Math.round(seconds / 86400) + "d";
  }
  function quotaStale(quota, now) {
    var asOf = Date.parse(quota.asOf);
    return !!(quota.stale || quota.err || now - asOf >= (quota.freshForSec || 1800) * 1000);
  }
  function limitExpired(row, now) {
    return Date.parse(row.resetsAt) <= now;
  }
  function tightestLimit(accounts, now) {
    var best;
    accounts.forEach(function (quota) {
      (quota.rows || []).forEach(function (row) {
        var pct = limitPercent(row, now);
        if (row.otherModel || !(pct >= 0)) return;
        var expired = limitExpired(row, now), reset = Date.parse(row.resetsAt) || Infinity;
        if (!best || pct < best.pct || (pct === best.pct &&
            ((best.expired && !expired) || (best.expired === expired && reset < best.reset)))) {
          best = { quota: quota, row: row, pct: pct, expired: expired, reset: reset };
        }
      });
    });
    return best;
  }
  // limitStanding is the one reading of a provider account that the header,
  // the phone summary and the Team badge share. It draws the view model's
  // headline rule (vm.ProviderLimits.Headline) on the page's clock between
  // frames: the tightest window (lowest % left) among the model groups the
  // Marshal would use, which the view model marks (a row with otherModel set
  // never decides it); whether the provider has no limit left (that window is
  // spent, or the view model says the provider is out); and whether the
  // reading is stale (labelled, never dropping a window).
  function limitStanding(main, now) {
    var best = tightestLimit([main], now);
    var stale = !!best && quotaStale(best.quota, now);
    return { best: best, stale: stale, limited: (!!best && best.pct === 0) || main.state === "out" };
  }
  // limitReached is what every surface says of a provider with no limit left:
  // the header, the phone summary and the Team badge (vm.LimitReached).
  var limitReached = "Limit reached";
  function limitReachedText(best) {
    var at = best && best.pct === 0 && Date.parse(best.row.resetsAt);
    return limitReached + (at ? " · resets at " + when(best.row.resetsAt) : "");
  }
  // spentGroups is the spent model groups the view model names with their
  // reset times ("Claude and GPT weekly spent, resets Nov 26 09:32"), said
  // even while another group has limit left; "" when there is none.
  function spentGroups(quota) { return quota && quota.state === "usable" && quota.reason || ""; }
  // Codex accounts are named by their home label.
  function accountText(quota) { return [quota.label, quota.plan, quota.provider === "codex" ? "" : quota.email].filter(Boolean).join(" · "); }
  function codexHomeText(quota) {
    if (quota.provider !== "codex" || quota.onlyAccount) return "";
    var label = quota.label || quota.account || "";
    return label && quota.dispatch ? label + " (in use)" : label;
  }
  function ageSince(at, now) {
    return now - at < 1000 ? "just now" : resetIn((now - at) / 1000) + " ago";
  }
  // dispatchAccount is the account Marshal's workers run with: the one
  // marked dispatch, else the first.
  function dispatchAccount(accounts) { return accounts.filter(function (q) { return q.dispatch; })[0] || accounts[0]; }
  function groupLimits(limits) {
    var groups = new Map();
    (limits || []).forEach(function (quota) {
      var accounts = groups.get(quota.provider) || [];
      accounts.push(quota);
      groups.set(quota.provider, accounts);
    });
    return groups;
  }
  function renderHeaderLimits(f) {
    if (!changed("header-limits", f.limits || [])) return;
    var strip = clear($("t-limits"));
    headerLimitClocks = [];
    var summary = [];
    groupLimits(f.limits).forEach(function (accounts, provider) {
      var main = dispatchAccount(accounts);
      var visible = provider === "codex" ? [main].concat(accounts.filter(function (q) { return q !== main; })) : [main];
      visible.forEach(function (quota) {
        var cell = link("#team", "", provider === "codex" ? "top-limit codex-limit" : "top-limit");
        cell.appendChild(el("b", "", provider));
        var label = provider === "codex" ? codexHomeText(quota) : quota.label;
        if (label) cell.appendChild(el("span", "account muted", label));
        if (quota.plan) cell.appendChild(el("span", "plan muted", quota.plan));
        var figure = el("span", "num");
        cell.appendChild(figure);
        // CSS places the meter before its figure.
        var meter = newBar(provider + (label ? " " + label : "") + " limit left", -1);
        cell.appendChild(meter);
        strip.appendChild(cell);
        var entry = {};
        summary.push(entry);
        headerLimitClocks.push(function (now) {
          var windows = (quota.rows || []).filter(function (row) { return limitPercent(row, now) >= 0; }).map(function (row) {
            var reading = [limitLabel(row), percentLeftText(limitPercent(row, now))];
            if (row.notStarted || limitExpired(row, now)) reading.push("not started");
            else if ((provider === "codex" || provider === "agy") && row.resetsAt) reading.push("resets " + when(row.resetsAt));
            if (provider === "codex" && row.observedAt) reading.push("reported " + when(row.observedAt));
            return reading.join(" · ");
          });
          cell.title = [accountText(quota), spentGroups(quota)].concat(windows, quota.err).filter(Boolean).join(" · ");
          var st = limitStanding(quota, now), best = st.best, stale = st.stale;
          var words = st.limited ? limitReachedText(best) : !best ? unknownLimit(quota) : headerWords(quota, best, now);
          var agyWords = provider === "agy" && agyHeaderWords(quota, now);
          if (agyWords) words = (st.limited ? words + " · " : "") + agyWords;
          var asOf = Date.parse(quota.asOf);
          var age = provider === "agy" && best && Number.isFinite(asOf) ? " · updated " + ageSince(asOf, now) : "";
          figure.textContent = words + (stale ? " · Stale" : "") + age;
          entry.tone = st.limited ? "bad" : stale ? "warn" : best ? leftTone(best.pct) : "";
          figure.className = "num " + (entry.tone ? toneClass(entry.tone) : best ? "" : "muted");
          entry.text = provider + (label ? " " + label : "") + " " +
            (agyWords ? words : st.limited ? limitReached : best ? Math.floor(best.pct) + "%" : provider === "opencode" ? words : "?") + age;
          meter.hidden = !best;
          if (best) setBar(meter, Math.max(0, Math.min(100, best.pct)), entry.tone);
        });
      });
    });
    // Phone: one summary line that opens the strip.
    headerLimitClocks.push(function () {
      $("limits-toggle").hidden = !summary.length;
      var text = clear($("lt-text"));
      summary.forEach(function (entry, i) {
        if (i) text.appendChild(document.createTextNode(" · "));
        text.appendChild(el("span", toneClass(entry.tone), entry.text));
      });
    });
    tickLimits(boardNow());
  }
  function tickLimits(now) {
    headerLimitClocks.forEach(function (update) { update(now); });
    teamLimitClocks.forEach(function (update) { update(now); });
  }
  function limitRows(quota, who) {
    var box = el("div", "quota");
    var info = el("p", "quota-info muted");
    var account = quota.provider === "codex" ? [codexHomeText(quota), quota.plan].filter(Boolean).join(" · ") :
      accountText(quota) || (quota.account && !quota.onlyAccount ? "Account " + quota.account : "");
    if (account) info.appendChild(el("span", "", account));
    if (quota.from) info.appendChild(el("span", "", quota.from));
    var stale = el("span");
    chip(stale, "Stale", "warn");
    stale.hidden = true;
    info.appendChild(stale);
    box.appendChild(info);
    if (quota.err) box.appendChild(el("p", "reason", "Limit read failed. " + quota.err));
    var ul = el("ul", "limits");
    var rows = quota.rows || [];
    rows.forEach(function (r) {
      var li = el("li"), pct = limitPercent(r), num, meter;
      var hasLabel = r.label || r.family || r.window;
      if (hasLabel) li.appendChild(el("span", "what", limitLabel(r)));
      if (pct >= 0) {
        num = li.appendChild(el("span", "num"));
        meter = li.appendChild(newBar(who + " " + limitLabel(r) + " left", pct, leftTone(pct)));
      } else {
        li.appendChild(el("span", "muted", r.source || "Limits unknown"));
      }
      var whenRow = el("span", "when");
      var resetAt = Date.parse(r.resetsAt), observedAt = Date.parse(r.observedAt || quota.asOf);
      var reset, age;
      if (r.notStarted) {
        reset = whenRow.appendChild(el("span", "", "not started"));
      } else if (Number.isFinite(resetAt)) {
        reset = el("time");
        reset.setAttribute("datetime", r.resetsAt);
        reset.title = when(r.resetsAt);
        whenRow.appendChild(reset);
      }
      if (Number.isFinite(observedAt)) {
        age = el("span");
        whenRow.appendChild(age);
      }
      if (r.durationSec) whenRow.appendChild(el("span", "", "Window " + limitCountdown(r.durationSec)));
      if (pct >= 0 && r.source && r.source !== quota.from) whenRow.appendChild(el("span", "", r.source));
      if (r.drives) whenRow.appendChild(el("span", "", "Decides dispatch"));
      if (whenRow.firstChild) li.appendChild(whenRow);
      ul.appendChild(li);
      teamLimitClocks.push(function (now) {
        paintLimitReading(r, now, num, meter, reset, resetAt);
        if (age) age.textContent = "updated " + Math.max(0, Math.floor((now - observedAt) / 1000)) + "s ago";
        li.classList.toggle("quota-stale", quotaStale(quota, now));
      });
    });
    if (!rows.length) box.appendChild(el("p", "muted", "Limits unknown"));
    else box.appendChild(ul);
    teamLimitClocks.push(function (now) {
      stale.hidden = !quotaStale(quota, now);
      info.hidden = !account && !quota.from && stale.hidden;
    });
    if (quota.readAt) info.title = "Last checked " + when(quota.readAt);
    return box;
  }
  function teamProviderFacts(worker, accounts) {
    var facts = worker.facts;
    var list = el("dl", "provider-facts");
    kv(list, "Installed", facts ? [facts.installation, facts.version].filter(Boolean).join(" · ") : worker.installed ? "Yes" : "Unknown");
    kv(list, "Signed in", facts ? [facts.signIn, facts.authSource].filter(Boolean).join(" · ") : worker.signedIn ? "Yes" : "Unknown");
    var readable = el("span"), verified = el("span");
    kv(list, "Limits readable", readable);
    kv(list, "Verified", verified);
    // Only the account workers run with counts: an extra home's figures or
    // failed read never answer for it.
    var mine = accounts.length ? [dispatchAccount(accounts)] : [];
    teamLimitClocks.push(function (now) {
      var current = mine.some(function (quota) {
        if (quotaStale(quota, now)) return false;
        return (quota.rows || []).some(function (row) { return limitPercent(row) >= 0 && !limitExpired(row, now); });
      });
      var last = tightestLimit(mine, now);
      readable.textContent = current ? "Yes" : worker.provider === "opencode" ? "limits not reported" :
        last ? "Stale" : mine.some(function (quota) { return quota.err; }) ? "Read failed" : "Unknown";
      var until = facts && Date.parse(facts.verifiedTill);
      verified.textContent = until ? now < until ? "Harness profile current" : "Harness profile expired" : "No harness verification recorded";
      if (facts && facts.verifiedAt) verified.title = "Harness verified " + when(facts.verifiedAt) + " · Expires " + when(facts.verifiedTill);
    });
    return list;
  }
  function paintLimitReading(row, now, num, meter, reset, resetAt) {
    if (num) {
      var pct = limitPercent(row, now), tone = leftTone(pct);
      num.textContent = percentLeftText(pct);
      num.className = (num.classList.contains("m-num") ? "m-num " : "") + "num " + toneClass(tone);
      setBar(meter, pct, tone);
    }
    if (reset) reset.textContent = row.notStarted || limitExpired(row, now)
      ? "not started" : "Resets in " + resetIn((resetAt - now) / 1000);
  }
  // limitMeters is the plain view of one account's limits: a name, a small
  // meter, the share left and when it resets. Sources and ages stay in Details.
  function limitMeters(quota, who) {
    var ul = el("ul", "meters");
    var rows = (quota.rows || []).filter(function (r) { return !r.otherModel && limitPercent(r) >= 0; }).slice(0, 4);
    rows.forEach(function (r) {
      var pct = limitPercent(r), li = el("li", "meter");
      li.appendChild(el("span", "m-what", limitLabel(r)));
      var num = li.appendChild(el("span", "m-num num"));
      var meter = li.appendChild(newBar(who + " " + limitLabel(r) + " left", pct, leftTone(pct)));
      var reset;
      var resetAt = Date.parse(r.resetsAt);
      if (r.notStarted) {
        reset = li.appendChild(el("span", "m-when", "not started"));
      } else if (Number.isFinite(resetAt)) {
        reset = el("time", "m-when");
        reset.setAttribute("datetime", r.resetsAt);
        reset.title = when(r.resetsAt);
        li.appendChild(reset);
      }
      ul.appendChild(li);
      teamLimitClocks.push(function (now) {
        paintLimitReading(r, now, num, meter, reset, resetAt);
        li.classList.toggle("quota-stale", quotaStale(quota, now));
      });
    });
    return rows.length ? ul : el("p", "muted m-none", unknownLimit(quota));
  }
  // providerHealth is the one line a card leads with, in plain words.
  function providerHealth(worker, accounts, extra, now) {
    var tag = worker && worker.tag || "";
    if (worker && (worker.installed === false || /not installed/.test(tag))) return { text: "Not installed", tone: "bad" };
    if (worker && (/not signed in/.test(tag) || (!tag && worker.installed && worker.signedIn === false))) return { text: "Needs sign-in", tone: "bad" };
    if (/checked on first use/.test(tag)) return { text: "Checked when a plan first uses it", tone: "" };
    var mine = accounts.length ? [dispatchAccount(accounts)] : [];
    var st = mine.length ? limitStanding(mine[0], now) : { best: null };
    if (st.limited) return { text: limitReachedText(st.best), tone: "bad" };
    if (extra && extra.out) return { text: limitReached, tone: "bad" };
    if (st.stale) return { text: "Ready · reading is stale", tone: "warn" };
    return { text: "Ready", tone: "ok" };
  }
  // teamCard draws one provider: name, role, health, the model, small meters,
  // problems in amber, and everything technical behind "Details".
  // As the terminal says it: a Codex chat on its default model is marked so.
  function marshalModelWords(model, defaulted) {
    if (!defaulted) return model;
    return model ? model + " (default)" : "Codex default (model unknown)";
  }
  // withLinks writes text into node; a web address in it can be opened.
  function withLinks(node, text) {
    String(text || "").split(/(https:\/\/[^\s<>"]+)/).forEach(function (part, i) {
      if (!part) return;
      if (i % 2 === 0) { node.appendChild(document.createTextNode(part)); return; }
      var a = el("a", "", part);
      a.href = part; a.target = "_blank"; a.rel = "noopener noreferrer";
      node.appendChild(a);
    });
    return node;
  }
  function teamCard(o) {
    var li = el("li", "tcard"), head = el("div", "tc-head");
    head.appendChild(el("b", "", (o.glyph ? o.glyph + " " : "") + o.name));
    head.appendChild(el("span", "tc-role", o.role));
    var health = el("span"); head.appendChild(health);
    li.appendChild(head);
    var sub = [o.model, o.effort && o.effort + " effort"].filter(Boolean).join(" · ");
    if (sub) li.appendChild(el("p", "tc-model", sub));
    var extras = [o.tag, o.doing && cap(o.doing)].filter(Boolean).join(" · ");
    if (extras) li.appendChild(el("p", "muted tc-doing", extras));
    var disp = dispatchAccount(o.accounts);
    var ordered = disp ? [disp].concat(o.accounts.filter(function (quota) { return quota !== disp; })) : [];
    if (ordered.length && disp.provider === "codex") {
      ordered.forEach(function (quota) {
        var heading = [codexHomeText(quota), quota.plan].filter(Boolean).join(" · ");
        if (heading) li.appendChild(el("p", "quota-info muted", heading));
        li.appendChild(limitMeters(quota, o.name));
      });
    } else {
      li.appendChild(limitMeters(disp || { provider: o.name, rows: o.fallbackRows || [] }, o.name));
    }
    if (o.contextPct >= 0) {
      var cl = el("ul", "meters"), ci = el("li", "meter");
      ci.appendChild(el("span", "m-what", "Context used"));
      ci.appendChild(el("span", "m-num num", o.contextPct + "%" + (o.contextWindow ? " of " + compact(o.contextWindow) : "") + (o.contextUsed ? " · " + compact(o.contextUsed) + " used" : "")));
      ci.appendChild(newBar("Marshal context used", o.contextPct, o.contextPct >= 85 ? "bad" : o.contextPct >= 65 ? "warn" : ""));
      cl.appendChild(ci); li.appendChild(cl);
    }
    (o.problems || []).forEach(function (p) { li.appendChild(withLinks(el("p", "reason"), p)); });
    var det = el("details", "tc-details");
    det.appendChild(el("summary", "", "Details"));
    if (o.facts) det.appendChild(o.facts);
    if (disp && (disp.state === "usable" || disp.state === "out")) {
      var dp = el("p", "muted"), why = [disp.model && "runs " + disp.model, webHint(disp.reason)].filter(Boolean).join(" · ");
      dp.textContent = cap(disp.state) + (why ? " · " + why : "");
      det.appendChild(dp);
    }
    (o.detailRows || []).forEach(function (n) { det.appendChild(n); });
    ordered.forEach(function (quota) { det.appendChild(limitRows(quota, o.name)); });
    li.appendChild(det);
    teamLimitClocks.push(function (now) {
      var h = providerHealth(o.worker, o.accounts, o.extra, now);
      chip(health, h.text, h.tone);
    });
    return li;
  }
  function teamWorkerCard(w, accounts) {
    var disp = accounts.length ? dispatchAccount(accounts) : undefined;
    var problems = [];
    // The limits reason may add the spent model groups to the worker's own.
    var same = !!(disp && disp.reason && w.reason && disp.reason.indexOf(w.reason) === 0);
    if (w.reason && !same) problems.push("⚠ " + webHint(w.reason));
    if (disp && disp.reason && disp.state !== "out" && (same || !w.reason || disp.state === "usable")) problems.push(webHint(disp.reason));
    var tag = w.tag && !/^(not installed|not signed in|checked on first use)$/.test(w.tag) ? w.tag.replace(/^(\d+) lanes?$/, function (all, n) { return plural(+n, "worker") + " running"; }) : "";
    return teamCard({ name: w.provider, glyph: w.glyph, role: "Worker", model: disp && disp.model, tag: tag, accounts: accounts,
      worker: w, problems: problems, facts: teamProviderFacts(w, accounts) });
  }
  function renderTeam(f) {
    var m = f.marshal;
    if (!changed("team", [m, f.workers, f.limits, f.lanes.limits, f.ready, f.chat, Math.floor(Date.now() / 60000)])) return;
    var limitsOf = groupLimits(f.limits);
    teamLimitClocks = [];
    var ul = clear($("team-cards"));
    setText("team-sum", f.workers.length ? plural(f.workers.length, "provider") : "");
    if (m.provider) {
      var rows = [];
      if (m.limit5hPct >= 0) rows.push({ family: m.model, window: "5h", percentLeft: m.limit5hPct });
      if (m.weeklyPct >= 0) rows.push({ family: m.model, window: "weekly", percentLeft: m.weeklyPct });
      var marshalLimits = limitsOf.get(m.provider) || [];
      var marshalWorker = f.workers.find(function (w) { return w.provider === m.provider; });
      var bound = m.chatBound || f.chat.bound;
      var detail = [];
      if (m.inputKnown) detail.push(el("p", "muted", m.inputClear ? "The Marshal's chat box is empty, so the Board can send now" : "The Marshal's chat box holds text you have not sent: the Board waits before it sends"));
      detail.push(el("p", "muted", bound ? "Connected to the Marshal's chat" + (f.chat.restarts ? " · restarted " + plural(f.chat.restarts, "time") : "") : "Not connected to the Marshal's chat"));
      var card = teamCard({ name: m.provider, role: "Marshal", model: marshalModelWords(m.model, m.modelDefault), effort: m.effort, doing: m.doing, accounts: marshalLimits, fallbackRows: rows,
        worker: marshalWorker, extra: { out: m.limit5hPct === 0 || m.weeklyPct === 0 }, contextPct: m.contextPct, contextWindow: m.contextWindow, contextUsed: m.contextUsed, tag: m.inUse ? "In use" : "Idle",
        problems: (bound ? [] : ["⚠ Not connected to the Marshal's chat"]).concat(spentGroups(marshalLimits.length ? dispatchAccount(marshalLimits) : null) || []),
        facts: marshalWorker ? teamProviderFacts(marshalWorker, marshalLimits) : null, detailRows: detail });
      ul.appendChild(card);
    }
    f.workers.forEach(function (w) { ul.appendChild(teamWorkerCard(w, limitsOf.get(w.provider) || [])); });
    if (!ul.firstChild) {
      var e = el("li", "empty");
      e.appendChild(el("b", "", "No provider reported yet"));
      e.appendChild(el("span", "", "The team appears once the Board has checked which providers are installed and signed in."));
      ul.appendChild(e);
    }
    tickLimits(boardNow());
    var dl = clear($("tm-defaults"));
    kv(dl, "Lane caps", f.lanes.limits ? f.lanes.limits.replace(/^limit /, "") : "");
    f.ready.defaults.forEach(function (d) { kv(dl, cap(d.name), d.value); });
    show("tm-rules", !!dl.firstChild);
    var r = f.ready;
    show("tm-ready", r.checks.length > 0);
    setText("r-count", r.total ? "· " + r.ready + " of " + r.total + " ready" : "");
    var cl2 = clear($("r-checks"));
    var marks = { ok: ["✓ ok", "ok"], warn: ["! check", "warn"], bad: ["✗ fix", "bad"] };
    r.checks.forEach(function (c) {
      var mk = marks[c.mark] || ["·", ""];
      var li = el("li");
      var ch = el("span"); chip(ch, mk[0], mk[1]); li.appendChild(ch);
      li.appendChild(el("b", "", c.label));
      li.appendChild(el("span", "", webHint(c.text)));
      li.appendChild(el("span", "muted", c.tag));
      if (c.hint) li.appendChild(el("span", "hint", webHint(c.hint)));
      cl2.appendChild(li);
    });
    setText("r-checked", r.checked ? "Checked " + when(r.checked) + ". A provider is checked by itself when a plan first uses it." : "");
  }

  // ---- Activity ------------------------------------------------------------------
  var tab = "all";
  function renderActivity(f) {
    // Requests that expired or were refused are told in Activity too, in
    // plain words.
    var settled = f.requests.filter(function (r) { return r.answer === "expired" || r.answer === "decline"; }).map(function (r) {
      return { at: r.sent, kind: "request", tone: "warn", count: 0,
        text: "The request to " + plainText(r.what) + (r.answer === "expired" ? " expired before it was answered" : " was refused") };
    });
    var all = f.activity.concat(settled).sort(function (a, b) { return (parse(b.at) || 0) - (parse(a.at) || 0); });
    if (changed("activity", all)) {
      var box = clear($("act-groups")), group = null, key = "";
      all.forEach(function (e) {
        var k = dayName(e.at);
        if (k !== key) {
          key = k;
          var g = el("section", "group");
          g.appendChild(el("h3", "", k));
          group = el("ol", "events");
          g.appendChild(group);
          box.appendChild(g);
        }
        group.appendChild(eventRow(e));
      });
      show("act-empty", all.length === 0);
    }
    if (changed("steps", [f.steps.items, f.steps.model])) {
      setText("st-model", f.steps.model ? "Model: " + f.steps.model : "");
      var ol = clear($("st-rows"));
      f.steps.items.forEach(function (x) {
        ol.appendChild(eventRow({ at: x.at, kind: x.kind, text: x.text, tone: "info" }));
      });
      show("st-empty", f.steps.items.length === 0);
    }
    setText("st-quiet", f.steps.quietSec ? "Last tool call " + dur(f.steps.quietSec + since()) + " ago" : "");
    if (changed("requests", f.requests)) {
      var tb = clear($("rq-rows"));
      f.requests.forEach(function (r) {
        var tr = el("tr");
        tr.appendChild(el("td", "num", hm(r.sent)));
        tr.appendChild(el("td", "", plainText(r.what)));
        var td = el("td"), c = el("span");
        var words = { allow: "allowed", decline: "refused", expired: "expired before it was answered", pending: "waiting for an answer" };
        chip(c, words[r.answer] || r.answer || "–", r.tone || (r.answer === "pending" || r.answer === "expired" ? "warn" : ""));
        td.appendChild(c);
        tr.appendChild(td);
        tr.appendChild(el("td", "num", r.latencySec ? dur(r.latencySec) : "–"));
        tb.appendChild(tr);
      });
      show("rq-empty", f.requests.length === 0);
      $("rq-rows").closest(".tablewrap").hidden = f.requests.length === 0;
    }
    var c = f.chat, notes = [];
    if (c.stage === "failed") notes.push("Marshal chat failed: " + (c.error || "") + " · Send a message to retry");
    if (c.answered) notes.push(plural(c.answered, "request") + " answered");
    if (c.resent) notes.push(c.resent + " resent");
    if (c.restarts) notes.push(plural(c.restarts, "chat restart") + (c.reboundAt ? ", rebound " + hm(c.reboundAt) : ""));
    setText("rq-chat", notes.join(" · "));
  }
  function selectTab(name, focus) {
    tab = name;
    [["all", "tab-all", "tp-all"], ["steps", "tab-steps", "tp-steps"], ["req", "tab-req", "tp-req"]].forEach(function (x) {
      var on = x[0] === name;
      $(x[1]).setAttribute("aria-selected", String(on));
      $(x[1]).tabIndex = on ? 0 : -1;
      $(x[2]).hidden = !on;
      if (on && focus) $(x[1]).focus();
    });
  }

  // ---- Memory ------------------------------------------------------------------
  // The owner's project memory: read through GET /api/memory and
  // /api/memory/record, changed only through the previewed and confirmed
  // memory/* commands. Record text is untrusted: it is written with
  // textContent only.
  var memCategories = ["decision", "requirement", "preference", "architecture", "done", "note"];
  var memState = { category: "", view: "active", q: "", entries: [], next: "", counts: null, selected: "", record: null, shown: false, seq: 0, recordSeq: 0, timer: null };
  var memLabels = { confirm: "Confirm as owner memory", edit: "Edit", reject: "Reject", tombstone: "Tombstone" };
  var memChurn = "Changing confirmed memory makes the accepted project contract out of date; the Marshal resubmits it and you accept it again before work continues.";
  var memBodyMax = 16384, memTitleMax = 256, memReasonMax = 2000;
  function memBytes(text) { return new TextEncoder().encode(String(text || "")).length; }
  function memStatus(e) {
    if (e.lifecycle === "candidate") return { text: "Proposed", tone: "info" };
    if (e.lifecycle === "durable" || e.lifecycle === "verified") {
      if (e.authority === "operator" || e.authority === "policy") return { text: "Confirmed by you", tone: "ok" };
      return { text: "Awaiting your confirmation", tone: "warn" };
    }
    return { text: cap(e.lifecycle || "unknown"), tone: "muted" };
  }
  function memBadge(text, tone) { var b = el("span", "chip mem-badge" + (tone ? " " + toneClass(tone) : ""), text); return b; }
  function memCapability(op) {
    return ((frame && frame.settingsActions || {}).capabilities || []).find(function (c) { return c.target.kind === "memory" && c.target.id === "project" && c.op === op; });
  }
  function memQuery(after) {
    var p = ["view=" + encodeURIComponent(memState.view), "limit=25"];
    if (memState.category) p.push("category=" + encodeURIComponent(memState.category));
    if (memState.q) p.push("q=" + encodeURIComponent(memState.q));
    if (after) p.push("after=" + encodeURIComponent(after));
    return "/api/memory?" + p.join("&");
  }
  function memLoad(more) {
    var seq = ++memState.seq;
    setText("mem-notice", more ? "Reading more…" : "Reading project memory…");
    return evGet(memQuery(more ? memState.next : "")).then(function (r) {
      if (seq !== memState.seq) return;
      if (!r.ok) {
        setText("mem-notice", r.code === 503 ? "Project memory is not available in this session." : r.code === 401 ? "This Board session has expired; open a new link." : "Project memory could not be read.");
        return;
      }
      setText("mem-notice", "");
      memState.entries = more ? memState.entries.concat(r.d.entries || []) : (r.d.entries || []);
      memState.next = r.d.next || "";
      memState.counts = r.d.counts || null;
      memDrawCounts(); memDrawList();
      // Wide screens show a record beside the list at once; a phone shows the list first.
      var inList = memState.entries.some(function (e) { return e.id === memState.selected; });
      if (!more && memState.entries.length && !inList && window.matchMedia("(min-width: 1001px)").matches) memOpen(memState.entries[0].id, false);
      if (!memState.entries.length) { memState.selected = ""; memState.record = null; memDrawRecord(); }
    }).catch(function () { if (seq === memState.seq) setText("mem-notice", "Project memory could not be read."); });
  }
  function memDrawCounts() {
    var c = memState.counts;
    var counts = clear($("mem-counts")), nav = $("n-memory");
    var awaiting = c && c.awaiting_confirmation || 0;
    setText("n-memory-count", awaiting ? String(awaiting) : "");
    nav.querySelector(".dot").hidden = !awaiting;
    if (awaiting) nav.setAttribute("aria-label", "Memory, " + plural(awaiting, "record") + " awaiting confirmation");
    else nav.removeAttribute("aria-label");
    if (!c) { show("mem-warn", false); return; }
    counts.appendChild(memBadge((c.confirmed || 0) + " confirmed", "ok"));
    counts.appendChild(memBadge(awaiting + " awaiting confirmation", awaiting ? "warn" : ""));
    counts.appendChild(memBadge((c.candidates || 0) + " proposed"));
    if (c.mandatory) counts.appendChild(memBadge("~" + c.mandatory.percent + "% of plan memory limit"));
    var warn = (c.warnings || []).concat(c.problems || []);
    setText("mem-warn", warn.join(" "));
    show("mem-warn", warn.length > 0);
    var cats = clear($("mem-cats"));
    [""].concat(memCategories).forEach(function (name) {
      var b = el("button", "", name ? cap(name) : "All"); b.type = "button";
      b.setAttribute("aria-pressed", String(memState.category === name));
      var n = name ? ((c.by_category || {})[name] || 0) : null;
      if (n !== null) b.appendChild(el("span", "n", String(n)));
      b.onclick = function () { memState.category = name; memLoad(false); };
      cats.appendChild(b);
    });
  }
  // memBare: the empty state hides the search; one record (listed or counted) brings it back.
  function memBare(counts, entries) {
    return !!(counts && counts.healthy && counts.total === 0) && entries.length === 0;
  }
  function memDrawList() {
    var list = clear($("mem-list"));
    memState.entries.forEach(function (e) {
      var li = el("li", "mem-row" + (e.id === memState.selected ? " sel" : ""));
      var b = el("button", "mem-open"); b.type = "button";
      b.setAttribute("aria-label", "Open " + e.id + ": " + e.title);
      if (e.id === memState.selected) b.setAttribute("aria-current", "true");
      var head = el("span", "mem-head");
      head.appendChild(el("b", "", e.title || e.id));
      var st = memStatus(e);
      head.appendChild(memBadge(e.category || "note"));
      head.appendChild(memBadge(st.text, st.tone));
      if (e.mandatory) head.appendChild(memBadge("mandatory", "vio"));
      b.appendChild(head);
      if (e.snippet) b.appendChild(el("span", "mem-snip muted", e.snippet));
      if (e.corrects) b.appendChild(el("span", "mem-snip", "Correction of " + e.corrects + ": confirming it replaces that rule."));
      b.appendChild(el("span", "faint", e.id + " · " + ago(e.updatedAt)));
      b.onclick = function () { memOpen(e.id, true); };
      li.appendChild(b); list.appendChild(li);
    });
    var none = memState.counts && memState.counts.healthy && memState.counts.total === 0, empty = clear($("mem-empty"));
    if (none) {
      empty.appendChild(el("b", "", "No memory yet"));
      empty.appendChild(el("span", "", "Memory is what Marshal keeps about this project: decisions, requirements and preferences. The Marshal and its workers propose records during a run. You read each one here and confirm or reject it. Workers get your confirmed decisions, requirements and preferences in their brief."));
    } else empty.textContent = "No memory matches this view. Try another category or view, or clear the search.";
    show("mem-empty", memState.entries.length === 0);
    $("s-memory").classList.toggle("mem-bare", memBare(memState.counts, memState.entries));
    show("mem-prompt", memState.entries.length > 0);
    show("mem-more", !!memState.next);
  }
  function memOpen(id, focus) {
    var seq = ++memState.recordSeq;
    memState.selected = id;
    if (focus) $("s-memory").classList.toggle("detail-open", true);
    if (memState.record && memState.record.id !== id) {
      memState.record = null;
      memDrawRecord();
    }
    memDrawList();
    setText("mem-notice", "Reading " + id + "…");
    return evGet("/api/memory/record?id=" + encodeURIComponent(id)).then(function (r) {
      if (seq !== memState.recordSeq) return;
      if (!r.ok) { setText("mem-notice", r.code === 404 ? id + " is gone or not visible to you." : "The record could not be read."); memState.record = null; show("mem-detail", false); return; }
      setText("mem-notice", "");
      memState.record = r.d;
      memDrawRecord();
      if (focus && route.name === "memory") {
        $("mem-title").focus({ preventScroll: true });
        if (window.matchMedia("(max-width: 1000px)").matches) $("mem-detail").scrollIntoView({ block: "start" });
      }
    }).catch(function () { if (seq === memState.recordSeq) setText("mem-notice", "The record could not be read."); });
  }
  function memDrawRecord() {
    var rec = memState.record;
    show("mem-detail", !!rec);
    if (!rec) return;
    setText("mem-title", rec.title || rec.id);
    var badges = clear($("mem-badges")), st = memStatus(rec);
    badges.appendChild(memBadge(rec.category || "note"));
    badges.appendChild(memBadge(st.text, st.tone));
    if (rec.mandatory) badges.appendChild(memBadge("mandatory" + (rec.mandatoryClass ? " · " + rec.mandatoryClass : ""), "vio"));
    badges.appendChild(el("span", "faint", " " + rec.id + " · revision " + rec.revision + " · " + plural(rec.bodyBytes || memBytes(rec.body), "byte")));
    $("mem-body").textContent = rec.body || "";
    var dl = clear($("mem-prov"));
    kv(dl, "Source", [rec.sourceKind, rec.sourceReference].filter(Boolean).join(" · "));
    kv(dl, "Provider", rec.provider);
    kv(dl, "Session", rec.sessionId);
    kv(dl, "Run", rec.runId);
    kv(dl, "Commit", [rec.headCommit, rec.branchName].filter(Boolean).join(" · "));
    kv(dl, "Created", when(rec.createdAt));
    kv(dl, "Observed", when(rec.observedAt));
    kv(dl, "Verified", when(rec.lastVerifiedAt));
    kv(dl, "Confirmed by", rec.confirmedBy);
    kv(dl, "Evidence", plural(rec.evidenceCount || 0, "reference"));
    kv(dl, "Supersedes", (rec.supersedes || []).join(", "));
    kv(dl, "Superseded by", (rec.supersededBy || []).join(", "));
    kv(dl, "Tombstone reason", rec.tombstoneReason);
    var acts = clear($("mem-acts"));
    clear($("mem-form"));
    (rec.actions || []).forEach(function (op) {
      var c = memCapability("memory/" + op);
      if (!c) return;
      var b = el("button", op === "reject" || op === "tombstone" ? "ghost danger" : "ghost", memLabels[op] || op); b.type = "button";
      b.onclick = function () { memForm(op, c, rec); };
      acts.appendChild(b);
    });
    if (!acts.firstChild && (rec.actions || []).length) acts.appendChild(el("p", "muted", "Changing memory needs the local owner's authority, which this Board session does not have."));
  }
  // memBindingHint says which confirmed categories reach workers as binding
  // memory, before the owner confirms or edits.
  var memBindingHint = "Workers get decisions, requirements and preferences in their brief as binding owner memory. A confirmed note, done item or architecture record is not sent to them that way; choose decision, requirement or preference to bind workers.";
  function memCategorySelect(current, label) {
    var sel = el("select"); sel.setAttribute("aria-label", label);
    var keep = el("option", "", "Keep " + (current || "note")); keep.value = ""; sel.appendChild(keep);
    memCategories.forEach(function (name) { if (name === current) return; var o = el("option", "", cap(name)); o.value = name; sel.appendChild(o); });
    return sel;
  }
  // memoryRequest is the bound memory/* command for one record: the record's
  // revision and digest are its compare-and-set.
  function memoryRequest(c, rec, extra) {
    var body = newSettingRequest(c, "");
    body.payload = Object.assign({ key: rec.id, memoryRevision: rec.revision, memoryDigest: rec.contentDigest }, extra);
    Object.keys(body.payload).forEach(function (k) { if (body.payload[k] === "" || body.payload[k] === undefined) delete body.payload[k]; });
    return body;
  }
  function memoryConfirm(c, rec, category, rationale, button) {
    previewSetting(memoryRequest(c, rec, { category: category, reason: rationale }), button);
  }
  function memForm(op, c, rec) {
    var form = clear($("mem-form")), confirmed = memState.counts && memState.counts.confirmed > 0;
    clear($("memory-confirm"));
    form.appendChild(el("h3", "lbl", memLabels[op] || op));
    if ((rec.mandatory || confirmed) && op !== "reject") form.appendChild(el("p", "tone-warn", memChurn));
    var go = el("button", "", "Preview"); go.type = "button";
    if (op === "confirm" || op === "edit") form.appendChild(el("p", "muted", memBindingHint));
    if (op === "confirm") {
      var cat = memCategorySelect(rec.category, "Category"); form.appendChild(cat);
      var why = el("input"); why.placeholder = "Why (optional)"; why.maxLength = memReasonMax; why.setAttribute("aria-label", "Confirm rationale"); form.appendChild(why);
      go.onclick = function () { memoryConfirm(c, rec, cat.value, why.value.trim(), go); };
    } else if (op === "edit") {
      var title = el("input"); title.value = rec.title || ""; title.maxLength = memTitleMax; title.setAttribute("aria-label", "Title"); form.appendChild(title);
      var text = el("textarea"); text.value = rec.body || ""; text.maxLength = memBodyMax; text.rows = 12; text.setAttribute("aria-label", "Body"); form.appendChild(text);
      var counter = el("p", "faint");
      var count = function () {
        var n = memBytes(text.value), t = memBytes(title.value);
        counter.textContent = n + " / " + memBodyMax + " bytes" + (t > memTitleMax ? " · title too long" : "");
        counter.className = n > memBodyMax || t > memTitleMax ? "tone-bad" : "faint";
        go.disabled = n > memBodyMax || t > memTitleMax || !text.value.trim() || !title.value.trim();
      };
      text.oninput = count; title.oninput = count;
      form.appendChild(counter);
      var ecat = memCategorySelect(rec.category, "Category"); form.appendChild(ecat);
      var ewhy = el("input"); ewhy.placeholder = "Why (optional)"; ewhy.maxLength = memReasonMax; ewhy.setAttribute("aria-label", "Edit rationale"); form.appendChild(ewhy);
      form.appendChild(el("p", "muted", "An edit saves a new owner-confirmed record that supersedes " + rec.id + "."));
      go.onclick = function () { previewSetting(memoryRequest(c, rec, { title: title.value.trim(), body: text.value.trim(), category: ecat.value, reason: ewhy.value.trim() }), go); };
      count();
    } else {
      var reason = el("input"); reason.maxLength = memReasonMax;
      reason.placeholder = op === "tombstone" ? "Reason (required)" : "Reason (optional)";
      reason.setAttribute("aria-label", op === "tombstone" ? "Tombstone reason" : "Reject reason"); form.appendChild(reason);
      go.onclick = function () {
        if (op === "tombstone" && !reason.value.trim()) { feedback("bad", "Say why this memory is tombstoned."); return; }
        previewSetting(memoryRequest(c, rec, { reason: reason.value.trim() }), go);
      };
    }
    form.appendChild(go);
  }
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
  // memAfterReceipt shows an applied memory command's answer (the contract
  // notice) and reads the list and the open record again; after an edit the
  // old record shows the one that superseded it.
  function memAfterReceipt(r) {
    if (r.status !== "applied") return;
    var panel = $("memory-confirm");
    if (r.result) panel.appendChild(el("p", "tone-ok", r.result));
    clear($("mem-form"));
    memLoad(false);
    if (memState.selected) memOpen(memState.selected);
  }
  function renderMemory(f) {
    // Read again each time the tab opens; a closed tab reads nothing.
    if (route.name !== "memory") { memState.shown = false; $("s-memory").classList.toggle("detail-open", false); return; }
    if (!memState.shown) { memState.shown = true; memLoad(false); }
    var caps = ((f.settingsActions || {}).capabilities || []).filter(function (c) { return c.target.kind === "memory"; }).map(function (c) { return c.op; });
    if (changed("memory-caps", caps) && memState.record) memDrawRecord();
  }
  $("mem-view").onchange = function () { memState.view = this.value; memLoad(false); };
  $("mem-search").oninput = function () {
    var v = this.value;
    clearTimeout(memState.timer);
    memState.timer = setTimeout(function () { memState.q = v.trim(); memLoad(false); }, 300);
  };
  $("mem-more").onclick = function () { memLoad(true); };
  $("mem-back").onclick = function () { $("s-memory").classList.toggle("detail-open", false); var open = document.querySelector(".mem-row.sel .mem-open"); if (open && open.focus) open.focus(); };
  $("mem-reload").onclick = function () { memLoad(false); if (memState.selected) memOpen(memState.selected); };
  // ---- end Memory --------------------------------------------------------------

  // ---- Settings ------------------------------------------------------------------
  // The server sends a key, its value and a capability that lists the allowed
  // values. The names, one-line meanings and groups below are the Board's own
  // wording of docs/configuration.md; a key not listed falls under Advanced with
  // its raw name, so a new catalogue key never disappears.
  var SETTING_GROUPS = [
    { id: "mode", title: "Work mode and control", blurb: "How much Marshal does by itself and what waits for you." },
    { id: "providers", title: "Providers and workers", blurb: "The model and effort the Marshal and each provider's workers start with, chosen together." },
    { id: "review", title: "Review and checks", blurb: "Who checks the work before it counts as done." },
    { id: "architecture", title: "Architecture", blurb: "How the accepted architecture is held to at delivery." },
    { id: "limits", title: "Limits", blurb: "How often a task may go back to its worker." },
    { id: "advanced", title: "Advanced", blurb: "Which providers may take work and how many run at once, the failover order, timing and recovery. The defaults suit most projects." },
    { id: "build", title: "Fixed in this build", blurb: "Set by the edition you run. They cannot be changed here." }
  ];
  var PROVIDER_NAMES = { codex: "Codex", claude: "Claude", agy: "Antigravity (agy)", opencode: "OpenCode" };
  function providerSetting(p, kind) {
    var name = PROVIDER_NAMES[p];
    if (kind === "enabled") return { g: "providers", label: "Use " + name, help: "Whether Marshal gives new work to " + name + ". Running workers finish first.", opts: { on: ["On", "Marshal may give work to " + name + "."], off: ["Off", "No new work goes to " + name + "."] } };
    return { g: "providers", label: name + " workers at once", help: "The most simultaneous " + name + " workers. 0 uses the default limit." };
  }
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
    "codex-home": { g: "providers", label: "Codex account", help: "Which Codex account new Codex work uses." },
    "claude-chat-services": { g: "providers", label: "Your Claude services in the Marshal chat" },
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
  function settingOption(meta, value) {
    var o = meta.opts && meta.opts[value];
    return o ? { label: o[0], meaning: o[1] || "" } : { label: String(value), meaning: "" };
  }
  // The current value in words: the option's name, or the number with its unit.
  function settingWords(row, meta, value) {
    if (value === "" || value === undefined) return "Default";
    // A pair's effective and next values are already words (mergeChoiceRows); its configured and staged values are "<model> <effort>".
    if (meta.pair) return row.effectiveWords && (value === row.effective || value === row.next) ? value : pairWords(value);
    if (meta.opts) return settingOption(meta, value).label;
    if (meta.zero && String(value) === "0") return meta.zero;
    return value + (row.units ? " " + row.units : "");
  }
  function settingKind(row, capability) {
    if (/-choice$/.test(row.key)) return "pair";
    var vals = capability && capability.values || [];
    if (vals.length === 2 && vals.indexOf("on") >= 0 && vals.indexOf("off") >= 0) return "switch";
    if (vals.length >= 2 && vals.length <= 4) return "seg";
    if (vals.length > 4) return "select";
    return "text";
  }
  var settingStaged = {};   // key -> value the owner chose and has not applied
  var invalidMarshalModel = null;   // keep the unsaved input across settings refreshes
  var invalidPairs = {};   // key -> {m, e}: a model-and-effort entry that was refused, kept across refreshes
  var settingUi = { filter: "", applying: false, reviewing: false, status: "", tone: "", active: "mode", flash: "" };
  function settingDirty() { return Object.keys(settingStaged); }
  // The Marshal's own model and effort are names, not numbers.
  function settingIsName(row) { return row.key === "marshal-model" || row.key === "marshal-effort" || /-choice$/.test(row.key); }
  function workerGrant(key) { return key === "worker-allow-commands" || key === "worker-read-dirs"; }
  function validSettingText(row, value) {
    if (workerGrant(row.key)) return true; // The server checks the list and local paths during preview.
    if (row.key === "failover-order" || row.key === "worker-stall-minutes") return true;
    if (settingIsName(row)) return /^[A-Za-z0-9][A-Za-z0-9._:\/\[\]-]{0,127}$/.test(value);
    return /^\d+$/.test(value);
  }
  function stageSetting(row, value) {
    if (value === row.value) delete settingStaged[row.key]; else settingStaged[row.key] = value;
    settingUi.reviewing = false; settingUi.status = ""; settingUi.tone = "";
    syncSettingRow(row.key); syncSettingBar();
  }
  var settingRows = {};   // key -> {row, meta, node, capability, kind}
  var settingApplied = {};   // key -> {value, at}: the value the server confirmed, shown until a frame carries it
  function renderSettingControl(entry, host) {
    var row = entry.row, meta = entry.meta, cap_ = entry.capability, kind = entry.kind;
    var current = settingStaged[row.key] !== undefined ? settingStaged[row.key] : row.value;
    var label = meta.label;
    var set = function (v) { stageSetting(row, v); };
    if (kind === "seg") {
      var seg = el("div", "seg wide"); seg.setAttribute("role", "group"); seg.setAttribute("aria-label", label);
      cap_.values.forEach(function (v) {
        var o = settingOption(meta, v);
        var b = el("button", "", o.label); b.type = "button"; b.setAttribute("aria-pressed", String(v === current));
        if (o.meaning) b.title = o.meaning;
        b.dataset.value = v; b.onclick = function () { set(v); };
        seg.appendChild(b);
      });
      host.appendChild(seg);
    } else if (kind === "switch") {
      var on = current === "on";
      var sw = el("button", "switch"); sw.type = "button"; sw.setAttribute("role", "switch"); sw.setAttribute("aria-checked", String(on)); sw.setAttribute("aria-label", label);
      sw.appendChild(el("span", "knob"));
      sw.onclick = function () { set(on ? "off" : "on"); };
      host.appendChild(sw);
      host.appendChild(el("span", "switch-word", on ? "On" : "Off"));
    } else if (kind === "select") {
      var sel = el("select"); sel.setAttribute("aria-label", label);
      cap_.values.forEach(function (v) { var o = settingOption(meta, v); var opt = el("option", "", o.label); opt.value = v; sel.appendChild(opt); });
      sel.value = current;
      sel.onchange = function () { set(sel.value); };
      host.appendChild(sel);
    } else if (kind === "pair") {
      // One choice, two fields: the model and its effort are staged as ONE value
      // ("<model> <effort>"), so Apply sends one request that saves both or neither.
      var halves = String(current).split(/\s+/), kept = invalidPairs[row.key];
      var pwrap = el("div", "numfield pairfield");
      var mIn = el("input"); mIn.type = "text"; mIn.setAttribute("aria-label", label + ": model"); mIn.placeholder = "model"; mIn.value = kept ? kept.m : (halves[0] || "");
      var eIn = el("input"); eIn.type = "text"; eIn.setAttribute("aria-label", label + ": effort"); eIn.placeholder = "effort"; eIn.value = kept ? kept.e : (halves[1] || "");
      var efforts = el("datalist"); efforts.id = "efforts-" + row.key;
      // The Marshal's own choice has no "none": default returns it to the usual one.
      ["minimal", "low", "medium", "high", "xhigh", "max", "ultra", "default"].concat(row.key === "marshal-choice" ? [] : ["none"]).forEach(function (v) { var o = el("option"); o.value = v; efforts.appendChild(o); });
      eIn.setAttribute("list", efforts.id);
      var perr = el("span", "serr"); perr.setAttribute("role", "alert");
      var prule = entry.modelRule, ppattern = prule ? new RegExp(prule.pattern) : null;
      var pname = /^[A-Za-z0-9][A-Za-z0-9._:\/\[\]-]{0,127}$/;
      var pairInput = function () {
        var m = mIn.value.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, ""), e = eIn.value.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "").toLowerCase();
        if (prule && m === prule.defaultAlias) m = "default";
        var bad = "";
        if (!m || !e) bad = "Choose a model and an effort together; type default for the usual one.";
        // A model with the catalogue's rule is checked by that rule alone below.
        else if (!ppattern && !pname.test(m) || !pname.test(e)) bad = "Each is one name without spaces.";
        else if (row.key === "marshal-choice" && (m.toLowerCase() === "none" || e === "none")) bad = "Type default, not none, to return to the usual choice.";
        else if (ppattern && m.toLowerCase() !== "default" && !ppattern.test(m)) bad = prule.message;
        if (bad) {
          invalidPairs[row.key] = { m: mIn.value, e: eIn.value };
          perr.textContent = bad; mIn.setAttribute("aria-invalid", "true"); eIn.setAttribute("aria-invalid", "true");
          set(row.value);   // nothing staged: half a choice is never sent
          return;
        }
        delete invalidPairs[row.key];
        perr.textContent = ""; mIn.removeAttribute("aria-invalid"); eIn.removeAttribute("aria-invalid");
        set(m + " " + e);
      };
      mIn.oninput = pairInput; eIn.oninput = pairInput;
      pwrap.appendChild(mIn); pwrap.appendChild(eIn); pwrap.appendChild(efforts);
      host.appendChild(pwrap); host.appendChild(perr);
      if (kept) { perr.textContent = "Choose a model and an effort together, each one name; nothing was staged."; mIn.setAttribute("aria-invalid", "true"); }
    } else {
      var wrap = el("div", "numfield");
      var inp = el("input"); inp.type = "text"; inp.setAttribute("aria-label", label); inp.value = current; inp.placeholder = "default";
      if (row.key !== "failover-order" && row.key !== "worker-stall-minutes" && !workerGrant(row.key) && !settingIsName(row)) inp.setAttribute("inputmode", "numeric");
      var err = el("span", "serr"); err.setAttribute("role", "alert");
      var rule = entry.modelRule, modelPattern = rule ? new RegExp(rule.pattern) : null;
      if (rule && invalidMarshalModel !== null) {
        inp.value = invalidMarshalModel;
        err.textContent = rule.message;
        inp.setAttribute("aria-invalid", "true");
      }
      inp.oninput = function () {
        // Match Go's TrimSpace for the catalogue rule.
        var v = rule ? inp.value.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "") : inp.value.trim();
        if (rule) {
          if (v === rule.defaultAlias || v.toLowerCase() === "default") v = "";
          if (v !== "" && !modelPattern.test(v)) {
            invalidMarshalModel = inp.value;
            set(row.value);
            err.textContent = rule.message;
            inp.setAttribute("aria-invalid", "true");
            return;
          }
          invalidMarshalModel = null;
        } else if (v !== "" || row.key === "worker-stall-minutes") {
          if (!validSettingText(row, v)) { err.textContent = settingIsName(row) ? "Enter one name without spaces, or leave it empty for the default." : "Enter a whole number, 0 or more."; inp.setAttribute("aria-invalid", "true"); return; }
        }
        err.textContent = ""; inp.removeAttribute("aria-invalid");
        set(v);
      };
      wrap.appendChild(inp);
      if (row.units) wrap.appendChild(el("span", "unit", row.units));
      host.appendChild(wrap); host.appendChild(err);
    }
  }
  // The row's text half: label, meaning, the value in words, and once changed what will happen.
  function syncSettingRow(key) {
    var entry = settingRows[key]; if (!entry) return;
    var row = entry.row, meta = entry.meta, node = entry.node;
    var staged = settingStaged[key];
    var isChanged = staged !== undefined;
    node.className = "srow" + (isChanged ? " changed" : "") + (entry.locked ? " locked" : "");
    var value = isChanged ? staged : row.value;
    var state = entry.state; clear(state);
    if (entry.locked) {
      state.appendChild(el("span", "sval", settingWords(row, meta, row.effective !== undefined ? row.effective : row.value) + " "));
      state.appendChild(el("span", "chip tone-muted", "Locked"));
      state.appendChild(el("span", "", " " + entry.locked));
    } else if (isChanged) {
      state.appendChild(el("span", "chip tone-warn", "Changed"));
      state.appendChild(el("span", "", " " + settingWords(row, meta, row.value) + " → " + settingWords(row, meta, staged) + ". Applies " + (row.applies || "next run") + "."));
    } else {
      // A choice with a stated meaning shows that meaning below; the value line is for numbers and free text.
      if (!(meta.opts && entry.kind !== "none")) {
        state.appendChild(el("span", "sval", settingWords(row, meta, row.effective !== undefined ? row.effective : row.value)));
        if (/^(runtime|catalogue) default( · |$)/.test(row.source || "")) state.appendChild(el("span", "", " · default"));
      }
    }
    // Behind the source comes who decides the setting. A change made outside
    // Marshal is said on every row.
    (row.source || "").split(" · ").forEach(function (part, i) {
      var outside = /^changed outside Marshal(;|$)/.test(part);
      if (outside || i > 0) state.appendChild(el("span", outside ? "tone-warn" : "", " · " + part));
    });
    var opt = entry.opt; clear(opt);
    if (meta.opts && !entry.locked) { var o = settingOption(meta, value); if (o.meaning) opt.textContent = o.label + ": " + o.meaning; }
    if (entry.kind === "seg") {
      Array.prototype.forEach.call(entry.ctl.firstChild.children, function (b) { b.setAttribute("aria-pressed", String(b.dataset.value === value)); });
    } else if (entry.kind === "switch") {
      var sw = entry.ctl.firstChild; sw.setAttribute("aria-checked", String(value === "on"));
      entry.ctl.children[1].textContent = value === "on" ? "On" : "Off";
      sw.onclick = function () { stageSetting(row, value === "on" ? "off" : "on"); };
    } else if (entry.kind === "select") {
      entry.ctl.firstChild.value = value;
    }
  }
  function settingChangeList() {
    return settingDirty().map(function (k) { return settingRows[k]; }).filter(Boolean);
  }
  function syncSettingBar() {
    var list = settingChangeList(), n = list.length;
    var bar = $("set-bar");
    bar.hidden = n === 0 && !settingUi.status;
    setText("set-bar-count", n === 1 ? "1 change" : n + " changes");
    $("set-bar-count").hidden = n === 0;
    var review = $("set-bar-review");
    review.hidden = n === 0 || settingUi.applying;
    review.textContent = settingUi.reviewing ? "Hide details" : "Review and apply";
    review.setAttribute("aria-expanded", String(settingUi.reviewing));
    $("set-bar-discard").hidden = n === 0 || settingUi.applying;
    var go = $("set-bar-apply");
    go.hidden = !(settingUi.reviewing && n > 0);
    go.disabled = settingUi.applying;
    go.textContent = settingUi.applying ? "Applying…" : (n === 1 ? "Apply 1 change" : "Apply " + n + " changes");
    var st = $("set-bar-status");
    st.textContent = settingUi.status;
    st.className = "set-bar-status" + (settingUi.tone ? " " + toneClass(settingUi.tone) : "");
    var rev = clear($("set-bar-list"));
    rev.hidden = !(settingUi.reviewing && n > 0);
    if (!rev.hidden) {
      list.forEach(function (e) {
        var li = el("li", "");
        li.appendChild(el("b", "", e.meta.label));
        li.appendChild(el("span", "", " " + settingWords(e.row, e.meta, e.row.value) + " → " + settingWords(e.row, e.meta, settingStaged[e.row.key])));
        li.appendChild(el("span", "faint", " · applies " + (e.row.applies || "next run")));
        rev.appendChild(li);
      });
      rev.appendChild(el("li", "faint", "Marshal previews each change with the server first and records who made it."));
    }
  }
  function settingNav(groups) {
    var nav = clear($("set-nav"));
    groups = groups.concat([{ id: "machine", title: "This computer and run" }, { id: "report", title: "Report a problem" }]);
    groups.forEach(function (g) {
      var b = el("button", "setnav" + (g.id === settingUi.active ? " on" : ""), g.title); b.type = "button"; b.dataset.id = g.id;
      if (g.id === settingUi.active) b.setAttribute("aria-current", "true");
      b.onclick = function () {
        settingUi.active = g.id;
        settingUi.spyUntil = Date.now() + 900;   // the scroll we start must not move the highlight away
        var t = $(g.id === "report" ? "report-panel" : "setsec-" + g.id); if (t && t.scrollIntoView) t.scrollIntoView({ block: "start", behavior: calmMotion() ? "auto" : "smooth" });
        renderSettingNavState();
      };
      nav.appendChild(b);
    });
  }
  function renderSettingNavState() {
    var nav = $("set-nav");
    Array.prototype.forEach.call(nav.children, function (b) {
      var on = b.dataset.id === settingUi.active;
      b.className = "setnav" + (on ? " on" : "");
      if (on) b.setAttribute("aria-current", "true"); else b.removeAttribute("aria-current");
    });
  }
  // The section the owner is reading: the last one whose top passed the header.
  function settingSpy() {
    if (route.name !== "settings" || Date.now() < (settingUi.spyUntil || 0)) return;
    var ids = Array.prototype.map.call($("set-nav").children, function (b) { return b.dataset.id; }), cur = "";
    var atEnd = window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 4;
    ids.forEach(function (id) {
      var t = $(id === "report" ? "report-panel" : "setsec-" + id);
      if (t && !t.hidden && t.getBoundingClientRect().top <= 170) cur = id;
    });
    if (atEnd && ids.length) cur = ids[ids.length - 1];
    if (cur && cur !== settingUi.active) { settingUi.active = cur; renderSettingNavState(); }
  }
  window.addEventListener("scroll", function () { if (!settingUi.spyBusy) { settingUi.spyBusy = true; requestAnimationFrame(function () { settingUi.spyBusy = false; settingSpy(); }); } }, { passive: true });
  function filterSettings() {
    var q = settingUi.filter.toLowerCase(), any = false;
    SETTING_GROUPS.forEach(function (g) {
      var sec = $("setsec-" + g.id); if (!sec) return;
      var shown = 0;
      Array.prototype.forEach.call(sec.querySelectorAll ? sec.querySelectorAll(".srow") : [], function (n) {
        var hit = !q || (n.dataset.search || "").indexOf(q) >= 0;
        n.hidden = !hit; if (hit) shown++;
      });
      sec.hidden = shown === 0; if (shown) any = true;
    });
    // The Theme holder (before settings load), the machine facts and the report panel only stay when they match too.
    ["setsec-theme-holder", "setsec-machine", "report-panel", "terminal-board-help", "set-notyet-panel"].forEach(function (id) {
      var n = $(id); if (!n) return;
      if (id === "setsec-theme-holder" && n.querySelector && !n.querySelector("#theme-row")) { n.hidden = true; return; }
      var hit = !q || (n.dataset.search || "").indexOf(q) >= 0;
      n.hidden = !hit; if (hit && q) any = true;
    });
    $("set-none").hidden = any || !q;
  }
  function settingLockText(row, serverReason) {
    if (/^launch environment( · |$)/.test(row.source || "")) return "Set by the launch configuration. Change it there and restart Marshal.";
    if (row.key === "role-turn-timeout") return "Set by MARSHAL_ROLE_TURN_TIMEOUT before launch. For builds, use Manual build timeout in Settings.";
    // With Auto locked there is no other mode to choose between goals either.
    if (row.key === "work-mode" && frame && frame.top && frame.top.autoLocked) return frame.top.autoLocked;
    if (row.key === "work-mode" || row.applies === "between goals") return "Work mode changes between goals. Finish or close the current goal first.";
    var reason = String(serverReason || "").trim();
    if (/choose the work mode first/i.test(reason)) return frame && frame.top && frame.top.autoLocked ? "Choose Manual on Home before changing this setting." : "Choose Auto or Manual on Home before changing this setting.";
    if (reason) return reason.charAt(0).toUpperCase() + reason.slice(1) + (/[.!?]$/.test(reason) ? "" : ".");
    return "Read only on the Web Board.";
  }
  function buildSettingRow(f, row) {
    var meta = settingMeta(row), capability = settingCapability(f, row.key);
    var locked = row.lockedReason ? settingLockText(row, row.lockedReason) : "";
    var reason = "";
    if (!locked && !capability) reason = settingLockText(row, "");
    var node = el("div", "srow");
    node.dataset.key = row.key;
    node.dataset.search = (meta.label + " " + row.key + " " + (meta.help || row.help || "")).toLowerCase();
    var text = el("div", "srow-text");
    var h = el("h3", "srow-label", meta.label);
    text.appendChild(h);
    if (row.key === "crash-reports" && route.name === "settings") deliveryNotice(text, row.notDelivered || "");
    if (meta.help || row.help) text.appendChild(el("p", "srow-help", meta.help || row.help));
    if (row.key === "work-mode" && f.top && f.top.autoLocked) {
      var auto = el("p", "srow-help");
      auto.appendChild(lockIcon());
      auto.appendChild(document.createTextNode("Auto · Soon" + (locked || reason ? "" : ". " + f.top.autoLocked)));
      text.appendChild(auto);
    }
    var state = el("p", "srow-state"); text.appendChild(state);
    var opt = el("p", "srow-opt"); text.appendChild(opt);
    var small = el("p", "srow-meta");
    small.appendChild(el("code", "skey", row.key));
    var bits = row.applies ? "· applies " + row.applies : "";
    if (bits) small.appendChild(el("span", "", " " + bits));
    // A switch that weakens a check is the owner's alone: this page is the owner's,
    // the Marshal and workers cannot change it.
    if (row.ownerOnly) { var oo = el("span", "chip tone-muted", "Owner only"); oo.title = "Only you can change this; the Marshal and workers cannot."; small.appendChild(document.createTextNode(" ")); small.appendChild(oo); }
    text.appendChild(small);
    var ctl = el("div", "srow-ctl");
    var kind = settingKind(row, capability);
    var entry = { row: row, meta: meta, node: node, capability: capability, kind: kind, state: state, opt: opt, ctl: ctl, locked: locked || reason };
    if (row.key === "marshal-choice") entry.modelRule = f.marshalModelRule;
    if (!entry.locked && capability) renderSettingControl(entry, ctl); else entry.kind = "none";
    node.appendChild(text); node.appendChild(ctl);
    settingRows[row.key] = entry;
    syncSettingRow(row.key);
    return node;
  }
  // settingRowsWithApplied shows a value the server just confirmed at once.
  // The next frame can still carry the old value for a moment; it must not
  // flash back. The override ends when a frame holds the value (or 30 s pass).
  function settingRowsWithApplied(rows, applied, nowMs, revision) {
    return rows.map(function (row) {
      var a = applied[row.key];
      if (!a) return row;
      // A locked run or a newer saved choice supersedes this tab's receipt.
      var currentMode = row.key === "work-mode" && (row.lockedReason || revision >= a.revision);
      if (currentMode || row.value === a.value || nowMs - a.at > 30000) { delete applied[row.key]; return row; }
      // A pair's effective and next values are words (mergeChoiceRows), its configured value "<model> <effort>".
      var shown = row.effectiveWords ? pairWords(a.value) : a.value;
      return Object.assign({}, row, { value: a.value, effective: shown, next: shown });
    });
  }
  // A frame can lag behind acknowledgement. Keep the notice readable for
  // this visit, but never redisplay a seen ID when Settings opens again.
  var seenDrops = new Set();
  var visitDrops = new Set();
  // Keep interrupted acknowledgements in this tab until the server accepts them.
  var unsavedDrops = new Set();
  try {
    (sessionStorage.getItem("marshal-crash-drops") || "").split(" ").forEach(function (id) {
      if (id) { seenDrops.add(id); unsavedDrops.add(id); }
    });
  } catch (e) {}
  function saveDropAcknowledgements() {
    try { sessionStorage.setItem("marshal-crash-drops", Array.from(unsavedDrops).join(" ")); } catch (e) {}
  }
  function acknowledgeDrops(ids) {
    if (!ids.length) return;
    postBoardStatus({action: "ack-crash-drops", value: ids.join(" ")}).then(function (r) {
      if (!r.ok) return;
      ids.forEach(function (id) { unsavedDrops.delete(id); });
      saveDropAcknowledgements();
    }).catch(function () {});
  }
  var dropObserver;
  function resetDeliveryNotice() {
    if (dropObserver) dropObserver.disconnect();
    dropObserver = null;
    if (route.name !== "settings") visitDrops.clear();
  }
  function deliveryNotice(text, ids) {
    var current = ids.split(" ").filter(Boolean);
    acknowledgeDrops(current.filter(function (id) { return unsavedDrops.has(id) && !visitDrops.has(id); }));
    var pending = current.filter(function (id) { return !seenDrops.has(id); });
    var shown = Array.from(visitDrops).concat(pending);
    if (!shown.length) return;
    var note = el("p", "srow-help", "Automatic crash report not delivered (" + shown.join(", ") + ").");
    text.appendChild(note);
    if (!pending.length) return;
    function acknowledge() {
      pending.forEach(function (id) { seenDrops.add(id); visitDrops.add(id); unsavedDrops.add(id); });
      saveDropAcknowledgements();
      acknowledgeDrops(pending);
    }
    if (typeof IntersectionObserver === "undefined") { acknowledge(); return; }
    dropObserver = new IntersectionObserver(function (entries, observer) {
      if (observer !== dropObserver || !entries.some(function (entry) { return entry.isIntersecting; })) return;
      observer.disconnect();
      dropObserver = null;
      acknowledge();
    });
    dropObserver.observe(note);
  }

  function renderSettings(f) {
    var r = f.ready;
    var s = f.system || {};
    if (!changed("settings", [route.name === "settings", f.top.version, f.top.project, f.top.run, r.telemetryAsk, r.telemetryOn, r.defaults, r.sessionLabel, f.plan.tokens, f.plan.tokensKnown, f.v, s, f.settings, f.marshalModelRule, Object.keys(settingApplied).join(), ((f.settingsActions || {}).capabilities || []).map(function (c) { return [c.op, c.target, c.revision, c.values]; })])) return;
    var settings = f.settings || { rows: [], changes: [] };
    if (!f.marshalModelRule) invalidMarshalModel = null;
    var rows = settingRowsWithApplied(mergeChoiceRows(settings.rows || []), settingApplied, Date.now(), settings.revision);
    // A choice the server already holds is no longer a change.
    var prevFocus = document.activeElement && document.activeElement.getAttribute ? document.activeElement.getAttribute("aria-label") : "";
    rows.forEach(function (row) { if (settingStaged[row.key] === row.value) delete settingStaged[row.key]; });
    Object.keys(settingStaged).forEach(function (k) { if (!rows.some(function (x) { return x.key === k; })) delete settingStaged[k]; });
    settingRows = {};
    // The Theme row is static HTML bound once at load. Take it out before the controls are cleared, then put the same node back.
    var themeList = $("theme-row") && $("setsec-theme-holder") ? $("setsec-theme-holder").querySelector(".setlist") : null;
    if (themeList && $("theme-row").parentNode !== themeList) themeList.appendChild($("theme-row"));
    resetDeliveryNotice();
    var host = clear($("settings-controls"));
    var byGroup = {};
    rows.forEach(function (row) { var g = settingMeta(row).g; (byGroup[g] = byGroup[g] || []).push(row); });
    // The browser Theme row is an Advanced setting, so Advanced shows whenever settings load.
    var used = SETTING_GROUPS.filter(function (g) { return byGroup[g.id] || (g.id === "advanced" && rows.length > 0); });
    var themeRow = $("theme-row"), themeHolder = $("setsec-theme-holder");
    $("set-loading").hidden = rows.length > 0;
    $("set-tools").hidden = rows.length === 0;
    var writable = ((f.settingsActions || {}).capabilities || []).some(function (c) { return c.op === "settings/set"; });
    $("set-readonly").hidden = !rows.length || writable;
    used.forEach(function (g) {
      var sec = el("section", "setsec"); sec.id = "setsec-" + g.id; sec.setAttribute("aria-labelledby", "sethead-" + g.id);
      var head = el("div", "setsec-head");
      var h2 = el("h2", "", g.title); h2.id = "sethead-" + g.id; head.appendChild(h2);
      head.appendChild(el("p", "muted", g.blurb));
      sec.appendChild(head);
      var list = el("div", "setlist");
      (byGroup[g.id] || []).forEach(function (row) { list.appendChild(buildSettingRow(f, row)); });
      if (g.id === "advanced" && themeRow) list.appendChild(themeRow);
      sec.appendChild(list);
      host.appendChild(sec);
    });
    // Show the holder only while the row has not moved into Advanced.
    if (themeHolder) themeHolder.hidden = !!themeRow && themeRow.parentNode !== themeList;
    settingNav(used);
    filterSettings();
    settingDirty().forEach(syncSettingRow);
    syncSettingBar();
    if (prevFocus) { var again = host.querySelector ? host.querySelector('[aria-label="' + prevFocus.replace(/"/g, "") + '"]') : null; if (again && again.focus) again.focus(); }
    renderSettingFacts(f, settings);
  }
  function renderSettingFacts(f, settings) {
    var r = f.ready, s = f.system || {};
    var facts = clear($("set-facts"));
    function group(title) {
      facts.appendChild(el("h3", "lbl", title));
      return facts.appendChild(el("dl", "kv big"));
    }
    var dl = group("This computer");
    kv(dl, "Version", (f.top.version || "unknown") + (s.updateAvailable ? " · " + s.updateAvailable + " is available (/update install in the terminal)" : ""),
      "");
    var pct = function (n, what) { return n >= 0 ? n + "% " + what : what + " unknown"; };
    var host = [pct(s.cpuPct, "CPU"), pct(s.memPct, "memory used"), pct(s.diskPct, "disk used") + (s.lowDisk ? " (low on space)" : ""),
      s.tempC >= 0 ? s.tempC + " °C" : ""].filter(Boolean).join(" · ");
    kv(dl, "Host load", host);
    kv(dl, "Thermal cap", s.thermalGuard ? "machine hot" + (s.thermalCap ? " · starting at most " + s.thermalCap + " workers until it cools" : " · no worker start was lowered yet") : "off", s.thermalGuard ? "tone-warn" : "");
    if (s.notice) kv(dl, "Host note", s.notice);
    kv(dl, "MCP", s.mcpFailure || (s.mcpFailed ? "failed in this session" : "working"), s.mcpFailed ? "tone-bad" : "");
    // Telemetry is known once the Board probed this computer (the checks
    // and the defaults come with it).
    var probed = r.checks.length > 0 || r.defaults.length > 0;
    kv(dl, "Usage counts (telemetry)", probed ? (r.telemetryOn ? "on · marshal telemetry disable turns it off" : "off") : "not checked yet · marshal telemetry status");
    kv(dl, "This page", "private link for this computer only · frame format " + f.v);
    dl = group("This run");
    var approval = "";
    r.defaults.forEach(function (d) { if (d.name === "approval") approval = d.value; });
    kv(dl, "Approval mode", approval || "not reported to this page yet");
    kv(dl, "Project", f.top.project || "–");
    kv(dl, "Run", runLabel(f.top.run) || "no run");
    if (f.plan.tokensKnown || f.plan.tokens) kv(dl, "Tokens this run", compact(f.plan.tokens));
    kv(dl, "Session label", r.sessionLabel || "unknown");
    var changes = settings.changes || [];
    dl = group("Recent setting changes · revision " + (settings.revision || 0));
    if (!changes.length) kv(dl, "History", "No changes recorded yet.");
    changes.forEach(function (c) {
      kv(dl, "r" + c.revision + " · " + c.at, c.key + ": " + c.old + " → " + c.new + " · " + c.actor);
    });
  }
  // One flow: the owner chooses, the page lists exact changes, and Apply sends
  // each through the server's preview and confirmation, one at a time, because
  // every applied change moves the settings revision the next one is bound to.
  function applySettingOne(key, value) {
    var entry = settingRows[key], label = entry ? entry.meta.label : key;
    return refresh().then(function () {
      if (settingStaged[key] !== value) return null;
      var capability = settingCapability(frame, key);
      if (!capability) throw new Error(label + " can no longer be changed here.");
      var body = newSettingRequest(capability, value);
      return settingPost(Object.assign({}, body, { preview: true, confirmation: undefined })).then(function (r) {
        body.confirmation = r.confirmation;
        return refresh();
      }).then(function () {
        // The field may have changed or turned invalid while its own preview was pending.
        if (settingStaged[key] !== value) return null;
        try { rememberSetting(body); sessionStorage.setItem(settingSubmitted, body.requestId); }
        catch (e) { throw new Error("Browser storage is unavailable. Enable it before applying."); }
        return settingPost(body).catch(function (e) {
          if (e.code === "not_started") forgetSetting();
          throw e;
        });
      }).then(function (receipt) {
        if (!receipt) return null;
        return showSettingReceipt(body, receipt).then(function () { return receipt; });
      });
    });
  }
  function applySettings() {
    if (settingUi.applying) return;
    if (sessionStorage.getItem(settingSubmitted)) { settingUi.status = "Checking the previous action first…"; settingUi.tone = "warn"; syncSettingBar(); return recoverSetting(); }
    var keys = settingDirty();
    settingUi.applying = true; settingUi.status = "Applying…"; settingUi.tone = "warn"; syncSettingBar();
    var done = 0, replies = [], chain = Promise.resolve(true);
    keys.forEach(function (key) {
      chain = chain.then(function (ok) {
        if (!ok) return false;
        var value = settingStaged[key];
        if (value === undefined) return true;
        return applySettingOne(key, value).then(function (receipt) {
          if (!receipt) return true;
          if (receipt.status === "applied") {
            if (workerGrant(key) && receipt.result) replies.push(receipt.result);
            delete settingStaged[key];
            settingApplied[key] = { value: value, at: Date.now(), revision: receipt.revision };
            done++;
            return true;
          }
          settingUi.status = receiptMessage(receipt); settingUi.tone = receipt.status === "queued" || receipt.status === "applying" ? "warn" : "bad";
          return false;
        });
      });
    });
    return chain.then(function (ok) {
      settingUi.applying = false;
      if (ok) {
        settingUi.reviewing = false;
        settingUi.status = replies.length ? replies.join(" ") : done ? (done === 1 ? "Saved 1 change." : "Saved " + done + " changes.") : "";
        settingUi.tone = done ? "ok" : "";
        sigs.settings = null; renderSettings(frame);
        if (done) setTimeout(function () { if (settingUi.tone === "ok" && !settingDirty().length) { settingUi.status = ""; syncSettingBar(); } }, 4000);
      } else { sigs.settings = null; renderSettings(frame); }
      syncSettingBar();
    }).catch(function (e) {
      settingUi.applying = false; settingUi.status = (done ? "Saved " + done + ", then stopped: " : "Nothing was saved: ") + e.message; settingUi.tone = "bad";
      sigs.settings = null; renderSettings(frame); syncSettingBar();
    });
  }
  $("set-bar-review").onclick = function () { settingUi.reviewing = !settingUi.reviewing; syncSettingBar(); };
  $("set-bar-discard").onclick = function () { settingStaged = {}; invalidMarshalModel = null; invalidPairs = {}; settingUi.reviewing = false; settingUi.status = ""; sigs.settings = null; renderSettings(frame); };
  $("set-bar-apply").onclick = applySettings;
  $("set-filter").oninput = function () { settingUi.filter = this.value.trim(); filterSettings(); };

  // ---- Report a problem: the form -------------------------------------------
  // Preview posts the form to /api/report/preview, which scrubs it and
  // answers with the exact text Submit would send and a single-use token for
  // those bytes. Submit posts only that token to /api/report/send; any edit
  // after Preview hides Submit until the next Preview. Every value goes into
  // the page as a text node.
  var problemState = { connected: false, token: "", seq: 0, failureId: "" };
  var problemIdPattern = /^MR-[A-Z2-7]{8}$/;
  var problemRefPattern = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$/;
  function problemPost(path, body) {
    var h = auth();
    h["Content-Type"] = "application/json";
    return boardFetch(path, { method: "POST", headers: h, body: JSON.stringify(body), cache: "no-store", credentials: "omit" }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (d) { return { ok: r.ok, code: r.status, d: d || {} }; });
    });
  }
  function problemStale() {
    problemState.token = "";
    show("problem-submit", false);
    show("problem-preview-box", false);
  }
  ["problem-summary", "problem-details", "problem-contact"].forEach(function (id) { $(id).addEventListener("input", problemStale); });
  ["problem-attach", "problem-security"].forEach(function (id) { $(id).addEventListener("change", problemStale); });
  function problemCountLine(r) {
    function n(k, one) { return (k === 1 ? "1 " + one : (k || 0) + " " + one + "s") + " removed"; }
    return n(r.secrets, "secret") + ", " + n(r.paths, "path") + ", " + n(r.names, "name");
  }
  function problemShowResult(res) {
    var p = $("problem-result");
    p.textContent = res.line || "";
    p.className = res.state === "sent" ? "ok" : res.state === "refused" ? "bad" : "warn";
    show("problem-result", !!res.line);
  }
  function problemLoadResults() {
    if (!problemState.connected || !token) return;
    evGet("/api/report/results").then(function (r) {
      var list = (r.ok && r.d.results) || [];
      var ul = clear($("problem-results"));
      list.slice(0, 10).forEach(function (x) { ul.appendChild(el("li", "", (x.at ? x.at.replace("T", " ").replace("Z", " UTC") + " · " : "") + x.line)); });
      show("problem-results-box", list.length > 0);
    }).catch(function () { /* the list is a convenience */ });
  }
  $("problem-preview").onclick = function () {
    var summary = $("problem-summary").value;
    if (!summary.trim()) { setText("problem-notice", "Write a summary of the problem first."); $("problem-summary").focus(); return; }
    var seq = ++problemState.seq, button = $("problem-preview");
    problemStale();
    show("problem-result", false);
    button.disabled = true;
    setText("problem-notice", "Scrubbing and preparing the preview…");
    problemPost("/api/report/preview", {
      summary: summary, details: $("problem-details").value, contact: $("problem-contact").value,
      attach: $("problem-attach").checked, security: $("problem-security").checked, failureId: problemState.failureId
    }).then(function (r) {
      if (seq !== problemState.seq) return;
      button.disabled = false;
      if (!r.ok || !r.d.token) {
        setText("problem-notice", r.code === 401 ? "This Board session has expired; open a new link." : (r.d.text || "The preview could not be made; run marshal report --send in a terminal."));
        return;
      }
      problemState.token = r.d.token;
      setText("problem-counts", "Report " + r.d.id + ": " + problemCountLine(r.d.removed || {}) + "." + ((r.d.notes || []).length ? " " + r.d.notes.join(" ") : ""));
      $("problem-text").textContent = r.d.text;
      $("problem-body").textContent = r.d.body;
      $("problem-body-box").open = false;
      show("problem-preview-box", true);
      show("problem-submit", true);
      var issue = $("report-issue");
      if (r.d.issue) { issue.href = r.d.issue; show("report-issue", true); }
      setText("problem-notice", "Read the preview. Submit sends exactly this, once." + (r.d.public ? "" : " This build keeps reports on this computer for your administrator."));
    }).catch(function () {
      if (seq !== problemState.seq) return;
      button.disabled = false;
      setText("problem-notice", "Marshal is not answering; run marshal report --send in a terminal.");
    });
  };
  $("problem-submit").onclick = function () {
    var token = problemState.token;
    if (!token) return;
    problemState.token = "";
    var button = $("problem-submit");
    button.disabled = true;
    setText("problem-notice", "Sending…");
    problemPost("/api/report/send", { token: token }).then(function (r) {
      button.disabled = false;
      show("problem-submit", false);
      if (!r.ok || !r.d.line) {
        setText("problem-notice", r.code === 401 ? "This Board session has expired; open a new link." : (r.d.text || "Nothing was sent; preview the report again."));
        return;
      }
      setText("problem-notice", "");
      problemShowResult(r.d);
      problemLoadResults();
    }).catch(function () {
      button.disabled = false;
      setText("problem-notice", "Marshal is not answering; nothing is known to be sent. Run marshal report --send in a terminal.");
    });
  };
  // #settings/report/<ref> opens the form for one failure: an MR- id selects
  // the stored failure the attached report describes; another reference (a
  // paused or failed task) starts Details.
  function problemRoute() {
    var h;
    try { h = decodeURIComponent((location.hash || "").replace(/^#/, "")); } catch (_) { return; }
    var parts = h.split("/");
    if (parts[0] !== "settings" || parts[1] !== "report") return;
    var ref = parts.slice(2).join("/");
    problemState.failureId = "";
    show("problem-about", false);
    if (ref && problemRefPattern.test(ref)) {
      if (problemIdPattern.test(ref)) problemState.failureId = ref;
      setText("problem-about", "About " + ref + (problemState.failureId ? ": the attached report describes this failure." : "."));
      show("problem-about", true);
      var details = $("problem-details");
      if (!problemState.failureId && details.value.indexOf("About: " + ref) < 0) details.value = "About: " + ref + "\n" + details.value;
    }
    problemStale();
    problemLoadResults();
    setTimeout(function () {
      $("report-panel").scrollIntoView({ block: "start" });
      $("problem-summary").focus({ preventScroll: true });
    }, 0);
  }
  window.addEventListener("hashchange", problemRoute);
  document.addEventListener("DOMContentLoaded", problemRoute);

  // ---- Report a problem: share it yourself -----------------------------------
  // GET /api/report builds the report in memory. Every value goes into the
  // page as a text node; the full text is put in only when the owner opens
  // it, and Download saves exactly those bytes.
  var reportState = { view: null, seq: 0 };
  function reportShow(view) {
    var dl = clear($("report-summary"));
    (view.summary || []).forEach(function (f) { kv(dl, f.name, f.value); });
    show("report-summary", true);
    var check = clear($("report-check"));
    (view.check || []).forEach(function (c) { check.appendChild(el("li", "", c)); });
    show("report-check-box", check.firstChild !== null);
    clear($("report-text"));
    $("report-full").open = false;
    show("report-full", true);
    show("report-download", true);
    var issue = $("report-issue");
    if (view.issue) { issue.href = view.issue; }
    show("report-issue", !!view.issue);
    setText("report-notice", view.public
      ? "Read the full report before you share it. To send it from here, use the form above. To share it yourself, download it and attach it to the prefilled GitHub issue."
      : "Read the full report, then give the downloaded file to your administrator.");
  }
  $("report-full").addEventListener("toggle", function () {
    var pre = $("report-text");
    if ($("report-full").open && reportState.view && !pre.firstChild) pre.textContent = reportState.view.text;
  });
  $("report-build").onclick = function () {
    var seq = ++reportState.seq, button = $("report-build");
    button.disabled = true;
    setText("report-notice", "Building the report…");
    evGet("/api/report").then(function (r) {
      if (seq !== reportState.seq) return;
      button.disabled = false;
      if (!r.ok || !r.d.text) {
        reportState.view = null;
        show("report-download", false); show("report-summary", false); show("report-full", false); show("report-check-box", false);
        setText("report-notice", r.code === 401 ? "This Board session has expired; open a new link." : (r.d.text || "The report could not be built; run marshal report in a terminal."));
        return;
      }
      reportState.view = r.d;
      button.textContent = "Build again";
      reportShow(r.d);
    }).catch(function () {
      if (seq !== reportState.seq) return;
      button.disabled = false;
      setText("report-notice", "Marshal is not answering; run marshal report in a terminal.");
    });
  };
  $("report-download").onclick = function () {
    var view = reportState.view;
    if (!view) return;
    var url = URL.createObjectURL(new Blob([view.text], { type: "text/markdown;charset=utf-8" }));
    var a = el("a");
    a.href = url; a.download = view.fileName; a.hidden = true;
    document.body.appendChild(a); a.click(); a.remove();
    setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
    setText("report-notice", "Saved " + view.fileName + " to your downloads. Marshal sent nothing.");
  };

  var settingStorage = "marshal-board-setting-request";
  var consoleStatus;
  var settingSubmitted = settingStorage + "-submitted";
  var interruptedStorage = settingStorage + "-interrupted";
  var settingReceiptTimer = null;
  var commandPreview = null, submittedComposer = null, interrupted = null;
  function workCapabilities(f, id) {
    return ((f.settingsActions || {}).capabilities || []).filter(function (c) {
      return c.target.kind === "task" && c.target.id === id || (c.target.kind === "lane" || c.op === "manual/drop") && c.taskId === id;
    });
  }
  function newWorkRequest(capability, payload) {
    var body = newSettingRequest(capability, "");
    body.runId = capability.runId; body.attemptId = capability.attemptId; body.payload = payload;
    return body;
  }
  function renderWorkControls(f, id, box, preview) {
    var labels = {"manual/drop": "Drop task", "task/retry": "Retry in a fresh session", "task/retry.debug": "Retry in a fresh session", "task/reassign": "Reassign worker", "task/model.set": "Change task provider", "task/skip": "Skip and require a revised plan", "task/accept": "Accept task", "task/return": "Return for rework", "task/approve-task": "Approve task", "lane/restart": "Restart this worker"};
    var caps = workCapabilities(f, id);
    var hasRetry = caps.some(function (c) { return c.op === "task/retry"; });
    var hasReassign = caps.some(function (c) { return c.op === "task/reassign"; });
    caps.forEach(function (c) {
      if (c.op === "task/approve-task") return;
      if (c.op === "task/retry.debug" && hasRetry || c.op === "task/model.set" && hasReassign) return;
      var row = el("div", "acts"), provider, reason;
      var changesProvider = c.op === "task/reassign" || c.op === "task/model.set";
      if (changesProvider) {
        provider = el("input"); provider.placeholder = "Provider [model] [effort]"; provider.setAttribute("aria-label", "New worker"); row.appendChild(provider);
      }
      if (c.op === "task/return" || c.op === "task/reassign") {
        reason = el("input"); reason.placeholder = "Reason"; reason.maxLength = 2000; reason.setAttribute("aria-label", "Action reason"); row.appendChild(reason);
      }
      var button = el("button", "ghost", labels[c.op]); button.type = "button";
      button.onclick = function () {
        var payload = {};
        if (provider) {
          payload.provider = provider.value.trim();
          if (!payload.provider) { provider.focus(); return; }
        }
        if (reason) payload.reason = reason.value.trim();
        if (c.approvalId) payload.approvalId = c.approvalId;
        (preview || previewSetting)(newWorkRequest(c, payload), button);
      };
      row.appendChild(button); box.appendChild(row);
    });
  }
  var composerOps = {"run/chat.send": "Message the Marshal", "run/plan.comment": "Comment on the plan", "run/architecture.comment": "Comment on the architecture", "run/goal.intake": "Add goal details", "run/goal.amend.propose": "Propose a goal change"};
  function composerCapabilities(f) {
    return ((f.settingsActions || {}).capabilities || []).filter(function (c) { return c.target.kind === "run" && composerOps[c.op]; });
  }
  function runCapabilities(f) {
    return ((f.settingsActions || {}).capabilities || []).filter(function (c) { return c.target.kind === "run" && !composerOps[c.op] && c.op.indexOf("manual/") !== 0; });
  }
  // renderComposerScopes lists what a message can be bound to now; the
  // choice names the plan, review, launch or goal the words are sent against.
  function renderComposerScopes(f) {
    var caps = composerCapabilities(f), sel = $("say-scope");
    if (!changed("say-scope", caps.map(function (c) { return [c.op, c.revision, c.attemptId]; }))) return;
    var keep = sel.value; clear(sel); sel.hidden = !caps.length;
    if (caps.length && !caps.some(function (c) { return c.op === "run/chat.send"; })) {
      var chat = el("option", "", composerOps["run/chat.send"]);
      chat.value = "run/chat.send";
      sel.appendChild(chat);
    }
    caps.forEach(function (c) { var o = el("option", "", composerOps[c.op]); o.value = c.op; sel.appendChild(o); });
    if (Array.prototype.some.call(sel.options, function (o) { return o.value === keep; })) sel.value = keep;
  }
  function openComposer(op) {
    var sel = $("say-scope");
    if (op && Array.prototype.some.call(sel.options, function (o) { return o.value === op; })) sel.value = op;
    $("say-text").focus();
  }
  // Board controls sit above Home and Work, so they stay reachable with a
  // card or a drawer open. Continue uses the action on the current card.
  function renderRunControls(f) {
    var labels = {"run/stop": "Stop", "run/resume": "Continue", "run/close": "Approve delivery", "run/amend.deny": "Deny the amendment"};
    renderComposerScopes(f);
    var pauseAction = f.paused && f.paused.actions.find(function (k) { return k.key === "y" || k.key === "⏎"; });
    var resumeChoice = f.decision && f.decision.choices.find(function (c) {
      return c.id === "requirements.confirm" || (f.decision.resume && c.id === "from-you.decide" && c.value === "allow");
    });
    var caps = runCapabilities(f).filter(function (c) {
      return labels[c.op] && !(c.op === "run/resume" && (f.inbox.inspecting || f.paused && !pauseAction));
    }), box = $("run-controls");
    box.hidden = !caps.length || route.name !== "home" && route.name !== "work";
    // Home: inside the progress panel. Work has no such panel, so the same
    // controls sit under its heading there.
    var host = $(route.name === "work" ? "work-run-slot" : "prog-head");
    if (host && box.parentNode !== host) host.appendChild(box);
    if (route.name === "home" && !box.hidden) $("home-progress").hidden = false;
    if (!changed("run-controls", [caps.map(function (c) { return [c.op, c.revision, c.attemptId]; }),
      pauseAction, resumeChoice, pending, f.act && f.act.card])) return;
    clear(box);
    popClosers = [];
    if (!caps.length) return;
    caps.forEach(function (c) {
      if (c.op === "run/stop" || c.op === "run/close" || c.op === "run/resume") {
        var style = c.op === "run/close" ? "primary" : "ghost";
        var b = el("button", style, labels[c.op]); b.type = "button";
        if (c.op === "run/resume" && (pauseAction || resumeChoice)) {
          b.disabled = pending || !f.act;
          b.title = cap((resumeChoice || pauseAction).label);
          b.onclick = function () {
            if (route.name !== "home") {
              location.hash = "#home";
              return;
            }
            return resumeChoice ? decide(resumeChoice, null, null, f) : runPausedCard(f, b.title);
          };
        } else {
          b.onclick = function () { previewSetting(newWorkRequest(c, {}), b); };
        }
        box.appendChild(b);
        return;
      }
      box.appendChild(reasonPopover(c, labels[c.op]));
    });
  }
  // reasonPopover is a stopping control that asks first: one "…" button that
  // opens a small popover with the optional reason and the confirm.
  var popClosers = [];
  var popListening = false;
  function reasonPopover(c, label) {
    var wrap = el("span", "pop-wrap"), id = "pop-" + c.op.replace(/[^a-z]/g, "-");
    var open = el("button", "ghost danger", label + "…"); open.type = "button";
    open.setAttribute("aria-haspopup", "dialog"); open.setAttribute("aria-expanded", "false"); open.setAttribute("aria-controls", id);
    var pop = el("div", "pop"); pop.id = id; pop.hidden = true; pop.setAttribute("role", "dialog"); pop.setAttribute("aria-label", label);
    var field = el("label", "pop-field", "Reason (optional)");
    var reason = el("input"); reason.maxLength = 2000; reason.setAttribute("aria-label", "Why you give this command"); reason.placeholder = "Why, for the record";
    field.appendChild(reason);
    var row = el("div", "pop-acts");
    var ok = el("button", "primary danger", label); ok.type = "button";
    var no = el("button", "ghost", "Cancel"); no.type = "button";
    row.appendChild(ok); row.appendChild(no);
    pop.appendChild(field); pop.appendChild(row);
    function close(back) { pop.hidden = true; open.setAttribute("aria-expanded", "false"); if (back) open.focus(); }
    open.onclick = function () {
      if (!pop.hidden) { close(true); return; }
      pop.hidden = false; open.setAttribute("aria-expanded", "true"); reason.focus();
    };
    no.onclick = function () { close(true); };
    pop.addEventListener("keydown", function (e) { if (e.key === "Escape") { e.stopPropagation(); close(true); } });
    ok.onclick = function () {
      var payload = {};
      if (reason.value.trim()) payload.reason = reason.value.trim();
      close(false);
      previewSetting(newWorkRequest(c, payload), open);
    };
    if (!popListening) { popListening = true; document.addEventListener("click", function (e) { popClosers.forEach(function (f) { f(e.target); }); }); }
    popClosers.push(function (target) { if (!pop.hidden && !wrap.contains(target)) close(false); });
    wrap.appendChild(open); wrap.appendChild(pop);
    return wrap;
  }
  var manualLabels = {"manual/goal": "Save goal", "manual/plan": "Draft requirements and design", "manual/architecture": "Open architecture review", "manual/tasks": "Prepare tasks", "manual/tasks.import": "Import published tasks", "manual/approve": "Approve plan", "manual/use-plan": "Bind approved plan", "manual/build": "Build", "manual/build.skip-tests": "Build without tests", "manual/build.from-scratch": "Build from scratch", "manual/review": "Review", "manual/accept-unreviewed": "Accept without review", "manual/merge": "Integrate", "manual/check": "Final check", "manual/close": "Deliver run"};
  function manualLabel(f, c, rebuild, id) {
    var name = id ? " " + id : "";
    if (c.op === "manual/build" && rebuild) return "Rebuild" + name;
    if (c.op === "manual/build.from-scratch") return "Build" + name + " from scratch";
    if (c.op === "manual/build.skip-tests" && c.taskId) return "Build" + name + " without tests";
    var label = manualLabels[c.op] + name;
    if (c.op !== "manual/merge") return label;
    if (f.manualMergeAction) label = (id ? id + " · " : "") + f.manualMergeAction;
    return c.warning ? label + " · " + c.warning : label;
  }
  // The steps of one Manual task in the Console's Tasks and Reviews. What waits
  // for a review has its own buttons, and Drop is among the task's own.
  function renderManualTask(f, t, box) {
    var wait = t.reviewWait && !t.reviewWait.historical ? t.reviewWait : {};
    var caps = ((f.settingsActions || {}).capabilities || []).filter(function (c) {
      return c.taskId === t.id && manualLabels[c.op] && !(c.op === "manual/merge" && wait.merge) && !(c.op === "manual/review" && wait.again);
    });
    var rebuild = caps.some(function (c) { return c.op === "manual/build.from-scratch"; });
    caps.forEach(function (c) {
      var button = el("button", "ghost", manualLabel(f, c, rebuild)); button.type = "button";
      button.onclick = function () { previewTask(newWorkRequest(c, {}), button); };
      box.appendChild(button);
    });
  }
  function renderManualPlanning(f) {
    var caps = ((f.settingsActions || {}).capabilities || []).filter(function (c) {
      // Home uses the chat for Manual steps and has a separate first-goal form.
      // Keep the bound Home editor mounted behind Console. A new binding
      // replaces it even if Home is hidden when the frame arrives.
      if (route.name === "home" || route.name === "console") return c.op === "manual/goal";
      return manualLabels[c.op] && c.op !== "manual/goal" && !(route.name === "architecture" && c.op === "manual/architecture");
    });
    var project = (f.settingsActions || {}).projectId;
    if (!changed("manual-planning-controls", [route.name, project].concat(caps.map(function (c) { return [c.op, c.target, c.runId, c.revision, c.attemptId, c.approvalId, c.warning]; })))) return;
    var box = clear($("manual-planning-controls")), goalBox = $("home-goal");
    var goalCap = caps.find(function (c) { return c.op === "manual/goal"; });
    var drawGoal = changed("home-goal", goalCap && [project, goalCap.target, goalCap.runId, goalCap.revision, goalCap.attemptId, goalCap.approvalId]);
    var goal;
    box.hidden = !caps.some(function (c) { return c.op !== "manual/goal"; });
    goalBox.hidden = !goalCap || route.name !== "home";
    if (!goalBox.hidden && !drawGoal && (!window.CSS || !CSS.supports("field-sizing", "content"))) resizeGoal();
    if (drawGoal) clear(goalBox);
    if (drawGoal && goalCap) {
      goal = el("textarea");
      goal.rows = 2;
      goal.placeholder = "Describe the goal";
      goal.setAttribute("aria-label", "Goal outcome");
      goal.maxLength = $("say-text").maxLength;
      goalBox.appendChild(goal);
      if (!window.CSS || !CSS.supports("field-sizing", "content")) {
        goal.oninput = resizeGoal;
        resizeGoal();
      }
    }
    var rebuilds = new Set(caps.filter(function (c) { return c.op === "manual/build.from-scratch"; }).map(function (c) { return c.taskId; }));
    caps.forEach(function (c) {
      if (c === goalCap && !drawGoal) return;
      var button = el("button", "ghost", manualLabel(f, c, rebuilds.has(c.taskId), c.taskId)); button.type = "button";
      button.onclick = function () {
        var payload = {};
        if (c.op === "manual/goal") {
          payload.text = goal.value.trim();
          if (!payload.text) { goal.focus(); return; }
        }
        previewSetting(newWorkRequest(c, payload), button);
      };
      (c.op === "manual/goal" ? goalBox : box).appendChild(button);
    });
  }
  function resizeGoal() {
    var goal = $("home-goal").querySelector("textarea");
    if (!goal) return;
    goal.style.height = "auto";
    goal.style.height = goal.scrollHeight + goal.offsetHeight - goal.clientHeight + "px";
  }
  if (!window.CSS || !CSS.supports("field-sizing", "content")) window.addEventListener("resize", resizeGoal);
  function teamCapabilities(f) {
    return ((f.settingsActions || {}).capabilities || []).filter(function (c) { return c.target.kind === "team"; });
  }
  function plannerAction(c) {
    return c.op === "team/provider.choose" || c.op === "team/provider.check";
  }
  // Team actions: each button previews and confirms its bound request. A
  // provider's sign-in only shows the command to type in a terminal; no
  // credential is typed on this page.
  var teamLabels = {"team/provider.verify": "Recheck", "team/provider.route-around": "Route its tasks around it", "team/provider.signin.start": "Show the sign-in command", "team/session.import.request": "Load an earlier session source", "team/architecture.open": "Show the accepted architecture map (read only)"};
  function teamPayload(c, value) {
    if (c.op === "team/telemetry.choose" || c.op === "team/crash-reports.choose" || c.op === "team/architecture.sync") return {value: value};
    return c.op.indexOf("team/provider.") === 0 ? {provider: c.target.id} : {};
  }
  function teamButton(c, label, value) {
    var b = el("button", "ghost", label); b.type = "button";
    b.onclick = function () { previewSetting(newWorkRequest(c, teamPayload(c, value)), b); };
    return b;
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
  function renderTeamActions(f) {
    var caps = teamCapabilities(f);
    if (!changed("team-acts", caps.map(function (c) { return [c.op, c.target.id, c.attemptId]; }))) return;
    var box = clear($("tm-acts")), open = clear($("ar-open")), n = 0;
    show("tm-acts-box", false);
    // The generated revision's buttons sit beside its offer on the
    // Architecture page.
    awSyncCap = caps.filter(function (c) { return c.op === "team/architecture.sync"; })[0] || null; awRevision();
    caps.forEach(function (c) {
      if (plannerAction(c) || c.op === "team/architecture.sync") return;
      if (c.op === "team/architecture.open") {
        var view = button("ghost", teamLabels[c.op] + (c.revision ? " · revision " + c.revision : ""), function () {
          return openAccepted(c, view);
        });
        open.appendChild(view);
        return;
      }
      var row = el("div", "acts");
      if (c.op === "team/telemetry.choose") {
        row.appendChild(el("span", "", "Usage counts"));
        row.appendChild(teamButton(c, "Keep usage counts on", "keep")); row.appendChild(teamButton(c, "Turn them off", "off"));
      } else if (c.op === "team/crash-reports.choose") {
        row.appendChild(el("span", "", "Crash reports"));
        row.appendChild(teamButton(c, "Always send", "always")); row.appendChild(teamButton(c, "Never send", "never")); row.appendChild(teamButton(c, "Ask at the next crash", "ask"));
      } else {
        var what = c.op === "team/session.import.request" ? "Earlier sessions " + (++n) : c.target.id;
        row.appendChild(el("span", "", what));
        row.appendChild(teamButton(c, teamLabels[c.op] || c.op));
      }
      box.appendChild(row);
    });
    show("tm-acts-box", !!box.firstChild);
  }
  function commandPanel(body) { return $(body && body.op === "manual/drop" ? "work-confirm" : body && body.target.kind === "memory" ? "memory-confirm" : body && body.target.kind === "architecture-element" ? "architecture-confirm" : body && body.target.kind === "team" ? "team-confirm" : body && (body.target.kind === "run" || body.op.indexOf("manual/") === 0) ? "run-confirm" : body && (body.target.kind === "task" || body.target.kind === "lane") ? "work-confirm" : "settings-confirm"); }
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
    if (r.status === "applied" && plannerAction(body) && route.name === "console" && conversationProject === body.projectId) {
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
    if (route.name === "architecture" && r.status === "applied" && body && body.requestId === r.requestId &&
        (body.op.indexOf("architecture/") === 0 || body.op === "team/architecture.sync")) awLoad();
    if (body.target.kind === "memory") memAfterReceipt(r);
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
    if (preview.route.name !== route.name || preview.route.task !== route.task) {
      closeCommandPreview();
      feedback("", "");
    } else if (preview.panel && frame && frame.settingsActions &&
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
    if (commandPreview || preview.notify || preview.route.name !== route.name || preview.route.task !== route.task ||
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
    var preview = {body: body, notify: notify, trigger: trigger, anchor: trigger && trigger.parentElement.closest("[id]"), route: route};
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
            else if (trigger && route.name === "console") focusConsoleHeading();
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
  var teamLimitsAsked = false;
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

  function refreshLimits(byHand) {
    if (byHand) setText("team-refresh-note", "Asking…");
    return postBoardStatus({action: "refresh-limits"}).then(function (r) {
      return r.json().then(function (res) {
        var text = res.text || (r.ok ? "Limits refresh requested." : "The refresh was refused.");
        if (byHand) setText("team-refresh-note", text);
        if (!r.ok) feedback("bad", text, res.commandFailureSequence);
      });
    }).catch(function () { if (byHand) setText("team-refresh-note", "The Board is not answering."); });
  }

  // byItself: the owner did nothing that this drawing answers, so it can wait
  // for the end of a press.
  function render(f, byItself) {
    if (!f) return;
    if (byItself && pressing) { frameWaits = true; return; }
    var panel = route.name === "console" && commandPreview?.panel;
    var focused = panel && panel.contains(document.activeElement) && document.activeElement;
    renderCommandFailure(f);
    if (route.name === "team" && !teamLimitsAsked) { teamLimitsAsked = true; refreshLimits(false); }
    if (!settingsRecovered) { settingsRecovered = true; recoverSetting(); }
    renderReview(f);
    renderTop(f); renderHeaderLimits(f); renderCard(f); renderInbox(f); renderHome(f); renderWork(f); renderArchitecture(f); renderMemory(f);
    renderTeam(f); renderTeamActions(f); renderActivity(f); renderSettings(f); renderRunControls(f); renderManualPlanning(f);
    renderInterruptedReceipts();
    if (route.name === "console") updateConsoleAuto(f);
    checkCommandPreview();
    if (route.name === "console") updateConsoleAttention(f);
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
  var boardFailureSequence = 0, boardFailureText = "", requestFailureText = "";
  function renderCommandFailure(f) {
    if (f && f.commandFailureSequence > boardFailureSequence) {
      boardFailureSequence = f.commandFailureSequence;
      boardFailureText = f.commandFailure || "";
      requestFailureText = "";
    } else if (f && f.commandFailureSequence === boardFailureSequence && !f.commandFailure) {
      boardFailureText = "";
    }
    var text = requestFailureText || boardFailureText;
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
        if (route.name !== "console" || !fb.animate || window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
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
      confirmStep = null;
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
          confirmStep = null;
          feedback("bad", text || "Refused: the page changed meanwhile. Look at it and choose again.", res.commandFailureSequence);
          return false;
        }
        if (x.code !== 200 || res.status === "refused") {
          if (text && body.confirmed && confirmStep && confirmStep.textOptional && sameCardBinding(frame, binding)) {
            confirmStep.prompt = text;
            setText("card-confirm-prompt", text);
          }
          feedback("bad", text || "The Board answered " + x.code + ".", res.commandFailureSequence);
          return false;
        }
        confirmStep = null;
        if (res.confirm && body.action === "decide") {
          if (!sameCardBinding(frame, binding)) { reportCardRefusal("stale-card", cardChanged); return false; }
          confirmStep = {prompt: res.confirm.prompt || text, text: !!res.confirm.text, textOptional: !!res.confirm.textOptional, binding: binding, choice: body.choice, value: body.value};
        }
        if (body.action === "decide" && body.choice === "requirements.edit") editing = null;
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

  // From the Console the architecture opens in the Console.
  function architectureAddress() {
    return route.name === "console" ? "#console/architecture" : "#architecture";
  }

  function send() {
    var box = $("say-text"), draft = box.value, text = draft.trim();
    if (!text) { box.focus(); return; }
    var max = frame && frame.act ? frame.act.sayMax : 2000;
    if (text.length > max) { feedback("bad", "Too long: at most " + max + " characters."); return; }
    var sel = $("say-scope"), cap = sel && !sel.hidden && composerCapabilities(frame).find(function (c) { return c.op === sel.value; });
    var clearDraft = function () { if (box.value === draft) box.value = ""; };
    var typedCommand = /^\/(goal|msg|say|handoff|marshal\s+(retry|build|stop\s+#?\d+))(\s|$)/i.test(text);
    if (cap && (cap.op !== "run/chat.send" || !typedCommand)) return previewSetting(newWorkRequest(cap, {text: text}), $("say-send"), clearDraft);
    return act({ action: "say", text: text }, "Send").then(function (ok) { if (ok) clearDraft(); });
  }

  function tick() {
    if (retryTimer !== null) paintRetry();
    var now = new Date(boardNow());
    if (route.name === "console" && consoleStatus) consoleStatus.tick(now);
    var c = $("t-clock");
    c.textContent = pad(now.getHours()) + ":" + pad(now.getMinutes());
    c.setAttribute("datetime", now.toISOString());
    tickLanes();
    tickLimits(now.getTime());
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
  function live(state, text) {
    if (route.name === "console" && state === "down") {
      updateConsoleAuto(frame);
      updateConsoleAttention(null);
      renderConsole(frame);
    }
    var l = $("t-live");
    l.textContent = text || "";
    l.className = "live " + toneClass(state === "live" ? "ok" : state === "down" ? "bad" : "warn") +
      (downAt && token && retrying ? " live-retry" : "");
    document.body.classList.toggle("is-down", state === "down");
    document.body.classList.toggle("is-expired", state === "down" && !token);
  }

  var retryAt = 0, offlineMessage = "";
  function retrySeconds() { return Math.max(1, Math.ceil((retryAt - performance.now()) / 1000)); }
  function paintRetry() {
    var waiting = !!token && retryTimer !== null;
    var text = offlineMessage + (waiting ? " Retrying in " + retrySeconds() + "s." : " Reconnecting…");
    $("retry-now").hidden = $("console-retry-now").hidden = !waiting;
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
    $("retry-now").hidden = $("console-retry-now").hidden = true;
  }

  function retryNow() {
    if (token && retryTimer !== null) connect();
  }

  function disconnected(why, label) {
    if (!downAt) downAt = performance.now();
    arvKey = "";
    arvAsking = null;
    clearTimeout(arvRetry);
    arvShow("", "");
    var o = $("offline");
    o.hidden = false;
    if (why.indexOf(newLinkMessage) === -1) why += " " + newLinkMessage;
    offlineMessage = "Disconnected from the Marshal Board. " + why + (lastOK ? " What you see is from " + pad(lastOK.getHours()) + ":" + pad(lastOK.getMinutes()) + ":" + pad(lastOK.getSeconds()) + "." : "");
    if (retryTimer !== null) paintRetry();
    else o.textContent = offlineMessage;
    live("down", label || "disconnected");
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
    if (!f || f.v !== 1) { disconnected("This page does not read this Board's format; reload it."); return; }
    retrying = false;
    frame = f; frameAt = performance.now(); lastOK = new Date(); retry = 0; downAt = 0;
    $("offline").hidden = true;
    live("live", "live");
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
    live("wait", retry ? "reconnecting…" : "connecting…");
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
  function evStatus(text) { $("ev-status").textContent = text || ""; }
  function evPre(text) { var p = el("pre", "ev-pre"); p.textContent = text; return p; }
  function evList(title, items) {
    var box = el("div", "ev-list");
    box.appendChild(el("h4", null, title));
    var ul = el("ul", "plain");
    items.forEach(function (t) { ul.appendChild(el("li", null, t)); });
    box.appendChild(ul);
    return box;
  }
  var drawerEvidenceRequest = 0;
  function renderDrawerEvidence(id, run, task, runId) {
    if (!changed("drawer-evidence", task ? [id, run, runId, task.state, task.note, task.kept] : [])) return;
    var request = ++drawerEvidenceRequest;
    var out = clear($("dr-evidence-body"));
    show("dr-evidence", !!task);
    if (!task) return;
    setText("dr-evidence-status", "Loading review details…");
    evGet("/api/details" + (runId ? "?run=" + encodeURIComponent(runId) : "")).then(function (x) {
      if (request !== drawerEvidenceRequest) return;
      if (!x.ok) { setText("dr-evidence-status", "Review details are unavailable."); return; }
      var evidence = (x.d.tasks || []).find(function (t) { return t.task === id; });
      if (!evidence || !(evidence.startEffort || evidence.verdict || evidence.reasons || evidence.checks || evidence.changed || evidence.diffId || evidence.retainedPath)) {
        setText("dr-evidence-status", "No review details yet.");
        return;
      }
      setText("dr-evidence-status", "");
      if (evidence.startEffort) out.appendChild(el("p", "", "Worker start effort: " + evidence.startEffort));
      // The reviewer's words are one block: the verdict, who gave it and why.
      var hasReasons = !!(evidence.reasons && evidence.reasons.length);
      var review = el("div", "note review");
      if (evidence.verdict || hasReasons) out.appendChild(review);
      if (evidence.verdict) {
        var verdict = { accept: ["Accepted", "ok"], return: ["Sent back", "warn"], reassign: ["Reassigned", "warn"], escalate: ["Needs your attention", "bad"] };
        var v = verdict[evidence.verdict] || ["Review recorded", ""];
        var head = review.appendChild(el("p", "note-head"));
        head.appendChild(el("span", "chip " + toneClass(v[1]), v[0]));
        if (task && task.reviewer) { head.appendChild(el("b", "", task.reviewer)); head.appendChild(el("span", "faint", "reviewer")); }
        review.className += " tone-" + (v[1] || "muted") + "-edge";
      }
      if (hasReasons) review.appendChild(el("div", "prose")).appendChild(evList("Reasons", evidence.reasons));
      if (evidence.checks && evidence.checks.length) out.appendChild(evList("Checks", evidence.checks));
      if (evidence.changed && evidence.changed.length) {
        var files = evList("Changed files", evidence.changed);
        files.className += " files";
        out.appendChild(files);
      }
      if (evidence.retainedPath) evRetainedEvidence(evidence.retainedPath, out);
      if (evidence.diffId) drawerDiff(evidence.diffId, out, request);
    }).catch(function () {
      if (request === drawerEvidenceRequest) setText("dr-evidence-status", "Review details are unavailable.");
    });
  }
  function evRetainedEvidence(path, into) {
    var box = into.appendChild(el("div", "ev-list"));
    box.appendChild(el("h4", null, "Retained worker evidence"));
    box.appendChild(evPre(path));
  }
  function drawerDiff(id, into, request) {
    var section = into.appendChild(el("div", "dr-diff"));
    section.appendChild(el("h4", null, "Reviewed diff"));
    var status = section.appendChild(el("p", "muted"));
    status.setAttribute("role", "status");
    var body = section.appendChild(el("div"));
    function load(page, trigger) {
      status.textContent = "Loading diff…";
      if (trigger) trigger.disabled = true;
      function unavailable() {
        if (request !== drawerEvidenceRequest) return;
        status.textContent = "The diff is unavailable. Reopen the task to try again.";
        if (trigger) trigger.disabled = false;
      }
      evGet("/api/details/page?id=" + encodeURIComponent(page)).then(function (x) {
        if (request !== drawerEvidenceRequest) return;
        if (!x.ok) { unavailable(); return; }
        clear(body);
        var d = x.d;
        status.textContent = d.note || (d.text ? "" : "No diff was saved.");
        if (d.text) {
          var pre = body.appendChild(el("pre", "dr-diff-text"));
          pre.setAttribute("tabindex", "0");
          pre.setAttribute("aria-label", "Reviewed diff");
          var preview = d.text.slice(0, 16000).split("\n", 120).join("\n");
          drawDiffLines(pre, preview);
          if (preview.length < d.text.length) {
            var all = body.appendChild(el("button", "ghost", "Show all"));
            all.type = "button";
            all.addEventListener("click", function () {
              drawDiffLines(pre, d.text);
              all.remove();
              pre.focus();
            });
          }
          if (trigger) pre.focus();
        }
        if (d.next) {
          var next = body.appendChild(el("button", "ghost", "Next files"));
          next.type = "button";
          next.addEventListener("click", function () { load(d.next, next); });
          if (trigger && !d.text) next.focus();
        }
      }).catch(unavailable);
    }
    load(id);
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
  function evMore(label, id, into, draw, status = evStatus) {
    var b = el("button", null, label);
    b.type = "button";
    b.addEventListener("click", function () {
      b.disabled = true;
      evGet("/api/details/page?id=" + encodeURIComponent(id)).then(function (x) {
        if (!x.ok) { status(x.d.text || "That page is out of date; show the details again."); b.disabled = false; return; }
        b.remove();
        if (status !== evStatus) status("");
        draw(x.d, into, status);
      }).catch(function () { status("The Board is not answering."); b.disabled = false; });
    });
    into.appendChild(b);
  }
  // evTranscript shows one page in place of the one before it.
  function evTranscript(t, into) {
    while (into.children.length > 2) into.removeChild(into.lastChild);
    var box = el("div", "ev-chat");
    (t.messages || []).forEach(function (m) {
      var row = el("div", "ev-msg");
      row.appendChild(el("b", null, "Claims to be " + m.role + (m.at ? " · " + m.at : "") + ": "));
      row.appendChild(el("span", null, m.text));
      box.appendChild(row);
    });
    if (t.older) evMore("Earlier messages", t.older, into, evTranscript);
    into.appendChild(box);
    if (t.unavailable) into.appendChild(el("p", "muted", "Earlier conversation unavailable: " + t.unavailable));
    if (t.newer) evMore("Later messages", t.newer, into, evTranscript);
  }
  function evRender(d) {
    var out = $("ev-body");
    out.textContent = "";
    if (d.paused) {
      var p = el("div", "ev-block");
      p.appendChild(el("h3", null, "Why the run is paused"));
      p.appendChild(el("p", null, pauseText(d.paused.reason)));
      if (d.paused.code) p.appendChild(el("p", "muted", "Code: " + d.paused.code));
      if (d.paused.raw) p.appendChild(evPre(d.paused.raw));
      if ((d.paused.resolutions || []).length) p.appendChild(evList("Ways forward", d.paused.resolutions.map(pauseText)));
      out.appendChild(p);
    }
    if (d.mcp) {
      var m = el("div", "ev-block");
      m.appendChild(el("h3", null, "MCP failure"));
      m.appendChild(evPre(d.mcp));
      out.appendChild(m);
    }
    (d.tasks || []).forEach(function (t) {
      var b = el("div", "ev-block");
      b.appendChild(el("h3", null, t.task + " · " + t.title + " · " + t.state));
      if (t.verdict) b.appendChild(el("p", null, "Review: " + t.verdict + (t.reviewer ? " by " + t.reviewer : "")));
      if (t.claimsRefusal) {
        b.appendChild(el("h4", null, "Hand-in claims"));
        b.appendChild(el("p", null, t.claimsRefusal));
      }
      [["Reasons", t.reasons], ["Checks", t.checks], ["Task scope", t.scope], ["Changed paths", t.changed], ["Limits", t.limits]].forEach(function (x) {
        if ((x[1] || []).length) b.appendChild(evList(x[0], x[1]));
      });
      if (t.base || t.result) b.appendChild(el("p", "muted", "Reviewed " + (t.base || "?") + " to " + (t.result || "?")));
      if (t.retainedPath) evRetainedEvidence(t.retainedPath, b);
      if (t.diffId) {
        var holder = el("div", "ev-diff");
        b.appendChild(holder);
        evMore("Show the reviewed diff", t.diffId, holder, drawDiffFiles);
      }
      out.appendChild(b);
    });
    var c = el("div", "ev-block");
    c.appendChild(el("h3", null, "Retained conversation"));
    c.appendChild(el("p", "muted", (d.transcript && d.transcript.note) || ""));
    out.appendChild(c);
    evTranscript(d.transcript || {}, c);
  }
  function evLoad() {
    evStatus("Reading…");
    evGet("/api/details").then(function (x) {
      if (!x.ok) { evStatus(x.d.text || "Details are not available."); return; }
      evStatus("");
      evRender(x.d);
    }).catch(function () { evStatus("The Board is not answering."); });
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
    $("retry-now").onclick = $("console-retry-now").onclick = retryNow;
    $("docs-link").href = docsURL;
    var runsButton = $("console-open-runs");
    runsButton?.addEventListener("click", function (event) {
      if (!consoleRuns) return;
      if (runsButton.getAttribute("aria-expanded") === "true") consoleRuns.close();
      else if (!downAt) consoleRuns.open(runsButton, {keyboard: event.detail === 0});
    });
    document.addEventListener("pointerdown", function (event) { consoleRuns?.outside(event.target); });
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
          event.defaultPrevented || event.isComposing || route.name !== "console" || document.querySelector("dialog[open]")) return;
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
      if (route.name === "console" && !viewAsked && history.state?.asked) viewAsked = {name: history.state.consoleView, fromLink: true};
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
      consoleViewBack = event.state?.consoleView || "chat";
      consoleAskedBack = !!event.state?.asked;
      returnConsoleView();
    });
    window.addEventListener("hashchange", function () { rehome(); applyRoute(true); returnConsoleView(); });
    document.querySelector(".skip").addEventListener("click", function (e) {
      e.preventDefault();
      $("main").focus();
    });
    // The pill leads to what waits: the card's main button on Home.
    $("you-pill").addEventListener("click", function (event) {
      if ($("you-pill").getAttribute("href") === "#architecture") {
        var decision = frame && frame.decision;
        var choice = decision && decision.kind === "architecture" &&
          (decision.choices || []).find(function (c) { return c.id === "architecture.open"; });
        if (choice && (!frame.review || frame.review.readOnly) && !arvHanded) {
          event.preventDefault();
          decide(choice);
        }
        return;
      }
      focusHomeAction();
    });
    ["all", "steps", "req"].forEach(function (name, i, all) {
      var id = { all: "tab-all", steps: "tab-steps", req: "tab-req" }[name];
      $(id).addEventListener("click", function () { selectTab(name, false); });
      $(id).addEventListener("keydown", function (e) {
        if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
        e.preventDefault();
        selectTab(all[(i + (e.key === "ArrowRight" ? 1 : all.length - 1)) % all.length], true);
      });
    });
    tick();
    setInterval(tick, 1000);
    $("say-send").addEventListener("click", send);
    $("ev-load").addEventListener("click", evLoad);
    $("ar-review-full").onclick = function () { arvFull(true); };
    $("ar-review-exit-full").onclick = function () { arvFull(false); };
    (function () {
      var btn = $("aw-help-btn"), pop = $("aw-help");
      function close(back) { pop.hidden = true; btn.setAttribute("aria-expanded", "false"); if (back) btn.focus(); }
      btn.onclick = function () { if (pop.hidden) { pop.hidden = false; btn.setAttribute("aria-expanded", "true"); } else close(true); };
      pop.addEventListener("keydown", function (e) { if (e.key === "Escape") { e.stopPropagation(); close(true); } });
      btn.addEventListener("keydown", function (e) { if (e.key === "Escape" && !pop.hidden) { e.stopPropagation(); close(true); } });
      document.addEventListener("click", function (e) { if (!pop.hidden && e.target !== btn && !pop.contains(e.target)) close(false); });
    })();
    $("ar-review-skip").onclick = function () {
      var now = architectureOpen ? $("console-map").querySelector(".ca-panel") : $("h-now");
      if (architectureOpen) now.setAttribute("tabindex", "-1");
      now.focus({ preventScroll: true });
      now.scrollIntoView({ block: "center" });
    };
    $("say-text").addEventListener("keydown", function (e) {
      if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); }
    });
    spendLink(function () {
      connect();
      if (!token) return;
      problemState.connected = true;
      problemLoadResults();
    });
  });
})();
