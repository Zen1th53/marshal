#!/usr/bin/env python3
"""Run a full-screen program on a pseudo-terminal of its own, for the walks.

button_walk.py and host_walk.py read a screen and press keys through a
PtyDriver: it starts the program itself, keeps the screen the program paints,
and writes the keys a terminal would send.

Screen is the terminal: it understands what full-screen programs send
(cursor movement, erasing, scrolling, the alternate screen, colours, wide
characters) and swallows every other control sequence, so an unknown one
never shows up as text. It does not re-wrap old rows when the width changes:
a program that wants its screen redrawn does that on the resize signal.

Standard library only; Linux and macOS.
"""
import codecs
import fcntl
import os
import pty
import re
import select
import signal
import struct
import subprocess
import termios
import threading
import time
import unicodedata

BLANK = (" ", None)
# Attribute numbers of SGR, and the codes that switch them off.
ATTRS = {1, 2, 3, 4, 5, 7, 8, 9}
ATTRS_OFF = {22: {1, 2}, 23: {3}, 24: {4}, 25: {5}, 27: {7}, 28: {8}, 29: {9}}

KEYS = {
    "Enter": "\r", "Escape": "\x1b", "Tab": "\t", "BTab": "\x1b[Z", "Space": " ", "BSpace": "\x7f",
    "PageUp": "\x1b[5~", "PageDown": "\x1b[6~", "IC": "\x1b[2~", "DC": "\x1b[3~",
    "F1": "\x1bOP", "F2": "\x1bOQ", "F3": "\x1bOR", "F4": "\x1bOS", "F5": "\x1b[15~", "F6": "\x1b[17~",
    "F7": "\x1b[18~", "F8": "\x1b[19~", "F9": "\x1b[20~", "F10": "\x1b[21~", "F11": "\x1b[23~", "F12": "\x1b[24~",
}
CURSOR_KEYS = {"Up": "A", "Down": "B", "Right": "C", "Left": "D", "Home": "H", "End": "F"}


def key_bytes(name, application=False):
    """What a terminal sends for a key named as in "Enter", "F11", "C-c" or
    "M-Left"; plain text is sent as it is. application is the cursor-key mode the program asked for."""
    if name in KEYS:
        return KEYS[name]
    if name in CURSOR_KEYS:
        return ("\x1bO" if application else "\x1b[") + CURSOR_KEYS[name]
    m = re.fullmatch(r"([CMS])-(.+)", name)
    if not m:
        return name
    mod, rest = m.groups()
    if rest in CURSOR_KEYS:
        return "\x1b[1;%d%s" % ({"S": 2, "M": 3, "C": 5}[mod], CURSOR_KEYS[rest])
    if mod == "M":
        return "\x1b" + key_bytes(rest, application)
    if mod == "C" and len(rest) == 1 and "@" <= rest.upper() <= "_":
        return chr(ord(rest.upper()) & 0x1f)
    raise ValueError("unknown key %r" % name)


def char_width(ch):
    if ch < "\u0300":
        return 1
    if unicodedata.category(ch) in ("Mn", "Me", "Cf"):
        return 0
    return 2 if unicodedata.east_asian_width(ch) in ("W", "F") else 1


class Row:
    """One row of cells. wrapped: the text runs on into the next row because
    the program wrote past the right edge."""

    def __init__(self, cols):
        self.cells = [BLANK] * cols
        self.wrapped = False


