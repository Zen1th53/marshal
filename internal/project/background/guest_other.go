//go:build !unix

package background

import (
	"errors"
	"net"
	"os"
)

func receive(*net.UnixConn, string) (*Guest, string) { return nil, noSense }

func lend(*net.UnixConn, []byte, *os.File, *os.File) error {
	return errors.New("this is not written for this system yet")
}
