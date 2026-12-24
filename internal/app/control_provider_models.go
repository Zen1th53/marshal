package app

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/adapter/claude"
	"github.com/Zen1th53/marshal/internal/adapter/codex"
	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/worker"
)

const providerModelsTTL = 10 * time.Minute
const nativeModelListTimeout = 20 * time.Second

var providerModelsCache = struct {
	sync.Mutex
	rows map[string]providerModelsRow
}{rows: map[string]providerModelsRow{}}

type providerModelsRow struct {
	at      time.Time
	catalog providers.Catalog
}

// cachedProviderModels is p.Models for the installed CLI at binary, reused
// for providerModelsTTL per provider and binary.
func cachedProviderModels(ctx context.Context, p providers.Provider, binary string, runner adapter.ProcessRunner) (providers.Catalog, error) {
	key := p.Spec().ID + "\x00" + binary
	providerModelsCache.Lock()
	row, ok := providerModelsCache.rows[key]
	providerModelsCache.Unlock()
	if ok && time.Since(row.at) < providerModelsTTL {
		return copyProviderCatalog(row.catalog), nil
	}
	catalog, err := p.Models(ctx, binary, runner)
	if err != nil {
		return providers.Catalog{}, err
	}
	providerModelsCache.Lock()
	if len(providerModelsCache.rows) >= 64 {
		providerModelsCache.rows = map[string]providerModelsRow{}
	}
	providerModelsCache.rows[key] = providerModelsRow{at: time.Now(), catalog: copyProviderCatalog(catalog)}
	providerModelsCache.Unlock()
	return catalog, nil
}

func (a *ControlAdapter) providerModels(ctx context.Context, name string) (providers.Catalog, error) {
	p, ok := providers.Get(name)
	if !ok {
		return providers.Catalog{}, fmt.Errorf("%w: %s", providers.ErrUnknownProvider, name)
	}
	var binary string
	var runner adapter.ProcessRunner
	switch p.Spec().ID {
	case "codex":
		client, err := a.getCodexClient(ctx)
		if err != nil {
			return providers.Catalog{}, err
		}
		binary, runner = client.Binary(), client.Runner()
	case "claude":
		client, err := a.getClaudeClient(ctx)
		if err != nil {
			return providers.Catalog{}, err
		}
		binary, runner = client.Binary(), client.Runner()
	default:
		found, err := project.FindBinary(p.Spec().Binary)
		if err != nil {
			return providers.Catalog{}, fmt.Errorf("%w: %s binary not found", model.ErrUnavailable, p.Spec().Binary)
		}
		binary, runner = found, worker.New(nativeModelListTimeout, 2*time.Second, 8<<20)
	}
	return cachedProviderModels(ctx, p, binary, runner)
}
func (a *ControlAdapter) getCodexClient(ctx context.Context) (*codex.Client, error) {
	if a == nil || a.runtime == nil {
		return nil, errControlNoRuntime
	}
	if candidate := a.runtime.Adapter("codex"); candidate != nil {
		if client, ok := candidate.(*codex.Client); ok {
			return client, nil
		}
	}
	binary, err := project.FindBinary("codex")
	if err != nil {
		return nil, fmt.Errorf("%w: codex binary not found", model.ErrUnavailable)
	}
	runner := worker.New(30*time.Second, 3*time.Second, 8<<20)
	return codex.New(binary, runner), nil
}
func (a *ControlAdapter) getClaudeClient(ctx context.Context) (*claude.Client, error) {
	if a == nil || a.runtime == nil {
		return nil, errControlNoRuntime
	}
	if candidate := a.runtime.Adapter("claude"); candidate != nil {
		if client, ok := candidate.(*claude.Client); ok {
			return client, nil
		}
	}
	binary, err := project.FindBinary("claude")
	if err != nil {
		return nil, fmt.Errorf("%w: claude binary not found", model.ErrUnavailable)
	}
	// Model discovery starts a short real session, so the runner budget is
	// wider than the Codex catalog probe, which is a plain subcommand.
	runner := worker.New(120*time.Second, 5*time.Second, 8<<20)
	return claude.New(binary, overAdapters("claude", runner, nil)), nil
}

func copyProviderCatalog(c providers.Catalog) providers.Catalog {
	c.Models = slices.Clone(c.Models)
	for i := range c.Models {
		c.Models[i].Efforts = slices.Clone(c.Models[i].Efforts)
	}
	return c
}
