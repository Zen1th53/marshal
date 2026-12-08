package app

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// ErrProjectIdentity marks a refused project location, which needs an owner action.
var ErrProjectIdentity = errors.New("project identity could not be confirmed")

type projectIdentityRefusal string

func (e projectIdentityRefusal) Error() string { return string(e) }
func (e projectIdentityRefusal) Is(target error) bool {
	return target == ErrProjectIdentity || target == model.ErrConflict
}

// ProjectAdmission is the decision about opening a project.
type ProjectAdmission struct {
	// Identity is the project's stable ID, when one was established.
	Identity projectid.ID
	// Verdict says how the observed repository relates to the recorded one.
	Verdict projectid.Verdict
	// Admitted reports whether the runtime may use the state found here.
	Admitted    bool
	needsRebind bool
	copied      bool
	// Reason is user-safe.
	Reason string
}

// admitProject decides whether the state in a project directory may be used.
//
// A location change requires confirmation. Repository evidence determines
// whether the state is eligible for adoption.
func admitProject(ctx context.Context, layout project.Layout, stored model.Project, confirmed bool) ProjectAdmission {
	resolution := projectid.Resolve(ctx, nil, layout.Root, layout.RuntimeDir)

	// A project predating identity binding has no binding to check. Its state
	// is admitted on the old path-equality rule, which is what it was written
	// under, and it acquires an identity on the way through so the next open
	// uses the stronger check. Refusing these outright would strand every
	// project created before this change.
	if !resolution.Bound {
		if stored.Repository != "" && stored.Repository != layout.Root {
			return ProjectAdmission{
				Verdict: projectid.VerdictUnverifiable,
				Reason:  "This project was set up at a different location and has no identity record to confirm it is the same one.",
			}
		}
		binding, err := projectid.Adopt(ctx, nil, layout.Root, layout.RuntimeDir)
		if err != nil {
			// Failing to record an identity is not a reason to refuse a
			// project that the previous rule would have admitted. It only
			// means the stronger check is unavailable next time.
			return ProjectAdmission{
				Admitted: true,
				Verdict:  projectid.VerdictUnverifiable,
				Reason:   "This project is in use but its identity could not be recorded.",
			}
		}
		return ProjectAdmission{
			Identity: binding.ID, Admitted: true, Verdict: projectid.VerdictSame,
			Reason: "This project is ready.",
		}
	}

	admission := ProjectAdmission{
		Identity:    resolution.ID,
		Verdict:     resolution.Comparison.Verdict,
		Admitted:    resolution.AdoptExisting,
		Reason:      resolution.Reason,
		needsRebind: resolution.NeedsRebind || resolution.Copied,
		copied:      resolution.Copied,
	}
	if admission.needsRebind {
		binding, found := projectid.LoadBinding(layout.RuntimeDir)
		admission.Admitted = confirmed && found
		admission.Identity = binding.ID
		if !admission.Admitted {
			remedy := projectid.MoveRemedy
			if resolution.Copied {
				remedy = projectid.CopyRemedy
			}
			admission.Reason += " " + remedy
		}
	}
	return admission
}

// ProjectIdentity returns the runtime's canonical project identity.
//
// It falls back to the legacy constant for projects that predate identity
// binding, so existing callers keep working while new projects get a real
// identity. Memory and evidence scoping use whatever this returns, which is
// what makes the transition safe: a project's records stay internally
// consistent either way.
func (r *Runtime) ProjectIdentity() string {
	if r == nil {
		return localProjectID
	}
	// Every agent's history guard asks on every tick, and loading the binding
	// validates the whole state tree; with a few dozen agent windows that
	// alone held several cores. The binding is reloaded at most every
	// projectIdentityTTL, so a rebinding is still seen within that window.
	r.projectIdentityMu.Lock()
	defer r.projectIdentityMu.Unlock()
	if !r.projectIdentityAt.IsZero() && time.Since(r.projectIdentityAt) < projectIdentityTTL {
		return r.projectIdentityValue
	}
	id := localProjectID
	if binding, found := projectid.LoadBinding(r.layout.RuntimeDir); found {
		id = string(binding.ID)
	}
	r.projectIdentityValue, r.projectIdentityAt = id, time.Now()
	return id
}

const projectIdentityTTL = 2 * time.Second
