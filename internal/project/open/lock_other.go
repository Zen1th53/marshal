//go:build !unix && !windows

package opennode

import "errors"

func lock(string) (unlock func(), err error) {
	return nil, errors.New("file locks are not written for this system yet")
}
