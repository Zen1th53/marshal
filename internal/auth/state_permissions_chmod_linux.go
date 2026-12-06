package auth

import (
	"strconv"

	"golang.org/x/sys/unix"
)

// chmodPathDescriptor changes an entry that cannot be opened for reading (a
// socket, a file without a read bit) through a path descriptor: it is
// opened without following a link, same checks that it is the expected
// entry, and the mode is set through the descriptor's own /proc entry,
// which names that inode and nothing a later rename put under the name.
func chmodPathDescriptor(dir int, name string, mode uint32, same func(fd int) error) error {
	fd, err := unix.Openat(dir, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := same(fd); err != nil {
		return err
	}
	return unix.Chmod("/proc/self/fd/"+strconv.Itoa(fd), mode)
}
