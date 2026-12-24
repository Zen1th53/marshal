package settingscatalog

// savedWords say in plain words when a saved change counts, by what the
// registry says about the setting (Descriptor.Applies).
var savedWords = map[string]string{
	"next run":                "It applies from the next run.",
	"next admission":          "It applies when the next worker starts.",
	"next build":              "It applies from the next build.",
	"next Manual build":       "It applies from the next build.",
	"next hand-in review":     "It applies from the next review of a result.",
	"next worker choice":      "It applies when the next worker is chosen.",
	"next Marshal chat start": "It applies when the conversation next starts.",
	"next verification":       "It applies from the next check.",
	"next retry":              "It applies from the next try.",
	"between goals":           "It applies from now on.",
	ClaudeChatServicesApplies: "It applies when the conversation next starts.",
	AdapterApplies:            "It applies when a conversation next starts.",
	"to the next final check, including a retry in this run": "It applies from the next final check, also in this run.",
}

// SavedSentence is the answer to a saved change of the setting key.
func SavedSentence(key string) string {
	key = Canonical(key)
	for _, r := range Catalogue() {
		if r.Key == key {
			if words := savedWords[r.Applies]; words != "" {
				return "Saved. " + words
			}
		}
	}
	return "Saved."
}
