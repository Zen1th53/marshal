//go:build !unix && !windows

package ownership

import "errors"

func Lock(string) (func(), error) { return nil, errors.New("project locks are unavailable") }
