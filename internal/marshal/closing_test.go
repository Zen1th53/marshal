package marshal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/work"
)

// Closing Marshal while work runs, in the terminal window itself: these tests give the program
// a terminal of the system, read what stands on it and click with the mouse.

// glass is that terminal: what the program has painted on it, row by row.
type glass struct {
	t    *testing.T
	keys *os.File

	mu   sync.Mutex
	rows map[int]string
}

// lookThrough makes the standard input and output a terminal until the end of the test.
func lookThrough(t *testing.T) *glass {
	t.Helper()
	keys, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("there is no terminal to be had here: ", err)
	}
	control := func(what uintptr, with unsafe.Pointer) {
		raw, err := keys.SyscallConn()
		if err == nil {
			_ = raw.Control(func(fd uintptr) {
				if _, _, bad := syscall.Syscall(syscall.SYS_IOCTL, fd, what, uintptr(with)); bad != 0 {
					err = bad
				}
			})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	size, name := struct{ rows, cols, x, y uint16 }{40, 120, 0, 0}, ""
	switch runtime.GOOS {
	case "darwin":
		var path [128]byte
		control(0x20007454, nil) // grant
		control(0x20007452, nil) // unlock
		control(0x40807453, unsafe.Pointer(&path))
		name = string(path[:bytes.IndexByte(path[:], 0)])
	case "linux":
		var locked, number int32
		control(0x40045431, unsafe.Pointer(&locked))
		control(0x80045430, unsafe.Pointer(&number))
		name = "/dev/pts/" + strconv.Itoa(int(number))
	default:
		t.Skip("not known how a terminal is made here")
	}
	screen, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	control(map[string]uintptr{"darwin": 0x80087467, "linux": 0x5414}[runtime.GOOS], unsafe.Pointer(&size))
	in, out := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = screen, screen
	g, over := &glass{t: t, keys: keys, rows: map[int]string{}}, make(chan struct{})
	go func() {
		defer close(over)
		g.read()
	}()
	t.Cleanup(func() {
		os.Stdin, os.Stdout = in, out
		screen.Close()
		keys.Close()
		<-over
	})
	return g
}

var (
	rowStart = regexp.MustCompile(`\x1b\[(\d+);1H\x1b\[2K`)
	marks    = regexp.MustCompile(`\x1b(\[[0-9;?<]*[a-zA-Z]|\][^\x07\x1b]*(\x07|\x1b\\))`)
)

// read reads to the end, because the program waits when nobody does.
func (g *glass) read() {
	const end = "\x1b[?2026l" // of what is painted at once
	var got []byte
	buf := make([]byte, 64<<10)
	for {
		n, err := g.keys.Read(buf)
		got = append(got, buf[:n]...)
		for {
			at := bytes.Index(got, []byte(end))
			if at < 0 {
				break
			}
			painted := string(got[:at])
			got = got[at+len(end):]
			g.mu.Lock()
			starts := rowStart.FindAllStringSubmatchIndex(painted, -1)
			for i, s := range starts {
				to := len(painted)
				if i+1 < len(starts) {
					to = starts[i+1][0]
				}
				row, _ := strconv.Atoi(painted[s[2]:s[3]])
				g.rows[row] = marks.ReplaceAllString(painted[s[1]:to], "")
			}
			g.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// find is the place of a text, counted from 1.
func (g *glass) find(text string) (x, y int, is bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for y, row := range g.rows {
		if before, _, is := strings.Cut(row, text); is {
			return utf8.RuneCountInString(before) + 1, y, true
		}
	}
	return 0, 0, false
}

func (g *glass) shown() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var all strings.Builder
	for y := 1; y <= 40; y++ {
		all.WriteString(strings.TrimRight(g.rows[y], " ") + "\n")
	}
	return all.String()
}

func (g *glass) waits(what string, is func() bool) {
	g.t.Helper()
	for end := time.Now().Add(patience); !is(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			g.t.Fatalf("never came: %s\n%s", what, g.shown())
		}
	}
}

func (g *glass) sees(text string) {
	g.t.Helper()
	g.waits(text, func() bool { _, _, is := g.find(text); return is })
}

func (g *glass) loses(text string) {
	g.t.Helper()
	g.waits("the end of "+text, func() bool { _, _, is := g.find(text); return !is })
}

// click presses a button with the mouse, once it stands there.
func (g *glass) click(text string) {
	g.t.Helper()
	g.sees(text)
	time.Sleep(600 * time.Millisecond) // a second click at once would count as a double one
	x, y, _ := g.find(text)
	at := ";" + strconv.Itoa(x+utf8.RuneCountInString(text)/2) + ";" + strconv.Itoa(y)
	_, _ = io.WriteString(g.keys, "\x1b[<0"+at+"M\x1b[<0"+at+"m")
}

// presses clicks as a user does: again, when nothing came of it. The window takes no click in the
// moment after its buttons moved, and on a slow computer they can move after the button was seen.
func (g *glass) presses(text, what string, came func() bool) {
	g.t.Helper()
	for range 10 {
		g.click(text)
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if came() {
				return
			}
		}
	}
	g.t.Fatalf("pressed 10 times, and never came: %s\n%s", what, g.shown())
}

func (g *glass) pressesTo(text, seen string) {
	g.t.Helper()
	g.presses(text, seen, func() bool { _, _, is := g.find(seen); return is })
}

// pressesAway clicks a button that goes when it is pressed.
func (g *glass) pressesAway(text string) {
	g.t.Helper()
	g.presses(text, "the end of "+text, func() bool { _, _, is := g.find(text); return !is })
}

// quits leaves while something is at work, and waits for the end of the program.
func (g *glass) quits(over <-chan error) {
	g.t.Helper()
	const stop = "[ Stop everything and quit ]"
	g.pressesTo("[ Quit ]", stop)
	g.presses(stop, "the end", func() bool { _, _, is := g.find(stop); return !is || len(over) > 0 })
	if err := next(g.t, over); err != nil {
		g.t.Fatal(err)
	}
}

// inTerminal runs the whole program in a repository, with its terminal window and the played
// engine, until the user leaves.
func inTerminal(t *testing.T, folder, state string) (g *glass, r *root, over <-chan error) {
	t.Helper()
	return inTerminalWith(t, folder, state, func(e *engines.Head) engineBranch { return e })
}

// inTerminalWith does so with what is made of the engines.
func inTerminalWith(t *testing.T, folder, state string, made func(*engines.Head) engineBranch) (g *glass, r *root, over <-chan error) {
	t.Helper()
	return inTerminalShown(t, folder, state, made, func(ctx context.Context, r *root, again bool) error { return r.show(ctx, again, io.Discard) })
}

// inTerminalShown is the same with a way of its own to show the window.
func inTerminalShown(t *testing.T, folder, state string, made func(*engines.Head) engineBranch, show func(ctx context.Context, r *root, again bool) error) (g *glass, r *root, over <-chan error) {
	t.Helper()
	git := gitHere(t)
	alone(t)
	t.Setenv("MARSHAL_WEB_OPEN", "0")
	t.Setenv("MARSHAL_PLAYED_ENGINE", filepath.Join(t.TempDir(), "walk.play"))
	repository(t, git, folder)
	t.Chdir(folder)
	g = lookThrough(t)
	opened, left := make(chan *root, 1), make(chan error, 1)
	ctx, stop := context.WithCancel(context.Background())
	go func() {
		defer close(left)
		left <- program{state: state, heads: func() *heads {
			h, e := newHeads(), engines.New()
			e.StartWith(func(program string, _ []string, _ string, _ []string) (engines.Process, error) {
				return nil, errors.New("nothing may start here: " + program)
			})
			h.engines = made(e)
			return h
		}, show: func(ctx context.Context, r *root, again bool) error {
			opened <- r
			return show(ctx, r, again)
		}}.run(ctx)
	}()
	t.Cleanup(func() {
		stop()
		for range left { // the test has the first one
		}
	})
	return g, next(t, opened), left
}

// Closing Marshal while a worker runs asks once. "Stay" keeps the work, the other button stops
// it, and the next start says that Marshal was closed and not that the user stopped it, whichever
// window ordered the work.
func TestClosingWhileAWorkerRuns(t *testing.T) {
	const sentence = "Closing Marshal stops the work that is running."
	for _, from := range []string{"terminal", "page"} {
		t.Run(from, func(t *testing.T) {
			folder, state := t.TempDir(), t.TempDir()
			g, r, over := inTerminal(t, folder, state)
			g.sees("Ready")
			if from == "page" {
				p := visit(t, r)
				p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
				p.do("work", "build", map[string]any{"text": "A long story"})
			} else {
				g.pressesTo("[ Functions ]", "  Build ")
				g.pressesTo("  Build ", "What is to be built?")
				_, _ = io.WriteString(g.keys, "A long story")
				g.sees("A long story")
				g.pressesAway("[ Give it to a worker ]")
			}
			g.waits("the worker at work", func() bool {
				all, _ := r.work.Runs()
				return len(all) == 1 && all[0].State == work.Running && len(r.work.Jobs()) == 1
			})
			if from == "page" {
				g.sees("1 at work")
			}

			g.pressesTo("[ Quit ]", sentence)
			g.sees("1 piece of work is still being done.")
			g.pressesAway("[ Stay ]")
			g.loses(sentence)
			if len(r.work.Jobs()) != 1 {
				t.Fatal("the work did not go on")
			}
			g.quits(over)

			again, p := playedIn(t, filepath.Join(t.TempDir(), "walk.play"), folder, state)
			defer again.close()
			all, err := again.work.Runs()
			if err != nil || len(all) != 1 || all[0].State != work.RunStopped || !all[0].Closed {
				t.Fatalf("not told truly: %+v %v", all, err)
			}
			p.until("what was stopped", rawHas("Marshal was closed before its worker was done."))
			if len(again.work.Jobs()) != 0 {
				t.Fatal("it goes on by itself")
			}
		})
	}
}

// Where there is no terminal to ask in, Marshal prints beforehand what closing it does.
func TestPrintedLinkSaysWhatClosingDoes(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	t.Setenv("MARSHAL_WEB_OPEN", "0")
	none, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer none.Close()
	in := os.Stdin
	os.Stdin = none
	defer func() { os.Stdin = in }()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	over := make(chan error, 1)
	from, to := io.Pipe()
	go func() {
		over <- r.show(ctx, false, to)
		to.Close()
	}()
	printed := make([]byte, 1<<10)
	n, _ := from.Read(printed)
	for _, want := range []string{"Marshal is open at http://127.0.0.1:", "Closing Marshal stops the work that is running."} {
		if !strings.Contains(string(printed[:n]), want) {
			t.Errorf("not %q in %q", want, printed[:n])
		}
	}
	stop()
	if err := next(t, over); err != nil {
		t.Error(err)
	}
}
