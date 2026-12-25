package bridge

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sync"
)

// Listen makes a place that only this user can reach, and gives each program that
// comes there to serve, until close is called. close waits for all of them. temporary
// makes the folder for it, whose path has to be short, and says how to remove it.
func Listen(temporary func() (folder string, remove func(), err error), serve func(ctx context.Context, in io.Reader, out io.Writer)) (path string, close func(), err error) {
	folder, remove, err := temporary()
	if err != nil {
		return "", nil, err
	}
	path = filepath.Join(folder, "work")
	door, err := net.Listen("unix", path)
	if err != nil {
		remove()
		return "", nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	var all sync.WaitGroup
	all.Add(1)
	go func() {
		defer all.Done()
		for {
			guest, err := door.Accept()
			if err != nil {
				return
			}
			all.Add(1)
			go func() {
				defer all.Done()
				defer guest.Close()
				defer context.AfterFunc(ctx, func() { guest.Close() })()
				serve(ctx, guest, guest)
			}()
		}
	}()
	return path, func() {
		cancel()
		door.Close()
		all.Wait()
		remove()
	}, nil
}

// Join passes everything between a pair of streams and the place, until in ends or
// the other side is gone.
func Join(path string, in io.Reader, out io.Writer) error {
	guest, err := net.Dial("unix", path)
	if err != nil {
		return errors.New("this Marshal does not run any more")
	}
	defer guest.Close()
	go func() {
		_, _ = io.Copy(guest, in)
		if half, ok := guest.(*net.UnixConn); ok {
			_ = half.CloseWrite() // what is still to be answered comes back first
		}
	}()
	_, err = io.Copy(out, guest)
	return err
}
