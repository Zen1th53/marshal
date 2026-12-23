package tui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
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
	// Arrow and Alt tell a word move made with Alt and an arrow key from the
	// other keys that mean the same.
	Arrow, Alt bool
	// PasteCut marks a paste of which only the first part arrived.
	PasteCut bool
	Raw      []byte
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
	in         io.Reader
	out        io.Writer // a terminalWriter: the one way to the terminal
	inFd       int
	outFd      int
	isTerm     bool
	resizeChan chan struct{}
	readErr    error
	readBuf    []byte
	// readAt is when readBuf's bytes were read; readBurst marks that a
	// letter or Enter was already taken from them, readPrev which one.
	readAt    time.Time
	readBurst bool
	readPrev  KeyEvent
	// pasteCut is set once a paste grew over pasteMax; the rest of it is
	// dropped until it ends.
	pasteCut bool
	// pasteRest is set while the rest of a paste that stalled may still come.
	pasteRest bool
	// quiet is how long a lone ESC or a cut sequence waits for the rest.
	quiet time.Duration

	mu         sync.Mutex // guards what follows
	oldState   *term.State
	modes      terminalMode
	mouseUsed  bool   // reports may still be on their way
	told       string // what showProgram wrote last
	signals    chan os.Signal
	signalDone chan struct{}
	loan       terminalLoan
	// ended is done once the terminal was handed back because the program was
	// told to end or the terminal is gone.
	ended  context.Context
	endNow context.CancelFunc
}

// terminalMode is the set of modes Marshal has switched on in the terminal.
type terminalMode uint8

const (
	modeAltScreen terminalMode = 1 << iota
	modePaste
	modeMouse
	modeTitle // the title and the state of the program (program_status.go)
	modeFrame // synchronized frames: one that was cut leaves the terminal holding
)

const (
	altScreenOn, altScreenOff = "\x1b[?1049h", "\x1b[?1049l"
	pasteOn, pasteOff         = "\x1b[?2004h", "\x1b[?2004l"
	mouseOn, mouseOff         = "\x1b[?1000h\x1b[?1003h\x1b[?1006h", "\x1b[?1006l\x1b[?1003l\x1b[?1000l"
	cursorOn, cursorOff       = "\x1b[?25h", "\x1b[?25l"
	pasteStart, pasteEnd      = "\x1b[200~", "\x1b[201~"
)

// undo is what switches the modes off again, the last one on first.
func (m terminalMode) undo() string {
	if m == 0 {
		return ""
	}
	out := ""
	if m&modeFrame != 0 {
		out += synchronizedEnd
	}
	if m&modeTitle != 0 {
		out += titleBack
	}
	if m&modeMouse != 0 {
		out += mouseOff
	}
	if m&modePaste != 0 {
		out += pasteOff
	}
	out += "\x1b[0m" + cursorOn
	if m&modeAltScreen != 0 {
		out += altScreenOff
	}
	return out
}

// switchMode writes on or off for one mode and keeps the set. A mode counts as
// on before its bytes are written, and as off only after.
func (t *Terminal) switchMode(m terminalMode, on bool, seq string) {
	set := func() {
		t.mu.Lock()
		if on {
			t.modes |= m
		} else {
			t.modes &^= m
		}
		t.mouseUsed = t.mouseUsed || t.modes&modeMouse != 0
		t.mu.Unlock()
	}
	if on {
		set()
	}
	fmt.Fprint(t.out, seq)
	if !on {
		set()
	}
}

// NewTerminal creates a terminal wrapper for the given reader and writer.
func NewTerminal(in io.Reader, out io.Writer) *Terminal {
	t := &Terminal{
		in:         in,
		out:        out,
		inFd:       -1,
		outFd:      -1,
		resizeChan: make(chan struct{}, 4),
		quiet:      escapeQuiet(os.Getenv),
	}
	if out != nil {
		t.out = &terminalWriter{out: out, lost: t.handBack}
	}
	t.ended, t.endNow = context.WithCancel(context.Background())

	if f, ok := in.(*os.File); ok {
		t.inFd = int(f.Fd())
		t.isTerm = term.IsTerminal(t.inFd)
	}
	if f, ok := out.(*os.File); ok {
		t.outFd = int(f.Fd())
	}
	return t
}

