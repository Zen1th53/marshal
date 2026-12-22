package tui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// KeyType identifies a parsed terminal input event.
type KeyType int

const (
	KeyRune KeyType = iota
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPgUp
	KeyPgDn
	KeyTab
	KeyShiftTab
	KeyEnter
	KeyEsc
	KeyBackspace
	KeyDelete
	KeyCtrlA
	KeyCtrlB
	KeyCtrlC
	KeyCtrlD
	KeyCtrlE
	KeyCtrlF
	KeyCtrlK
	KeyCtrlN
	KeyCtrlP
	KeyCtrlR
	KeyCtrlU
	KeyCtrlW
	KeyCtrlX
	KeyWordLeft
	KeyWordRight
	KeyWordDeleteAfter
	KeyAltM
	KeyAltP
	KeyCtrlJ
	KeyCtrlY
	KeyPaste
	// Function keys F1-F12
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
	// KeyMouse carries an SGR mouse report. Mouse input is navigation-only in
	// the frozen IA; it never bypasses the same confirmation path as a key.
	KeyMouse
	// KeyMarshalPick is the private sequence a click on [m] in the docked
	// chat's title row sends the Board (marshalPickSeq): open the picker.
	KeyMarshalPick
	// KeyMarshalSlash is the private sequence the chat pane's Enter sends the
	// Board while its input holds a /marshal line (marshalSlashSeq).
	KeyMarshalSlash
	KeyUnknown
)

// KeyEvent represents a single keyboard interaction.
type KeyEvent struct {
	Type         KeyType
	Rune         rune
	Paste        string
	MouseButton  int // 0 left, 1 middle, 2 right, 64/65 wheel up/down
	MouseColumn  int // one-indexed terminal cell
	MouseRow     int // one-indexed terminal row
	MouseRelease bool
	Raw          []byte
	// At is when the bytes of a key read from the terminal arrived; zero
	// for a key Marshal made itself (a click's key, a test). Keys that
	// arrive together share it.
	At time.Time
	// Burst marks a letter or Enter that arrived in one read with another
	// letter or Enter: pasted or typed text, never a single deliberate
	// press (board_typing.go).
	Burst bool
	// settled marks a Board key handed back to the Board once it waited
	// out keySettle with no key after it (holdBoardKey): it acts at once.
	settled bool
}

// Terminal handles raw mode, window sizing, resize signals, and ANSI escape sequences.
type Terminal struct {
	writerMu   sync.Mutex
	in         io.Reader
	out        io.Writer
	inFd       int
	outFd      int
	isTerm     bool
	oldState   *term.State
	resizeChan chan struct{}
	readErr    error
	readBuf    []byte
	// readAt is when readBuf's bytes were read; readBurst marks that a
	// letter or Enter was already taken from them, readPrev which one.
	readAt     time.Time
	readBurst  bool
	readPrev   KeyEvent
	signals    chan os.Signal
	signalDone chan struct{}
}

// NewTerminal creates a terminal wrapper for the given reader and writer.
func NewTerminal(in io.Reader, out io.Writer) *Terminal {
	t := &Terminal{
		in:         in,
		out:        out,
		inFd:       -1,
		outFd:      -1,
		resizeChan: make(chan struct{}, 4),
	}

	if f, ok := in.(*os.File); ok {
		t.inFd = int(f.Fd())
		t.isTerm = term.IsTerminal(t.inFd)
	}
	if f, ok := out.(*os.File); ok {
		t.outFd = int(f.Fd())
	}
	return t
}

// MakeRaw puts the terminal into raw mode if stdin is a terminal.
func (t *Terminal) MakeRaw() error {
	if !t.isTerm || t.inFd < 0 {
		return nil
	}
	if t.oldState != nil {
		return nil
	}
	state, err := term.MakeRaw(t.inFd)
	if err != nil {
		return err
	}
	t.oldState = state

	// Listen for window resize signals (SIGWINCH)
	sigChan := make(chan os.Signal, 1)
	done := make(chan struct{})
	t.signals, t.signalDone = sigChan, done
	signal.Notify(sigChan, syscall.SIGWINCH)
	go func() {
		for {
			select {
			case <-done:
				return
			case <-sigChan:
				select {
				case t.resizeChan <- struct{}{}:
				default:
				}
			}
		}
	}()
	return nil
}

