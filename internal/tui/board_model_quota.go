package tui

import (
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// providerModelLeft reports the percent left of the limits that apply to one
// model of a provider, from the last local reading, and whether it is known.
// For a provider with one limit per model family (agy) it is the family's
// most-constrained known window; for any other provider the same figure as
// providerLeft. When a matching bucket has reset, scoped distinguishes it
// from a model whose provider-level quota still applies.
func (w *Workspace) providerModelLeft(provider, model string) (left int, known, scoped bool) {
	qs, _ := w.usageQuotas()
	q, _ := usage.DispatchQuota(qs, quotaProviderKey(provider))
	q = w.quotaAfterAuth(q)
	if win, ok := q.ModelBindingAt(model, time.Now()); ok {
		return usageLeft(win), true, q.HasModelSpecificWindows(model)
	}
	return 0, false, q.HasModelSpecificWindows(model)
}

// providerModelRoomSince reports whether the last local reading of provider
// is current, was taken after since (a provider-wide limit) and shows limit
// left in the group model runs on: the rule the Board's provider row and the
// Marshal picker apply to a provider-wide limit (usage.FamilyRoomAfter).
// Only a provider with one limit per model group (agy) can say yes.
func (w *Workspace) providerModelRoomSince(provider, model string, since time.Time) bool {
	qs, ok := w.usageQuotas()
	if !ok {
		return false
	}
	q, found := usage.DispatchQuota(qs, quotaProviderKey(provider))
	return found && usage.FamilyRoomAfter(q, model, since, time.Now())
}

// providerSignedOut reports a provider the Board shows as not signed in, by
// the Board's own rule and inputs (v2MarshalIn.signedOut): the provider
// check, a failed sign-in seen by this workspace, or the provider's limits
// report asking for authentication (agy).
func (w *Workspace) providerSignedOut(provider string) bool {
	name := quotaProviderKey(provider)
	in := w.v2MarshalInput(time.Now())
	q, _ := in.quota(name)
	_, out := in.signedOut(name, q, in.Chat.Live && in.Chat.Provider == name)
	return out
}

// modelLeftIn is providerModelLeft on a reading at now: a window that has
// reset by now no longer counts.
func modelLeftIn(qs []usage.Quota, provider, model string, now time.Time) (int, bool) {
	q, found := usage.DispatchQuota(qs, quotaProviderKey(provider))
	if !found {
		return 0, false
	}
	win, known := q.ModelBindingAt(model, now)
	if !known {
		return 0, false
	}
	return usageLeft(win), true
}

func (w *Workspace) quotaAfterAuth(q usage.Quota) usage.Quota {
	if q.Provider != "codex" {
		return q
	}
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	return quotaAfterCodexAuth(q, rt.ProviderCheckSnapshot("codex"), time.Now())
}

// quotaProviderKey is a worker or provider name as the limits reader names it.
func quotaProviderKey(provider string) string {
	key := strings.ToLower(strings.TrimSpace(provider))
	switch key {
	case "antigravity":
		return "agy"
	case "claude-code":
		return "claude"
	}
	return key
}
