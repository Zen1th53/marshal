package tui

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/Zen1th53/marshal/internal/permission"
)

// Screen is the workspace's frame buffer.
//
// The workspace composes a full frame of lines, hands it here, and this type
// writes only what changed, addressing each row absolutely. Two properties
// follow, and both were previously violated:
//
//   - A redraw never appends to scrollback. The old loop printed the prompt and
//     let the terminal scroll, so every keystroke left another copy of the
//     status banner behind.
//   - However many times state changes, exactly one statusline and one composer
//     exist on screen, because they are rows in a frame rather than output
//     events.
type Screen struct {
	clock                headerClock
	vitals               string
	term                 *Terminal
	prev                 []string
	cursorRow, cursorCol int
	rows                 int
	cols                 int
	// sync wraps painted frames in synchronizedBegin and synchronizedEnd.
	// syncTmux leaves the markers out of a change of one row or less: tmux
	// redraws its whole pane at the end of every synchronized frame.
	sync, syncTmux bool
}

func NewScreen(t *Terminal) *Screen {
	return &Screen{
		term:     t,
		sync:     t != nil && t.outFd >= 0 && term.IsTerminal(t.outFd) && synchronizedOutput(os.Getenv),
		syncTmux: os.Getenv("TERM_PROGRAM") == "tmux",
	}
}

// DEC private mode 2026: the terminal holds what it shows from the first
// marker to the second and then presents the whole frame at once.
const (
	synchronizedBegin = "\x1b[?2026h"
	synchronizedEnd   = "\x1b[?2026l"
)

var tmuxRelease = regexp.MustCompile(`^([0-9]+)\.([0-9]+)([a-z]?)$`)

// synchronizedOutput reports whether the terminal described by the environment
// is known to present synchronized frames. Any other terminal gets the same
// bytes as without the mode.
//
// A multiplexer stands between Marshal and the terminal, so inside one only the
// multiplexer counts; the terminal's own variables may be inherited. tmux names
// the version of the running server in every pane it makes. It handles the mode
// for its panes since 3.7, but 3.7a does not redraw the pane at the end of a
// frame, so the first release used is 3.7b.
func synchronizedOutput(getenv func(string) string) bool {
	if getenv("STY") != "" || getenv("ZELLIJ") != "" {
		return false
	}
	program, name := getenv("TERM_PROGRAM"), getenv("TERM")
	if getenv("TMUX") != "" || program == "tmux" || strings.HasPrefix(name, "tmux") || strings.HasPrefix(name, "screen") {
		return program == "tmux" && tmuxSynchronizes(getenv("TERM_PROGRAM_VERSION"))
	}
	switch program {
	case "iTerm.app", "WezTerm", "ghostty", "vscode", "alacritty":
		return true
	}
	switch name {
	case "xterm-kitty", "xterm-ghostty", "alacritty", "alacritty-direct":
		return true
	}
	return false
}

func tmuxSynchronizes(version string) bool {
	parts := tmuxRelease.FindStringSubmatch(version)
	if parts == nil {
		return false
	}
	major, _ := strconv.Atoi(parts[1])
	minor, _ := strconv.Atoi(parts[2])
	return major > 3 || major == 3 && (minor > 7 || minor == 7 && parts[3] >= "b")
}

// Reset discards the diff baseline so the next Render repaints every row. Use it
// after a resize or after leaving an overlay that wrote outside the model.
func (s *Screen) Reset() {
	s.prev = nil
}

// Render paints the frame, writing only rows whose content changed, then places
// the hardware cursor at (cursorRow, cursorCol), both 1-indexed. Row 0 leaves it
// hidden, for a frame that draws a caret of its own.
//
// The cursor is hidden for the duration of the paint so a partially drawn frame
// never flickers under it. Where the terminal supports it, the frame is also
// synchronized. Both markers travel in the frame's single write.
func (s *Screen) Render(lines []string, cols, rows int, cursorRow, cursorCol int) {
	if s.term == nil {
		return
	}
	if cols != s.cols || rows != s.rows {
		s.cols, s.rows = cols, rows
		s.prev = nil
	}

	// Clip to the terminal height; the frame owns the whole screen.
	if len(lines) > rows {
		lines = lines[:rows]
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}

	if s.prev != nil && cursorRow == s.cursorRow && cursorCol == s.cursorCol && slices.Equal(s.prev, lines) {
		return
	}
	s.cursorRow, s.cursorCol = cursorRow, cursorCol

	var output strings.Builder
	paint := &Terminal{out: &output}
	paint.HideCursor()

	painted := 0
	if s.prev == nil {
		painted = len(lines)
		paint.ClearScreen()
		for i, line := range lines {
			paint.CursorTo(i+1, 1)
			fmt.Fprint(paint.out, line)
			paint.ClearToEndOfLine()
		}
	} else {
		for i, line := range lines {
			if i < len(s.prev) && s.prev[i] == line {
				continue
			}
			painted++
			paint.CursorTo(i+1, 1)
			fmt.Fprint(paint.out, line)
			paint.ClearToEndOfLine()
		}
	}

	if cursorRow > 0 {
		paint.CursorTo(cursorRow, cursorCol)
		paint.ShowCursor()
	}
	frame := output.String()
	if s.sync && (!s.syncTmux || painted > 1) {
		s.term.frameOpened()
		frame = synchronizedBegin + frame + synchronizedEnd
	}
	if _, err := io.WriteString(s.term.out, frame); err != nil {
		s.prev = nil
		return
	}
	s.prev = append(s.prev[:0], lines...)
}

