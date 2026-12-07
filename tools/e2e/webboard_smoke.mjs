// From the repo root, with Go, Node 22+ and Chromium or Chrome installed:
//
//   node tools/e2e/webboard_smoke.mjs /tmp/marshal-webboard --demo
//
// This starts the running tasklist demo on loopback and writes PNGs named
// <fixture>-<view>-<width>x<height>-<theme>.png. For a server already running,
// pass 'running=http://127.0.0.1:8765/?t=demo' in place of --demo.
// Set MARSHAL_HEADLESS_SHELL to a Chromium or Chrome executable if the
// default lookup misses it. Set MARSHAL_WEBBOARD_DEMO_ADDR to change the
// demo address. --views-only skips the retry that changes the demo state.
import { spawn } from "node:child_process";
import { once } from "node:events";
import { accessSync, constants, readdirSync, writeFileSync, mkdirSync, mkdtempSync, rmSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";

const [out, ...args] = process.argv.slice(2);
const startDemo = args.includes("--demo");
const demos = args.filter((arg) => !arg.startsWith("--")).map((arg) => arg.split(/=(.*)/s).slice(0, 2));
if (!out || startDemo === (demos.length > 0) || demos.some(([name, url]) => !/^\w+$/.test(name) || !url)) {
  console.error("Usage: node tools/e2e/webboard_smoke.mjs OUTDIR (--demo | fixture=URL ...) [--views-only]");
  process.exit(2);
}

function chromium() {
  if (process.env.MARSHAL_HEADLESS_SHELL) return process.env.MARSHAL_HEADLESS_SHELL;
  const cache = process.platform === "darwin" ? join(homedir(), "Library/Caches/ms-playwright") :
    join(process.env.XDG_CACHE_HOME || join(homedir(), ".cache"), "ms-playwright");
  const builds = readdirSync(cache, { throwIfNoEntry: false })?.filter((name) => name.startsWith("chromium_headless_shell-")).sort().reverse() || [];
  const cached = builds.flatMap((build) => ["chrome-mac/headless_shell", "chrome-mac-arm64/chrome-headless-shell",
    "chrome-mac-x64/chrome-headless-shell", "chrome-linux/headless_shell", "chrome-linux64/chrome-headless-shell"]
    .map((path) => join(cache, build, path)));
  const candidates = [...cached, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    ...["chromium", "chromium-browser", "google-chrome", "google-chrome-stable"].flatMap((name) =>
      (process.env.PATH || "").split(":").filter(Boolean).map((dir) => join(dir, name)))];
  for (const candidate of candidates) {
    try {
      accessSync(candidate, constants.X_OK);
      return candidate;
    } catch { /* try the next executable */ }
  }
  throw new Error("Chromium or Chrome is required. Set MARSHAL_HEADLESS_SHELL to its executable.");
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
async function waitFor(check, label, timeout = 8000) {
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    const found = await check();
    if (found) return found;
    await sleep(100);
  }
  throw new Error("Timed out waiting for " + label);
}

function assert(ok, label) {
  if (!ok) throw new Error(label);
}

let demo, browser, profile, ws;
let previewingRetry = false;
const pending = new Map();
const problems = [];
let request = 0;
function send(method, params = {}) {
  return new Promise((resolve, reject) => {
    const id = ++request;
    const timeout = setTimeout(() => {
      pending.delete(id);
      reject(new Error("Chromium did not answer " + method));
    }, 8000);
    pending.set(id, { resolve, reject, timeout });
    ws.send(JSON.stringify({ id, method, params }));
  });
}

function onMessage(event) {
  const message = JSON.parse(event.data);
  const call = pending.get(message.id);
  if (call) {
    pending.delete(message.id);
    clearTimeout(call.timeout);
    if (message.error) call.reject(new Error(message.error.message));
    else call.resolve(message.result);
  }
  const p = message.params;
  if (message.method === "Runtime.exceptionThrown") {
    problems.push(p.exceptionDetails.exception?.description || p.exceptionDetails.text);
  }
  if (message.method === "Runtime.consoleAPICalled" && ["error", "assert"].includes(p.type)) {
    problems.push(p.args.map((arg) => arg.value || arg.description).join(" "));
  }
  if (message.method === "Log.entryAdded" && p.entry.level === "error") {
    const path = p.entry.url ? new URL(p.entry.url).pathname : "";
    // The page asks whether this request already has a receipt before it previews.
    const newReceipt = previewingRetry && /^\/api\/act\/receipts\/[a-f0-9]{32}$/.test(path) && p.entry.text.includes("status of 404");
    if (path !== "/favicon.ico" && !newReceipt) problems.push([path, p.entry.text].filter(Boolean).join(" "));
  }
}

async function evaluate(expression) {
  const response = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
  if (response.exceptionDetails) throw new Error(response.exceptionDetails.exception?.description || response.exceptionDetails.text);
  return response.result.value;
}

const element = (selector) => `document.querySelector(${JSON.stringify(selector)})`;
const visible = (selector) => `Boolean(${element(selector)}?.checkVisibility({ visibilityProperty: true }))`;
const expect = async (expression, label) => assert(await evaluate(expression), label);
const until = (expression, label) => waitFor(() => evaluate(expression), label);
const click = (selector) => evaluate(`${element(selector)}.click()`);

async function open(url) {
  await send("Page.navigate", { url });
  await until(`document.readyState === "complete" && document.getElementById("t-live")?.textContent === "live"`, "the Board stream");
}

async function assertClean(label) {
  const csp = await evaluate("(window.__csp || []).splice(0)");
  const errors = problems.splice(0).concat(csp);
  assert(errors.length === 0, `${label}: browser errors: ${errors.join(" | ")}`);
}

const sections = ["home", "work", "architecture", "memory", "team", "activity"];
async function visit(route) {
  const nav = `a.nav[data-route="${route}"]`;
  const link = route === "settings" && await evaluate(visible("a.gear")) ? "a.gear" : nav;
  await expect(visible(link), `The ${route} link is hidden`);
  await click(link);
  await until(`${visible("#s-" + route)} && ${element(nav)}.ariaCurrent === "page"`, route);
}

async function openTask(id) {
  await click(`#task-rows a[href="#work/${id}"]`);
  await until(`${visible("#drawer")} && ${element("#dr-title")}.textContent.startsWith("${id} ·")`, `${id} drawer`);
  await expect(`(() => {
    const title = ${element("#dr-title")}.getBoundingClientRect();
    return title.top >= 0 && title.bottom <= innerHeight;
  })()`, `${id} drawer title is outside the viewport`);
}

async function checkLayout(label, width, height) {
  await expect(`innerWidth === ${width} && innerHeight === ${height} &&
    document.documentElement.scrollWidth <= ${width} + 1`, `${label} has horizontal overflow or an incorrect viewport`);
}

async function screenshot(name, route, width, height, theme) {
  const label = `${name}-${route}-${width}x${height}-${theme}`;
  await checkLayout(label, width, height);
  await assertClean(label);
  const { data } = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: false });
  const file = join(out, label + ".png");
  writeFileSync(file, Buffer.from(data, "base64"));
  console.log("ok", file);
}

