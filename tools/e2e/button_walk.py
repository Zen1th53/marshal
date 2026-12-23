#!/usr/bin/env python3
"""Press what the terminal Board offers, by key and by mouse.

    button_walk.py --out DIR [--engine NAME] [--groups home,sides,commands]
                   [--commands /status,/help] [--project DIR] -- marshal [ARGS...]

The program is started on a terminal of its own in a new Git project, in Manual
(host_walk.py does that part and ends it again). The walk then presses

  home      every key of the Board's home
  sides     F11, Alt with an arrow and a click on either side, which move the
            keyboard between the chat and the Board, and [m] in the chat's title,
            which opens the choice of the Marshal
  commands  every slash command the program completes, typed once without words
            after it

and looks for the answer each one must give. The sides need a provider CLI that
is installed and signed in, named with --engine; without it they are skipped.

Each step prints PASS, FAIL or SKIP and leaves its screen in DIR. The exit
status is 1 when a step failed. Run it where no work can be lost, as
host_walk.py: commands act on the project the walk made.
"""
import pathlib
import re
import sys
import time

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import host_walk  # noqa: E402
from host_walk import Failed, Skipped, flat  # noqa: E402

WORKSPACE = pathlib.Path(__file__).resolve().parents[2] / "internal" / "tui" / "workspace.go"
PANIC = re.compile(r"panic:|runtime error|nil pointer|goroutine \d+ \[")
UNKNOWN = re.compile(r"[Uu]nknown command|not a command|[Nn]o such command")
CLOCK = re.compile(r"\b\d\d:\d\d\b")
# They leave the program, sign in or install, also without a word after them.
ONLY_TYPED = ("/quit", "/exit", "/update", "/login", "/logout")
LEAVE = r"Leave this terminal\?"
PALETTE = "ACTIONS +type to search"
SAY = r"to the Marshal ›"
PICKER = r"WHO PLANS\?"
CODES = re.compile(r"\[[0-9;]+m")
CHAT, BOARD = "chat", "Board"
ANSWER = 8  # seconds a key or a click may take


def commands(source):
    """The slash commands the program completes."""
    found = re.search(r"Commands:\s*\[\]string\{(.*?)\n\t*\},", source, re.S)
    return re.findall(r'"(/[^"]+)"', found.group(1)) if found else []


def key_line(screen):
    """The row of the home's keys, counted from 0, or -1."""
    rows = [i for i, line in enumerate(screen.splitlines()) if "s say" in line and "q quit" in line]
    return rows[-1] if rows else -1


def side(screen):
    """The side whose title says that it has the keyboard, or ''."""
    for line in screen.splitlines():
        if "KEYS HERE" in line:
            return CHAT if "MARSHAL CHAT" in line.split("KEYS HERE")[1].split("F11 to type")[0] else BOARD
    return ""


def said(screen, before):
    """The first words on a screen that the home before it did not have. The
    text line, where the command stood, and what changes by itself (the clock,
    the load of the computer) are no answer. Under the key line stands the
    last answer, which may be the same again."""
    def rows(text):
        for line in text.splitlines():
            if not re.search(r"\bcpu \d+%", line):
                # Beside the chat, the Board is right of the first rule.
                board = line.split("│", 1)[-1] if side(text) else line
                yield flat(re.sub(r"[│╭╮╰╯─]+", " ", CLOCK.sub("", board))).strip()

    old = set(rows("\n".join(before.splitlines()[:key_line(before) + 1])))
    for words in rows(screen):
        if words not in old and re.search(r"\w", words) and words != "ANSWER" and not words.startswith("/"):
            return words
    return ""


