package background

import (
	"net"
	"os"
	"sync"
)

// Guest is a terminal that somebody lends to this program. In and Out are that
// terminal itself: a window draws on them as on its own. Its size is asked from
// Out; that it changed is not told.
type Guest struct {
	In, Out *os.File

	env  map[string]string
	conn *net.UnixConn
	gone chan struct{}
	left func()
	once sync.Once
}

// Env is a variable of the guest's own environment, as os.Getenv. Only those that
// tell what the terminal can do are known.
func (g *Guest) Env(name string) string { return g.env[name] }

// Gone is closed when the one who lent the terminal wants it back or has ended.
// The window has to close then.
func (g *Guest) Gone() <-chan struct{} { return g.gone }

// Leave gives the terminal back. Nothing may use In and Out any more.
func (g *Guest) Leave() {
	g.once.Do(func() {
		g.In.Close()
		g.Out.Close()
		answer(g.conn, reply{Over: true})
		g.conn.Close()
		g.left()
	})
}

// listen waits for the end of the guest, who says nothing more.
func (g *Guest) listen() {
	defer close(g.gone)
	part := make([]byte, 64)
	for {
		if _, err := g.conn.Read(part); err != nil {
			return
		}
	}
}

// ofTerminals are the variables that tell what a terminal can do and which
// language it shows.
var ofTerminals = []string{
	"TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "COLORFGBG", "NO_COLOR", "MARSHAL_REDUCED_MOTION",
	"LANG", "LC_ALL", "LC_CTYPE", "TMUX", "STY", "ZELLIJ", "SSH_CONNECTION", "SSH_TTY", "WT_SESSION", "VTE_VERSION", "KITTY_WINDOW_ID",
}

func environment() map[string]string {
	env := map[string]string{}
	for _, name := range ofTerminals {
		if value := os.Getenv(name); value != "" {
			env[name] = value
		}
	}
	return env
}