// Frame is one composed workspace screen: a product header, a live activity
// viewport, one statusline and one composer, plus any overlay.
type Frame struct {
	Header          []string
	Body            []string
	Status          string
	Composer        []string
	Popup           []string
	ScrollOffset    int
	UnreadCount     int
	CursorRowOffset int
	CursorCol       int
}

func (f Frame) bodyViewport(rows int) (height int, popup []string) {
	// Reserve the separator, statusline, and at least one composer row.
	available := max(rows, 4) - len(f.Header) - 2 - max(1, len(f.Composer))
	popup = f.Popup[:min(len(f.Popup), max(0, available-1))]
	return max(0, available-len(popup)), popup
}

// Lines lays the frame out for a terminal of the given size.
//
// The composer and statusline are pinned to the last rows so they hold still
// while the body scrolls, and the body is padded or clipped to fill exactly the
// space between. Returns the frame plus the row the cursor belongs on.
func (f Frame) Lines(cols, rows int) ([]string, int) {
	var out []string
	out = append(out, f.Header...)

	composerLines := f.Composer
	if len(composerLines) == 0 {
		composerLines = []string{""}
	}
	bodyHeight, popup := f.bodyViewport(rows)

	body := f.Body
	if len(body) > bodyHeight {
		total := len(body)
		start := total - bodyHeight - f.ScrollOffset
		if start < 0 {
			start = 0
		}
		// When following activity, keep a permission block's heading with
		// its items if the whole prompt fits. Reuse Render's boundary lines
		// so the network context and all item/help formatting stay intact.
		if f.ScrollOffset == 0 {
			prompt, _ := permission.Render(nil)
			promptLines := strings.Split(strings.TrimSpace(prompt), "\n")
			heading := PadCell("   "+promptLines[0], cols)
			footer := PadCell("   "+promptLines[len(promptLines)-1], cols)
			// Anchor on the latest visible footer so an older heading cannot
			// displace a newer prompt or pair with its footer. Both searches
			// are bounded by the viewport height.
			for j := total - 1; j >= start; j-- {
				if body[j] != footer {
					continue
				}
				for i := j - 1; i >= max(0, j-bodyHeight+1); i-- {
					if body[i] == footer {
						break
					}
					if body[i] == heading {
						if i < start {
							start = i
						}
						break
					}
				}
				break
			}
		}
		end := start + bodyHeight
		if end > total {
			end = total
		}
		body = body[start:end]
	}
	out = append(out, body...)
	for len(out) < len(f.Header)+bodyHeight {
		out = append(out, "")
	}

	out = append(out, popup...)
	sep := strings.Repeat("─", cols)
	if f.ScrollOffset > 0 {
		indicator := fmt.Sprintf("──[ ↑ %d lines scrolled | %d new events ↓ (End to follow) ]─", f.ScrollOffset, f.UnreadCount)
		if len(indicator) < cols {
			sep = indicator + strings.Repeat("─", cols-len(indicator))
		}
	}
	out = append(out, sep)
	out = append(out, f.Status)
	composerStartRow := len(out) + 1
	out = append(out, composerLines...)

	cursorRow := composerStartRow + f.CursorRowOffset
	if cursorRow > len(out) {
		cursorRow = len(out)
	}
	return out, cursorRow
}

// A header can sit beside a native chat or below the vitals row. Replace
// only a complete, still visible header. An overlay, reset or resize always
// takes precedence. Clock glyphs have fixed width and never move hit regions.
type headerClock struct {
	at     time.Time
	every  time.Duration
	line   string
	render func(time.Time) string
}

func newHeaderClock(at time.Time, every time.Duration, render func(time.Time) string) headerClock {
	return headerClock{at.Truncate(every), every, render(at), render}
}

func (s *Screen) tickClock(now time.Time) {
	c := &s.clock
	if c.render == nil || len(s.prev) == 0 || c.at.Equal(now.Truncate(c.every)) {
		return
	}
	c.at = now.Truncate(c.every)
	line := c.render(now)
	if line == c.line || c.line == "" {
		return
	}
	for i, row := range s.prev[:min(4, len(s.prev))] {
		if j := strings.LastIndex(row, c.line); j >= 0 {
			next := slices.Clone(s.prev)
			next[i] = row[:j] + line + row[j+len(c.line):]
			c.line = line
			s.Render(next, s.cols, s.rows, s.cursorRow, s.cursorCol)
			return
		}
	}
}
