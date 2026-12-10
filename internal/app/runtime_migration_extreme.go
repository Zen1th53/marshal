//go:build !governed

package app

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/store"
)

// A same-schema attachment may share operator access with a live owner. Schema
// changes require the lifecycle lock, so an old owner never runs on a database
// migrated underneath it. Reading the ledger does not create migration tables.
func migrateRuntimeStore(ctx context.Context, database *store.Store, ownsLifecycle bool) error {
	if ownsLifecycle {
		if err := database.Migrate(ctx); err != nil {
			return err
		}
		// Freeze legacy accepted rules before this binary's first memory write.
		// An error is ignored so Marshal opens; the final check retries and fails closed.
		_ = database.FreezeAcceptedRuleStanding(ctx)
		return nil
	}
	return verifyAttachedRuntimeSchema(ctx, database)
}

// Bootstrap holds a temporary owner lock through migration only. Setup's other
// file/project initialization retains its existing behavior.
func migrateBootstrapStore(ctx context.Context, database *store.Store, stateDir string) error {
	lock, err := acquireRuntimeOwner(stateDir)
	if err != nil && !errors.Is(err, ErrRuntimeOwned) {
		return err
	}
	if lock != nil {
		defer lock.Close()
	}
	return migrateRuntimeStore(ctx, database, lock != nil)
}
