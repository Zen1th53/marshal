package workerterminal

import (
	"context"
	"io"
	"os"
	"os/exec"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

type lifecycleKey struct{}
type Lifecycle func(processgroup.Reference) error

func WithLifecycle(ctx context.Context, observer Lifecycle) context.Context {
	return context.WithValue(ctx, lifecycleKey{}, observer)
}

// LifecycleOf returns the start observer ctx carries, if any.
func LifecycleOf(ctx context.Context) Lifecycle {
	observer, _ := ctx.Value(lifecycleKey{}).(Lifecycle)
	return observer
}

// Meter is told when a worker's process starts and when it prints something.
// It never sees the output and cannot refuse a start.
type Meter interface {
	Started(processgroup.Reference)
	Output()
}

type meterKey struct{}

func WithMeter(ctx context.Context, meter Meter) context.Context {
	return context.WithValue(ctx, meterKey{}, meter)
}

// meteredWriter reports each write to the meter and passes it on unchanged.
type meteredWriter struct {
	io.Writer
	meter Meter
}

func (w meteredWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		w.meter.Output()
	}
	return w.Writer.Write(p)
}

// meterOutput lets the meter ctx carries follow the output of cmd. Output
// that goes straight to a file is left alone: it does not pass through here.
func meterOutput(ctx context.Context, cmd *exec.Cmd) {
	meter, _ := ctx.Value(meterKey{}).(Meter)
	if meter == nil {
		return
	}
	for _, out := range []*io.Writer{&cmd.Stdout, &cmd.Stderr} {
		if _, file := (*out).(*os.File); *out != nil && !file {
			*out = meteredWriter{*out, meter}
		}
	}
}

func Started(ctx context.Context, cmd *exec.Cmd) error {
	if meter, _ := ctx.Value(meterKey{}).(Meter); meter != nil {
		// Without an identity the memory stays unknown, and nothing else.
		ref, _ := processgroup.Identify(cmd)
		meter.Started(ref)
	}
	observer, _ := ctx.Value(lifecycleKey{}).(Lifecycle)
	if observer == nil {
		return nil
	}
	ref, err := processgroup.Identify(cmd)
	if err != nil {
		return err
	}
	return observer(ref)
}

// Completion records the driver's outcome independently of the terminal relay.
type completionKey struct{}
type Completion func(int) error

func WithCompletion(ctx context.Context, observer Completion) context.Context {
	return context.WithValue(ctx, completionKey{}, observer)
}
func Completed(ctx context.Context, exitCode int) error {
	if observer, _ := ctx.Value(completionKey{}).(Completion); observer != nil {
		return observer(exitCode)
	}
	return nil
}
