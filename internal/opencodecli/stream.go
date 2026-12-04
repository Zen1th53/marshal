package opencodecli

// IsErrorEvent identifies a provider or session failure even when the CLI exits zero.
func IsErrorEvent(event map[string]any) bool {
	return event["type"] == "error"
}
