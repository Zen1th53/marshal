//go:build linux

package cli

import (
	"io"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A signal that comes after the key, while the Enter behind it is waited for,
// is no answer: the Enter is still taken and not left for the next question.
func TestSetupKeyTakesTheEnterAfterASignal(t *testing.T) {
	waiting := func(fd uintptr) int {
		n, err := unix.IoctlGetInt(int(fd), unix.TIOCINQ)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for attempt := 1; ; attempt++ {
		master, slave := setupPTY(t)
		type answer struct{ yes, keyed bool }
		thread, done := make(chan int, 1), make(chan answer, 1)
		asked, question := io.Pipe()
		go func() {
			runtime.LockOSThread() // the signal goes to the thread that waits
			defer runtime.UnlockOSThread()
			thread <- unix.Gettid()
			yes, keyed := readSetupKey(slave, question, "Set up? ")
			done <- answer{yes, keyed}
		}()
		tid := <-thread
		if _, err := io.ReadFull(asked, make([]byte, len("Set up? "))); err != nil {
			t.Fatal(err)
		}
		go func() { _, _ = io.Copy(io.Discard, asked) }()
		if _, err := master.WriteString("y"); err != nil {
			t.Fatal(err)
		}
		pressed := time.Now()
		for waiting(slave.Fd()) > 0 || time.Since(pressed) < 20*time.Millisecond {
			if time.Since(pressed) > 10*time.Second {
				t.Fatal("the key is not read")
			}
			time.Sleep(time.Millisecond)
		}
		// Go uses this signal for itself, so it only ends the wait.
		for range 10 {
			if err := unix.Tgkill(unix.Getpid(), tid, unix.SIGURG); err != nil {
				t.Fatal(err)
			}
			time.Sleep(2 * time.Millisecond)
		}
		if _, err := master.WriteString("\r"); err != nil {
			t.Fatal(err)
		}
		inTime := time.Since(pressed) < 200*time.Millisecond
		var got answer
		select {
		case got = <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the question does not end")
		}
		if !inTime && attempt < 5 {
			continue // too slow a machine for a wait of 300 ms
		}
		if !inTime {
			t.Skip("the machine is too slow for this test")
		}
		if !got.yes || !got.keyed {
			t.Fatalf("answer %+v", got)
		}
		if n := waiting(slave.Fd()); n != 0 {
			t.Fatalf("%d characters are left for the next question", n)
		}
		return
	}
}
