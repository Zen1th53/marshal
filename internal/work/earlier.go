package work

import (
	"encoding/json"
	"slices"

	"github.com/Zen1th53/marshal/internal/work/auto"
)

const (
	earlierKind = "work-earlier"
	earlierKey  = "told"
)

// told is what the user was told already of an earlier Marshal's work.
type told struct {
	Auto     bool     // that the project is no longer in Auto
	Branches []string // the branches of runs that did not end
}

// FromEarlier settles what an earlier Marshal left in this project: the mode it
// saved, and the branches of its Auto runs that did not end. The mode is always
// "manual". The notes are sentences for the user. Each is given once: what was
// given is kept, and left out at the next start.
func (h *Head) FromEarlier(savedMode string, unfinishedAuto []string) (mode string, notes []string) {
	h.records.Lock()
	defer h.records.Unlock()
	var before told
	readable := h.needs.Store.Load != nil
	if readable {
		r, found, err := h.needs.Store.Load(earlierKind, earlierKey)
		readable = err == nil
		if found && err == nil {
			_ = json.Unmarshal(r.Data, &before) // a damaged note is told and written again
		}
	}
	mode, now := savedMode, before
	now.Auto = savedMode == "auto"
	if before.Auto && now.Auto {
		mode = ""
	}
	var branches []string
	for _, branch := range unfinishedAuto {
		if !slices.Contains(now.Branches, branch) {
			branches = append(branches, branch)
			now.Branches = append(now.Branches, branch)
		}
	}
	if readable && (now.Auto != before.Auto || len(branches) > 0) {
		if data, err := json.Marshal(now); err == nil {
			_ = h.needs.Store.Save(Record{Kind: earlierKind, Key: earlierKey, Data: data}) // else it is told once more
		}
	}
	return auto.Settle(mode, branches)
}
