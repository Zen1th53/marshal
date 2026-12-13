package app

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/opencode"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/worker"
)

// OpenCode reports no current model, so Marshal cannot ask it which one it
// would use. The owner's choice (/model select opencode <id>) is kept as the
// project's execution model preference for "opencode". The harness check
// probes it, the Marshal chat and an OpenCode session opened from the Board
// run it, and workers then run the checked model. MARSHAL_OPENCODE_MODEL
// still names one for a launch when no choice was saved.

// OpenCodeModelPreference is the owner's saved OpenCode model.
func (r *Runtime) OpenCodeModelPreference(ctx context.Context) (model.ExecutionModelPreference, error) {
	if r == nil || r.store == nil {
		return model.ExecutionModelPreference{}, fmt.Errorf("runtime store is unavailable")
	}
	return r.store.GetExecutionModelPreference(ctx, localProjectID, "opencode")
}

// SetOpenCodeModelPreference saves model for OpenCode after checking that
// the installed OpenCode offers it now (`opencode models`, which runs no
// model).
func (r *Runtime) SetOpenCodeModelPreference(ctx context.Context, modelName string, expectedRevision int64) (model.ExecutionModelPreference, error) {
	if r == nil || r.store == nil {
		return model.ExecutionModelPreference{}, fmt.Errorf("runtime store is unavailable")
	}
	modelName = strings.TrimSpace(modelName)
	if modelName == "" || strings.ContainsAny(modelName, " \t\n") || strings.HasPrefix(modelName, "-") {
		return model.ExecutionModelPreference{}, fmt.Errorf("%w: an OpenCode model is provider/model, for example one /models opencode lists", model.ErrInvalid)
	}
	binary, err := project.FindBinary("opencode")
	if err != nil {
		return model.ExecutionModelPreference{}, fmt.Errorf("%w: opencode CLI is missing", model.ErrUnavailable)
	}
	models, err := opencode.DiscoverModels(ctx, binary, worker.New(60*time.Second, 2*time.Second, 4<<20))
	if err != nil {
		return model.ExecutionModelPreference{}, err
	}
	if !slices.Contains(models, modelName) {
		return model.ExecutionModelPreference{}, fmt.Errorf("%w: opencode does not offer %q; /models opencode lists the ones it does", model.ErrInvalid, modelName)
	}
	return r.store.SetExecutionModelPreference(ctx, model.ExecutionModelPreference{
		ProjectID: localProjectID,
		Adapter:   "opencode",
		Model:     modelName,
	}, expectedRevision)
}

// ExplicitOpenCodeModel returns the model named in a saved preference or
// in the launch environment.
func (r *Runtime) ExplicitOpenCodeModel(ctx context.Context) string {
	if r != nil && r.store != nil {
		if preference, err := r.store.GetExecutionModelPreference(ctx, localProjectID, "opencode"); err == nil && strings.TrimSpace(preference.Model) != "" {
			return strings.TrimSpace(preference.Model)
		}
	}
	if m := strings.TrimSpace(os.Getenv("MARSHAL_OPENCODE_MODEL")); m != "" {
		return m
	}
	return ""
}

// OpenCodeModel falls back to the last harness probe for ordinary sessions.
func (r *Runtime) OpenCodeModel(ctx context.Context) string {
	if id := r.ExplicitOpenCodeModel(ctx); id != "" {
		return id
	}
	if r != nil && r.store != nil {
		if profile, err := r.store.GetHarnessProfile(ctx, "opencode"); err == nil && profile != nil {
			return strings.TrimSpace(profile.DefaultModel)
		}
	}
	return ""
}