// Restore restores the terminal to its previous state.
func (t *Terminal) Restore() error {
	if t.signals != nil {
		signal.Stop(t.signals)
		close(t.signalDone)
		t.signals, t.signalDone = nil, nil
	}
	if t.oldState != nil && t.inFd >= 0 {
		err := term.Restore(t.inFd, t.oldState)
		t.oldState = nil
		return err
	}
	return nil
}

// ResizeEvents returns a channel triggered when the terminal window changes dimensions.
func (t *Terminal) ResizeEvents() <-chan struct{} {
	return t.resizeChan
}

// IsTerminal reports whether stdin is connected to an interactive terminal.
func (t *Terminal) IsTerminal() bool {
	return t.isTerm
}

// ClearScreen clears the terminal screen and homes the cursor.
func (t *Terminal) ClearScreen() {
	fmt.Fprint(t.out, "\x1b[2J\x1b[H")
}

// ClearLine clears the current line and returns the cursor to the left margin.
func (t *Terminal) ClearLine() {
	fmt.Fprint(t.out, "\x1b[2K\r")
}

// CursorMoveToCol positions the cursor at the specified 1-indexed column.
func (t *Terminal) CursorMoveToCol(col int) {
	fmt.Fprintf(t.out, "\x1b[%dG", col)
}

// CursorTo positions the cursor at a 1-indexed row and column. Absolute
// placement is what lets the workspace repaint a frame in place instead of
// appending each redraw to scrollback.
func (t *Terminal) CursorTo(row, col int) {
	if row < 1 {
		row = 1
	}
	if col < 1 {
		col = 1
	}
	fmt.Fprintf(t.out, "\x1b[%d;%dH", row, col)
}

// ClearToEndOfLine erases from the cursor to the end of the row, leaving
// everything to its left untouched.
func (t *Terminal) ClearToEndOfLine() {
	fmt.Fprint(t.out, "\x1b[K")
}

// EnterAltScreen switches to the alternate screen buffer. The user's scrollback
// is untouched while the workspace runs, and LeaveAltScreen restores it exactly
// as it was, so a session leaves no UI fragments behind in the shell.
func (t *Terminal) EnterAltScreen() {
	fmt.Fprint(t.out, "\x1b[?1049h")
}

// LeaveAltScreen returns to the primary screen buffer.
func (t *Terminal) LeaveAltScreen() {
	fmt.Fprint(t.out, "\x1b[?1049l")
}

// EnableBracketedPaste instructs the terminal to frame pasted text in \x1b[200~ ... \x1b[201~.
func (t *Terminal) EnableBracketedPaste() {
	fmt.Fprint(t.out, "\x1b[?2004h")
}

// DisableBracketedPaste turns off bracketed paste mode on terminal cleanup.
func (t *Terminal) DisableBracketedPaste() {
	fmt.Fprint(t.out, "\x1b[?2004l")
}

// EnableMouse enables SGR mouse reporting. SGR reports full terminal
// coordinates and release events, unlike the legacy X10 protocol, so the
// navigation surface can offer the same focused controls to keyboard and
// mouse users without guessing a target.
func (t *Terminal) EnableMouse() {
	fmt.Fprint(t.out, "\x1b[?1000h\x1b[?1006h")
}

// DisableMouse restores the terminal's ordinary mouse behaviour on cleanup.
func (t *Terminal) DisableMouse() {
	fmt.Fprint(t.out, "\x1b[?1006l\x1b[?1000l")
}

// HideCursor hides the terminal text cursor.
func (t *Terminal) HideCursor() {
	fmt.Fprint(t.out, "\x1b[?25l")
}

// ShowCursor restores the terminal text cursor.
func (t *Terminal) ShowCursor() {
	fmt.Fprint(t.out, "\x1b[?25h")
}