class Screen:
    def __init__(self, cols, rows, reply=None):
        self.cols, self.rows = cols, rows
        self.reply = reply or (lambda text: None)
        self.reset()

    def reset(self):
        self.grid = [Row(self.cols) for _ in range(self.rows)]
        self.x = self.y = 0
        self.pending = False  # the last column is written; the next character wraps
        self.top, self.bottom = 0, self.rows - 1
        self.fg = self.bg = None
        self.attrs = frozenset()
        self.style = None
        self.saved = (0, 0, None, None, frozenset())
        self.main = None  # the main screen, while the alternate one shows
        self.autowrap = True
        self.app_cursor = False
        self.state = self._ground
        self.args = ""

    # ------------------------------------------------------------ reading

    def text(self, joined=False):
        """The rows as text, trailing blanks cut. joined puts a row that ran
        past the right edge back together with its continuation."""
        out, carry = [], ""
        for row in self.grid:
            line = carry + "".join(c for c, _ in row.cells)
            if joined and row.wrapped:
                carry = line
                continue
            carry = ""
            out.append(line.rstrip(" "))
        if carry:
            out.append(carry.rstrip(" "))
        return "\n".join(out) + "\n"

    def ansi(self):
        """The rows as text with their colours and attributes."""
        out = []
        for row in self.grid:
            cells = list(row.cells)
            while cells and cells[-1] == BLANK:
                cells.pop()
            line, style = "", None
            for ch, st in cells:
                if st != style:
                    line += "\x1b[0m" + sgr(st)
                    style = st
                line += ch
            out.append(line + ("\x1b[0m" if style else ""))
        return "\n".join(out) + "\n"

    # ------------------------------------------------------------ writing

    def feed(self, text):
        for ch in text:
            self.state(ch)

    def resize(self, cols, rows):
        cursor = self.y
        self.grid, self.y = self._fit(self.grid, cursor, cols, rows)
        if self.main:
            grid, x, y = self.main
            grid, y = self._fit(grid, y, cols, rows)
            self.main = (grid, min(x, cols - 1), y)
        self.cols, self.rows = cols, rows
        self.x = min(self.x, cols - 1)
        self.pending = False
        self.top, self.bottom = 0, rows - 1

    @staticmethod
    def _fit(grid, y, cols, rows):
        # Rows below the cursor go first, then rows off the top.
        cut = max(0, len(grid) - rows)
        below = min(cut, len(grid) - 1 - y)
        grid = grid[cut - below:len(grid) - below]
        y -= cut - below
        for row in grid:
            if cols < len(row.cells):
                del row.cells[cols:]
                if char_width(row.cells[-1][0][:1] or " ") == 2:
                    row.cells[-1] = BLANK
            row.cells += [BLANK] * (cols - len(row.cells))
            row.wrapped = False
        return grid + [Row(cols) for _ in range(rows - len(grid))], y

    def _ground(self, ch):
        if ch == "\x1b":
            self.state = self._escape
        elif ch == "\r":
            self.x, self.pending = 0, False
        elif ch in "\n\v\f":
            self._index()
        elif ch == "\b":
            self.x, self.pending = max(0, self.x - 1), False
        elif ch == "\t":
            self.x, self.pending = min(self.cols - 1, (self.x // 8 + 1) * 8), False
        elif ch >= " " and not "\x7f" <= ch < "\xa0":
            self._put(ch)

    def _put(self, ch):
        width = char_width(ch)
        if width == 0:
            x = self.x if self.pending else self.x - 1
            cells = self.grid[self.y].cells
            if x > 0 and cells[x][0] == "":
                x -= 1
            if x >= 0:
                cells[x] = (cells[x][0] + ch, cells[x][1])
            return
        if width > self.cols:
            return
        if self.pending or self.x + width > self.cols:
            if self.autowrap:
                self.grid[self.y].wrapped = True
                self.x = 0
                self._index()
            else:
                self.x = self.cols - width
            self.pending = False
        cells = self.grid[self.y].cells
        self._split(cells, self.x)
        self._split(cells, self.x + width)
        cells[self.x] = (ch, self.style)
        if width == 2:
            cells[self.x + 1] = ("", self.style)
        self.x += width
        if self.x >= self.cols:
            self.x, self.pending = self.cols - 1, True

    @staticmethod
    def _split(cells, x):
        """A wide character cut in half at x leaves blanks."""
        if 0 < x < len(cells) and cells[x][0] == "":
            cells[x - 1] = cells[x] = BLANK

    def _index(self):
        self.pending = False
        if self.y == self.bottom:
            self._scroll(self.top, 1)
        elif self.y < self.rows - 1:
            self.y += 1

    def _scroll(self, top, n):
        """Move rows top..bottom up by n, or down when n is negative."""
        size = self.bottom - top + 1
        k = min(abs(n), size)
        region = self.grid[top:self.bottom + 1]
        fresh = [self._cleared() for _ in range(k)]
        self.grid[top:self.bottom + 1] = region[k:] + fresh if n > 0 else fresh + region[:size - k]

    def _blank(self):
        # Erased cells take the current background, as terminals paint them.
        return (" ", (None, self.bg, frozenset())) if self.bg else BLANK

    def _cleared(self):
        row = Row(self.cols)
        row.cells = [self._blank()] * self.cols
        return row

    def _erase(self, y, start, end):
        row = self.grid[y]
        end = min(end, self.cols)
        self._split(row.cells, start)
        self._split(row.cells, end)
        row.cells[start:end] = [self._blank()] * (end - start)
        if end == self.cols:
            row.wrapped = False

    def _escape(self, ch):
        self.state = self._ground
        if ch == "[":
            self.args, self.state = "", self._csi
        elif ch == "]":
            self.state = self._osc
        elif ch in "PX^_":
            self.state = self._string
        elif " " <= ch <= "/":
            self.state = self._designate
        elif ch == "7":
            self._save()
        elif ch == "8":
            self._restore()
        elif ch == "D":
            self._index()
        elif ch == "E":
            self.x = 0
            self._index()
        elif ch == "M":
            self.pending = False
            if self.y == self.top:
                self._scroll(self.top, -1)
            else:
                self.y = max(0, self.y - 1)
        elif ch == "c":
            self.reset()

    def _designate(self, ch):
        if not " " <= ch <= "/":
            self.state = self._ground

    def _osc(self, ch):
        if ch == "\x07":
            self.state = self._ground
        elif ch == "\x1b":
            self.state = self._string_end

    def _string(self, ch):
        if ch == "\x1b":
            self.state = self._string_end

    def _string_end(self, ch):
        self.state = self._ground
        if ch != "\\":  # not the terminator: a new sequence starts here
            self._escape(ch)

    def _save(self):
        self.saved = (self.x, self.y, self.fg, self.bg, self.attrs)

    def _restore(self):
        x, y, self.fg, self.bg, self.attrs = self.saved
        self._restyle()
        self._move(x, y)

    def _move(self, x, y):
        self.x = max(0, min(self.cols - 1, x))
        self.y = max(0, min(self.rows - 1, y))
        self.pending = False

    def _csi(self, ch):
        if ch == "\x1b":
            self.state = self._escape
        elif ch in "\x18\x1a":
            self.state = self._ground
        elif " " <= ch < "@":
            self.args += ch
        elif ch < " ":
            self._ground(ch)
        else:
            self.state = self._ground
            self._control(ch, self.args)

    def _control(self, final, args):
        private = args[:1] if args[:1] in tuple("<=>?") else ""
        body = args[len(private):]
        if re.search(r"[^\d;:]", body):
            return
        if final == "m" and not private:
            self._sgr(body)
            return
        nums = [int(p.split(":")[0] or 0) for p in body.split(";")] if body else []
        if private == "?" and final in "hl":
            for n in nums:
                self._mode(n, final == "h")
            return
        if private:
            return
        first = nums[0] if nums else 0
        n = max(1, first)
        cells = self.grid[self.y].cells
        if final == "A":
            self._move(self.x, max(self.y - n, self.top if self.y >= self.top else 0))
        elif final in "Be":
            self._move(self.x, min(self.y + n, self.bottom if self.y <= self.bottom else self.rows - 1))
        elif final in "Ca":
            self._move(self.x + n, self.y)
        elif final == "D":
            self._move(self.x - n, self.y)
        elif final == "E":
            self._move(0, self.y + n)
        elif final == "F":
            self._move(0, self.y - n)
        elif final in "G`":
            self._move(n - 1, self.y)
        elif final == "d":
            self._move(self.x, n - 1)
        elif final in "Hf":
            self._move((nums[1] if len(nums) > 1 else 1) - 1, n - 1)
        elif final == "J":
            if first in (0, 1):
                self._erase(self.y, *((self.x, self.cols) if first == 0 else (0, self.x + 1)))
                rest = range(self.y + 1, self.rows) if first == 0 else range(self.y)
            else:
                rest = range(self.rows) if first == 2 else ()
            for y in rest:
                self.grid[y] = self._cleared()
        elif final == "K":
            self._erase(self.y, 0 if first else self.x, self.x + 1 if first == 1 else self.cols)
        elif final == "X":
            self._erase(self.y, self.x, self.x + n)
        elif final in "@P":
            n = min(n, self.cols - self.x)
            self._split(cells, self.x)
            if final == "@":
                self._split(cells, self.cols - n)
                cells[self.x:] = [self._blank()] * n + cells[self.x:self.cols - n]
            else:
                self._split(cells, self.x + n)
                cells[self.x:] = cells[self.x + n:] + [self._blank()] * n
        elif final in "LM":
            if self.top <= self.y <= self.bottom:
                self._scroll(self.y, -n if final == "L" else n)
                self.x, self.pending = 0, False
        elif final in "ST":
            self._scroll(self.top, n if final == "S" else -n)
        elif final == "r":
            top, bottom = n - 1, (nums[1] if len(nums) > 1 and nums[1] else self.rows) - 1
            if top < min(bottom, self.rows - 1):
                self.top, self.bottom = top, min(bottom, self.rows - 1)
                self._move(0, 0)
        elif final == "s":
            self._save()
        elif final == "u":
            self._restore()
        elif final == "c":
            self.reply("\x1b[?1;2c")
        elif final == "n" and first == 5:
            self.reply("\x1b[0n")
        elif final == "n" and first == 6:
            self.reply("\x1b[%d;%dR" % (self.y + 1, self.x + 1))

    def _mode(self, n, on):
        if n == 1:
            self.app_cursor = on
        elif n == 7:
            self.autowrap = on
        elif n in (47, 1047, 1049):
            if on and self.main is None:
                self.main = (self.grid, self.x, self.y)
                self.grid = [Row(self.cols) for _ in range(self.rows)]
            elif not on and self.main is not None:
                self.grid, x, y = self.main
                self.main = None
                if n == 1049:
                    self._move(x, y)

    def _sgr(self, body):
        params = [p.split(":") for p in body.split(";")]
        i = 0
        while i < len(params):
            p = params[i]
            code = int(p[0] or 0)
            i += 1
            if code in (38, 48, 58):
                if len(p) > 1:  # 38:5:n, 38:2:r:g:b or 38:2::r:g:b
                    colour = [int(v or 0) for v in p[1:]]
                    if colour[0] == 2:
                        colour = [2] + colour[-3:]
                else:
                    size = {"5": 2, "2": 4}.get(params[i][0] if i < len(params) else "", 1)
                    colour = [int(q[0] or 0) for q in params[i:i + size]]
                    i += size
                value = {(5, 2): tuple(colour[1:]), (2, 4): tuple(colour[1:])}.get((colour[0] if colour else 0, len(colour)))
                if value and code == 38:
                    self.fg = value
                elif value and code == 48:
                    self.bg = value
            elif code == 0:
                self.fg = self.bg = None
                self.attrs = frozenset()
            elif code == 4 and p[1:] == ["0"]:
                self.attrs -= {4}
            elif code in ATTRS:
                self.attrs |= {code}
            elif code in ATTRS_OFF:
                self.attrs -= ATTRS_OFF[code]
            elif 30 <= code <= 37 or 90 <= code <= 97:
                self.fg = (code - 30 if code < 90 else code - 82,)
            elif 40 <= code <= 47 or 100 <= code <= 107:
                self.bg = (code - 40 if code < 100 else code - 92,)
            elif code == 39:
                self.fg = None
            elif code == 49:
                self.bg = None
        self._restyle()

    def _restyle(self):
        self.style = (self.fg, self.bg, self.attrs) if self.fg or self.bg or self.attrs else None


def sgr(style):
    if not style:
        return ""
    fg, bg, attrs = style
    codes = [str(a) for a in sorted(attrs)]
    for base, colour in ((38, fg), (48, bg)):
        if colour:
            codes.append(";".join(str(v) for v in (base, 5 if len(colour) == 1 else 2, *colour)))
    return "\x1b[%sm" % ";".join(codes) if codes else ""


class PtyDriver:
    """A program on its own pseudo-terminal, read and typed into."""

    def __init__(self, argv, cols=200, rows=60, env=None, cwd=None):
        self.name = os.path.basename(argv[0])
        self._lock = threading.Lock()
        self._stop = False
        self._painted = 0  # chunks of output read so far
        self._last = time.monotonic()
        env = dict(os.environ if env is None else env)
        # The program must not believe it runs inside somebody's multiplexer.
        for key in ("TMUX", "TMUX_PANE", "COLUMNS", "LINES"):
            env.pop(key, None)
        env["TERM"] = "xterm-256color"
        self._master, slave = pty.openpty()
        try:
            self._winsize(cols, rows)
            self.screen = Screen(cols, rows, self._write)
            self.process = subprocess.Popen(
                argv, stdin=slave, stdout=slave, stderr=slave, env=env, cwd=cwd, start_new_session=True,
                preexec_fn=lambda: fcntl.ioctl(0, termios.TIOCSCTTY, 0))
        except BaseException:
            os.close(self._master)
            raise
        finally:
            os.close(slave)
        self._reader = threading.Thread(target=self._read, daemon=True)
        self._reader.start()

    # ------------------------------------------------- what the walks use

    def capture(self, color=False, joined=False):
        with self._lock:
            return self.screen.ansi() if color else self.screen.text(joined)

    def keys(self, *names):
        for name in names:
            self._write(key_bytes(name, self.screen.app_cursor))

    def text(self, text):
        self._write(text)

    def size(self):
        with self._lock:
            return self.screen.cols, self.screen.rows

    def resize_window(self, cols, rows):
        """Resize, then let the program repaint: until its output pauses, or
        for a second when it has nothing to say."""
        with self._lock:
            if (cols, rows) == (self.screen.cols, self.screen.rows):
                return
            self.screen.resize(cols, rows)
            before = self._painted
            # The kernel tells the foreground process group (SIGWINCH).
            self._winsize(cols, rows)
        start = time.monotonic()
        while time.monotonic() - start < 3 and self.process.poll() is None:
            now = time.monotonic()
            if now - self._last > 0.2 if self._painted != before else now - start > 1:
                return
            time.sleep(0.02)

    def close(self, grace=3.0):
        """Stop the program and return its exit status.

        Only this object reaps the program, so until wait() returns its
        process ID cannot belong to anything else. It leads its own session
        and process group, which the signals address."""
        for sig in (signal.SIGTERM, signal.SIGKILL):
            if self.process.poll() is not None:
                break
            try:
                os.killpg(self.process.pid, sig)
                self.process.wait(grace)
            except (ProcessLookupError, PermissionError, subprocess.TimeoutExpired):
                pass
        self._stop = True
        self._reader.join(5)
        if not self._reader.is_alive() and self._master >= 0:
            os.close(self._master)
            self._master = -1
        return self.process.poll()

    def wait(self, seconds):
        """The exit status once the program ended by itself, else None."""
        try:
            self.process.wait(seconds)
        except subprocess.TimeoutExpired:
            return None
        self._reader.join(1)  # the last output it wrote
        return self.process.returncode

    # ------------------------------------------------------------ plumbing

    def _winsize(self, cols, rows):
        fcntl.ioctl(self._master, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))

    def _write(self, text):
        data = text.encode("utf-8")
        try:
            while data:
                data = data[os.write(self._master, data):]
        except OSError:
            pass  # the program is gone; the screen keeps its last frame

    def _read(self):
        # Always reading: a program must never block on a full terminal. The
        # timeout is for close(), as a leftover child can hold the terminal.
        decoder = codecs.getincrementaldecoder("utf-8")("replace")
        while not self._stop:
            if not select.select([self._master], [], [], 0.1)[0]:
                continue
            try:
                data = os.read(self._master, 65536)
            except OSError:  # Linux reports the end of a terminal as an error
                return
            if not data:
                return
            with self._lock:
                self.screen.feed(decoder.decode(data))
                self._painted += 1
                self._last = time.monotonic()


def add_driver_args(ap):
    ap.add_argument("--start-size", default="200x60", help="the terminal's size at the start")
    ap.add_argument("--start-wait", type=float, default=30, help="seconds to wait for the first screen")
    ap.add_argument("program", nargs="+", help="the program to run, after --")


def open_driver(a, ready):
    """Start the program the arguments name. ready tells from a screen that
    it can be walked."""
    driver = PtyDriver(a.program, *(int(x) for x in a.start_size.split("x")))
    deadline = time.time() + a.start_wait
    while not ready(driver.capture()) and time.time() < deadline and driver.wait(0.1) is None:
        pass
    return driver