async function walk(name, url, width, height, theme) {
  await send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: width < 720 });
  await send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: theme }] });
  await open(url);
  await evaluate(`document.documentElement.dataset.theme = ${JSON.stringify(theme)}`);
  const routes = await evaluate(`[...document.querySelectorAll(".navlist a.nav")]
    .filter((link) => link.checkVisibility()).map((link) => link.dataset.route)`);
  assert(JSON.stringify(routes) === JSON.stringify(sections), "The visible navigation should include Home, Work, Architecture, Memory, Team and Activity");

  for (const route of [...sections, "settings"]) {
    await visit(route);
    await expect(`Boolean(${element("#s-" + route)}.innerText.trim())`, `${route} is blank`);
    if (route === "architecture") {
      await until('document.querySelectorAll("#aw-views .aw-target").length >= 8', "the accepted architecture diagram");
      if (name === "running") await until(visible("#aw-revision-offer"), "the generated revision offer");
    }
    if (route === "memory") {
      await until('document.querySelectorAll("#mem-list .mem-row").length >= 4', "the memory records");
    }
    if (route === "team") {
      await until('document.querySelectorAll("#team-cards > li").length > 0', "the provider cards");
    }
    await screenshot(name, route, width, height, theme);
    if (name === "running" && route === "work") {
      await openTask("T01");
      await screenshot(name, "work-T01", width, height, theme);
      await click("#drawer .close");
      await until(`!${visible("#drawer")}`, "the task drawer to close");
    }
    if (route === "memory") {
      await click("#mem-list button");
      await until(`${visible("#mem-detail")} && ${element("#mem-body")}.textContent.trim()`, "the memory record body");
      await checkLayout("Memory record", width, height);
      await assertClean("Memory record");
    }
  }
}

async function press(key, code, windowsVirtualKeyCode) {
  for (const type of ["keyDown", "keyUp"]) await send("Input.dispatchKeyEvent", { type, key, code, windowsVirtualKeyCode });
}

