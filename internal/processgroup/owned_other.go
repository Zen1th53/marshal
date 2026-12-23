//go:build !linux && !darwin

package processgroup

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"time"
)

func noteStarted(*exec.Cmd) {}

var errOwnedUnsupported = errors.New("owned worker processes require Linux or macOS")

type StopOptions struct {
	Stdin io.Closer
	Known []Reference
	Grace time.Duration
}

func WrapOwned(*exec.Cmd) (func(), error) { return nil, errOwnedUnsupported }

func ReferenceOf(int) (Reference, bool, error) { return Reference{}, false, errOwnedUnsupported }

func Descendants(Reference) ([]Reference, error) { return nil, errOwnedUnsupported }

func StopOwned(Reference, StopOptions) ([]Reference, error) { return nil, errOwnedUnsupported }

type SessionOptions struct{ Stdin io.Closer }

type Session struct{}

func StartSession(*exec.Cmd, SessionOptions) (*Session, error) { return nil, errOwnedUnsupported }

func (*Session) PID() int               { return 0 }
func (*Session) Ended() <-chan struct{} { return nil }
func (*Session) Wait() error            { return errOwnedUnsupported }
func (*Session) Stop() error            { return errOwnedUnsupported }

func SessionOutput(*exec.Cmd) ([]byte, error) { return nil, errOwnedUnsupported }

type ChildRecord struct {
	Program    string      `json:"program"`
	Supervisor Reference   `json:"supervisor"`
	Below      []Reference `json:"below,omitempty"`
}

type Children struct{}

func FollowChildren(func([]ChildRecord) error) (*Children, error) { return nil, errOwnedUnsupported }

func (*Children) Close() {}

type Leftover struct {
	ChildRecord
	Running []Reference
	Reason  string
}

func StopLeftovers(context.Context, []ChildRecord) (int, []Leftover) { return 0, nil }

func RunningOf(...ChildRecord) ([]Reference, error) { return nil, errOwnedUnsupported }

func BootID() (string, error) { return "", errOwnedUnsupported }
