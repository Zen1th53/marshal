import importlib.util
import pathlib
import re
import unittest


ROOT = pathlib.Path(__file__).resolve().parents[2]
MODULE_PATH = ROOT / "tools" / "e2e" / "board_walk.py"
GOLDENS = ROOT / "internal" / "tui" / "testdata" / "board"
ANSI = re.compile(r"\x1b\[[0-9;]*m")


def load_walk():
    spec = importlib.util.spec_from_file_location("board_walk", MODULE_PATH)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def golden(name):
    """A Board golden as a capture shows it: no colour, trailing blanks cut."""
    text = ANSI.sub("", (GOLDENS / name).read_text(encoding="utf-8"))
    return "\n".join(l.rstrip() for l in text.split("\n"))


class ScreenTests(unittest.TestCase):
    """The walk's screen checks, against the reviewed Board goldens."""

    def setUp(self):
        self.walk = load_walk()

    def test_board_frames_are_recognised_at_every_size(self):
        for name in ["demo-home-100x30.golden", "demo-home-120x40.golden", "demo-home-170x45.golden",
                     "demo-home-200x60.golden", "demo-split-120x40.golden", "demo-home-80x24.golden"]:
            screen = golden(name)
            self.assertTrue(self.walk.board_shown(screen), name)
            self.assertTrue(self.walk.footer_ok(screen), name)
            self.assertEqual(self.walk.focused(screen), "tasks", name)
            self.assertFalse(self.walk.help_open(screen), name)
            self.assertFalse(self.walk.inspector_open(screen), name)
            w = int(re.search(r"-(\d+)x\d+", name).group(1))
            self.assertLessEqual(self.walk.widest(screen), w, name)

    def test_overlays(self):
        self.assertTrue(self.walk.help_open(golden("help-split-120x40.golden")))
        self.assertTrue(self.walk.inspector_open(golden("demo-inspector-120x40.golden")))
        self.assertTrue(self.walk.inspector_open(golden("demo-inspector-200x60.golden")))

    def test_focus_moves(self):
        screen = golden("demo-home-120x40.golden")
        lanes = screen.replace("> TASKS", "TASKS").replace("LANES", "> LANES", 1)
        self.assertEqual(self.walk.focused(lanes), "lanes")
        inbox = screen.replace("> TASKS", "TASKS").replace("INBOX", "> INBOX", 1)
        self.assertEqual(self.walk.focused(inbox), "inbox")

    def test_not_a_board(self):
        for screen in ["", "MARSHAL · Team\nNo Marshal run is open\n", "codex> hello\n"]:
            self.assertFalse(self.walk.board_shown(screen), screen)


if __name__ == "__main__":
    unittest.main()
