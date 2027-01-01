// The page of Marshal: the conversation, and the sections that open beside it.
// It reads the stream of frames, keeps the address (#console/<section>), sends
// what the user presses and loads the module of each part. Every value from the
// frame is written with textContent, never as HTML.
"use strict";
(function () {
  var $ = function (id) { return document.getElementById(id); };
  var frame = null, displayed = null, lastOK = null;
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
          if (r.status !== 401) {
            button.disabled = false;
            disconnected("Marshal could not reopen this page. Try again.", false);
            return;
          }
          if (againKey() === key) againKey(null);
          button.disabled = false;
          disconnected("This page could not be opened again.", false, true);
        });
      })
      .catch(function () { button.disabled = false; disconnected("Marshal is not answering.", true); });
  }

  function loseSession(restarted, revoked) {
    token = null;
    disposeConsoleAttention();
    disposeConsoleConversation();
    disposeConsoleArchitecture();
    cancelRetry();
    try { sessionStorage.removeItem(tokenKey); } catch (e) { /* in memory only */ }
    // Marshal said that it starts anew, and is back: that is no sign-out.
    if (revoked) {
      againKey(null);
      disconnected("This link was used before, so the page it opened was signed out for safety.", true, true);
      return;
    }
    if ((restarted || startsAnew()) && againKey()) { openAgain(); return; }
    disconnected(startsAnew() ? "Marshal has started anew, so this page has to be opened again." : "This page is signed out.", false, true);
  }

  // Another folder was opened or a saved copy brought back in this window. Marshal
  // then starts anew and does not know the open pages; each opens itself again.
  function startsAnew() {
    var places = frame?.places || {};
    return !!(frame?.restarting || places.copies?.then || places.install?.then);
  }

  // Marshal's clock counts down to a reset, also on a device whose own clock
  // is wrong. Its answers have the time to the second, so a small difference
  // is none.
  var clockOff = 0;
  function boardNow() { return Date.now() + clockOff; }
  // Since when the page has no connection, 0 while it has one. The clocks of the frame
  // stop then: they do not run on data that is no longer live.
  var downAt = 0;

  function boardFetch(path, options) {
    // A late refusal belongs to the session sent, even if a new link has opened.
    var sent = options?.headers?.Authorization;
    return fetch(path, options).then(function (r) {
      if (r.status === 401 && token && sent === auth().Authorization) {
        loseSession(r.headers?.get?.("X-Marshal-Restart") === "1", r.headers?.get?.("X-Marshal-Board-Link-Reused") === "1");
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
          if (x.d.warning) showFailure(x.d.warning);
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
  function setText(id, text) { $(id).textContent = text; }
  function pad(n) { return n < 10 ? "0" + n : "" + n; }

  // Sections are rebuilt only when what they show changed, so a frame that
  // only moved a clock does not take the focus from under the owner.
  var sigs = {};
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
  function conversationPost(body, signal) {
    return boardFetch("/api/conversation", {
      method: "POST", cache: "no-store", credentials: "omit", body: JSON.stringify(body), signal,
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
        const conversation = displayed?.conversation?.id;
        return conversation && displayed.act && function () {
          return conversationPost({conversation, request: conversationRequestID(), action: "new"}).then(function (reply) {
            if (reply.status !== "done") feedback("bad", reply.text || "The conversation could not be opened.");
            return refresh();
          }, function () { feedback("bad", "Marshal is not answering."); });
        };
      },
      told: function (good, text) { feedback(good ? "" : "bad", text); refresh(); },
      redraw: function () { if ($("offline").hidden && frame) updateConsoleConversation(frame); }
    });
    // What waits is next to the box it was written in.
    $("console-composer").prepend(document.querySelector(".console-delivery"));
    return consoleDelivery.update(f);
  }

  // The model window and the files, for the same conversations. The provider's script
  // uses the list of files and commands, so that one is asked for first.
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
  var providerFunctions = {
    now: boardNow,
    post: function (body) { return providerFetch("/api/conversation/provider", "application/json", JSON.stringify(body)); },
    attach: function (id, request, file) {
      return providerFetch("/api/conversation/file?" + new URLSearchParams({ conversation: id, request: request, name: file.name || "" }), file.type || "application/octet-stream", file);
    },
    id: conversationRequestID,
    // One press for an engine that cannot be used yet, as on the Team page.
    team: function (button, action, fields) { return pressPlace(button, "team", action, fields); },
    again: conversationPause
  };

  var conversation, conversationProject, conversationOwner, conversationLoading, conversationReady, conversationClosed;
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
  // sayFromConsole sends the words of the message box. The answer is the composer's.
  function sayFromConsole(text) {
    var max = frame && frame.act ? frame.act.sayMax : 0;
    if (max && text.length > max) return Promise.resolve({message: "Too long: at most " + max + " characters."});
    if (pending) return Promise.resolve({message: "Wait for the previous action to finish."});
    return act(text).then(function (ok) {
      // The message itself appears in the conversation.
      return ok ? {accepted: true, message: ""} : {message: $("command-failure").textContent || "Not sent. Try again."};
    });
  }
  function disposeConsoleConversation() {
    if (consoleDelivery) consoleDelivery.dispose();
    consoleDelivery = null;
    if (conversation) conversation.dispose();
    conversation = null;
  }

  var consoleAttention, attentionModule, attentionLoading, attentionFailed, attentionProject, attentionOwner;
  function disposeConsoleAttention() {
    if (!consoleAttention) return;
    consoleAttention.dispose();
    consoleAttention = null;
  }

  var consoleArchitecture, architectureModules, architectureLoading, architectureProject, architectureOwner;
  var architectureOpen = false, architectureOffline = false;

  // The optional views by their place in architectureModules. One that did not
  // load is asked for again after a pause, under a new address: a browser may
  // remember the failure of the old one.
  var optionalViews = {
    2: again => Promise.all([import("/console-logs.js" + again), import("/console-logs-adapter.js" + again)]),
    3: again => import("/console-health-adapter.js" + again)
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
      if (viewsCame && frame) updateConsoleArchitecture(frame);
    });
  }

  var consoleLogs, logsOpen = false;
  var consoleHealth, healthFrame, healthSystem, healthView = "";

  function showConsoleView(current) {
    var open = current === "architecture", logs = current === "logs";
    var health = current === "limits" || current === "host" ? current : "";
    var own = ownSections.indexOf(current) >= 0 ? current : "";
    if (architectureOpen === open && logsOpen === logs && healthView === health && sectionOpen === own) return;
    leaveSection();
    sectionOpen = own;
    if (consoleHealth) {
      consoleHealth.dispose();
      consoleHealth = healthFrame = null;
      $("console-health").hidden = true;
    }
    healthView = health;
    architectureOpen = open;
    logsOpen = logs;
    $("console-chat").hidden = $("console-composer").hidden = open || logs || !!health || !!own;
  }

  // A view asked for by an address or a button of the Console, until the views
  // are there. viewHere keeps them; Chat ends it.
  var viewAsked = null, viewHere = false;
  function openConsoleView(name, step) {
    viewAsked = {name: name, step: step};
    if (frame) renderConsole(frame);
  }
  function openAskedView() {
    var asked = viewAsked, name = asked.name;
    viewAsked = null;
    var module = {logs: 2, limits: 3, host: 3}[name];
    if (module && !architectureModules[module] || name === "logs" && !consoleLogs) {
      feedback("bad", "This view could not be loaded. Reload the page to try again.");
      return;
    }
    viewHere = true;
    if (asked.step) rememberConsoleView(name);
    goConsoleView(name);
    openDetail(name, asked.detail);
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
    // A part can say the same outcome as the page. Announce matching text once.
    if (typeof MutationObserver !== "undefined") {
      var sources = [$("console-attention"), $("console-composer")];
      var echoes = new WeakMap();
      function reconcile() {
        var messages = new Set();
        host.querySelectorAll("#command-failure, #feedback").forEach(line => messages.add(line.textContent));
        sources.forEach(function (source) {
          source.querySelectorAll(".ca-status, .cc-feedback").forEach(function (line) {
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
      if (route.view !== "chat" || consoleArchitecture) viewAsked = {name: route.view, focus: focus, detail: route.detail};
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

  var pending = false; // a message is on its way

  // ---- header and nav ------------------------------------------------------
  // One saved choice for this browser.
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
    if (look.navigation && sectionsForm !== form) {
      sectionsForm = form;
      if (consoleNav) consoleNav.layout();
    }
  }

  // What Marshal has to say before anything else: what is missing on this
  // computer, and an earlier crash. It stands over the conversation.
  var firstModule, firstLoading, firstHost;
  function updateFirst(f) {
    var host = $("console-first"), install = f?.places?.install;
    if (!host) return;
    var needed = install && ((install.checks || []).some(c => !c.ready && !c.canWait) || install.question || install.outcome || install.moved);
    if (!needed && !firstHost) return;
    if (!firstModule) {
      if (!firstLoading) firstLoading = Promise.all([import("/console-report.js"), sectionStyle("report")]).then(function (x) {
        firstModule = x[0];
        updateFirst(frame);
      }).catch(function () { firstLoading = null; });
      return;
    }
    if (!firstHost) firstHost = firstModule.mountFirst(host, {press: pressPlace, get: evGet, feedback: feedback});
    firstHost.update(install, !!downAt, f?.workers);
  }

  // What waits for the user in other places. One press opens the place.
  var waitsModule, waitsLoading, waitsHost;
  var waitsPage = {};
  var treeModule, treeLoading, chatTree, mapTree, mapSlot;
  // As much as the tree takes above the message box is left free below it, see app.css.
  const treeRoom = () => $("console-shell").style.setProperty("--tree-room", $("console-tree").offsetHeight + "px");
  function updateTree(f) {
    const state = !downAt && f?.places?.tree;
    if (!treeModule) {
      if (state && !treeLoading) treeLoading = import("/console-tree.js").then(m => {
        treeModule = m;
        updateTree(frame);
      }).catch(() => { treeLoading = null; });
      return;
    }
    const send = (b, action, fields) => pressPlace(b, "tree", action, fields);
    if (!chatTree) {
      chatTree = treeModule.mountTree($("console-tree"), false, send,
        () => goSection("architecture"), () => $("console-composer").querySelector(".cc-input")?.focus());
      if (typeof ResizeObserver === "function") new ResizeObserver(treeRoom).observe($("console-tree")); // a window of another width
    }
    const conversation = f?.conversation?.kept, turn = f?.thread?.turns?.at(-1)?.kept;
    chatTree.update(state, f?.folder, state?.CanPlan && conversation && turn ? {conversation, turn} : null, {talking: waitsPage.talking, under: waitsPage.card || workAsks(f)});
    treeRoom(); // at once: a busy browser tells of a new size only later, and a click can come before
    const slot = $("console-map").querySelector(".tree-slot");
    if (slot !== mapSlot) {
      mapSlot = slot;
      mapTree = slot && treeModule.mountTree(slot, true, send, () => {
        consoleArchitecture?.reload();
        $("console-map").querySelector(".ca-root")?.scrollIntoView?.({block: "start"});
      }, () => goSection("chat"));
    }
    mapTree?.update(architectureOpen && state, f?.folder, null, {unmapped: f?.places?.map?.state === "none"});
  }
  // Beside a conversation one thing at a time stands open, and the others are a line each:
  // first the card of a question, then the question of a worker, then what the tree asks.
  const workAsks = f => (f?.waits || []).some(w => w.blocks && w.choices?.length);
  const treeAsks = tree => !!(tree && (tree.Question || tree.Plan || tree.Suggestion));
  function updateWaits(f) {
    var waits = f && !downAt && f.waits || [];
    if (!waits.length && !waitsHost && !f?.places?.work?.jobs?.some(j => j.fixing)) return;
    if (!waitsModule) {
      if (!waitsLoading) waitsLoading = import("/console-waits.js").then(function (x) { waitsModule = x; updateWaits(frame); }).catch(function () { waitsLoading = null; });
      return;
    }
    if (!waitsHost) waitsHost = waitsModule.mountWaits($("console-waits"), openWait, (b, wait, choice) => wait.place === "tasks" ?
      pressPlace(b, "work", choice.action || "answer", choice.action ? {id: wait.id, decision: wait.run?.decision, ...choice.fields} : {id: wait.job, question: wait.question, choice: choice.id, ...choice.fields}) :
      pressPlace(b, wait.place, "choose", {id: wait.id, choice: choice.id, seen: wait.seen, target: wait.target, targetSeen: wait.targetSeen}));
    waitsHost.update(waits, {...waitsPage, tree: treeAsks(!downAt && f?.places?.tree) && !workAsks(f), work: !downAt && f?.places?.work, engines: f?.settings?.engines});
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
      postJSON("/api/conversation/provider", {conversation: displayed?.conversation?.id, request: conversationRequestID(), action: "unpoint"})
        .then(refresh, function () { feedback("bad", "Marshal is not answering."); })
        .finally(function () { away.disabled = false; });
    };
    host.append(el("span", "", "About " + about), away);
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
      target = null;
    }
    function showHint(event) {
      if (event.pointerType === "touch") return;
      // A tap focuses a button too. The hint is for a keyboard's focus.
      if (event.type === "focusin" && !event.target.matches?.(":focus-visible")) return;
      var button = event.target.closest?.("button");
      if (!button || button === target || button.disabled || button.dataset.hint === "none") return;
      // What a button already says in words is not said twice.
      if (!button.dataset.hint && !button.getAttribute("aria-keyshortcuts") &&
        /\w{2}/.test(button.innerText)) return;
      hide();
      target = button;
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
      postJSON("/api/link", {}).then(function (r) {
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
    var menu = $("console-menu");
    if (!menu) return;
    setupOwnPage(menu);
    if (consoleTheme && menu.appendChild) {
      var theme = el("button", "", "Theme options");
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

  // These plain scripts only declare factories. Load them once, then use
  // the current route and frame even if either changed during the download.
  // They run in the order in which they are asked for, however they arrive: a
  // script may use the ones before it, and has to ask whether a later one is there.
  function loadConversationScript(src) {
    return new Promise(function (resolve, reject) {
      var script = document.createElement("script");
      script.src = src;
      script.async = false;
      script.onload = resolve;
      script.onerror = reject;
      document.head.appendChild(script);
    });
  }

  function closed(removed = false) {
    if (!token) return;
    token = null;
    retrying = resting = false;
    cancelRetry();
    clearTimeout(asksFrames);
    leaveStream?.();
    downAt = performance.now() || 1;
    offlineMessage = removed ? "Marshal was removed." : "Marshal is closed. Start it again in this folder to go on.";
    $("console-again").hidden = true;
    $("offline").hidden = false;
    $("offline").textContent = offlineMessage;
    live("down");
  }

  // Ask at the time of the press, even if the last frame showed no work.
  var closeButton = $("console-close");
  closeButton.onclick = function () {
    if (downAt) return;
    pressPlace(closeButton, "window", "close").then(function (reply) {
      if (reply?.status !== "done") return;
      if (!reply.confirm) return closed();
      if (downAt) return;
      var dialog = el("dialog", "console-theme");
      dialog.setAttribute("aria-label", "Close Marshal");
      var stay = el("button", "", "Stay"), stop = el("button", "", "Stop the work and close");
      dialog.append(el("h2", "", "Closing Marshal stops the work that is running."), stay, stop);
      stay.onclick = function () { dialog.close(); };
      stop.onclick = function () {
        dialog.close();
        if (!downAt) pressPlace(closeButton, "window", "stopAndClose").then(reply => {
          if (reply?.status === "done") closed();
        });
      };
      dialog.onclose = function () { dialog.remove(); };
      $("console-shell").appendChild(dialog);
      dialog.showModal();
    });
  };

  function consoleTools(f) {
    var items = [];
    if (consoleTheme) items.push(["Theme", "Follow system, light or dark", consoleTheme]);
    // Marshal's own Auto. An engine's auto mode is one of its permissions.
    var auto = f.places?.auto;
    if (auto?.locked) items.push([auto.name, "Soon", () => goSection("auto"), auto.does, true]);
    for (const one of f.places?.work?.functions || []) items.push([one.name, one.ready ? one.does : one.why || one.does, () => goSection("tasks", "function:" + one.id)]);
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

  // The message box and the list of functions beside it.
  function consoleFunctions(slot) {
    var functions;
    return {
      mount: function (composer) {
        functions = createConsoleFunctions(composer);
        slot.append(functions.element);
      },
      update: function (f, state) {
        state.tools = () => f ? consoleTools(f) : [];
        state.empty = !!f && !f.thread?.turns?.length && !f.decision;
        state.contextWindow ??= f?.marshal?.contextWindow;
        state.tokens = f?.console?.status?.tokens;
        state.contextPct ??= f?.console?.status?.contextPct;
        // Offline the draft stays, without anything to choose.
        functions.update(state, !!f);
      },
      dispose: function () {
        functions.dismiss();
        functions.element.remove();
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
    var project = f.folder;
    if (conversation && (project !== conversationProject || !!f.act !== conversationOwner)) {
      disposeConsoleConversation();
    }
    if (!project || !document.head) return;
    var dock = $("console-composer"), slot = $("console-functions");
    // Frames come while the scripts do. None is drawn before the last script ran.
    if (!conversationReady) {
      if (!conversationLoading) {
        var scripts = ["/console-marks.js", "/console-ask.js", "/console-particles.js", "/console-living.js", "/console-level.js", "/console-thread-turn.js", "/console-reading.js", "/console-pair.js", "/console-thread.js", "/console-composer.js", "/console-functions.js", "/console-conversation.js"];
        // The names of engines and models, for the scripts that import nothing.
        import("/console-engines.js").then(function (module) {
          window.consoleNames = module;
          if ($("offline").hidden && frame) render(frame, true);
        }, function () { /* The names stay as they came. */ });
        conversationLoading = Promise.all(scripts.map(loadConversationScript))
          .then(function () {
            conversationReady = true;
            setText("console-thread", "");
            if ($("offline").hidden) updateConsoleConversation(frame);
          }, function () { // only a script that did not come, never a fault in drawing
            conversationLoading = null; // the next frame asks for them once more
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
      createConsoleThread.held = function () { return pressing; };
      createConsoleThread.team = f.act ? function (button, action, fields) { return pressPlace(button, "team", action, fields); } : null;
      // What went wrong is written into the report. Nothing is sent by this.
      createConsoleThread.report = frame?.places?.install?.can?.report ? function (why) { goSection("report", "The reply ended early: " + why); } : null;
      conversation = mountConsoleConversation($("console-thread"), dock, {
        composer: consoleFunctions(slot),
        draft: consoleDraft, say: sayFromConsole, provider: providerFunctions
      });
    }
    // It comes after the conversation is on the page, which takes it in when it is there.
    if (f.conversation) loadConsoleProvider();
    var drawn = withDelivery(f);
    createConsoleThread.goBack = consoleDelivery && f.act && f.conversation?.facts?.can?.copy ? turn => consoleDelivery.goBack(turn) : null;
    createConsoleThread.two = f.act && f.conversation?.facts?.second ? pressTwo : null;
    conversation.update(drawn);
  }

  // One press about the two models of the conversation. A lost answer is asked for
  // again under the same ID, so that it never becomes a second press.
  function pressTwo(button, body) {
    var whole = {conversation: displayed?.conversation?.id, request: conversationRequestID(), ...body};
    if (body.action === "stop") whole.turn = displayed?.conversation?.facts?.turn?.id;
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

  function updateConsoleArchitecture(f) {
    if (conversationClosed || !token) return;
    var project = f && f.folder;
    var kept = viewHere ? consoleViewNow() : "chat";
    if (viewAsked) viewHere = true;
    var wanted = viewHere;
    var map = $("console-map");
    if (consoleArchitecture && (!wanted || !project || project !== architectureProject || !!f.act !== architectureOwner)) {
      var focused = map.contains(document.activeElement) ||
        (logsOpen && $("console-logs").contains(document.activeElement)) ||
        (healthView && $("console-health").contains(document.activeElement)) ||
        (sectionOpen && $("console-section").contains(document.activeElement));
      disposeConsoleArchitecture();
      if (wanted && project && kept !== "chat" && !viewAsked) viewAsked = {name: kept};
      if (focused) focusConsoleHeading();
    }
    if (!wanted || !project) return;
    if (!$("offline").hidden) {
      if (consoleArchitecture) {
        architectureOffline = true;
        if (healthView) {
          $("console-health").querySelectorAll("button").forEach(button => { button.hidden = true; });
        }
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
          optionalViews[3]("").catch(() => null)
        ])
          .then(function (modules) {
            architectureModules = modules;
            viewsAskedAt = Date.now();
            if (frame) { updateConsoleArchitecture(frame); updateTree(frame); }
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
    // Logs that came later are mounted with the map, while the conversation is on
    // screen, so that no open view is lost.
    if (viewsCame && consoleArchitecture && !architectureOpen && !logsOpen && !healthView && !sectionOpen) disposeConsoleArchitecture();
    if (!consoleArchitecture) {
      viewsCame = false;
      architectureProject = project;
      architectureOwner = !!f.act;
      var logs = architectureModules[2];
      if (logs) consoleLogs = logs[1].mountConsoleLogsView($("console-logs"), logs[0]);
      consoleArchitecture = architectureModules[1].mountConsoleArchitecture(map, architectureModules[0], {
        get: evGet,
        // One press, for the map alone.
        press: (button, action, fields) => architectureOffline ? Promise.resolve(null) : pressPlace(button, "map", action, fields),
        feedback: feedback,
        grow: (...args) => mapTree?.grow(...args),
        study: button => mapTree?.study(button),
        chat: draft => {
          goSection("chat");
          if (draft) $("console-composer").dispatchEvent(new CustomEvent("marshal-draft", {detail: {text: draft}}));
        }
      });
    }
    if (architectureOffline) {
      architectureOffline = false;
      $("console-chat").hidden = architectureOpen || logsOpen || !!healthView || !!sectionOpen;
      if (healthView) $("console-health").querySelectorAll("button").forEach(button => { button.hidden = false; });
      // Mark the hidden map stale before reopening so reconnect reads once.
      consoleArchitecture.reload();
    }
    if (viewAsked) openAskedView();
    // Back in the conversation, the views are over.
    if (viewHere && consoleViewNow() === "chat") {
      disposeConsoleArchitecture();
      return;
    }
    if (consoleArchitecture) updateConsoleViews(f, consoleViewNow());
  }

  function consoleViewNow() {
    return architectureOpen ? "architecture" : logsOpen ? "logs" : healthView || sectionOpen || "chat";
  }
  function goConsoleView(current) {
    showConsoleView(current);
    renderConsole(frame);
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
    try { history.pushState({consoleView: current, asked: true}, "", "#console"); } catch (e) { /* Back then leaves the Console. */ }
  }
  var consoleViewBack, consoleAskedBack;
  function returnConsoleView() {
    var current = consoleViewBack;
    consoleViewBack = undefined;
    if (current === undefined || !frame ||
        current === consoleViewNow() || architectureOffline) return;
    if (!consoleArchitecture) {
      if (consoleAskedBack && current !== "chat") openConsoleView(current, false);
      return;
    }
    goConsoleView(current);
  }

  function updateConsoleViews(f, current) {
    consoleArchitecture.update(f, {current});
    consoleLogs?.update(f, {current});
    if (healthView && !architectureOffline) updateConsoleHealth(f);
    if (sectionOpen) updateSection(f);
  }

  function updateConsoleHealth(f) {
    var slot = $("console-health");
    if (!consoleHealth) {
      slot.hidden = false;
      slot.scrollTop = 0;
      var pane = architectureModules[3].mountConsoleHealth(slot, healthView, {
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
  //   get(path)                            {ok, code, d}
  //   press(button, place, action, fields) carries it out with this one press
  //   save(path, name), send(path, file)   a file for the browser, and one from it
  //   feedback(kind, text), now(), show(section, detail)
  var consoleNav, navModule, navLoading, navView = "chat";
  var sectionOpen = "", section = null, sectionModules = {}, sectionAsked = 0;

  function leaveSection() {
    var slot = $("console-section");
    sectionAsked++;
    if (!sectionOpen) return;
    forgetFailure();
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
    const target = {section: place, action: action};
    if (place === "work" && (action === "accept" || action === "settle")) target.conversation = displayed?.conversation?.kept;
    if (place === "map" && (action === "talk" || action === "point")) target.conversation = displayed?.conversation?.id;
    return postJSON("/api/do", Object.assign({}, fields, target)).then(function (r) {
      if (r.ok && r.d.status === "done") {
        feedback("", "");
        forgetFailure();
        if (place === "install" && action === "uninstall") closed(true);
        return r.d;
      }
      const onCard = (action === "joinbranch" || action === "undojoin") && $("console-waits").contains(button);
      if ((place === "tree" || onCard) && r.d?.text) return r.d;
      if (!r.d?.state) feedback("bad", r.d?.text || "Marshal is not answering.");
      if (place === "work" && r.d?.version >= 0) refusedWork = {id: fields.id, version: r.d.version};
      return r.d?.state ? r.d : null;
    }, function () { feedback("bad", "Marshal is not answering."); return null; }).finally(function () { if (button) button.disabled = false; });
  }

  function sectionBoard(id, slot) {
    var mine = sectionAsked;
    function here(button) { return mine === sectionAsked && sectionOpen === id && !downAt && (!button || slot.contains(button)); }
    return {
      id: id, get: evGet, now: boardNow, feedback: feedback,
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
      show: goSection
    };
  }

  function updateSection(f) {
    var id = sectionOpen, slot = $("console-section");
    if (section) {
      section.update(f, {now: boardNow(), offline: !!downAt});
      return;
    }
    // The names of the sections come with the way to them, which can arrive later.
    if (!slot.hidden || !navModule) return;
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
      openConsoleView(id, true);
      if (viewAsked) viewAsked.detail = detail;
      else openDetail(id, detail);
    }
  }

  // The user's choice in Settings of how the sections stand: "menu" opens them from
  // the M, "icons" keeps a rail of them in sight. A phone always has the menu.
  var sectionsForm = "menu";

  function updateConsoleNav(f) {
    var root = $("console-nav");
    if (!root) return;
    if (!navModule) {
      if (!navLoading) navLoading = import("/console-nav.js").then(function (module) {
        navModule = module;
        updateConsoleNav(frame);
        if (sectionOpen && frame) updateSection(frame);
      }).catch(function () { navLoading = null; });
      return;
    }
    if (!consoleNav) {
      var phone = window.matchMedia("(max-width:719px)");
      consoleNav = navModule.mountConsoleNav(root, {open: goSection, sheet: () => phone.matches || sectionsForm === "menu",
        theme: () => consoleTheme.set(document.documentElement.dataset.theme === "light" ? "dark" : "light"),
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

  function focusConsoleHeading() {
    $("console-lead").focus();
  }

  function updateConsoleAttention(f) {
    var slot = $("console-attention");
    if (!slot || !token || conversationClosed) return;
    if (!f || !$("offline").hidden) {
      if (consoleAttention) {
        consoleAttention.update(null);
      }
      return;
    }
    if (!attentionModule) {
      if (!attentionLoading) {
        attentionLoading = import("/console-attention.js").then(function (module) {
          attentionModule = module;
          if (frame && !conversationClosed) renderConsole(frame);
          updateConsoleAttention(frame);
        }, function () {
          attentionFailed = true;
          updateConsoleAttention(frame);
        });
      }
      if (attentionFailed) {
        setText("console-attention", f.decision ? "Could not load this card. Reload the page to try again." : "");
      }
      return;
    }

    var project = f.folder;
    if (consoleAttention && (attentionProject !== project || attentionOwner !== !!f.act)) disposeConsoleAttention();
    if (!consoleAttention) {
      attentionProject = project;
      attentionOwner = !!f.act;
      consoleAttention = attentionModule.mountConsoleAttention(slot, {send: postAction, refresh, feedback, open: () => goSection("chat")});
    }
    consoleAttention.update(f);
  }

  // consoleLead is the Console's heading: one sentence on what waits on the
  // owner, or else on what Marshal does.
  function consoleLead(f) {
    if (!f) return "Marshal Console";
    if (!$("offline").hidden) return token ? "Showing the last known state." : "This page is signed out.";
    var c = f.console;
    // "One" would contradict the count on the card.
    if (c.attention) return c.attention.remaining > 0 ? "More than one thing waits on you." : "One question waits on you.";
    var queued = f.conversation?.queue || [];
    if (queued.some(function (m) { return m.state === "uncertain"; })) return "One message waits for your answer.";
    if (f.system?.thermalGuard) return "The host is warm.";
    // A reply that waits for a limit does not work.
    if (c.run === "working") return (f.thread?.turns || []).at(-1)?.waits ? "Marshal is waiting." : "Marshal is working.";
    // The same that stands under it with its buttons, and in the memory.
    var tree = f.places?.tree;
    var decision = tree && (tree.Offer.Show || tree.Plan || tree.Suggestion || tree.Study && !tree.Study.Saved && !tree.Chosen);
    var elsewhere = f.waits || [], asks = elsewhere.filter(w => w.blocks).length, more = elsewhere.length;
    if (tree?.Question) return asks ? "More than one thing waits on you." : "One question waits for your answer.";
    if (tree?.Running && !more) return "Marshal is working.";
    if (decision && !tree.Running) more++;
    if (asks && elsewhere.some(w => w.blocks && (w.place === "tasks" || w.choices?.length))) return (asks === 1 ? "One question waits" : asks + " questions wait") + " for your answer.";
    if (asks) return asks === 1 ? "One question waits in another place." : asks + " questions wait in other places.";
    var proposed = Math.max(elsewhere.filter(w => w.place === "memory").length, (f.places?.memory?.waiting || []).length);
    if (proposed && proposed >= more) return (proposed === 1 ? "One memory waits" : proposed + " memories wait") + " for your word.";
    // What the two discussed can have been an order that both left undone. Such a reply has
    // one line of its own below it. A second one was saved later, such as at an Accept, and
    // then the folder may have changed since.
    var last = (f.thread?.turns || []).at(-1);
    if (!more && last?.unchanged && !(last.after?.length > 1)) return "Nothing was changed in the folder.";
    return !more ? "Nothing waits on you." : more === 1 ? "One thing waits for your word." : more + " things wait for your word.";
  }

  // An empty conversation begins in the middle of the page. With the first
  // message the box travels to its place at the foot.
  var beginnings = ["Read this project and explain it", "Find the weakest part and fix it", "Plan the next feature with me"];
  // Only the box moves when the page begins.
  function consoleStart(on, last) {
    var shell = $("console-shell"), box = $("console-composer"), starts = $("console-starts");
    if (!starts || !shell.toggleAttribute) return;
    if (on && !starts.firstChild) consoleBeginnings(starts, box);
    if (on) offerLast(starts, last);
    show("console-starts", on);
    if (on === shell.hasAttribute("data-start")) return;
    var from = box.getBoundingClientRect().top;
    shell.toggleAttribute("data-start", on);
    var way = from - box.getBoundingClientRect().top;
    if (!on && way && !document.hidden && box.animate && window.matchMedia("(prefers-reduced-motion: no-preference)").matches)
      box.animate([{transform: "translateY(" + way + "px)"}, {transform: "none"}], {duration: 460, easing: "cubic-bezier(.25,1,.5,1)"});
  }
  function consoleBeginnings(starts, box) {
    beginnings.forEach(function (words) {
      var b = el("button", "", words);
      b.type = "button";
      b.onclick = function () {
        var input = box.querySelector(".cc-input");
        if (!input || input.readOnly) return;
        var empty = !input.value;
        input.value = empty ? words : input.value + "\n" + words;
        input.dispatchEvent(new Event("input", {bubbles: true}));
        if (empty) box.querySelector(".cc-submit").click();
        input.focus({preventScroll: true});
      };
      starts.append(b);
    });
  }

  // One press goes on with the conversation that was used last.
  function offerLast(starts, last) {
    var b = starts.querySelector(".go-on");
    if (!last) return b?.remove();
    if (!b) {
      b = el("button", "go-on");
      b.type = "button";
      starts.insertBefore(b, starts.firstChild);
    }
    var name = Array.from(last.title), words = "Go on with: " + (name.length > 40 ? name.slice(0, 39).join("") + "…" : last.title);
    if (b.textContent !== words) b.textContent = words;
    b.title = last.title;
    b.onclick = function () { openWait({place: "chat", id: last.id}, b); };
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
    if (c.attention) return (left > 0 ? left + 1 + " need you" : "1 needs you") + " · Marshal";
    var others = (f && f.waits || []).filter(w => w.blocks).length + (f?.places?.tree?.Question ? 1 : 0);
    if (others) return (others === 1 ? "1 needs you" : others + " need you") + " · Marshal";
    return (c.run === "working" ? "Working · " : "") + "Marshal";
  }

  // Sentences of Marshal that belong to no reply. They stand here until they are
  // closed, then in no window any more.
  // One line of them is enough beside a conversation, the newest: a press shows them all, whole.
  var allNotices = false;
  function drawNotices(f) {
    var told = f && f.notices || [], box = $("console-notice"), words = box.querySelector(".told-words"), shut = box.querySelector("[aria-label]"), several = told.length > 1;
    if (!f || !changed("console-notice", [f.dismissed, told, allNotices])) return;
    var newest = briefly(told.at(-1) || ""), more = several || newest !== told[0] || newest.length > 160;
    box.querySelectorAll(".notice-all").forEach(old => old.remove());
    words.replaceChildren(...(allNotices ? told : [newest]).map(one => el("p", "", one)));
    box.classList.toggle("notice-brief", more && !allNotices);
    if (more) {
      var all = el("button", "notice-all", allNotices ? "Show less" : several ? "Show all " + told.length : "Show all");
      all.type = "button";
      all.setAttribute("aria-expanded", String(allNotices));
      all.onclick = function () { allNotices = !allNotices; drawNotices(frame); box.querySelector(".notice-all")?.focus(); };
      box.insertBefore(all, shut);
    }
    // Nobody closes one that they have not seen without knowing it.
    shut.textContent = several ? "Dismiss all" : "Dismiss";
    shut.setAttribute("aria-label", several ? "Dismiss all notices" : "Dismiss notice");
    shut.onclick = function () {
      box.hidden = true;
      allNotices = false;
      conversationPost({request: conversationRequestID(), action: "noticed", revision: f.dismissed, value: String(told.length)}).then(refresh, function () { feedback("bad", "Marshal is not answering."); });
    };
    box.hidden = !told.length;
  }
  // The name of a piece of work can be the whole order. Its beginning tells which one it is.
  const briefly = text => text.replace(/“([^”]{61,})”/g, (_, name) => "“" + [...name].slice(0, 60).join("").trimEnd() + "…”");

  // Those that stand by themselves, with a list or a button of their own. Beside a conversation
  // the newest shows whole lines of its beginning, and a press shows them all (see the styles).
  var allTold = false;
  function drawTold(f) {
    var told = f && f.told || [], newest = told.at(-1);
    if (!told.length) allTold = false;
    if (!f || !changed("console-told", [told, allTold])) return;
    var more = told.length > 1 || !!newest && (newest.lines.length > 0 || newest.text.length > (matchMedia("(max-width:719px)").matches ? 80 : 160));
    $("console-told").classList.toggle("told-brief", more && !allTold);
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
      if (more && one === newest) {
        var all = el("button", "told-all", allTold ? "Show less" : told.length > 1 ? "Show all " + told.length : "Show all");
        all.type = "button";
        all.setAttribute("aria-expanded", String(allTold));
        all.onclick = function () { allTold = !allTold; drawTold(frame); $("console-told").querySelector(".told-all")?.focus(); };
        box.append(all);
      }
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
    var offline = $("offline"), lead = consoleLead(f);
    document.title = consoleTitle(f);
    var project = f && f.top.project;
    closeButton.hidden = !f?.canClose || !offline.hidden;
    updateFirst(f);
    updateAbout(f);
    updateNews(f);
    followLook(f);
    updateConsoleConversation(offline.hidden ? f : null);
    updateConsoleArchitecture(f);
    updateConsoleNav(f);
    drawNotices(f);
    drawTold(f);
    var starting = !!f && offline.hidden && !f.decision && !replying(f) && !f.thread?.turns?.length && consoleViewNow() === "chat";
    consoleStart(starting, f?.conversation?.last);
    drawDots(starting);
    if (starting) lead = "What should Marshal build?";
    waitsPage = {lead: lead, talking: !!f?.thread?.turns?.length, card: !!f?.decision, now: boardNow()};
    updateTree(f);
    updateWaits(f);
    if (!changed("console", [lead, project, offline.hidden, offline.textContent])) return;
    setText("console-lead", lead);
    setText("console-project", project || "");
    setText("console-offline", offline.hidden ? "" : lostWords());
    show("console-offline", !offline.hidden);
  }

  $("command-failure").addEventListener("click", forgetFailure);
  $("command-failure").addEventListener("keydown", function (e) {
    if (e.key === "Enter" || e.key === " " || e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      forgetFailure();
    }
  });
  document.addEventListener("input", function (e) {
    if (e.target.matches("input, textarea") || e.target.isContentEditable) forgetFailure();
  }, true);

  // ---- requests --------------------------------------------------------------
  function postJSON(path, body) {
    var h = auth();
    h["Content-Type"] = "application/json";
    return boardFetch(path, { method: "POST", headers: h, body: JSON.stringify(body), cache: "no-store", credentials: "omit" }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (d) { return { ok: r.ok, code: r.status, d: d || {} }; });
    });
  }

  // The raw answer: a message and an answer read it themselves.
  function postAction(body) {
    var headers = auth(); headers["Content-Type"] = "application/json";
    return boardFetch("/api/act", {method: "POST", headers: headers, credentials: "omit", cache: "no-store",
      body: JSON.stringify(body)});
  }
  // ---- render ------------------------------------------------------------------
  function askTrust(f) {
    show("console-shell", false);
    if (!$("folder-trust").hidden) return;
    setText("folder-question", f.question);
    setText("folder-reason", f.reason);
    setText("folder-yes", f.yes);
    setText("folder-no", f.no);
    setText("folder-path", f.trustFolder);
    show("folder-trust", true);
    var yes = $("folder-yes"), no = $("folder-no");
    function choose(trust) {
      yes.disabled = no.disabled = true;
      setText("folder-answer", trust ? "Opening the folder…" : "The folder was not opened.");
      postJSON("/api/do", {trust: trust}).then(function (reply) {
        if (reply.d.status !== "done") throw new Error();
      }).catch(function () {
        setText("folder-answer", "Marshal could not take the answer. Try again.");
        yes.disabled = no.disabled = false;
      });
    }
    yes.onclick = function () { choose(true); };
    no.onclick = function () { choose(false); };
  }

  // byItself: the owner did nothing that this drawing answers, so it can wait
  // for the end of a press.
  function render(f, byItself) {
    if (!f) return;
    if (f.trustFolder) return askTrust(f);
    if (byItself && pressing) { frameWaits = true; return; }
    window.consoleNames?.learnModels(Object.values(f.settings?.engines || {}).flatMap(e => e.model?.options || []), f.conversation?.facts?.model?.options || []);
    displayed = f;
    forgetSettled(f.places?.work);
    renderConsole(f);
    updateConsoleAttention(f);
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

  // Why something failed stands in a line of its own. Progress messages and
  // frame refreshes leave it in place.
  function showFailure(text) {
    refusedWork = null;
    var line = $("command-failure");
    if (line.textContent !== text) line.textContent = text;
    line.hidden = !text;
  }

  // Why work could not be taken in is told until that is over, as on its card: Marshal can have
  // connected the branch anew meanwhile. A frame of before the refusal does not know of it yet.
  var refusedWork = null;
  function forgetSettled(work) {
    if (!refusedWork || !(work?.version > refusedWork.version)) return;
    var run = (work.runs || []).find(function (r) { return r.id === refusedWork.id; });
    if (!run?.unsettled && !run?.joining) forgetFailure();
  }

  // Why a press did not work is no news after the next one that does, or in
  // another place.
  function forgetFailure() { showFailure(""); }

  // A confirmation fades after four seconds, a sentence to read after twelve.
  // Failures stay until typing, dismissal, another failure or a press that works.
  function feedback(kind, text) {
    var fb = $("feedback");
    if (fb.fadeTimer) { clearTimeout(fb.fadeTimer); fb.fadeTimer = null; }
    if (kind === "bad") {
      showFailure(text);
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

  // refresh reads the frame now, so the next click has a fresh token. It gives true when
  // one came.
  function refresh() {
    return boardFetch("/api/board", { headers: auth(), cache: "no-store", credentials: "omit" }).then(function (r) {
      if (!r.ok) return null;
      return r.text().then(function (data) { onFrame(data, true); return true; });
    }).catch(function () { return null; });
  }

  // act sends the words of the message box, with the frame's one-use token.
  function act(text) {
    if (pending) return Promise.resolve();
    if (!displayed?.act) { feedback("bad", "Not connected to Marshal yet."); return Promise.resolve(); }
    pending = true;
    render(frame);
    feedback("wait", "Sending…");
    return postAction({action: "say", text: text, card: displayed.act.card, token: displayed.act.tokens.say}).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (res) {
        if (r.status === 401) { feedback("bad", "Refused: this page is signed out."); return false; }
        if (r.status !== 200 || res.status !== "done") {
          feedback("bad", res.text || "The reply was incomplete. Check the conversation before sending again.");
          return false;
        }
        feedback("", "");
        return true;
      });
    })
      .catch(function () { feedback("bad", "Marshal is not answering. Check the conversation before sending again."); return false; })
      .then(function (ok) {
        return refresh().then(function () {
          pending = false;
          render(frame);
          return ok;
        });
      });
  }

  function tick() {
    if (retryTimer !== null) paintRetry();
    var now = new Date(boardNow());
    // Connected renders already advance the pane through update(frame).
    if (downAt && consoleHealth && !document.hidden) consoleHealth.tick(now.getTime());
    // An idle Marshal sends no frame while nothing changes: draw the last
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
    if (frame?.trustFolder) return;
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
  }

  function onFrame(data, fromRefresh) {
    // A late action refresh cannot restore a dropped event stream.
    if (!token || (fromRefresh && retrying)) return;
    var f;
    try { f = JSON.parse(data); } catch (e) { return; }
    if (!f || f.v !== 1) { disconnected("This page is older than Marshal. Reload it."); return; }
    if (f.closing) return closed(f.removed);
    if (f.sequence <= frame?.sequence) return;
    retrying = false;
    frame = f; lastOK = new Date(); retry = 0; downAt = 0;
    $("offline").hidden = !f.removing;
    if (f.removing) {
      downAt = performance.now() || 1;
      $("offline").textContent = offlineMessage = f.removing;
    }
    live("live");
    render(f, true);

    if (f.trustFolder) return;
    // Only accepted frames advance the visit, never clock redraws.
    if (returnModule) updateReturn();
    else if (!returnLoading) {
      returnLoading = import("/console-return.js").then(function (view) {
        returnModule = view;
        updateReturn();
      }).catch(function () { /* The page works without notices. */ });
    }
  }

  var returnModule, returnLoading;
  function updateReturn() {
    if (!token || downAt || !frame) return;
    try { returnModule.update(frame, () => goSection("chat")); }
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
  }

  // A browser has only a few connections for all pages of one address, and each page
  // keeps one for its stream. When many are open, Marshal asks the others to give theirs
  // back. A page that nobody sees then rests until it is looked at. One that is in view
  // beside the page that is used asks for a frame each second instead, which holds a
  // connection only for a moment. It connects again when it is used, and after a while,
  // since the other pages can be closed by then.
  var leaveStream = null, resting = false, asksFrames = null;
  function rest() {
    if (!leaveStream || !document.hidden && document.hasFocus()) return;
    resting = true;
    leaveStream();
    if (!document.hidden) askFrames(30);
  }
  function wake() {
    if (!resting) return;
    if (document.hidden) return clearTimeout(asksFrames);
    resume();
  }
  function resume() {
    if (!resting) return;
    resting = false;
    clearTimeout(asksFrames);
    if (token) connect();
  }
  function askFrames(left) {
    asksFrames = setTimeout(function () {
      if (!left) return resume();
      refresh().then(function (ok) {
        if (!resting || document.hidden) return;
        if (ok) askFrames(left - 1);
        else resume(); // connecting says what is wrong
      });
    }, 1000);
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
    window.addEventListener("focus", resume);
    fadeNotices();
    $("console-retry-now").onclick = retryNow;
    $("console-again").onclick = openAgain;
    setupFeedback();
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
    applyRoute(false);
    // A reload keeps the view that an address opened.
    try {
      if (!viewAsked && history.state?.asked) viewAsked = {name: history.state.consoleView};
    } catch (e) { /* the conversation is shown */ }
    window.addEventListener("pagehide", function (event) {
      if (event.persisted) return;
      conversationClosed = true;
      disposeConsoleAttention();
      disposeConsoleArchitecture();
      disposeConsoleConversation();
    });
    // Back and Forward name the view first; another section is drawn
    // by the change of the address that follows.
    window.addEventListener("popstate", function (event) {
      // An address from elsewhere has no state: it names the section itself.
      consoleViewBack = event.state?.consoleView || readRoute().view || "chat";
      consoleAskedBack = !!event.state?.asked;
      returnConsoleView();
    });
    window.addEventListener("hashchange", function () { applyRoute(true); returnConsoleView(); });
    tick();
    setInterval(tick, 1000);
    spendLink(function () {
      // A new tab at the plain address has no secret of its own, but the browser is known.
      if (!token && againKey()) openAgain();
      else connect();
    });
  });
})();