// GetSize returns current terminal (width, height). Defaults to (100, 30) if non-interactive.
func (t *Terminal) GetSize() (int, int) {
	if t.outFd >= 0 {
		w, h, err := term.GetSize(t.outFd)
		if err == nil && w > 0 && h > 0 {
			return w, h
		}
	}
	if t.inFd >= 0 {
		w, h, err := term.GetSize(t.inFd)
		if err == nil && w > 0 && h > 0 {
			return w, h
		}
	}
	return 100, 30
}

// Size returns current terminal (width, height).
func (t *Terminal) Size() (int, int) {
	return t.GetSize()
}

// ReadKey reads and parses the next KeyEvent from input, buffering any unconsumed bytes.
func (t *Terminal) ReadKey() (KeyEvent, error) { return t.ReadKeyContext(context.Background()) }

// ReadKeyContext waits for file input or a cancellation pipe so cancellation can
// release the reader without closing the operator's shared stdin descriptor.
func (t *Terminal) ReadKeyContext(ctx context.Context) (KeyEvent, error) {
	empty := 0
	pasteScan := len("\x1b[200~")
	for {
		if err := ctx.Err(); err != nil {
			return KeyEvent{}, err
		}
		if len(t.readBuf) > 0 {
			// Search only newly received paste bytes, including the terminator boundary.
			incompletePaste := false
			if bytes.HasPrefix(t.readBuf, []byte("\x1b[200~")) {
				if pasteScan > len(t.readBuf) {
					pasteScan = len("\x1b[200~")
				}
				incompletePaste = bytes.Index(t.readBuf[pasteScan:], []byte("\x1b[201~")) < 0
				if incompletePaste {
					pasteScan = len(t.readBuf) - len("\x1b[201~") + 1
					if pasteScan < len("\x1b[200~") {
						pasteScan = len("\x1b[200~")
					}
				}
			}
			var evt KeyEvent
			consumed := 0
			if !incompletePaste {
				evt, consumed = ParseNextKey(t.readBuf)
			}
			if consumed > 0 {
				t.readBuf = t.readBuf[consumed:]
				t.stampKey(&evt)
				return evt, nil
			}
		}

		if t.readErr != nil {
			return KeyEvent{}, t.readErr
		}
		buf := make([]byte, 4096)
		if t.inFd >= 0 && ctx.Done() != nil {
			if err := waitForKey(ctx, t.inFd); err != nil {
				return KeyEvent{}, err
			}
		}
		n, err := t.in.Read(buf)
		t.readErr = err
		if n == 0 && err == nil {
			empty++
			if empty >= 100 {
				return KeyEvent{}, io.ErrNoProgress
			}
		} else {
			empty = 0
		}
		if n > 0 {
			if len(t.readBuf) == 0 {
				t.readBurst = false
			}
			t.readAt = time.Now()
		}
		t.readBuf = append(t.readBuf, buf[:n]...)
	}
}

// stampKey marks evt, just taken from readBuf, with when it arrived and
// whether it came in one read with a different letter or Enter (typed or
// pasted text, not a single key press). The same key read twice is a held
// key repeating (j, k), not text.
func (t *Terminal) stampKey(evt *KeyEvent) {
	evt.At = t.readAt
	if evt.Type != KeyRune && evt.Type != KeyEnter {
		return
	}
	other := func(k KeyEvent) bool {
		return (k.Type == KeyRune || k.Type == KeyEnter) && (k.Type != evt.Type || k.Rune != evt.Rune)
	}
	if t.readBurst && other(t.readPrev) {
		evt.Burst = true
	}
	if next, n := ParseNextKey(t.readBuf); n > 0 && other(next) {
		evt.Burst = true
	}
	t.readBurst, t.readPrev = true, KeyEvent{Type: evt.Type, Rune: evt.Rune}
}

