//go:build linux || darwin

package tmuxshim

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	socketClientArg = "__owner_socket_client"

	// SocketRefusedCode is what the client exits with when it was kept away
	// from the socket. Every other way to fail has another code, so a client
	// that never started, or a socket nobody listens on, is not mistaken for
	// a refusal.
	SocketRefusedCode = 96
	socketFailedCode  = 95

	socketRefused = "owner socket refused: "
	socketTimeout = 20 * time.Second
)

// Socket stands in for a program of the owner that runs whatever it is told
// through a Unix socket, as a tmux server does. Tests use it to prove that a
// confined worker cannot give it an order.
type Socket struct {
	Path string

	t        testing.TB
	listener net.Listener
	mu       sync.Mutex
	accepted int // connections from anyone
	own      int // connections made by Run
}

// SocketDir returns a new directory for sockets. Its path is short, because
// the system limits the length of a socket's path, and free of links.
func SocketDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "mts-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

// ListenSocket starts the stand-in at path and stops it when the test ends.
// It runs in the test's own process, outside any confinement.
func ListenSocket(t testing.TB, path string) *Socket {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	s := &Socket{Path: path, t: t, listener: listener}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.serve()
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return s
}

// serve takes one connection after the other. An answer to a later caller
// therefore means that every earlier one was counted and finished.
func (s *Socket) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.accepted++
		s.mu.Unlock()
		_ = conn.SetDeadline(time.Now().Add(socketTimeout / 2))
		if order, err := bufio.NewReader(conn).ReadString(0); err == nil {
			cmd := exec.Command("/bin/sh", "-c", order[:len(order)-1])
			output, err := cmd.CombinedOutput()
			status := 0
			if err != nil {
				status = 1
				output = append(output, err.Error()...)
			}
			_, _ = fmt.Fprintf(conn, "%d\n%s", status, output)
		}
		_ = conn.Close()
	}
}

// Run gives the stand-in an order from the test itself. It shows that the
// socket is alive and really runs orders.
func (s *Socket) Run(order string) error {
	s.mu.Lock()
	s.own++
	s.mu.Unlock()
	output, err := sendOrder(s.Path, order)
	if err != nil {
		return fmt.Errorf("owner's order: %w: %s", err, output)
	}
	return nil
}

// CheckRefused says whether a worker was kept away from the socket. Output is
// what the worker's SocketClient printed: it must report the refusal itself.
// The socket must still answer the owner, and must have heard nobody else.
func (s *Socket) CheckRefused(output []byte) error {
	var problems []error
	if err := s.CheckUntouched(); err != nil {
		problems = append(problems, err)
	}
	if !bytes.Contains(output, []byte(socketRefused)) {
		problems = append(problems, fmt.Errorf("the worker's client did not report a refusal: %q", output))
	}
	return errors.Join(problems...)
}

// CheckUntouched is CheckRefused for a worker that did not reach the point of
// starting its client.
func (s *Socket) CheckUntouched() error {
	if err := s.Run(":"); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if others := s.accepted - s.own; others != 0 {
		return fmt.Errorf("the worker reached the owner's socket %d times", others)
	}
	return nil
}

// SocketClient is the command that gives the socket at path an order. It
// prints the order's output and exits with 0, or says why it could not. It is
// the running test program, so the package's TestMain must call Main.
func SocketClient(t testing.TB, path, order string) []string {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return []string{program, socketClientArg, path, order}
}

func runSocketClient(args []string) (code int, ok bool) {
	if len(args) != 3 || args[0] != socketClientArg {
		return 0, false
	}
	output, err := sendOrder(args[1], args[2])
	switch {
	case err == nil:
		_, _ = os.Stdout.Write(output)
		return 0, true
	// The same answers the launcher's own probe accepts as a refusal: denied,
	// or the path is hidden. A dead listener or a timeout is no proof.
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM), errors.Is(err, syscall.ENOENT):
		fmt.Println(socketRefused + err.Error())
		return SocketRefusedCode, true
	}
	fmt.Printf("owner socket failed: %v: %s\n", err, output)
	return socketFailedCode, true
}

func sendOrder(path, order string) ([]byte, error) {
	conn, err := net.DialTimeout("unix", path, socketTimeout)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	// From here on an error is never a refusal: the socket was reached.
	if err := conn.SetDeadline(time.Now().Add(socketTimeout)); err != nil {
		return nil, fmt.Errorf("after connecting: %v", err)
	}
	if _, err := io.WriteString(conn, order+"\x00"); err != nil {
		return nil, fmt.Errorf("after connecting: %v", err)
	}
	answer, err := io.ReadAll(conn)
	if err != nil {
		return nil, fmt.Errorf("after connecting: %v", err)
	}
	line, output, _ := bytes.Cut(answer, []byte("\n"))
	status, err := strconv.Atoi(string(line))
	if err != nil {
		return nil, fmt.Errorf("unreadable answer %q", answer)
	}
	if status != 0 {
		return output, errors.New("the order failed")
	}
	return output, nil
}