class ButtonWalk(host_walk.Walk):
    @property
    def window(self):
        return self.windows[0]

    def step(self, name, action):
        passed = super().step(name, action)
        if self.windows:  # with its colours, for ansi_png.py
            (self.out / (name + ".ans")).write_text(self.window.driver.capture(color=True) + "\n")
        return passed

    def screen(self):
        return self.window.screen()

    def click(self, col, row):
        """A left press and release on a cell counted from 0, as a terminal
        in SGR mouse mode reports it."""
        for end in "Mm":
            self.window.driver.text("\x1b[<0;%d;%d%s" % (col + 1, row + 1, end))
            time.sleep(0.05)

    def home(self):
        """The bare home of the Board, with the keyboard."""
        for _ in range(6):
            screen = self.screen()
            if side(screen) == CHAT:
                self.window.key("F11")
            elif self.last_line(self.window).lstrip().startswith("/"):
                self.window.key("Escape")  # the list of commands closes first
                self.window.key("C-c")
            elif key_line(screen) < 0 or re.search(LEAVE + "|Esc close|Press Ctrl.X again|" + SAY, flat(screen)):
                self.window.key("Escape")
            else:
                return
        raise Failed("the home of the Board does not come back")

    def answer(self, press, pattern):
        """From the home, press something and wait for its answer."""
        def action():
            self.home()
            if re.search(pattern, flat(self.screen())):
                raise Failed("already on the screen before the key: " + pattern)
            press()
            self.window.wait(pattern, ANSWER)
        return action

    def on_board(self):
        if self.engine:
            self.window.line("/harness verify " + self.engine)
            self.window.wait(self.engine + " is ready", 120)
        self.window.line("/view board")
        end = time.monotonic() + 15
        while key_line(self.screen()) < 0:
            if time.monotonic() > end:
                raise Failed("no Board on the screen")
            time.sleep(0.2)

    # ------------------------------------------------------------ groups

    def walk_home(self):
        key = self.window.key
        for name, press, pattern in (
                ("s", "s", SAY), ("slash", "/", "Tab complete"), ("ctrl-k", "C-k", PALETTE), ("space", "Space", PALETTE),
                ("q", "q", LEAVE), ("w", "w", r"[Ll]ink|http|browser"), ("y", "y", "Nothing waits for you"),
                ("ctrl-x", "C-x", "Nothing is running|Nothing to stop|Stop"), ("letter", "z", "z does nothing here")):
            self.step("home-" + name, self.answer(lambda press=press: key(press), pattern))

    def title(self, words):
        """The cell where words of the title row over the two sides start."""
        for row, line in enumerate(self.screen().splitlines()):
            if "KEYS HERE" in line and words in line:
                return line.find(words), row
        raise Failed("%r is not in the title row" % words)

    def goes_to(self, want):
        end = time.monotonic() + ANSWER
        while side(self.screen()) != want:
            if time.monotonic() > end:
                raise Failed("the keyboard is on the side %r, not on the %s" % (side(self.screen()), want))
            time.sleep(0.1)

    def walk_sides(self):
        key = self.window.key

        def start_chat():
            if not self.engine:
                raise Skipped("no --engine given")
            self.home()
            key("Enter")
            self.window.wait("KEYS HERE", 60)
            self.goes_to(CHAT)

        if not self.step("sides-enter", start_chat):
            return

        def move(press, want):
            def action():
                self.goes_to(CHAT if want == BOARD else BOARD)
                press()
                self.goes_to(want)
            return action

        def click(words, below=0):
            col, row = self.title(words)
            self.click(col, row + below)

        for name, press, want in (
                ("f11-to-board", lambda: key("F11"), BOARD), ("f11-to-chat", lambda: key("F11"), CHAT),
                ("alt-right", lambda: key("M-Right"), BOARD), ("alt-left", lambda: key("M-Left"), CHAT),
                ("click-board-title", lambda: click("BOARD"), BOARD), ("click-chat-title", lambda: click("MARSHAL CHAT"), CHAT),
                ("click-board", lambda: click("BOARD", 6), BOARD), ("click-chat", lambda: click("MARSHAL CHAT", 6), CHAT)):
            self.step("sides-" + name, move(press, want))

        def picker():
            click("[m]")
            self.window.wait(PICKER, ANSWER)
            if side(self.screen()) == CHAT:
                raise Failed("the chat has the keyboard")

        self.step("sides-m-opens-the-choice", picker)
        key("Escape")

    def walk_commands(self, names):
        def command(name):
            def action():
                self.home()
                before = self.screen()
                self.window.driver.text(name)
                time.sleep(0.4)
                if name not in flat(self.last_line(self.window)):
                    raise Failed("not in the text line: " + self.last_line(self.window).strip()[:80])
                if name in ONLY_TYPED:
                    self.window.key("C-c")
                    return "only typed"
                self.window.driver.keys("Enter")
                end = time.monotonic() + ANSWER
                while not said(self.screen(), before):
                    if time.monotonic() > end:
                        raise Failed("no answer")
                    time.sleep(0.1)
                time.sleep(1)
                found = PANIC.search(self.screen()) or UNKNOWN.search(self.screen())
                if found:
                    raise Failed(found.group(0))
                if CODES.search(self.screen()):
                    raise Failed("colour codes as text: " + said(self.screen(), before)[:100])
                return said(self.screen(), before)[:100]
            return action

        for name in names:
            self.step("command-" + name[1:].replace("?", "question"), command(name))
            if key_line(self.screen()) < 0:  # it opened another view
                self.window.key("Escape")
                if key_line(self.screen()) < 0:
                    self.window.line("/view board")
                    time.sleep(1)

    def run(self):
        if self.step("01-project", self.make_project) and self.step("02-set-up", self.set_up) and self.step("03-board", self.on_board):
            for group in self.groups:
                if group == "home":
                    self.walk_home()
                elif group == "sides":
                    self.walk_sides()
                else:
                    self.walk_commands(self.names)
        self.step("end", self.end)
        self.step("tmux-never-called", self.no_tmux)
        return 1 if self.failed else 0


def main():
    parser = host_walk.arguments(__doc__)
    parser.add_argument("--groups", default="home,sides,commands")
    parser.add_argument("--commands", help="only these, with commas between")
    options = parser.parse_args()
    walk = ButtonWalk(options)
    walk.groups = options.groups.split(",")
    if not set(walk.groups) <= {"home", "sides", "commands"}:
        parser.error("unknown group in " + options.groups)
    walk.names = options.commands.split(",") if options.commands else commands(WORKSPACE.read_text(encoding="utf-8"))
    return walk.run()


if __name__ == "__main__":
    sys.exit(main())
