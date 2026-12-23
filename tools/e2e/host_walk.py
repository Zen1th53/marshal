#!/usr/bin/env python3
"""Walk the whole life of a project's background Marshal, as a person would.

    host_walk.py --out DIR [--engine NAME] [--project DIR] -- marshal [ARGS...]

The program is started on a terminal of its own in a new Git project: set-up,
work mode, one order from the text line to the target branch, a second
terminal, leaving, a closed terminal, coming back, and the background Marshal
ending without warning. After every step the same background process must
still be there. A failing tmux stands first on PATH: any call to it fails the
walk.

The order needs a provider CLI that is installed and signed in, named with
--engine, and spends its limits; without the option those steps are skipped and
Marshal gets a HOME of its own in DIR, apart from the Marshal you use.
Each step prints PASS, FAIL or SKIP and leaves its screen in DIR. The exit
status is 1 when a step failed.

Run it where no work can be lost: in a container or a scratch account. It
stops only the background Marshal of the project it made.
"""
import argparse
import os
import pathlib
import re
import signal
import subprocess
import sys
import time

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from pty_driver import PtyDriver  # noqa: E402

ORDER = "Make a file greeting.txt that says hello."
# What stands on the first screen of a project that is set up.
READY = r"TYPE|MARSHAL · |/provider use"


class Failed(Exception):
    pass


class Skipped(Exception):
    pass


def flat(text):
    return re.sub(r"\s+", " ", text)


class Terminal:
    """One window of Marshal."""

    def __init__(self, walk):
        self.driver = PtyDriver(walk.program, cols=140, rows=44, env=walk.env, cwd=str(walk.project))
        walk.windows.append(self)

    def screen(self):
        return self.driver.capture()

    def wait(self, pattern, seconds):
        end = time.monotonic() + seconds
        while True:
            if re.search(pattern, flat(self.screen())):
                return
            if time.monotonic() > end:
                raise Failed("not on the screen after %d s: %s" % (seconds, pattern))
            time.sleep(0.1)

    def line(self, text):
        self.driver.text(text)
        time.sleep(0.3)  # an Enter in the same moment belongs to the pasted text
        self.driver.keys("Enter")

    def key(self, name):
        self.driver.keys(name)
        time.sleep(1.5)  # an Enter right after a mode key is not taken


