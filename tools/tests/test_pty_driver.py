"""The walks' pseudo-terminal driver: its screen, its keys and its programs.

Nothing here calls tmux: a fake one stands first on PATH where a walk runs,
and the walk must leave it untouched."""
import argparse
import importlib.util
import io
import json
import os
import pathlib
import re
import signal
import sys
import tempfile
import textwrap
import time
import unittest
from contextlib import redirect_stdout


ROOT = pathlib.Path(__file__).resolve().parents[2]
E2E = ROOT / "tools" / "e2e"
GOLDENS = ROOT / "internal" / "tui" / "testdata" / "board"


def load(name):
    spec = importlib.util.spec_from_file_location(name, E2E / (name + ".py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


# A Board that behaves as the real one does on a terminal: it uses the
# alternate screen, repaints on a resize with the frame for that width, and
# answers the Board's keys. After each paint it writes the size it painted.
REPAINTING_BOARD = textwrap.dedent('''\
    import os, select, signal, sys, tty
    goldens, status = sys.argv[1:3]
    fixed = sys.argv[3] if len(sys.argv) > 3 else ""
    state = ["home", "tasks"]
    titles = {"tasks": "TASKS", "lanes": "LANES", "inbox": "INBOX"}
    def paint():
        cols, rows = os.get_terminal_size(1)
        size = fixed or ("200x60" if cols >= 200 else "170x45" if cols >= 170 else "120x40" if cols >= 120 else "100x30")
        name = {"home": "demo-home-" + size, "help": "help-split-120x40", "inspector": "demo-inspector-120x40"}[state[0]]
        frame = open(os.path.join(goldens, name + ".golden"), encoding="utf-8").read().rstrip("\\n")
        if state[1] != "tasks":
            title = titles[state[1]]
            frame = frame.replace("> TASKS", "TASKS").replace(title, "> " + title, 1)
        rowsout = frame.split("\\n")[:rows]
        os.write(1, ("\\x1b[H\\x1b[2J" + "\\r\\n".join(rowsout) + "\\x1b[0m").encode())
        with open(status + ".new", "w") as fh:
            fh.write("%dx%d" % (cols, rows))
        os.replace(status + ".new", status)
    tty.setraw(0)
    os.write(1, b"\\x1b[?1049h\\x1b[?25l")
    # A resize wakes the loop through a pipe: a paint is never cut in two.
    woken, wake = os.pipe()
    os.set_blocking(wake, False)
    signal.set_wakeup_fd(wake)
    signal.signal(signal.SIGWINCH, lambda *_: None)
    paint()
    while True:
        if woken in select.select([0, woken], [], [])[0]:
            os.read(woken, 64)
            paint()
            continue
        k = os.read(0, 1).decode()
        if k == "?":
            state[0] = "help"
        elif k == "\\r":
            state[0] = "inspector"
        elif k in ("\\x1b", "t", "j"):
            state[:] = ["home", "tasks"]
        elif k in ("l", "i"):
            state[:] = ["home", {"l": "lanes", "i": "inbox"}[k]]
        paint()
''')

# A full-screen program for the driver itself.
ECHO = textwrap.dedent('''\
    import os, signal, sys, tty
    def size(*_):
        os.write(1, ("\\x1b[2;1H\\x1b[Ksize %dx%d" % os.get_terminal_size(1)).encode())
    tty.setraw(0)
    signal.signal(signal.SIGWINCH, size)
    os.write(1, "\\x1b[?1049h\\x1b[2J\\x1b[H\\x1b[1;38;2;1;2;3mready\\x1b[0m žś漢".encode())
    size()
    while True:
        k = os.read(0, 64)
        if k == b"q":
            os.write(1, b"\\x1b[?1049l")
            sys.exit(7)
        os.write(1, ("\\x1b[3;1H\\x1b[Kkey %r" % k.decode()).encode())
''')

DEAF = textwrap.dedent('''\
    import os, signal, time
    for s in (signal.SIGTERM, signal.SIGHUP, signal.SIGINT):
        signal.signal(s, signal.SIG_IGN)
    os.write(1, b"deaf")
    while True:
        time.sleep(60)
''')


# A chat beside a Board, as the title row shows them. Alt+Right is dead.
TWO_SIDES = textwrap.dedent('''\
    import os, re, tty
    tty.setraw(0)
    chat, choice = False, False
    os.write(1, b"\\x1b[?1000h\\x1b[?1006h")
    while True:
        titles = (" > KEYS HERE MARSHAL CHAT claude [m]", " F11 to type BOARD") if chat else (" F11 to type MARSHAL CHAT claude [m]", " > KEYS HERE BOARD")
        rows = [titles[0].ljust(40) + "|" + titles[1]] + ["WHO PLANS?" if choice else ""] * 8 + ["  s say   q quit"]
        os.write(1, ("\\x1b[H\\x1b[2J" + "\\r\\n".join(rows)).encode())
        key = os.read(0, 64)
        press = re.search(rb"<0;(\\d+);(\\d+)M", key)
        if key == b"\\x1b[23~":
            chat = not chat
        elif key == b"\\x1b[1;3D":
            chat = True
        elif key == b"\\x1b":
            choice = False
        elif key == b"\\r":
            chat = True
        elif press:
            col, row = int(press[1]) - 1, int(press[2]) - 1
            choice = row == 0 and titles[0].find("[m]") <= col < titles[0].find("[m]") + 3
            chat = col < 40 and not choice
''')


def until(read, ok, seconds=10):
    deadline = time.time() + seconds
    value = read()
    while not ok(value) and time.time() < deadline:
        time.sleep(0.02)
        value = read()
    return value


class ScreenTests(unittest.TestCase):
    def setUp(self):
        self.pty = load("pty_driver")

    def screen(self, text, cols=10, rows=4, **kw):
        s = self.pty.Screen(cols, rows, **kw)
        s.feed(text)
        return s

    def rows(self, text, **kw):
        return self.screen(text, **kw).text().split("\n")[:-1]

    def test_text_and_cursor(self):
        self.assertEqual(self.rows("ab\r\ncd\x1b[1;5Hx\x1b[4;1Hend"), ["ab  x", "cd", "", "end"])
        self.assertEqual(self.rows("abcdef\x1b[3D!\x1b[Gz\x1b[2dv"), ["zbc!ef", " v", "", ""])
        self.assertEqual(self.rows("a\tb\bc"), ["a       c", "", "", ""])

    def test_erase_insert_delete(self):
        self.assertEqual(self.rows("abcdef\x1b[3G\x1b[K"), ["ab", "", "", ""])
        self.assertEqual(self.rows("abcdef\x1b[3G\x1b[1K"), ["   def", "", "", ""])
        self.assertEqual(self.rows("abcdef\x1b[3G\x1b[2P"), ["abef", "", "", ""])
        self.assertEqual(self.rows("abcdef\x1b[3G\x1b[2@"), ["ab  cdef", "", "", ""])
        self.assertEqual(self.rows("abcdef\x1b[3G\x1b[2X"), ["ab  ef", "", "", ""])
        self.assertEqual(self.rows("1\r\n2\r\n3\r\n4\x1b[2;1H\x1b[J"), ["1", "", "", ""])
        self.assertEqual(self.rows("1\r\n2\r\n3\r\n4\x1b[2;1H\x1b[L"), ["1", "", "2", "3"])
        self.assertEqual(self.rows("1\r\n2\r\n3\r\n4\x1b[2;1H\x1b[M"), ["1", "3", "4", ""])

    def test_scrolling_stays_in_its_region(self):
        self.assertEqual(self.rows("1\r\n2\r\n3\r\n4\r\n5"), ["2", "3", "4", "5"])
        self.assertEqual(self.rows("1\r\n2\r\n3\r\n4\x1b[2;3r\x1b[3;1H\n"), ["1", "3", "", "4"])
        self.assertEqual(self.rows("1\r\n2\r\n3\r\n4\x1b[2;3r\x1b[2;1H\x1bM"), ["1", "", "2", "4"])

    def test_wrapped_rows_join(self):
        s = self.screen("0123456789abc")
        self.assertEqual(s.text(), "0123456789\nabc\n\n\n")
        self.assertEqual(s.text(joined=True), "0123456789abc\n\n\n")
        # A row that only fills the width has not wrapped.
        s = self.screen("0123456789\r\nabc")
        self.assertEqual(s.text(joined=True), "0123456789\nabc\n\n\n")
        self.assertEqual(self.rows("\x1b[?7l0123456789abc"), ["012345678c", "", "", ""])

    def test_wide_and_combining_characters(self):
        self.assertEqual(self.rows("漢x"), ["漢x", "", "", ""])
        self.assertEqual(self.rows("漢x\x1b[1;3Hy"), ["漢y", "", "", ""])
        self.assertEqual(self.rows("漢x\x1b[1;2Hy"), [" yx", "", "", ""])
        self.assertEqual(self.rows("123456789漢"), ["123456789", "漢", "", ""])
        self.assertEqual(self.rows("e\u0301x"), ["e\u0301x", "", "", ""])

    def test_colours_survive_a_round_trip(self):
        text = "\x1b[1;31ma\x1b[22mb\x1b[38;5;200;48;2;9;8;7mc\x1b[m d\x1b[4:3;97me\x1b[24;39mf"
        s = self.screen(text)
        cells = s.grid[0].cells
        self.assertEqual(cells[0], ("a", ((1,), None, frozenset({1}))))
        self.assertEqual(cells[1], ("b", ((1,), None, frozenset())))
        self.assertEqual(cells[2], ("c", ((200,), (9, 8, 7), frozenset())))
        self.assertEqual(cells[3], (" ", None))
        self.assertEqual(cells[5], ("e", ((15,), None, frozenset({4}))))
        self.assertEqual(cells[6], ("f", None))
        again = self.screen(s.ansi().rstrip("\n").replace("\n", "\r\n"))
        self.assertEqual([r.cells for r in again.grid], [r.cells for r in s.grid])

    def test_alternate_screen_gives_the_main_one_back(self):
        s = self.screen("shell\x1b[?1049h\x1b[2J\x1b[Hboard")
        self.assertEqual(s.text().split("\n")[0], "board")
        s.feed("\x1b[?1049l$")
        self.assertEqual(s.text().split("\n")[0], "shell$")

    def test_control_strings_are_never_text(self):
        self.assertEqual(self.rows("a\x1b]52;c;SGk=\x07b\x1b]0;title\x1b\\c\x1bPq#0\x1b\\d\x1b[?2004h\x1b[>4;1me\x1b(Bf"),
                         ["abcdef", "", "", ""])

    def test_queries_are_answered(self):
        said = []
        self.screen("ab\x1b[6n\x1b[c\x1b[5n", reply=said.append)
        self.assertEqual(said, ["\x1b[1;3R", "\x1b[?1;2c", "\x1b[0n"])

    def test_resize_keeps_the_rows_near_the_cursor(self):
        s = self.screen("1\r\n2\r\n3\r\n4")
        s.resize(5, 2)
        self.assertEqual(s.text(), "3\n4\n")
        s.resize(5, 3)
        self.assertEqual(s.text(), "3\n4\n\n")
        s = self.screen("1\r\n2")
        s.resize(5, 2)
        self.assertEqual(s.text(), "1\n2\n")
        # The new edge falls on a character with a combining one, and
        # through a wide one.
        for text, want in [("abc\u26a0\ufe0fde", "abc\u26a0\ufe0f\n"), ("abc漢\u0301", "abc\n")]:
            s = self.screen(text, cols=6, rows=1)
            s.resize(4, 1)
            self.assertEqual(s.text(), want)

    def test_key_names(self):
        for name, want in {"j": "j", "?": "?", "Enter": "\r", "Escape": "\x1b", "BSpace": "\x7f", "C-c": "\x03",
                           "C-p": "\x10", "F11": "\x1b[23~", "Up": "\x1b[A", "M-Right": "\x1b[1;3C", "M-x": "\x1bx"}.items():
            self.assertEqual(self.pty.key_bytes(name), want, name)
        self.assertEqual(self.pty.key_bytes("Up", application=True), "\x1bOA")
        with self.assertRaises(ValueError):
            self.pty.key_bytes("C-Nope")


class DriverTests(unittest.TestCase):
    def setUp(self):
        self.pty = load("pty_driver")

    def start(self, source, **kw):
        d = self.pty.PtyDriver([sys.executable, "-I", "-c", source], **kw)
        self.addCleanup(d.close, 0.2)
        return d

    def test_text_keys_resize_colour_and_exit(self):
        d = self.start(ECHO, cols=80, rows=24)
        until(d.capture, lambda s: "size 80x24" in s)
        self.assertEqual(d.capture().split("\n")[:2], ["ready žś漢", "size 80x24"])
        self.assertIn("\x1b[1;38;2;1;2;3mready", d.capture(color=True))
        for key, want in [("a", "key 'a'"), ("Up", "key '\\x1b[A'"), ("C-c", "key '\\x03'")]:
            d.keys(key)
            until(d.capture, lambda s: want in s)
            self.assertEqual(d.capture().split("\n")[2], want)
        d.text("\x1b[<0;5;6M")
        self.assertIn("key '\\x1b[<0;5;6M'", until(d.capture, lambda s: "<0" in s))
        d.resize_window(100, 30)  # returns once the program has repainted
        self.assertEqual(d.capture().split("\n")[1], "size 100x30")
        self.assertEqual(d.size(), (100, 30))
        self.assertIsNone(d.wait(0))
        d.keys("q")
        self.assertEqual(d.wait(10), 7)
        self.assertEqual(d.close(), 7)

    def test_a_program_that_ignores_signals_is_stopped(self):
        d = self.start(DEAF)
        until(d.capture, lambda s: "deaf" in s)
        self.assertEqual(d.close(grace=0.3), -signal.SIGKILL)
        with self.assertRaises(ProcessLookupError):
            os.kill(d.process.pid, 0)
        self.assertEqual(d.close(), -signal.SIGKILL)

    def test_the_program_does_not_see_a_surrounding_tmux(self):
        source = "import os; print(sorted(k for k in os.environ if 'TMUX' in k), os.environ['TERM'])"
        d = self.start(source, env=dict(os.environ, TMUX="/tmp/x,1,0", TMUX_PANE="%1"))
        self.assertEqual(d.wait(10), 0)
        self.assertEqual(d.capture().split("\n")[0], "[] xterm-256color")


class PtyWalkTests(unittest.TestCase):
    """board_walk.py and button_walk.py, with a fake tmux in the way."""

    def setUp(self):
        self.walk = load("board_walk")
        tmp = tempfile.TemporaryDirectory(prefix="pw-")
        self.addCleanup(tmp.cleanup)
        self.dir = pathlib.Path(tmp.name)
        self.calls = self.dir / "tmux-calls"
        fake = self.dir / "bin" / "tmux"
        fake.parent.mkdir()
        fake.write_text('#!/bin/sh\necho "$*" >>"%s"\nexit 97\n' % self.calls, encoding="utf-8")
        fake.chmod(0o755)
        old = os.environ["PATH"]
        os.environ["PATH"] = "%s:%s" % (fake.parent, old)
        self.addCleanup(os.environ.__setitem__, "PATH", old)
        (self.dir / "board.py").write_text(REPAINTING_BOARD, encoding="utf-8")

    def records(self, *board_args, sizes="100x30,120x40,170x45,200x60", program=None):
        program = program or [sys.executable, "-I", str(self.dir / "board.py"), str(GOLDENS), str(self.dir / "size"), *board_args]
        out = io.StringIO()
        with redirect_stdout(out):
            self.walk.main(["--out", str(self.dir / "cap"), "--sizes", sizes, "--", *program])
        return [json.loads(l) for l in out.getvalue().splitlines()]

    def test_walk_passes_without_tmux(self):
        recs = self.records()
        self.assertEqual({r["status"] for r in recs}, {"PASS"}, recs)
        self.assertEqual(len(recs), 12, recs)
        # The capture is the frame the program painted, cell for cell.
        want = re.sub(r"\x1b\[[0-9;]*m", "", (GOLDENS / "demo-home-120x40.golden").read_text(encoding="utf-8"))
        got = (self.dir / "cap" / "board-120x40.txt").read_text(encoding="utf-8")
        self.assertEqual(got.rstrip("\n").split("\n"), [l.rstrip() for l in want.rstrip("\n").split("\n")])
        # The Board was given back at the size it was started with.
        self.assertEqual((self.dir / "size").read_text(), "200x60")
        self.assertFalse(self.calls.exists(), "the walk called tmux")

    def test_frame_wider_than_its_terminal_fails(self):
        # The keys are pressed at the last size, where the frame fits.
        by = {r["id"]: r for r in self.records("170x45", sizes="100x30,170x45")}
        self.assertEqual(by["BW1-render-100x30"]["status"], "FAIL", by)
        self.assertIn("cells in a 100-cell terminal", by["BW1-render-100x30"]["evidence"])
        self.assertEqual(by["BW1-render-170x45"]["status"], "PASS", by)

    def test_a_program_that_is_no_board_skips(self):
        recs = self.records(program=["/bin/sh", "-c", "echo plain shell"])
        self.assertEqual([(r["id"], r["status"]) for r in recs], [("BW00-board-on-screen", "SKIP")])

    def test_button_walk_on_the_two_sides(self):
        walk = load("button_walk")
        (self.dir / "sides.py").write_text(TWO_SIDES, encoding="utf-8")
        program = [sys.executable, "-I", str(self.dir / "sides.py")]
        options = argparse.Namespace(out=self.dir / "out", project=self.dir, program=program, engine="claude", patience=1)
        buttons = walk.ButtonWalk(options)
        self.addCleanup(lambda: [w.driver.close() for w in buttons.windows])
        window = walk.host_walk.Terminal(buttons)
        window.key = window.driver.keys  # the stand-in needs no pause
        walk.ANSWER = 2
        until(lambda: walk.side(buttons.screen()), bool)
        out = io.StringIO()
        with redirect_stdout(out):
            buttons.walk_sides()
        results = {l.split()[1]: l.split()[0] for l in out.getvalue().splitlines()}
        # The stand-in does not know Alt with the arrow to the Board, and the
        # walk has to notice that. The next step then finds the keyboard where
        # it wants it to go.
        failed = {name for name, status in results.items() if status != "PASS"}
        self.assertEqual(failed, {"sides-alt-right", "sides-alt-left"}, out.getvalue())
        self.assertEqual(len(results), 10, out.getvalue())
        self.assertIn("> KEYS HERE BOARD", (self.dir / "out" / "sides-click-board.ans").read_text(encoding="utf-8"))
        self.assertFalse(self.calls.exists(), "the walk called tmux")

    def test_button_walk_finds_the_commands(self):
        walk = load("button_walk")
        names = walk.commands(walk.WORKSPACE.read_text(encoding="utf-8"))
        self.assertLessEqual({"/status", "/help", *walk.ONLY_TYPED}, set(names))

    def test_driver_arguments(self):
        for argv in (["--out", "x"], ["--", "true"], ["--driver", "tmux", "--out", "x", "--", "true"],
                     ["--target", "t", "--out", "x", "--", "true"]):
            with self.assertRaises(SystemExit), open(os.devnull, "w") as null:
                old, sys.stderr = sys.stderr, null
                try:
                    self.walk.main(argv)
                finally:
                    sys.stderr = old


if __name__ == "__main__":
    unittest.main()
