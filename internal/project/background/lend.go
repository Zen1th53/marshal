package background

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"time"
)

var (
	// ErrNobody says that no program is behind the door, or that it ends just now.
	ErrNobody = errors.New("the Marshal in the background has ended")
	// ErrOther says that the program behind the door cannot take this terminal.
	ErrOther = errors.New("the Marshal that runs in the background is another version. It ends by itself some minutes after its work is done and its windows are closed; open Marshal again then")
	// ErrSilent says that a program is behind the door and does not answer.
	ErrSilent = errors.New("the Marshal in the background does not answer. It was left running")
	// ErrLost says that the program ended while it had the terminal.
	ErrLost = errors.New("the Marshal in the background ended unexpectedly. What was saved is kept; open Marshal again")
)

const (
	greeted = 10 * time.Second // how long an answer may take
	givenUp = 3 * time.Second  // how long the terminal may stay away after it was asked back
)

// Lend gives the terminal to the program behind the door and returns when it is
// given back, or when ctx ends. The terminal is then as it was before.
func Lend(ctx context.Context, address string, in, out *os.File) error {
	dialer := net.Dialer{Timeout: 2 * time.Second}
	dialed, err := dialer.DialContext(ctx, "unix", address)
	if err != nil {
		return ErrNobody
	}
	conn := dialed.(*net.UnixConn)
	defer conn.Close()
	giveBack := remember(in, out)
	said, _ := json.Marshal(hello{Wire: wire, Env: environment()})
	if err := lend(conn, append(said, '\n'), in, out); err != nil {
		return ErrNobody
	}
	lines := bufio.NewScanner(conn)
	hear := func() (r reply, ok bool) {
		return r, lines.Scan() && json.Unmarshal(lines.Bytes(), &r) == nil
	}
	_ = conn.SetReadDeadline(time.Now().Add(greeted))
	switch r, ok := hear(); {
	case errors.Is(lines.Err(), os.ErrDeadlineExceeded):
		return ErrSilent
	case !ok || r.No == noEnding:
		return ErrNobody
	case !r.Welcome:
		return ErrOther
	}
	_ = conn.SetReadDeadline(time.Time{})
	defer context.AfterFunc(ctx, func() {
		_ = conn.SetReadDeadline(time.Now().Add(givenUp))
		_ = conn.CloseWrite()
	})()
	if r, ok := hear(); ok && r.Over {
		return nil
	}
	// Nobody has cleaned up behind the window.
	giveBack()
	if ctx.Err() != nil {
		return nil
	}
	return ErrLost
}

// cleared ends what a window of Marshal switches on: focus and mouse reports,
// marked pastes, colours, a hidden cursor and the second screen.
const cleared = "\x1b[?1004l\x1b[?1006l\x1b[?1000l\x1b[?2004l\x1b[0m\x1b[?25h\x1b[?1049l"
