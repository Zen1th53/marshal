//go:build !governed

package app

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

const verificationTimeout = time.Duration(marshal.DefaultVerificationTimeoutSeconds) * time.Second

func effectiveVerificationTimeout(s marshal.Settings) time.Duration {
	return time.Duration(s.EffectiveVerificationTimeoutSeconds()) * time.Second
}

func (r *Runtime) effectiveVerificationTimeout(ctx context.Context) time.Duration {
	if r == nil || r.store == nil {
		return verificationTimeout
	}
	rec, err := r.store.GetMarshalSettings(ctx, r.ProjectID())
	if err != nil {
		return verificationTimeout
	}
	return effectiveVerificationTimeout(rec.Value)
}
