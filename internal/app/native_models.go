package app

import (
	"context"
	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/worker"
	"time"
)

func NativeCurrentModel(ctx context.Context, provider string) (string, bool) {
	p, ok := providers.Get(provider)
	if !ok {
		return "", false
	}
	if _, reports := p.(providers.CurrentModelReporter); !reports {
		return "", false
	}
	binary, err := project.FindBinary(p.Spec().Binary)
	if err != nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	current, ok, err := providers.CurrentModel(ctx, provider, binary, overAdapters(p.Spec().ID, worker.New(60*time.Second, 2*time.Second, 8<<20), nil))
	if err != nil {
		return "", false
	}
	return current, ok && current != ""
}

const nativeCurrentModelTTL = 30 * time.Minute

type nativeModelProbe struct {
	at    time.Time
	done  chan struct{}
	model string
	found bool
}

// CurrentModel shares a bounded provider probe across terminal attachments.
// Canceling a client stops waiting, while the admitted probe belongs to the host.
func (n *NativeTransport) CurrentModel(ctx context.Context, provider string) (string, bool) {
	if ctx.Err() != nil {
		return "", false
	}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return "", false
	}
	probe := n.modelProbes[provider]
	if probe == nil || time.Since(probe.at) >= nativeCurrentModelTTL {
		probe = &nativeModelProbe{at: time.Now(), done: make(chan struct{})}
		n.modelProbes[provider] = probe
		n.launches.Add(1)
		go func() {
			defer n.launches.Done()
			model, found := n.modelProber(n.ctx, provider)
			n.mu.Lock()
			probe.model, probe.found = model, found
			close(probe.done)
			n.mu.Unlock()
		}()
	}
	n.mu.Unlock()
	select {
	case <-ctx.Done():
		return "", false
	case <-probe.done:
		return probe.model, probe.found
	}
}
