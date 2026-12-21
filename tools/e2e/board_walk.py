#!/usr/bin/env python3
"""Walk the Board (TUI v3) of a MARSHAL TUI, through tmux or its own terminal.

TUI3-0012: the Board renders at 100/120/170/200 columns, the help overlay
opens and closes, the focus keys move between tasks, lanes and the inbox,
and the inspector opens on a task and closes again. The walk only presses
navigation keys: it never opens an inbox confirmation, never types into the
composer and never decides anything.

Usage:
  board_walk.py --target SESSION:WINDOW --out DIR [--sizes 100x30,120x40,...]
  board_walk.py --driver pty --out DIR [--sizes ...] -- PROGRAM [ARG...]

The tmux driver (the default) walks a TUI that already runs in a tmux window.
The pty driver starts PROGRAM on a pseudo-terminal of its own, walks it and
stops it; it never calls tmux.

Prints one JSON object per check on stdout, as flow_driver.py does:
  {"id": "...", "status": "PASS|FAIL|SKIP|INFO", "seconds": n, "evidence": "..."}
and writes DIR/board-<check>.txt captures. The tmux driver requires
TMUX_TMPDIR to point at the isolated tmux server that owns SESSION. When the
screen shows no Board (no Marshal run is open) every check is SKIP.
"""
import argparse
import importlib.util
import json
import os
import re
import subprocess
import sys
import time

SIZES = "100x30,120x40,170x45,200x60"
PANIC = re.compile(r"panic:|runtime error|nil pointer|goroutine \d+ \[", re.I)
FOCUS = {"tasks": "TASKS", "lanes": "LANES", "inbox": "INBOX"}


def tmux(*args):
    return subprocess.run(["tmux", *args], capture_output=True, text=True, check=False)


def emit(cid, status, seconds, evidence):
    print(json.dumps({"id": cid, "status": status, "seconds": round(seconds, 1), "evidence": evidence[:400]}), flush=True)


# ---------------------------------------------------------------- drivers

class TmuxDriver:
    """Reads and types into a pane of a running tmux server.

    PtyDriver in pty_driver.py offers the same methods without tmux."""

    # Other panes, such as the docked chat, can share the window.
    panes = True

    def __init__(self, target):
        self.name = self.target = target

    def capture(self, color=False, joined=False):
        flags = (["-e"] if color else []) + (["-J"] if joined else [])
        return tmux("capture-pane", "-p", *flags, "-t", self.target).stdout

    def keys(self, *k):
        tmux("send-keys", "-t", self.target, *k)

    def text(self, text):
        tmux("send-keys", "-t", self.target, "-l", text)

    def _size(self, what):
        out = tmux("display-message", "-p", "-t", self.target, "#{%s_width} #{%s_height}" % (what, what)).stdout.split()
        return (int(out[0]), int(out[1])) if len(out) == 2 else (0, 0)

    def pane_size(self):
        return self._size("pane")

    def window_size(self):
        return self._size("window")

    def resize_window(self, cols, rows):
        tmux("resize-window", "-t", self.target, "-x", str(cols), "-y", str(rows))

    def close(self):
        """The window belongs to whoever started it."""


def add_driver_args(ap):
    ap.add_argument("--driver", choices=["tmux", "pty"], default="tmux")
    ap.add_argument("--target", help="tmux driver: the pane or window to walk")
    ap.add_argument("--start-size", default="200x60", help="pty driver: the terminal's size at the start")
    ap.add_argument("--start-wait", type=float, default=30, help="pty driver: seconds to wait for the first Board")
    ap.add_argument("program", nargs="*", help="pty driver: the program to run, after --")


def open_driver(ap, a, ready):
    """The driver the arguments ask for. ready tells from a screen that a
    program just started by the pty driver can be walked."""
    if a.driver == "tmux":
        if not a.target or a.program:
            ap.error("the tmux driver needs --target and no program")
        return TmuxDriver(a.target)
    if a.target or not a.program:
        ap.error("the pty driver needs a program after -- and no --target")
    driver = load_pty_driver().PtyDriver(a.program, *(int(x) for x in a.start_size.split("x")))
    deadline = time.time() + a.start_wait
    while not ready(driver.capture()) and time.time() < deadline and driver.wait(0.1) is None:
        pass
    return driver


