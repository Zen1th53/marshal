package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/web"
)

func (r *root) webInstaller() func(context.Context, string) <-chan web.UpdateLine { return nil }
