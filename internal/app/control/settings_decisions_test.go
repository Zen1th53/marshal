package control

import (
	"strings"
	"testing"
	"time"
)

func TestSettingChoiceText(t *testing.T) {
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("synthetic", 3600))
	for name, c := range map[string]struct {
		choice SettingChoice
		want   string
	}{
		"nothing written down": {SettingChoice{Key: "global-cap", Why: "left out"}, ""},
		"another value": {SettingChoice{State: SettingChoiceMade, Value: "4", Why: "4 workers: synthetic.", At: at},
			"Marshal would choose 4 · why: 4 workers: synthetic. · noted 2026-03-04 04:06 UTC"},
		"the same": {SettingChoice{State: SettingChoiceMade, Value: "4", Same: true, Why: "Synthetic.", Owner: "owner-set"},
			"Marshal would choose the same · why: Synthetic. · you set the value in use"},
		"the provider's choice": {SettingChoice{State: SettingChoiceMade}, "Marshal would leave this to the provider"},
		"no choice": {SettingChoice{State: SettingChoiceOpen, Why: "The limit is not known."},
			"Marshal has no choice of its own · why: The limit is not known."},
		"passed over": {SettingChoice{State: SettingChoiceMade, Value: "codex", PassedOver: []SettingPassedOver{{"claude", "signed-out"}, {"", "no-room"}}},
			"Marshal would choose codex · not chosen: claude (not signed in), a value (at its limit)"},
		"many passed over": {SettingChoice{State: SettingChoiceMade, Value: "e", PassedOver: []SettingPassedOver{{"a", "no-room"}, {"b", "no-room"}, {"c", "no-room"}, {"d", "no-room"}, {"f", "no-room"}}},
			"Marshal would choose e · not chosen: a (at its limit), b (at its limit), c (at its limit) and 2 more"},
		"changed since": {SettingChoice{State: SettingChoiceOutdated, Value: "4", Why: "left out"},
			"Marshal's own choice: unknown, it has not looked at this value yet"},
		"newer log": {SettingChoice{State: SettingChoiceNewer},
			"Marshal's own choice: unknown, a newer version of Marshal wrote it down"},
		"unreadable log": {SettingChoice{State: SettingChoiceUnreadable},
			"Marshal's own choice: unknown, its notes could not be read"},
	} {
		if got := c.choice.Text(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Every reason code of the rules and of the owner's settings has a text, and an
// unknown one is still readable.
func TestSettingReasonsInWords(t *testing.T) {
	for _, code := range []string{"not-checked", "disabled", "install-unknown", "not-installed", "sign-in-unknown", "signed-out",
		"paused", "no-room", "not-offered", "weak-model", "strength-unknown", "name-too-long"} {
		if _, ok := settingPassedOverWords[code]; !ok {
			t.Errorf("no text for %s", code)
		}
	}
	for _, code := range []string{"owner-kept", "owner-set", "saved-value", "unreadable-history", "launch-environment"} {
		if _, ok := settingOwnerWords[code]; !ok {
			t.Errorf("no text for %s", code)
		}
	}
	for _, words := range []map[string]string{settingPassedOverWords, settingOwnerWords} {
		for code, text := range words {
			if text == "" || strings.Contains(text, code) && strings.Contains(code, "-") {
				t.Errorf("%s: %q", code, text)
			}
		}
	}
	if got := settingPassedOverText("too-new"); got != "too new" {
		t.Errorf("unknown code: %q", got)
	}
	if got := settingPassedOverText(""); got != "no reason given" {
		t.Errorf("no code: %q", got)
	}
}
