//go:build unix

package background

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"syscall"
	"time"
)

const longestHello = 64 << 10

// receive reads the greeting. The files of the terminal come with it.
func receive(conn *net.UnixConn, version string) (g *Guest, no string) {
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var said []byte
	var files []*os.File
	defer func() {
		if g == nil {
			for _, f := range files {
				f.Close()
			}
		}
	}()
	for !bytes.HasSuffix(said, []byte("\n")) {
		part, rights := make([]byte, 8<<10), make([]byte, syscall.CmsgSpace(8*4))
		n, r, _, _, err := conn.ReadMsgUnix(part, rights) // what it brings is not handed on to other programs
		files = append(files, taken(rights[:r])...)
		if err != nil || n == 0 || len(said)+n > longestHello {
			return nil, noSense
		}
		said = append(said, part[:n]...)
	}
	var h hello
	switch {
	case json.Unmarshal(said, &h) != nil:
		return nil, noSense
	case h.Wire != wire:
		return nil, noVersion
	case len(files) != 2:
		return nil, noSense
	}
	_ = conn.SetReadDeadline(time.Time{})
	answer(conn, reply{Welcome: true, Version: version})
	g = &Guest{In: files[0], Out: files[1], env: h.Env, conn: conn, gone: make(chan struct{})}
	go g.listen()
	return g, ""
}

func taken(rights []byte) (files []*os.File) {
	messages, err := syscall.ParseSocketControlMessage(rights)
	if err != nil {
		return nil
	}
	for _, m := range messages {
		numbers, err := syscall.ParseUnixRights(&m)
		if err != nil {
			continue
		}
		for _, n := range numbers {
			files = append(files, os.NewFile(uintptr(n), "terminal"))
		}
	}
	return files
}

// lend sends the greeting with the files.
func lend(conn *net.UnixConn, said []byte, in, out *os.File) error {
	_, _, err := conn.WriteMsgUnix(said, syscall.UnixRights(int(in.Fd()), int(out.Fd())), nil)
	return err
}
