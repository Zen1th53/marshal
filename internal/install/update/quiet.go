package update

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/install/update/find"
	"github.com/Zen1th53/marshal/internal/install/update/quiet"
)

// Quiet looks for a newer release without being told to. It returns the zero
// value unless there is one that is not in place yet: nobody asked, so there is
// nothing to say about a failure or about having the newest.
func (u *Updater) Quiet(ctx context.Context) Found {
	if offline() || u.Wanted == nil || !find.IsRelease(u.Current) {
		return Found{}
	}
	newest, ok := u.quiet.Look(time.Now(), u.Wanted, func() (quiet.Release, error) {
		version, page, err := find.Newest(ctx, u.API, u.Pages)
		return quiet.Release{Version: version, Page: page}, err
	})
	if !ok {
		return Found{}
	}
	if found := u.compare(newest.Version, newest.Page); found.Newer {
		return found
	}
	return Found{}
}