// ParseNextKey parses the first KeyEvent from byte buffer and returns the number of bytes consumed.
func ParseNextKey(b []byte) (KeyEvent, int) {
	if len(b) == 0 {
		return KeyEvent{Type: KeyUnknown}, 0
	}

	// 1. Bracketed paste: \x1b[200~ ... \x1b[201~
	if bytes.HasPrefix(b, []byte("\x1b[200~")) {
		endIdx := bytes.Index(b, []byte("\x1b[201~"))
		if endIdx != -1 {
			content := b[len("\x1b[200~"):endIdx]
			consumed := endIdx + len("\x1b[201~")
			return KeyEvent{
				Type:  KeyPaste,
				Paste: string(content),
				Raw:   b[:consumed],
			}, consumed
		}
		return KeyEvent{Type: KeyUnknown}, 0
	}

	// 2. Escape sequences
	if b[0] == 0x1b {
		if len(b) == 1 {
			return KeyEvent{Type: KeyEsc, Raw: b[:1]}, 1
		}

		// Alt+b, Alt+f, Alt+d
		if b[1] == 'b' || b[1] == 'B' {
			return KeyEvent{Type: KeyWordLeft, Raw: b[:2]}, 2
		}
		if b[1] == 'f' || b[1] == 'F' {
			return KeyEvent{Type: KeyWordRight, Raw: b[:2]}, 2
		}
		if b[1] == 'd' || b[1] == 'D' {
			return KeyEvent{Type: KeyWordDeleteAfter, Raw: b[:2]}, 2
		}
		if b[1] == 'm' || b[1] == 'M' {
			return KeyEvent{Type: KeyAltM, Raw: b[:2]}, 2
		}
		if b[1] == 'p' || b[1] == 'P' {
			return KeyEvent{Type: KeyAltP, Raw: b[:2]}, 2
		}

		// SGR mouse: ESC [ < button ; column ; row M/m. Parse it before the
		// generic CSI path because its final M/m is also an alphabetic CSI
		// terminator.
		if bytes.HasPrefix(b, []byte("\x1b[<")) {
			end := -1
			for i := 3; i < len(b); i++ {
				if b[i] == 'M' || b[i] == 'm' {
					end = i
					break
				}
			}
			if end == -1 {
				return KeyEvent{Type: KeyUnknown}, 0
			}
			raw := b[:end+1]
			parts := strings.Split(string(b[3:end]), ";")
			if len(parts) != 3 {
				return KeyEvent{Type: KeyUnknown, Raw: raw}, len(raw)
			}
			button, buttonErr := strconv.Atoi(parts[0])
			column, columnErr := strconv.Atoi(parts[1])
			row, rowErr := strconv.Atoi(parts[2])
			if buttonErr != nil || columnErr != nil || rowErr != nil || column < 1 || row < 1 {
				return KeyEvent{Type: KeyUnknown, Raw: raw}, len(raw)
			}
			return KeyEvent{Type: KeyMouse, MouseButton: button, MouseColumn: column,
				MouseRow: row, MouseRelease: b[end] == 'm', Raw: raw}, len(raw)
		}

		// CSI sequences: \x1b[... or \x1bO...
		if b[1] == '[' || b[1] == 'O' {
			// A real sequence has the shape of one. Esc followed at once by
			// typed text ("Esc", then "Order…" or "[x") is the Esc key and
			// the text, not a sequence that swallows the text.
			if b[1] == 'O' && len(b) > 2 && !bytes.ContainsRune([]byte("PQRSABCDHF"), rune(b[2])) && (b[2] < '0' || b[2] > '?') {
				return KeyEvent{Type: KeyEsc, Raw: b[:1]}, 1
			}
			for i := 2; i < len(b); i++ {
				c := b[i]
				if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '~' || c >= 0x20 && c <= 0x3f || c == '[') {
					return KeyEvent{Type: KeyEsc, Raw: b[:1]}, 1
				}
				if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '~' {
					seq := string(b[2 : i+1])
					consumed := i + 1
					raw := b[:consumed]

					switch seq {
					case "A":
						return KeyEvent{Type: KeyUp, Raw: raw}, consumed
					case "B":
						return KeyEvent{Type: KeyDown, Raw: raw}, consumed
					case "C":
						return KeyEvent{Type: KeyRight, Raw: raw}, consumed
					case "D":
						return KeyEvent{Type: KeyLeft, Raw: raw}, consumed
					case "1;5D", "1;3D", "5D":
						return KeyEvent{Type: KeyWordLeft, Raw: raw}, consumed
					case "1;5C", "1;3C", "5C":
						return KeyEvent{Type: KeyWordRight, Raw: raw}, consumed
					case "H", "1~":
						return KeyEvent{Type: KeyHome, Raw: raw}, consumed
					case "F", "4~":
						return KeyEvent{Type: KeyEnd, Raw: raw}, consumed
					case "5~":
						return KeyEvent{Type: KeyPgUp, Raw: raw}, consumed
					case "6~":
						return KeyEvent{Type: KeyPgDn, Raw: raw}, consumed
					case "3~":
						return KeyEvent{Type: KeyDelete, Raw: raw}, consumed
					case "3;5~", "3;3~":
						return KeyEvent{Type: KeyWordDeleteAfter, Raw: raw}, consumed
					case "Z":
						return KeyEvent{Type: KeyShiftTab, Raw: raw}, consumed
					case "P", "OP", "11~", "[A":
						return KeyEvent{Type: KeyF1, Raw: raw}, consumed
					case "Q", "OQ", "12~", "[B":
						return KeyEvent{Type: KeyF2, Raw: raw}, consumed
					case "R", "OR", "13~", "[C":
						return KeyEvent{Type: KeyF3, Raw: raw}, consumed
					case "S", "OS", "14~", "[D":
						return KeyEvent{Type: KeyF4, Raw: raw}, consumed
					case "15~", "[E":
						return KeyEvent{Type: KeyF5, Raw: raw}, consumed
					case "17~":
						return KeyEvent{Type: KeyF6, Raw: raw}, consumed
					case "18~":
						return KeyEvent{Type: KeyF7, Raw: raw}, consumed
					case "19~":
						return KeyEvent{Type: KeyF8, Raw: raw}, consumed
					case "20~":
						return KeyEvent{Type: KeyF9, Raw: raw}, consumed
					case "21~":
						return KeyEvent{Type: KeyF10, Raw: raw}, consumed
					case "23~":
						return KeyEvent{Type: KeyF11, Raw: raw}, consumed
					case "24~":
						return KeyEvent{Type: KeyF12, Raw: raw}, consumed
					case "9001~":
						return KeyEvent{Type: KeyMarshalPick, Raw: raw}, consumed
					case "9002~":
						return KeyEvent{Type: KeyMarshalSlash, Raw: raw}, consumed
					default:
						return KeyEvent{Type: KeyUnknown, Raw: raw}, consumed
					}
				}
			}
			return KeyEvent{Type: KeyUnknown}, 0
		}
		return KeyEvent{Type: KeyEsc, Raw: b[:1]}, 1
	}

	// 3. Control keys (1 byte)
	switch b[0] {
	case 0x01:
		return KeyEvent{Type: KeyCtrlA, Raw: b[:1]}, 1
	case 0x02:
		return KeyEvent{Type: KeyCtrlB, Raw: b[:1]}, 1
	case 0x03:
		return KeyEvent{Type: KeyCtrlC, Raw: b[:1]}, 1
	case 0x04:
		return KeyEvent{Type: KeyCtrlD, Raw: b[:1]}, 1
	case 0x05:
		return KeyEvent{Type: KeyCtrlE, Raw: b[:1]}, 1
	case 0x06:
		return KeyEvent{Type: KeyCtrlF, Raw: b[:1]}, 1
	case 0x09:
		return KeyEvent{Type: KeyTab, Raw: b[:1]}, 1
	case 0x0A:
		return KeyEvent{Type: KeyCtrlJ, Raw: b[:1]}, 1
	case 0x0B:
		return KeyEvent{Type: KeyCtrlK, Raw: b[:1]}, 1
	case 0x0D:
		return KeyEvent{Type: KeyEnter, Raw: b[:1]}, 1
	case 0x0E:
		return KeyEvent{Type: KeyCtrlN, Raw: b[:1]}, 1
	case 0x10:
		return KeyEvent{Type: KeyCtrlP, Raw: b[:1]}, 1
	case 0x12:
		return KeyEvent{Type: KeyCtrlR, Raw: b[:1]}, 1
	case 0x15:
		return KeyEvent{Type: KeyCtrlU, Raw: b[:1]}, 1
	case 0x17:
		return KeyEvent{Type: KeyCtrlW, Raw: b[:1]}, 1
	case 0x18:
		return KeyEvent{Type: KeyCtrlX, Raw: b[:1]}, 1
	case 0x19:
		return KeyEvent{Type: KeyCtrlY, Raw: b[:1]}, 1
	case 0x7F, 0x08:
		return KeyEvent{Type: KeyBackspace, Raw: b[:1]}, 1
	}

	// 4. Unicode Runes
	if !utf8.FullRune(b) {
		return KeyEvent{Type: KeyUnknown}, 0
	}
	r, size := utf8.DecodeRune(b)
	if r != utf8.RuneError {
		return KeyEvent{Type: KeyRune, Rune: r, Raw: b[:size]}, size
	}

	return KeyEvent{Type: KeyUnknown, Raw: b[:1]}, 1
}