// escapeQuiet is how long nothing may follow an ESC before it is the Escape
// key. Over a network the bytes of one key can arrive further apart.
func escapeQuiet(getenv func(string) string) time.Duration {
	if getenv("SSH_CONNECTION") != "" || getenv("SSH_TTY") != "" {
		return 100 * time.Millisecond
	}
	return 30 * time.Millisecond
}

// MakeRaw puts the terminal into raw mode if stdin is a terminal. From then on
// a signal that ends the program first gives the terminal back.
func (t *Terminal) MakeRaw() error {
	if !t.isTerm || t.inFd < 0 {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.oldState != nil {
		return nil
	}
	state, err := term.MakeRaw(t.inFd)
	if err != nil {
		return err
	}
	t.oldState = state

	resized := make(chan os.Signal, 1)
	ending := make(chan os.Signal, 1)
	done := make(chan struct{})
	t.signals, t.signalDone = resized, done
	signal.Notify(resized, syscall.SIGWINCH)
	signal.Notify(ending, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGINT)
	go func() {
		defer signal.Stop(ending)
		// A resize can go unannounced inside a multiplexer or while the
		// program was stopped, so the size is also looked at.
		look := time.NewTicker(time.Second)
		defer look.Stop()
		cols, rows := t.GetSize()
		for {
			select {
			case <-done:
				return
			case <-ending:
				// A second signal has its ordinary effect.
				signal.Stop(ending)
				t.handBack()
				continue
			case <-resized:
				cols, rows = t.GetSize()
			case <-look.C:
				c, r := t.GetSize()
				if c == cols && r == rows {
					continue
				}
				cols, rows = c, r
			}
			select {
			case t.resizeChan <- struct{}{}:
			default:
			}
		}
	}()
	return nil
}

// handBack returns the terminal to its owner at once and ends the reading of
// keys, so that the workspace leaves in its ordinary way. Nothing painted
// after it reaches the terminal.
func (t *Terminal) handBack() {
	t.mu.Lock()
	undo, state, mouse := t.modes.undo(), t.oldState, t.mouseUsed
	t.modes, t.oldState = 0, nil
	t.mu.Unlock()
	if w, ok := t.out.(*terminalWriter); ok {
		w.handBack(undo)
	}
	if state != nil {
		if mouse {
			// One reader at a time; a terminal lent to a program is not ours.
			if giveBack, ok := t.loan.lend(); ok {
				defer giveBack()
				t.dropLateReports()
			}
		}
		_ = term.Restore(t.inFd, state)
	}
	if t.endNow != nil {
		t.endNow()
	}
}

// frameOpened notes that frames are synchronized from now on, so that the
// terminal is told to stop holding one when it is given back.
func (t *Terminal) frameOpened() {
	t.mu.Lock()
	t.modes |= modeFrame
	t.mu.Unlock()
}

// Restore switches off what is still on and returns the terminal to its
// previous state. Calling it again changes nothing.
func (t *Terminal) Restore() error {
	t.mu.Lock()
	if t.signals != nil {
		signal.Stop(t.signals)
		close(t.signalDone)
		t.signals, t.signalDone = nil, nil
	}
	undo, state, mouse := t.modes.undo(), t.oldState, t.mouseUsed
	t.modes, t.oldState, t.mouseUsed = 0, nil, false
	t.mu.Unlock()
	if undo != "" {
		fmt.Fprint(t.out, undo)
	}
	if w, ok := t.out.(*terminalWriter); ok {
		// Whoever restores has stopped painting; its last words may be read.
		w.reopen()
	}
	if state == nil || t.inFd < 0 {
		return nil
	}
	if mouse {
		t.dropLateReports()
	}
	return term.Restore(t.inFd, state)
}

// dropLateReports reads away mouse reports the terminal sent before it
// switched them off: the shell would take them for typed text.
func (t *Terminal) dropLateReports() {
	buf := make([]byte, 1024)
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); {
		fds := []unix.PollFd{{Fd: int32(t.inFd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, 50)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 || fds[0].Revents&unix.POLLIN == 0 {
			return
		}
		if n, err := unix.Read(t.inFd, buf); n <= 0 || err != nil {
			return
		}
	}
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
	t.switchMode(modeAltScreen, true, altScreenOn)
}

// LeaveAltScreen returns to the primary screen buffer.
func (t *Terminal) LeaveAltScreen() {
	t.switchMode(modeAltScreen, false, altScreenOff)
}

// EnableBracketedPaste instructs the terminal to frame pasted text in \x1b[200~ ... \x1b[201~.
func (t *Terminal) EnableBracketedPaste() {
	t.switchMode(modePaste, true, pasteOn)
}

// DisableBracketedPaste turns off bracketed paste mode on terminal cleanup.
func (t *Terminal) DisableBracketedPaste() {
	t.switchMode(modePaste, false, pasteOff)
}

// EnableMouse enables SGR mouse reporting. SGR reports full terminal
// coordinates and release events, unlike the legacy X10 protocol, so the
// navigation surface can offer the same focused controls to keyboard and
// mouse users without guessing a target.
func (t *Terminal) EnableMouse() {
	t.switchMode(modeMouse, true, mouseOn)
}

// DisableMouse restores the terminal's ordinary mouse behaviour on cleanup.
func (t *Terminal) DisableMouse() {
	t.switchMode(modeMouse, false, mouseOff)
}

// HideCursor hides the terminal text cursor.
func (t *Terminal) HideCursor() {
	fmt.Fprint(t.out, cursorOff)
}

// ShowCursor restores the terminal text cursor.
func (t *Terminal) ShowCursor() {
	fmt.Fprint(t.out, cursorOn)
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
// After the terminal was handed back it returns io.EOF.
func (t *Terminal) ReadKeyContext(ctx context.Context) (KeyEvent, error) {
	if t.ended != nil {
		// Before the wait, so that the wait ends with either of the two.
		both, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(t.ended, cancel)()
		ctx = both
	}
	stopped := func(err error) (KeyEvent, error) {
		if t.ended != nil && t.ended.Err() != nil {
			err = io.EOF
		}
		return KeyEvent{}, err
	}
	empty := 0
	pasteScan := len(pasteStart)
	for {
		if err := ctx.Err(); err != nil {
			return stopped(err)
		}
		// wait is how long the buffered bytes may stay undecided, 0 for as
		// long as it takes.
		wait := time.Duration(0)
		if len(t.readBuf) > 0 {
			var evt KeyEvent
			consumed := 0
			if bytes.HasPrefix(t.readBuf, []byte(pasteStart)) {
				evt, consumed, pasteScan = t.takePaste(pasteScan)
				wait = t.pasteQuiet()
			} else if rest, n := t.takePasteRest(); n > 0 {
				evt, consumed = rest, n
			} else if t.timed() && t.readErr == nil && unfinishedEscape(t.readBuf) {
				wait = max(t.quiet, time.Millisecond)
			} else {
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
		done := func() {}
		if t.timed() {
			left := time.Duration(-1)
			if wait > 0 {
				left = max(0, wait-time.Since(t.readAt))
			}
			turn, release, err := t.loan.read(ctx)
			if err != nil {
				return stopped(err)
			}
			ready, err := waitForKey(turn, t.inFd, left)
			if err != nil {
				release()
				if turn.Err() != nil && ctx.Err() == nil {
					continue // another program has the terminal now
				}
				return stopped(err)
			}
			done = release
			if !ready {
				release()
				evt, consumed := t.decideQuiet()
				t.readBuf = t.readBuf[consumed:]
				t.stampKey(&evt)
				return evt, nil
			}
		}
		buf := make([]byte, 4096)
		n, err := t.in.Read(buf)
		done()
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

// pasteMax is the most of one paste that is taken.
const pasteMax = 4 << 20

// pasteQuiet is how long nothing may arrive inside a paste before it counts as
// ended, a second or three over a network: a lost end marker would swallow
// every later key.
func (t *Terminal) pasteQuiet() time.Duration { return max(30*t.quiet, time.Second) }

// timed reports whether the reader can stop waiting for input by itself.
func (t *Terminal) timed() bool { return t.inFd >= 0 }

// An Alt shortcut and Esc followed by the start of a word share two bytes.
// Give the rest of the word the same interval as a split arrow sequence.
func altLetter(b byte) bool { return strings.ContainsRune("bBfFdDmMpP", rune(b)) }

// unfinishedEscape reports whether b is a lone ESC or the first part of a
// sequence: what it is depends on what follows.
func unfinishedEscape(b []byte) bool {
	if b[0] != 0x1b {
		return false
	}
	if len(b) == 1 || len(b) == 2 && altLetter(b[1]) {
		return true
	}
	_, n := ParseNextKey(b)
	return n == 0
}

// decideQuiet decides the bytes nothing has followed: a lone ESC is the Escape
// key, and so is one before a single "[" or "O" that was typed; the rest of a
// cut sequence means nothing and is dropped, never typed.
func (t *Terminal) decideQuiet() (KeyEvent, int) {
	b := t.readBuf
	if bytes.HasPrefix(b, []byte(pasteStart)) {
		t.pasteRest = true
		return t.endPaste(len(b), len(b), true)
	}
	if len(b) == 2 && altLetter(b[1]) {
		return ParseNextKey(b)
	}
	if len(b) <= 2 {
		return KeyEvent{Type: KeyEsc, Raw: b[:1]}, 1
	}
	return KeyEvent{Type: KeyUnknown, Raw: b}, len(b)
}

// takePaste looks for the end of the paste readBuf starts with, from scan on;
// nothing inside it is read as a key. It returns where to look next time.
func (t *Terminal) takePaste(scan int) (KeyEvent, int, int) {
	b := t.readBuf
	if scan > len(b) || scan < len(pasteStart) {
		scan = len(pasteStart)
	}
	if i := bytes.Index(b[scan:], []byte(pasteEnd)); i >= 0 {
		evt, n := t.endPaste(scan+i, scan+i+len(pasteEnd), t.pasteCut)
		return evt, n, 0
	}
	// The marker itself may be cut.
	next := max(len(pasteStart), len(b)-len(pasteEnd)+1)
	if limit := len(pasteStart) + pasteMax; len(b) > limit+len(pasteEnd) {
		// Keep the first part, and the end for a marker that begins there.
		t.pasteCut = true
		tail := b[len(b)-len(pasteEnd)+1:]
		t.readBuf = b[:limit+copy(b[limit:], tail)]
		next = limit
	}
	return KeyEvent{}, 0, next
}

// takePasteRest is what still came of a paste that had stalled: text up to its
// end marker, or several characters read at once. One character alone is a key
// again, since the end marker may be lost.
func (t *Terminal) takePasteRest() (KeyEvent, int) {
	if !t.pasteRest {
		return KeyEvent{}, 0
	}
	b := t.readBuf
	if i := bytes.Index(b, []byte(pasteEnd)); i >= 0 {
		t.pasteRest = false
		n := i + len(pasteEnd)
		return KeyEvent{Type: KeyPaste, Paste: string(b[:i]), Raw: b[:n]}, n
	}
	if len(b) > 1 && bytes.HasPrefix([]byte(pasteEnd), b) {
		return KeyEvent{}, 0
	}
	n := len(b)
	if esc := bytes.IndexByte(b, 0x1b); esc >= 0 {
		n = esc
	}
	for i := 1; i < utf8.UTFMax && i < n; i++ {
		if tail := b[n-i : n]; utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				n -= i // the other half of a character is still to come
			}
			break
		}
	}
	if utf8.RuneCount(b[:n]) < 2 {
		t.pasteRest = false
		return KeyEvent{}, 0
	}
	return KeyEvent{Type: KeyPaste, Paste: string(b[:n]), PasteCut: true, Raw: b[:n]}, n
}

// endPaste is the paste whose text ends at end in readBuf.
func (t *Terminal) endPaste(end, consumed int, cut bool) (KeyEvent, int) {
	b := t.readBuf
	t.pasteCut = false
	text := b[len(pasteStart):min(end, len(pasteStart)+pasteMax)]
	if cut {
		// No half of a character, and no half of an end marker.
		for i := 1; i < utf8.UTFMax && len(text) >= i; i++ {
			if tail := text[len(text)-i:]; utf8.RuneStart(tail[0]) {
				if !utf8.FullRune(tail) {
					text = text[:len(text)-i]
				}
				break
			}
		}
		for i := min(len(text), len(pasteEnd)-1); i > 0; i-- {
			if bytes.HasPrefix([]byte(pasteEnd), text[len(text)-i:]) {
				text = text[:len(text)-i]
				break
			}
		}
	}
	return KeyEvent{Type: KeyPaste, Paste: string(text), PasteCut: cut, Raw: b[:consumed]}, consumed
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

		// Alt with an arrow, as some terminals send it: ESC, then the arrow.
		switch {
		case bytes.HasPrefix(b, []byte("\x1b\x1b[D")):
			return KeyEvent{Type: KeyWordLeft, Arrow: true, Alt: true, Raw: b[:4]}, 4
		case bytes.HasPrefix(b, []byte("\x1b\x1b[C")):
			return KeyEvent{Type: KeyWordRight, Arrow: true, Alt: true, Raw: b[:4]}, 4
		}

		// ESC followed by the start of a word is typing. Keep
		// standalone Alt shortcuts when no more letters follow.
		if len(b) > 2 && altLetter(b[1]) {
			if next, _ := utf8.DecodeRune(b[2:]); unicode.IsLetter(next) {
				return KeyEvent{Type: KeyEsc, Raw: b[:1]}, 1
			}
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
						return KeyEvent{Type: KeyWordLeft, Arrow: true, Alt: seq == "1;3D", Raw: raw}, consumed
					case "1;5C", "1;3C", "5C":
						return KeyEvent{Type: KeyWordRight, Arrow: true, Alt: seq == "1;3C", Raw: raw}, consumed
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

// Bell rings the terminal.
func (t *Terminal) Bell() error {
	_, err := io.WriteString(t.out, "\a")
	return err
}

// SendCopy asks the terminal to put text on its clipboard (OSC 52). No
// terminal answers it, so nil means sent, not copied.
func (t *Terminal) SendCopy(text string) error {
	if t == nil || t.out == nil || !t.IsTerminal() {
		return errors.New("no terminal")
	}
	_, err := fmt.Fprintf(t.out, "\x1b]52;c;%s\x07", base64.StdEncoding.EncodeToString([]byte(text)))
	return err
}

// waitForKey waits until fd has something to read, for at most wait when that
// is not negative, and reports whether it has.
//
// Keep the operator's descriptor blocking and under its owner's control.
// Closing the private writer wakes poll even if no more keys arrive.
func waitForKey(ctx context.Context, fd int, wait time.Duration) (bool, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return false, err
	}
	defer r.Close()
	defer w.Close()
	stop := context.AfterFunc(ctx, func() { _ = w.Close() })
	defer stop()
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}, {Fd: int32(r.Fd()), Events: unix.POLLIN}}
	until := time.Now().Add(wait)
	for {
		ms := -1
		if wait >= 0 {
			ms = int((max(0, time.Until(until)) + time.Millisecond - 1) / time.Millisecond)
		}
		n, err := unix.Poll(fds, ms)
		if err == unix.EINTR {
			continue
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return n > 0, err
	}
}
