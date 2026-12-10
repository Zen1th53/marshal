//go:build governed

package marshal

type concurrencySettings struct{}

func (*Run) RefreshManualBuildSettings(Settings) bool { return false }

func (s Settings) validateConcurrencySettings() error { return nil }

func EffectiveWorkerLimits(Settings) (map[string]int, int) {
	return defaultProviderLimits(), defaultGlobalWorkerCap
}