def load_pty_driver():
    """pty_driver.py beside this file, also when this file was loaded by path."""
    path = os.path.join(os.path.dirname(os.path.abspath(__file__)), "pty_driver.py")
    spec = importlib.util.spec_from_file_location("pty_driver", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


# ---------------------------------------------------------------- screens
# Pure functions over a captured screen, unit-tested against the goldens.

def lines(screen):
    return screen.rstrip("\n").split("\n") if screen else []


def board_shown(screen):
    """The Board's header and at least one of its panes are on screen.

    Row 0 is the vitals row on every view, so the header is row 1; a frame
    too small for the vitals row still has the header on row 0."""
    ls = lines(screen)
    head = next((i for i, l in enumerate(ls[:2]) if l.lstrip().startswith(("MARSHAL", "Marshal"))), -1)
    if head < 0:
        return False
    body = "\n".join(ls[head + 1:])
    return bool(re.search(r"(^|[\s│>])(TASKS|LANES|INBOX)\b", body, re.M))


def footer_ok(screen):
    """The footer still shows the help key or a status line, never nothing."""
    tail = [l for l in lines(screen) if l.strip()]
    return bool(tail) and any(mark in tail[-1] for mark in ("j/k", "help", "›", "esc"))


def focused(screen):
    """The pane the Board has focused: its title is drawn '> NAME'."""
    for name, title in FOCUS.items():
        if re.search(r"(^|[\s│])> %s\b" % title, screen, re.M):
            return name
    return ""


def help_open(screen):
    return bool(re.search(r"\bKEYS\b", screen)) and "Esc or ? closes" in screen


def inspector_open(screen):
    return "IDENTITY" in screen and "AUTHORITY" in screen


def nav_open(screen):
    """A full-screen section bar in row one: no longer reachable, still guarded against."""
    first = lines(screen)[0] if screen else ""
    return "Home" in first and "Control" in first and "System" in first


def widest(screen):
    return max((len(l.rstrip()) for l in lines(screen)), default=0)


# ------------------------------------------------------------------- walk

class Walk:
    def __init__(self, driver, out):
        self.driver = driver
        self.out = out

    def cap(self):
        return self.driver.capture()

    def cap_joined(self):
        """The screen with wrapped rows joined: a row the Board painted wider
        than its pane shows here as one over-long line."""
        return self.driver.capture(joined=True)

    def keys(self, *k):
        self.driver.keys(*k)

    def save(self, name, screen):
        with open(os.path.join(self.out, "board-%s.txt" % name), "w", encoding="utf-8") as fh:
            fh.write(screen)

    def pane_size(self):
        return self.driver.pane_size()

    def window_size(self):
        return self.driver.window_size()

    def close_overlays(self):
        for _ in range(4):
            screen = self.cap()
            if help_open(screen) or inspector_open(screen):
                self.keys("Escape")
            elif nav_open(screen):
                self.keys("q")
            else:
                return
            time.sleep(0.4)

    def wait(self, ok, seconds=6.0):
        deadline = time.time() + seconds
        screen = self.cap()
        while not ok(screen) and time.time() < deadline:
            time.sleep(0.2)
            screen = self.cap()
        return screen, ok(screen)

    def resize_board(self, cols, rows):
        """Size the window so the Board's own pane is cols wide.

        The docked Marshal chat shares the window, so the window grows by
        whatever the chat takes, measured, not assumed."""
        self.driver.resize_window(cols, rows)
        self._wait_pane_size(cols, timeout=2.0)
        for _ in range(3):
            pw, _ = self.pane_size()
            ww, _ = self.window_size()
            if pw == cols or pw <= 0:
                break
            self.driver.resize_window(ww + cols - pw, rows)
            self._wait_pane_size(cols, timeout=2.0)
        return self.pane_size()

    def _wait_pane_size(self, cols, timeout=2.0):
        deadline = time.time() + timeout
        while time.time() < deadline:
            pw, _ = self.pane_size()
            if pw == cols:
                return
            time.sleep(0.05)


def run(driver, out, sizes):
    os.makedirs(out, exist_ok=True)
    w = Walk(driver, out)
    t0 = time.time()
    screen = w.cap()
    if not board_shown(screen):
        w.save("none", screen)
        emit("BW00-board-on-screen", "SKIP", time.time() - t0, "no Board on %s (no Marshal run open)" % driver.name)
        return 0
    emit("BW00-board-on-screen", "PASS", time.time() - t0, screen.split("\n", 1)[0].strip()[:200])
    original = w.window_size()
    fails = 0
    try:
        for size in sizes:
            t = time.time()
            cols, rows = (int(x) for x in size.split("x"))
            pw, ph = w.resize_board(cols, rows)
            screen, ok = w.wait(lambda s: board_shown(s) and footer_ok(s))
            w.save(size, screen)
            bad = []
            if not ok:
                bad.append("Board header/footer missing")
            if PANIC.search(screen):
                bad.append("panic text: " + PANIC.search(screen).group(0))
            joined = w.cap_joined()
            if widest(joined) > pw:
                bad.append("a row is %d cells in a %d-cell pane" % (widest(joined), pw))
            status = "FAIL" if bad else "PASS"
            fails += bool(bad)
            emit("BW1-render-%s" % size, status, time.time() - t,
                 "; ".join(bad) or "Board pane %dx%d: header, footer, panes" % (pw, ph))
        # Navigation at the widest size that still shows every pane.
        w.resize_board(*(int(x) for x in sizes[min(2, len(sizes) - 1)].split("x")))
        checks = [
            ("BW20-help-opens", ["?"], help_open, "help overlay lists the keys"),
            ("BW21-help-closes", ["Escape"], lambda s: not help_open(s) and board_shown(s), "Esc closes it"),
            ("BW22-focus-tasks", ["t"], lambda s: focused(s) == "tasks", "t focuses the tasks"),
            ("BW23-inspector-opens", ["j", "Enter"], inspector_open, "Enter inspects the task"),
            ("BW24-inspector-closes", ["Escape"], lambda s: not inspector_open(s) and board_shown(s), "Esc closes it"),
            ("BW25-focus-lanes", ["l"], lambda s: focused(s) == "lanes", "l focuses the lanes"),
            ("BW26-focus-inbox", ["i"], lambda s: focused(s) == "inbox", "i focuses the inbox"),
        ]
        for cid, keys, ok, what in checks:
            t = time.time()
            for k in keys:
                w.keys(k)
                time.sleep(0.3)
            screen, passed = w.wait(ok)
            w.save(cid, screen)
            if PANIC.search(screen):
                passed = False
            fails += not passed
            emit(cid, "PASS" if passed else "FAIL", time.time() - t,
                 what if passed else "%s: not seen; focus=%r" % (what, focused(screen)))
    finally:
        # Leave the Board as it was found: tasks focused, nothing open. Esc
        # only closes what is open; on the bare Board it does nothing.
        w.close_overlays()
        w.keys("t")
        if original[0] > 0:
            driver.resize_window(*original)
    return 1 if fails else 0


def main(argv=None):
    ap = argparse.ArgumentParser()
    add_driver_args(ap)
    ap.add_argument("--out", required=True)
    ap.add_argument("--sizes", default=SIZES)
    a = ap.parse_args(argv)
    driver = open_driver(ap, a, board_shown)
    try:
        run(driver, a.out, [s for s in a.sizes.split(",") if s])
    finally:
        driver.close()
    # Failures are records, not an exit status: the caller tallies them.
    return 0


if __name__ == "__main__":
    sys.exit(main())