class Walk:
    def __init__(self, options):
        self.out = pathlib.Path(options.out).resolve()
        self.out.mkdir(parents=True, exist_ok=True)
        self.project = pathlib.Path(options.project or self.out / "project").resolve()
        self.program = options.program
        self.engine = options.engine
        self.patience = options.patience
        self.windows = []
        self.host = 0
        self.failed = 0
        self.calls = self.out / "tmux-calls"
        self.calls.write_text("")
        shim = self.out / "bin"
        shim.mkdir(exist_ok=True)
        (shim / "tmux").write_text('#!/bin/sh\necho "$PPID $*" >>"%s"\nexit 97\n' % self.calls)
        (shim / "tmux").chmod(0o700)
        self.env = dict(os.environ, PATH="%s:%s" % (shim, os.environ.get("PATH", "")), MARSHAL_WEB_OPEN="0")
        if not self.engine:  # an engine needs the sign-in in the real HOME
            home = self.out / "home"
            home.mkdir(exist_ok=True)
            self.env = {k: v for k, v in self.env.items() if not k.startswith("XDG_") and k not in ("CODEX_HOME", "CLAUDE_CONFIG_DIR")}
            self.env.update(HOME=str(home), MARSHAL_ISOLATE_BY_HOME="1")

    def step(self, name, action):
        start, status, why = time.monotonic(), "PASS", ""
        try:
            why = action() or ""
        except Skipped as e:
            status, why = "SKIP", str(e)
        except (Failed, OSError, subprocess.SubprocessError) as e:
            status, why = "FAIL", str(e)
            self.failed += 1
        if self.windows:
            (self.out / (name + ".txt")).write_text(self.windows[-1].screen() + "\n")
        print("%-4s %-28s %5.1fs  %s" % (status, name, time.monotonic() - start, why), flush=True)
        return status == "PASS"

    def git(self, *args):
        return subprocess.run(("git", "-C", str(self.project)) + args, check=True, capture_output=True, text=True).stdout

    def host_pid(self):
        """The background Marshal the project names, when it runs."""
        try:
            pid = int((self.project / ".marshal" / "pid").read_text())
            os.kill(pid, 0)
        except (OSError, ValueError):
            return 0
        # A killed one whose parent has not collected it answers the signal too.
        state = subprocess.run(["ps", "-o", "stat=", "-p", str(pid)], capture_output=True, text=True).stdout.strip()
        return 0 if state.startswith("Z") or not state else pid

    def same_host(self):
        now = self.host_pid()
        if not self.host or now != self.host:
            raise Failed("the background Marshal was process %s and is now %s" % (self.host or "unknown", now or "gone"))

    # ------------------------------------------------------------- steps

    def make_project(self):
        self.project.mkdir(parents=True)  # never an existing folder
        (self.project / "README.md").write_text("# Demo\n\nA small project for a walk.\n")
        self.git("init", "-q", "-b", "main")
        self.git("add", "README.md")
        self.git("-c", "user.name=walk", "-c", "user.email=walk@example.invalid", "commit", "-qm", "Initial commit")

    def set_up(self):
        first = Terminal(self)
        first.wait(r"Set up Marshal here\?", 40)
        first.line("y")
        # Without any provider the default edition opens the Console at once.
        first.wait(r"\[Enter\] continue to the Board|choose mode", 30)
        if "choose mode" in flat(first.screen()):
            self.leave_text_line(first)
            first.key("m")
            first.wait("Work mode set to manual", 10)
            return
        first.key("m")
        first.wait("Work mode set to manual", 10)
        first.key("Enter")
        first.wait(READY, 20)

    def host_runs(self):
        end = time.monotonic() + 10
        while not self.host_pid():
            if time.monotonic() > end:
                raise Failed("the project names no running background Marshal")
            time.sleep(0.2)
        self.host = self.host_pid()
        windows = {w.driver.process.pid for w in self.windows}
        if self.host in windows or os.getsid(self.host) in windows:
            raise Failed("process %d belongs to the window and would end with it" % self.host)
        return "process %d" % self.host

    def order(self):
        if not self.engine:
            raise Skipped("no --engine given")
        window = self.windows[0]
        window.line("/harness verify " + self.engine)
        window.wait(self.engine + " is ready", 120)
        window.line("/marshal chat")
        window.wait("Session opened", 60)
        window.line(ORDER)
        window.wait("order-1 is built", self.patience)
        self.same_host()

    def deliver(self):
        if not self.engine:
            raise Skipped("no --engine given")
        window = self.windows[0]
        window.line("merge order-1")
        window.wait("[Dd]elivered", self.patience)
        if "hello" not in self.git("show", "main:greeting.txt"):
            raise Failed("the ordered file is not on the target branch")
        if self.git("status", "--porcelain").strip():
            raise Failed("the project folder was left with changes")

    def shows_project(self, window):
        window.wait(READY, 40)
        if self.engine:
            window.wait("order-1", 20)

    def second_terminal(self):
        self.shows_project(Terminal(self))
        self.same_host()
        if self.windows[0].driver.process.poll() is not None:
            raise Failed("the first window ended when the second opened")

    @staticmethod
    def last_line(window):
        return next((l for l in reversed(window.screen().splitlines()) if l.strip()), "")

    def leave_text_line(self, window):
        # In the text line a letter is text. A window plays its opening for
        # some seconds, and a Tab in that time does not count.
        for _ in range(10):
            time.sleep(1)
            if not re.search(r"\bTYPE\b", flat(self.last_line(window))):
                return
            window.key("Tab")
        raise Failed("Tab does not leave the text line")

    def leave(self):
        window = self.windows[-1]
        self.leave_text_line(window)
        window.key("q")
        window.wait(r"Leave this terminal\?", 5)
        window.key("Enter")
        code = window.driver.wait(20)
        if code != 0:
            raise Failed("leaving ended with %s" % code)
        self.same_host()

    def closed_terminal(self):
        self.windows[0].driver.close()
        time.sleep(2)
        self.same_host()

    def come_back(self):
        self.shows_project(Terminal(self))
        self.same_host()

    def host_dies(self):
        if self.host_pid() != self.host or not self.host:
            raise Failed("there is no background Marshal to end")
        os.kill(self.host, signal.SIGKILL)
        self.windows[-1].driver.close()
        old = self.host
        self.shows_project(Terminal(self))
        self.host = self.host_pid()
        if self.host in (0, old):
            raise Failed("no new background Marshal serves the project")
        return "process %d serves the project now" % self.host

    def no_tmux(self):
        calls = self.calls.read_text().splitlines()
        if calls:
            raise Failed("tmux was called %d times, first: %s" % (len(calls), calls[0]))

    def end(self):
        for window in self.windows:
            window.driver.close()
        pid = self.host_pid()
        if not pid:
            return
        os.kill(pid, signal.SIGTERM)
        end = time.monotonic() + 30
        while self.host_pid():
            if time.monotonic() > end:
                raise Failed("the background Marshal %d did not end when asked" % pid)
            time.sleep(0.2)

    def run(self):
        opened = self.step("01-project", self.make_project) and self.step("02-set-up", self.set_up)
        if opened:
            self.step("03-background-marshal", self.host_runs)
            if self.step("04-order-built", self.order):
                self.step("05-order-delivered", self.deliver)
            self.step("06-second-terminal", self.second_terminal)
            self.step("07-leave", self.leave)
            self.step("08-closed-terminal", self.closed_terminal)
            self.step("09-come-back", self.come_back)
            self.step("10-background-marshal-killed", self.host_dies)
        self.step("11-end", self.end)
        self.step("12-tmux-never-called", self.no_tmux)
        return 1 if self.failed else 0


def arguments(doc):
    parser = argparse.ArgumentParser(description=doc, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--out", required=True, help="folder for the screens")
    parser.add_argument("--project", help="folder to create for the project (default: OUT/project)")
    parser.add_argument("--engine", help="installed and signed-in provider to use, for example claude")
    parser.add_argument("--patience", type=int, default=600, help="seconds the provider may take for the order")
    parser.add_argument("program", nargs="+", help="Marshal and its arguments, after --")
    return parser


def main():
    return Walk(arguments(__doc__).parse_args()).run()


if __name__ == "__main__":
    sys.exit(main())
