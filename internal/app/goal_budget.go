package app

import "context"

// BeginGoalDispatch holds the SQLite writer reservation through launch admission.
// A goal cancel cannot slip between the check and the provider start.
func (r *storePlanGoalReader) BeginGoalDispatch(ctx context.Context, session, id string, revision int64) (func(), error) {
	return r.store.BeginGoalDispatch(ctx, session, id, revision)
}