async function keyboardAndRetry(url) {
  await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
  const boardURL = new URL(url);
  boardURL.hash = "team";
  await open(boardURL.href);
  await expect(`${visible("#s-team")} && !new URLSearchParams(location.search).has("t")`, "The deep link or token removal is broken");
  await evaluate('document.querySelector("#n-home").focus()');
  await press("Tab", "Tab", 9);
  await expect('document.activeElement.id === "n-work" && getComputedStyle(document.activeElement).outlineStyle !== "none"', "Tab should focus Work with a visible outline");
  await press("Enter", "Enter", 13);
  await until(visible("#s-work"), "keyboard navigation to Work");
  await evaluate("history.back()");
  await until(visible("#s-team"), "Back to Team");

  if (!args.includes("--views-only")) {
    await visit("work");
    await openTask("T12");
    previewingRetry = true;
    await click('#dr-acts button');
    await until(visible(".command-confirm button.primary"), "the named retry preview");
    previewingRetry = false;
    await expect('document.querySelector(".command-confirm").innerText.includes("Retry task T12")', "The retry preview does not name T12");
    await click(".command-confirm button.primary");
    await until(`${element("#feedback")}.textContent.includes("T12 starts again in a fresh session")`, "the applied retry receipt");
    await until('!Array.from(document.querySelectorAll("#dr-acts button")).some((button) => button.textContent.includes("Retry"))', "the spent retry capability to disappear");
  }
  await assertClean("Keyboard and retry");
  console.log(args.includes("--views-only") ? "ok keyboard navigation" : "ok keyboard navigation and named retry receipt");
}

try {
  const executable = chromium();
  mkdirSync(out, { recursive: true });
  if (startDemo) {
    const addr = process.env.MARSHAL_WEBBOARD_DEMO_ADDR || "127.0.0.1:0";
    demo = spawn("go", ["test", "./internal/webboard", "-run", "^TestDemo$", "-count=1", "-timeout", "0", "-v"], {
      cwd: join(dirname(fileURLToPath(import.meta.url)), "..", ".."), detached: true, stdio: ["ignore", "pipe", "inherit"],
      env: { ...process.env, MARSHAL_WEBBOARD_DEMO: "running", MARSHAL_WEBBOARD_DEMO_ADDR: addr },
    });
    let demoError, output = "";
    demo.on("error", (error) => { demoError = error; });
    demo.stdout.on("data", (data) => { output += data; });
    const url = await waitFor(() => {
      if (demoError) throw demoError;
      if (demo.exitCode !== null) throw new Error("The Go demo exited before serving the Board: " + output.trim());
      return output.match(/Web Board demo \(running\): (http:\/\/127\.0\.0\.1:\d+\/\?t=demo)\s/)?.[1];
    }, "the demo server", 60000);
    demos.push(["running", url]);
  }
  profile = mkdtempSync(join(tmpdir(), "wb-smoke-"));
  browser = spawn(executable, ["--headless", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run", "about:blank"], {
    stdio: ["ignore", "ignore", "pipe"],
  });
  const debuggerURL = await new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(() => reject(new Error("Chromium did not start: " + output)), 10000);
    browser.on("error", (error) => { clearTimeout(timeout); reject(error); });
    browser.on("exit", () => { clearTimeout(timeout); reject(new Error("Chromium exited: " + output)); });
    browser.stderr.on("data", (data) => {
      output = (output + data).slice(-4000);
      const match = output.match(/DevTools listening on (ws:\/\/[^/]+)\//);
      if (match) { clearTimeout(timeout); resolve(match[1].replace("ws:", "http:")); }
    });
  });
  const tabs = await (await fetch(debuggerURL + "/json/list")).json();
  ws = new WebSocket(tabs.find((tab) => tab.type === "page").webSocketDebuggerUrl);
  ws.addEventListener("message", onMessage);
  await once(ws, "open");
  await send("Page.enable");
  await send("Runtime.enable");
  await send("Log.enable");
  await send("Page.addScriptToEvaluateOnNewDocument", {
    source: 'window.__csp = []; document.addEventListener("securitypolicyviolation", (event) => window.__csp.push("CSP: " + event.violatedDirective));',
  });
  for (const [name, url] of demos) {
    for (const [width, height] of [[1440, 900], [390, 844]]) {
      for (const theme of ["dark", "light"]) await walk(name, url, width, height, theme);
    }
    if (name === "running") await keyboardAndRetry(url);
  }
} catch (error) {
  console.error("FAIL", error.message);
  process.exitCode = 1;
} finally {
  ws?.close();
  if (browser && browser.exitCode === null && browser.pid) {
    const exited = once(browser, "exit");
    browser.kill();
    await exited;
  }
  if (profile) rmSync(profile, { recursive: true, force: true });
  if (demo?.pid) {
    try { process.kill(-demo.pid, "SIGTERM"); } catch (error) {
      if (error.code !== "ESRCH") throw error;
    }
  }
}