// ParseKey parses a byte sequence (for single-key tests).
func ParseKey(b []byte) KeyEvent {
	k, _ := ParseNextKey(b)
	return k
}

// IsNoColor reports whether the NO_COLOR environment variable is set and nonempty.
// See https://no-color.org.
func IsNoColor() bool {
	return os.Getenv("NO_COLOR") != ""
}

// IsUTF8 reports whether the active locale specifies UTF-8 encoding.
//
// The effective locale is the first nonempty of LC_ALL, LC_CTYPE and LANG, in
// that order (POSIX precedence), so LC_ALL=C wins over a UTF-8 LANG. A locale
// naming UTF-8 is UTF-8; C, POSIX and any locale naming another charset are
// not. With no locale set at all the terminal is assumed to be UTF-8.
func IsUTF8() bool {
	for _, env := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		val := os.Getenv(env)
		if val == "" {
			continue
		}
		upper := strings.ToUpper(val)
		if strings.Contains(upper, "UTF-8") || strings.Contains(upper, "UTF8") {
			return true
		}
		if upper == "C" || upper == "POSIX" {
			return false
		}
		// An explicit charset that is not UTF-8 (en_US.ISO-8859-1).
		if strings.Contains(upper, ".") {
			return false
		}
		return true
	}
	return true
}

