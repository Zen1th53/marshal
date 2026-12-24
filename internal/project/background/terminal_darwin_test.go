package background

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A real terminal device: its size is known on the other side, and its settings
// come back when the program that changed them is gone.
func TestLostTerminal(t *testing.T) {
	keyboard, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer keyboard.Close()
	fd := keyboard.Fd()
	var name [128]byte
	for _, ask := range []struct{ what, with uintptr }{{unix.TIOCPTYGRANT, 0}, {unix.TIOCPTYUNLK, 0}, {unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name))}} {
		if _, _, no := unix.Syscall(unix.SYS_IOCTL, fd, ask.what, ask.with); no != 0 {
			t.Skip(no)
		}
	}
	tty, err := os.OpenFile(string(name[:bytes.IndexByte(name[:], 0)]), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	if err := unix.IoctlSetWinsize(int(tty.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 33, Col: 99}); err != nil {
		t.Fatal(err)
	}
	if null, err := os.Open(os.DevNull); err != nil || !IsTerminal(tty) || IsTerminal(null) {
		t.Error("what is a terminal is not told rightly")
	}
	before, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	over := make(chan error, 1)
	go func() { over <- Lend(t.Context(), d.Address, tty, tty) }()
	g := <-d.Guests()
	if size, err := unix.IoctlGetWinsize(int(g.Out.Fd()), unix.TIOCGWINSZ); err != nil || size.Col != 99 || size.Row != 33 {
		t.Errorf("%+v, %v", size, err)
	}
	raw := *before
	raw.Lflag &^= unix.ECHO | unix.ICANON | unix.ISIG
	if err := unix.IoctlSetTermios(int(g.In.Fd()), unix.TIOCSETA, &raw); err != nil {
		t.Fatal(err)
	}
	g.conn.Close()
	if err := <-over; !errors.Is(err, ErrLost) {
		t.Error(err)
	}
	after, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TIOCGETA)
	if err != nil || *after != *before {
		t.Errorf("before %+v\nafter  %+v, %v", before, after, err)
	}
	g.Leave()
	part := make([]byte, 200)
	n, _ := keyboard.Read(part)
	if !bytes.Contains(part[:n], []byte("\x1b[?1049l")) {
		t.Errorf("the second screen is still there: %q", part[:n])
	}
}
