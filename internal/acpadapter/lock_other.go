//go:build !unix

package acpadapter

import (
	"context"
	"errors"
)

// Without these locks two Marshals could install over each other, so there is
// no adapter here and the provider keeps Marshal's own connection.
var errNoLock = errors.New("ACP adapters are not supported on this system")

func lockFile(string) (func(), error)                  { return nil, errNoLock }
func waitLock(context.Context, string) (func(), error) { return nil, errNoLock }
func tryLock(string) (func(), bool, error)             { return nil, false, errNoLock }
func holdFolder(string) (func(), bool, error)          { return nil, false, errNoLock }
func claimFolder(string) (func(), bool, error)         { return nil, false, errNoLock }
