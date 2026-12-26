//go:build !unix

package ownership

import "errors"

func Lock(string) (func(), error) { return nil, errors.New("project locks are unavailable") }
