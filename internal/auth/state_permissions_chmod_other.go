//go:build !linux

package auth

import "golang.org/x/sys/unix"

// chmodPathDescriptor has no path descriptor to use here: these kernels
// have the no-follow chmod, so an entry that reaches this is left as it is
// and named in the report.
func chmodPathDescriptor(int, string, uint32, func(fd int) error) error {
	return unix.EOPNOTSUPP
}
