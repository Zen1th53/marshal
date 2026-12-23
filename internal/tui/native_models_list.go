package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
)

const (
	nativeModelListTimeout = 20 * time.Second
	nativeModelListLines   = 200
)

// listNativeModels lists the models the provider's installed CLI offers, as
// its registered Provider.Models reads them, without opening a terminal.
func listNativeModels(ctx context.Context, provider, title string) string {
	return listNativeModelsSelected(ctx, provider, title, "")
}

// listNativeModelsSelected is listNativeModels with the owner's selection
// marked.
func listNativeModelsSelected(ctx context.Context, provider, title, selected string) string {
	d := app.ObserveProviderDialect(ctx, provider)
	if d.Binary == "" {
		return fmt.Sprintf("%s MODELS: %s is not installed, so there are no models to list. Install it, then run /models %s again.", title, provider, provider)
	}
	_, ok := providers.Get(provider)
	if !ok {
		return fmt.Sprintf("%s MODELS: %s is not a registered provider.", title, provider)
	}
	ctx, cancel := context.WithTimeout(ctx, nativeModelListTimeout)
	defer cancel()
	snapshot, err := app.NewControlAdapter(nil).Snapshot(ctx, control.NativeProviderModels{Name: provider, Binary: d.Binary})
	catalog := snapshot.NativeProviderModels
	if ctx.Err() != nil {
		return fmt.Sprintf("%s MODELS: %s did not answer within %s. Run /%s in its own session to browse models.", title, provider, nativeModelListTimeout, provider)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		reason := err.Error()
		if len(reason) > 300 {
			reason = reason[:300] + "…"
		}
		if strings.Contains(reason, "listed no models") {
			return fmt.Sprintf("%s MODELS: %s reported no models. Sign in with /login %s and try again.", title, provider, provider)
		}
		return fmt.Sprintf("%s MODELS: could not list models: %s", title, reason)
	}
	if len(catalog.Models) == 0 {
		return fmt.Sprintf("%s MODELS: %s reported no models. Sign in with /login %s and try again.", title, provider, provider)
	}
	return renderProviderCatalog(title, provider, catalog, selected)
}

// renderProviderCatalog is one view of a provider's catalog for every
// provider: each model the CLI reported, its name when the CLI gives one,
// the efforts it advertises for it, and which is the CLI's default and the
// owner's selection.
func renderProviderCatalog(title, provider string, catalog providers.Catalog, selected string) string {
	var b strings.Builder
	header := fmt.Sprintf("%s MODELS (%d", title, len(catalog.Models))
	if catalog.Default != "" {
		header += ", default: " + catalog.Default
	}
	b.WriteString(header + "):\n")
	shown := catalog.Models
	if len(shown) > nativeModelListLines {
		shown = shown[:nativeModelListLines]
	}
	for _, m := range shown {
		marker := "  "
		if selected != "" && m.ID == selected {
			marker = "▶ "
		}
		line := fmt.Sprintf(" %s%-28s", marker, m.ID)
		if m.Name != "" && m.Name != m.ID {
			line += fmt.Sprintf(" %-28s", m.Name)
		}
		if len(m.Efforts) > 0 {
			line += " efforts: " + strings.Join(m.Efforts, ", ")
		}
		if m.Default {
			line += " (default)"
		}
		if provider == "opencode" && openCodeFreeModel(m.ID) {
			// OpenCode's free models cost nothing to run.
			line += " free"
		}
		if selected != "" && m.ID == selected {
			line += " [SELECTED]"
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	if more := len(catalog.Models) - len(shown); more > 0 {
		fmt.Fprintf(&b, "  … and %d more (run %s models in a terminal for the full list)\n", more, provider)
	}
	return strings.TrimRight(b.String(), "\n")
}

// openCodeFreeModel reports whether OpenCode names id as a free model (its
// free models end in "-free").
func openCodeFreeModel(id string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(id)), "-free")
}

const openCodeRole = "OpenCode can only be a worker. It cannot be the Marshal."

// OpenCode reports no running model. Show the choice for new sessions.
func openCodeModelsFooter(current string) string {
	now := "none chosen: OpenCode's own configuration decides"
	if current != "" {
		now = current
	}
	return "\nOpenCode model for new sessions: " + now + ".\n" + openCodeRole + " Choose a model with /model select opencode <model> (free ones are marked free)."
}
