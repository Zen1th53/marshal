package app

import (
	"context"
	"fmt"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/usage"
)

// CodexAccountStatus is safe for the planner's status response.
type CodexAccountStatus struct {
	Label   string         `json:"label"`
	Plan    string         `json:"plan,omitempty"`
	Windows []usage.Window `json:"windows,omitempty"`
	AsOf    time.Time      `json:"as_of,omitzero"`
	Stale   bool           `json:"stale,omitempty"`
	Reason  string         `json:"reason,omitempty"`
}

// PlannerCodexAccount reads the host's dispatch account when this runtime
// owns polling. A stdio planner reads the home it inherited at launch.
func (r *Runtime) PlannerCodexAccount() *CodexAccountStatus {
	now := time.Now()
	var q usage.Quota
	if s := r.pollingService.Load(); s != nil {
		q, _ = usage.DispatchQuota(s.Quotas(), "codex")
	} else {
		dir, err := providerspec.Must("codex").StateDirIn(nil, r.ProjectRoot())
		if err != nil {
			return nil
		}
		homes := usage.CodexHomes(userHomeDir(), dir)
		if len(homes) == 0 {
			return nil
		}
		q = usage.ReadCodexLimits(now, homes[0].Dir)
		q.Label = homes[0].Label
	}
	if q.Label == "" {
		return nil
	}
	updateQuotaWindows(&q, now)
	return &CodexAccountStatus{Label: q.Label, Plan: q.Plan, Windows: q.Windows, AsOf: q.AsOf, Stale: q.Stale, Reason: q.Reason}
}

// OperatorCodexState is sent over the authenticated operator socket. Home is
// the launch directory the terminal needs for planners it starts itself.
type OperatorCodexState struct {
	Home       string
	Label      string
	Quotas     []usage.Quota
	LastSwitch CodexSwitchNotice
	// Card asks what to do about a used-up account; nil when nothing is asked,
	// always in the governed edition.
	Card *control.CodexCard `json:",omitempty"`
}

// CodexSwitchNotice lets detached terminals recognize a new Activity message.
type CodexSwitchNotice struct {
	ID, Text string
}

func (s *PollingService) operatorCodexStateLocked() OperatorCodexState {
	card := s.codexCardLocked()
	state := OperatorCodexState{Home: s.codexActive, Quotas: s.quotaSnapshotLocked(), LastSwitch: s.codexLastSwitch, Card: card}
	if i := s.codexJobLocked(""); i >= 0 {
		state.Label = s.quotaJobs[i].Label
	}
	return state
}

func (r *Runtime) OperatorCodexAccount() (OperatorCodexState, error) {
	s := r.pollingService.Load()
	if s == nil {
		return OperatorCodexState{}, model.ErrUnavailable
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	return s.operatorCodexStateLocked(), nil
}

// SelectOperatorCodexAccount applies a listed label at the lifecycle owner.
func (r *Runtime) SelectOperatorCodexAccount(ctx context.Context, label string) (OperatorCodexState, error) {
	s := r.pollingService.Load()
	if !r.IsLifecycleOwner() || s == nil {
		return OperatorCodexState{}, model.ErrUnavailable
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	i := s.codexChoiceLocked(label)
	if i < 0 {
		return OperatorCodexState{}, fmt.Errorf("%w: %w", model.ErrInvalid, ErrCodexHomeNotListed)
	}
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		return OperatorCodexState{}, err
	}
	prefs, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		return OperatorCodexState{}, err
	}
	if err := ctx.Err(); err != nil {
		return OperatorCodexState{}, err
	}
	labels := make([]string, 0, len(s.quotaJobs))
	for _, job := range s.quotaJobs {
		if job.Provider == "codex" && job.Home != "" {
			labels = append(labels, job.Label)
		}
	}
	if _, err := settingscatalog.ApplyListedCodexHome(path, label, "owner", prefs.Revision, labels); err != nil {
		return OperatorCodexState{}, err
	}
	if s.quotaJobs[i].Home != s.codexActive {
		s.useCodexHomeLocked(i)
		s.hub.PublishObservation(control.Observation{Quotas: s.quotaSnapshotLocked()})
	}
	return s.operatorCodexStateLocked(), nil
}
