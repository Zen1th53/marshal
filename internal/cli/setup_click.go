package cli

import (
	"fmt"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	setupYes   = "[ Yes ]"
	setupNo    = "[ No ]"
	setupWords = "  " + setupYes + "  " + setupNo + " "

	setupMouseOn  = "\x1b[?1000h\x1b[?1006h"
	setupMouseOff = "\x1b[?1006l\x1b[?1000l"
	setupWhere    = "\x1b[6n"
)

type setupReportKind int

const (
	setupKeyOnly setupReportKind = iota // the Esc key, or another key that starts with it
	setupClick                          // the left button was let go
	setupCursor                         // where the cursor is
	setupOther                          // another report of the mouse
)

// setupReport is what the terminal sent behind an Esc byte.
type setupReport struct {
	kind     setupReportKind
	row, col int
}

// readSetupReport reads the rest of a report whose Esc byte was read. A report
// arrives in one piece, so a pause after Esc is the Esc key.
func readSetupReport(fds []unix.PollFd) setupReport {
	var text []byte
	for len(text) < 32 {
		n, err := unix.Poll(fds, 50)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 || fds[0].Revents&unix.POLLIN == 0 {
			return setupReport{}
		}
		var b [1]byte
		n, err = unix.Read(int(fds[0].Fd), b[:])
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 {
			return setupReport{}
		}
		text = append(text, b[0])
		if len(text) == 1 && b[0] != '[' {
			return setupReport{}
		}
		if len(text) > 1 && b[0] >= 0x40 && b[0] <= 0x7e {
			break
		}
	}
	return parseSetupReport(string(text))
}

func parseSetupReport(text string) setupReport {
	var button, row, col int
	if strings.HasPrefix(text, "[<") {
		n, _ := fmt.Sscanf(text, "[<%d;%d;%d", &button, &col, &row)
		if n == 3 && button == 0 && strings.HasSuffix(text, "m") {
			return setupReport{kind: setupClick, row: row, col: col}
		}
		return setupReport{kind: setupOther}
	}
	if n, _ := fmt.Sscanf(text, "[%d;%d", &row, &col); n == 2 && strings.HasSuffix(text, "R") {
		return setupReport{kind: setupCursor, row: row, col: col}
	}
	return setupReport{}
}

// setupWordAt is the answer at column col, when the cursor waits at column end
// right behind setupWords: y, n, or 0 beside the words. A narrow window that
// broke the words over two lines has no clickable one on the first of them.
func setupWordAt(col, end int) byte {
	no := end - len(setupNo) - 1
	yes := no - 2 - len(setupYes)
	switch {
	case no >= 1 && col >= no && col < no+len(setupNo):
		return 'n'
	case yes >= 1 && col >= yes && col < yes+len(setupYes):
		return 'y'
	}
	return 0
}
