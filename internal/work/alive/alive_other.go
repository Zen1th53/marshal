//go:build !unix && !windows

package alive

import "errors"

// Hold is not there on this system, so no worker starts.
func Hold(string) (func(), error) { return nil, errors.New("no file locks on this system") }

// Held reports whether a living process holds the file at path.
func Held(string) bool { return false }
