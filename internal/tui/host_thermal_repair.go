package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

// Compatibility names remain for the legacy workspace path and its tests;
// persistence repair itself is owned by app.Runtime.
const (
	legacyThermalObject = "/marshal settings global-cap "
	legacyThermalScope  = "this project, next Marshal run"
	legacyThermalReason = "halve lanes"
)

type thermalRepairStore interface {
	GetMarshalSettings(ctx context.Context, projectID string) (store.MarshalRecord[marshal.Settings], error)
	MarshalSettingsChanges(ctx context.Context, projectID string) ([]store.SettingChange, error)
	ListEvents(ctx context.Context) ([]model.Event, error)
}

func repairLegacyThermalCap(ctx context.Context, st thermalRepairStore, projectID string) (bool, string, error) {
	return app.RepairLegacyThermalCap(ctx, st, projectID)
}

func thermalRepairNoticePath(root string) string {
	return app.ThermalRepairNoticePath(root)
}

func thermalRepairOnce(root string, revision int64, notice string) string {
	return app.ThermalRepairOnce(root, revision, notice)
}

func (w *Workspace) repairThermalCap(ctx context.Context) string {
	return w.runtime.RepairThermalCap(ctx)
}