// ResolveTheme turns the requested theme mode into the effective mode and
// Unicode setting for this terminal. An explicit --no-color always wins and
// keeps the plain ASCII glyph set it has always had. Otherwise NO_COLOR in
// the environment turns the default theme colourless (an explicitly chosen
// --theme is user configuration and is kept), and the glyph set follows the
// locale: a non-UTF-8 locale gets ASCII box drawing and glyphs.
func ResolveTheme(mode ThemeMode) (ThemeMode, bool) {
	if mode == ThemeNoColor {
		return ThemeNoColor, false
	}
	if (mode == "" || mode == ThemeDefault) && IsNoColor() {
		mode = ThemeNoColor
	}
	if mode == "" {
		mode = ThemeDefault
	}
	return mode, IsUTF8()
}

// Bell rings the terminal under the writer lock.
func (t *Terminal) Bell() error {
	t.writerMu.Lock()
	defer t.writerMu.Unlock()
	_, err := io.WriteString(t.out, "\a")
	return err
}

// Keep the operator's descriptor blocking and under its owner's control.
// Closing the private writer wakes poll even if no more keys arrive.
func waitForKey(ctx context.Context, fd int) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	defer w.Close()
	stop := context.AfterFunc(ctx, func() { _ = w.Close() })
	defer stop()
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}, {Fd: int32(r.Fd()), Events: unix.POLLIN}}
	for {
		_, err = unix.Poll(fds, -1)
		if err == unix.EINTR {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
}
