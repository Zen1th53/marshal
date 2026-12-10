//go:build !governed

package marshal

import "errors"

// ProviderLimits captures per-provider worker concurrency limits.
type ProviderLimits struct {
	Codex    int `json:"codex,omitempty"`
	Claude   int `json:"claude,omitempty"`
	Agy      int `json:"agy,omitempty"`
	OpenCode int `json:"opencode,omitempty"`
}

type concurrencySettings struct {
	ProviderLimits ProviderLimits `json:",omitempty"`
	GlobalCap      int            `json:",omitempty"`
}

// RefreshManualBuildSettings applies the project's live build limits to an
// admitted standalone Manual build and reports whether they changed.
func (r *Run) RefreshManualBuildSettings(current Settings) bool {
	if !r.StandaloneManual() {
		return false
	}
	limits := r.Settings.ProviderLimits
	limits.Claude, limits.Codex, limits.Agy = current.ProviderLimits.Claude, current.ProviderLimits.Codex, current.ProviderLimits.Agy
	wall := current.Budget.WallTime.Task
	if limits == r.Settings.ProviderLimits && current.GlobalCap == r.Settings.GlobalCap &&
		current.ManualBuildMinutes == r.Settings.ManualBuildMinutes && wall == r.Settings.Budget.WallTime.Task {
		return false
	}
	r.Settings.ProviderLimits = limits
	r.Settings.GlobalCap = current.GlobalCap
	r.Settings.ManualBuildMinutes = current.ManualBuildMinutes
	r.Settings.Budget.WallTime.Task = wall
	return true
}

func (s Settings) validateConcurrencySettings() error {
	if s.GlobalCap < 0 || s.ProviderLimits.Codex < 0 || s.ProviderLimits.Claude < 0 || s.ProviderLimits.Agy < 0 || s.ProviderLimits.OpenCode < 0 {
		return errors.New("invalid settings limit")
	}
	return nil
}

// EffectiveWorkerLimits is the dispatch capacity, including unconfigured defaults.
func EffectiveWorkerLimits(s Settings) (map[string]int, int) {
	limits := defaultProviderLimits()
	for p, n := range map[string]int{"codex": s.ProviderLimits.Codex, "claude": s.ProviderLimits.Claude, "agy": s.ProviderLimits.Agy, "opencode": s.ProviderLimits.OpenCode} {
		if n > 0 {
			limits[p] = n
		}
	}
	cap := s.GlobalCap
	if cap == 0 {
		cap = defaultGlobalWorkerCap
	}
	return limits, cap
}
