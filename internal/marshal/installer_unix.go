//go:build !windows

package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/web"
)

func (r *root) webInstaller() func(context.Context, string) <-chan web.UpdateLine {
	return func(ctx context.Context, version string) <-chan web.UpdateLine {
		return relay(r.update(ctx, version), func(p install.Progress) web.UpdateLine { return web.UpdateLine(p) })
	}
}
