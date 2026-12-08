package marshal

const defaultGlobalWorkerCap = 12

func defaultProviderLimits() map[string]int {
	return map[string]int{"codex": 4, "claude": 2, "agy": 4, "opencode": 4}
}
