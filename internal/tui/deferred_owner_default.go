//go:build governed

package tui

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/store"
)

func (w *Workspace) deferredChatApply(store.DeferredOwnerOrder) (func(context.Context) (string, error), error) {
	return nil, errors.New("saved Marshal chat orders are unavailable in this edition")
}

func (w *Workspace) saveTypedOwnerEdit(context.Context, string, app.ManualTaskEdit, string) (string, bool) {
	return "", false
}

func (w *Workspace) saveTypedOwnerBuild(context.Context, string, string, string) (string, bool) {
	return "", false
}
