package usage

import (
	"slices"
	"time"
)

// The Marshal on agy runs one model family (Gemini 4 Neon) whatever agy's
// other families have left. One rule decides whether such a provider can
// lead while a provider-wide cooldown runs: the Marshal picker, the Board's
// readiness and startup readiness (doctor, the launch check) all use it, so
// a provider the picker offers is never called limited elsewhere.

// MarshalFamilyModel is the model whose family's limits decide whether
// provider can take the Marshal role, "" for a provider whose limits are not
// per family.
func MarshalFamilyModel(provider string) string {
	switch provider {
	case "agy", "antigravity":
		return "gemini-4-neon-high"
	}
	return ""
}

// MarshalWindows is the windows of the model groups Marshal would use on a
// provider: every window that limits one of models (the model its planner
// runs there and the model its workers run), by the rule dispatch applies
// (ModelWindows). The Board's headline for the provider is the tightest of
// these; a window of any other group never decides it. A model the quota
// cannot place adds nothing.
func (q Quota) MarshalWindows(models ...string) []Window {
	var out []Window
	for _, model := range models {
		wins, _ := q.ModelWindows(model)
		for _, w := range wins {
			if !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	return out
}

// FamilyRoomAfter reports whether q, a current reading of a per-family
// provider, shows room in modelID's family and was taken after the
// provider-wide limit hit at limitAt: that reading then overrides the
// provider's cooldown for a role that runs only that family. A stale
// reading, one taken before the limit, or one with no room never does.
func FamilyRoomAfter(q Quota, modelID string, limitAt, now time.Time) bool {
	if MarshalFamilyModel(q.Provider) == "" || modelID == "" || limitAt.IsZero() || !q.Known || q.Stale || q.AsOf.IsZero() || now.Sub(q.AsOf) >= FreshFor || !q.AsOf.After(limitAt) {
		return false
	}
	win, ok := q.ModelBinding(modelID)
	if !ok || !win.ResetsAt.After(now) {
		return false
	}
	if family, _ := SplitLabel(win.Label); family == "" {
		return false
	}
	return win.LeftPercent > 0
}

// FamilyOffered reports, for a provider that lists its model offer (agy),
// whether modelID's family is offered now; listed is false when the offer
// does not name that family.
func (q Quota) FamilyOffered(modelID string) (offered, listed bool) {
	group := OfferFamily(modelID)
	if group == "" {
		return false, false
	}
	for _, g := range q.Offer {
		if g.Name == group {
			return g.Offered, true
		}
	}
	return false, false
}

// OfferFamily names the family a provider's model offer lists modelID under
// ("Gemini 4"), "" when it has none.
func OfferFamily(modelID string) string { return agyGroup(modelID) }

// UsedModel is the model whose group's limits decide whether provider is out
// of limit for work Marshal gives it: model when Marshal knows which model
// runs there, else the model of the one family Marshal runs on a provider
// with per-family limits (MarshalFamilyModel); "" when neither is known.
func UsedModel(provider, model string) string {
	if model != "" {
		return model
	}
	return MarshalFamilyModel(provider)
}

// UsedLeft is the percent left (0-100) of the model group Marshal would use
// on q's provider (UsedModel), and whether it is known: the tightest window
// of that group that has not reset by now. A provider is out of limit only
// when this figure is known and 0: agy with its "Claude and GPT" group spent
// and "Gemini" at 36% reports 36 for a Gemini model and 0 for a Claude one.
// A group whose windows have all reset or are unknown is not known (never
// spent). So is a group a per-family reading does not report at all: when
// agy reports only its spent "Claude and GPT" group, the Gemini group is
// unknown, never 0%. Only a provider whose limits are not per family falls
// back to its tightest window (BindingAt).
func (q Quota) UsedLeft(model string, now time.Time) (left int, known bool) {
	if !q.Known {
		return 0, false
	}
	if used := UsedModel(q.Provider, model); used != "" {
		if win, ok := q.ModelBindingAt(used, now); ok {
			return 100 - win.UsedShown(), true
		}
		if _, matched := q.ModelWindows(used); matched || q.grouped() {
			return 0, false
		}
	}
	if win, ok := q.BindingAt(now); ok {
		return 100 - win.UsedShown(), true
	}
	return 0, false
}

// OutOfLimit reports whether the model group Marshal would use on q's
// provider is known to be spent.
func (q Quota) OutOfLimit(model string, now time.Time) bool {
	left, known := q.UsedLeft(model, now)
	return known && left <= 0
}
