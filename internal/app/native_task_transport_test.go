package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

type continuationDriver struct{ launches atomic.Int32 }

func TestNativeTaskConcurrentAttachmentsShareAdmission(t *testing.T) {
	n := NewNativeTransport()
	defer n.Close()
	inner := &continuationDriver{}
	options := NativeTaskOptions{Root: t.TempDir()}
	req := driver.Request{RunID: "run", Task: marshal.Task{PlanTaskID: "task"}}
	start := make(chan struct{})
	var wg sync.WaitGroup
	var admitted atomic.Int32
	var winner driver.Driver
	var handle *driver.Handle
	for range 8 {
		// Each attachment composes its own wrapper around the same host.
		wrapped := n.TaskDriver(inner, options)
		wg.Go(func() {
			<-start
			h, err := wrapped.Launch(t.Context(), req)
			if err != nil {
				if !errors.Is(err, model.ErrConflict) {
					t.Errorf("launch: %v", err)
				}
				return
			}
			if admitted.Add(1) == 1 {
				winner, handle = wrapped, h
			}
		})
	}
	close(start)
	wg.Wait()
	if admitted.Load() != 1 || inner.launches.Load() != 1 {
		t.Fatalf("admissions=%d process launches=%d", admitted.Load(), inner.launches.Load())
	}
	if _, err := winner.Wait(t.Context(), handle); err != nil {
		t.Fatal(err)
	}
}

func (d *continuationDriver) Mode() marshal.WorkerMode { return marshal.Native }
func (d *continuationDriver) Launch(_ context.Context, req driver.Request) (*driver.Handle, error) {
	d.launches.Add(1)
	h := driver.NewHandle(req)
	h.Complete()
	return h, nil
}
func (d *continuationDriver) Wait(context.Context, *driver.Handle) (marshal.HandIn, error) {
	return marshal.HandIn{}, nil
}
func (d *continuationDriver) Cancel(*driver.Handle) error { return nil }

func TestNativeTaskContinuationReservesIdentityAgain(t *testing.T) {
	n := NewNativeTransport()
	defer n.Close()
	inner := &continuationDriver{}
	wrapped := n.TaskDriver(inner, NativeTaskOptions{Root: t.TempDir()})
	req := driver.Request{RunID: "run", Task: marshal.Task{PlanTaskID: "task"}}
	id := nativeTaskID(req)
	previousCtx, cancel := context.WithCancel(context.Background())
	previous := &nativeTask{cancel: cancel, view: NativeTaskView{Record: NativeAgentRecord{ID: id}}}
	n.tasks[id] = previous
	if _, err := wrapped.Launch(t.Context(), req); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("active duplicate: %v", err)
	}
	// Wait authorizes continuation only after the previous handle has finished.
	n.tasks[id].resumable = true
	h, err := wrapped.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.finishTask(previous, "stopped by operator"); err != nil {
		t.Fatal(err)
	}
	if len(n.Tasks()) != 1 {
		t.Fatal("stale cleanup removed the continuation")
	}
	if previousCtx.Err() == nil {
		t.Fatal("previous attempt context retained")
	}
	if _, err := wrapped.Launch(t.Context(), req); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("continuation duplicate: %v", err)
	}
	if _, err := wrapped.Wait(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if inner.launches.Load() != 1 {
		t.Fatalf("launches: %d", inner.launches.Load())
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err := wrapped.Launch(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled admission: %v", err)
	}
	if inner.launches.Load() != 1 {
		t.Fatal("canceled admission launched")
	}
}

func TestNativeTaskCancelBeforeWaitReleasesTransport(t *testing.T) {
	n := NewNativeTransport()
	defer n.Close()
	wrapped := n.TaskDriver(&continuationDriver{}, NativeTaskOptions{Root: t.TempDir()})
	req := driver.Request{RunID: "run", Task: marshal.Task{PlanTaskID: "task"}}
	h, err := wrapped.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := wrapped.Cancel(h); err != nil {
		t.Fatal(err)
	}
	if tasks := n.Tasks(); len(tasks) != 0 {
		t.Fatalf("cancel retained transport: %+v", tasks)
	}
	retry, err := wrapped.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrapped.Wait(t.Context(), retry); err != nil {
		t.Fatal(err)
	}
}
