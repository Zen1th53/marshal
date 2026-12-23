package control

import (
	"fmt"
	"strings"
	"time"
)

// SettingChoice is what Marshal would choose for one setting, copied from its
// decision log for display. It is only a text for the owner: nothing can be
// applied through it, and the value in use stays as it is.
type SettingChoice struct {
	Key   string
	State SettingChoiceState
	// Value is what Marshal would choose. A blank one leaves the choice to the
	// provider. Same reports that it is the value in use.
	Value string
	Same  bool
	// Why is the rule's own reason, with the readings of At.
	Why string
	// Owner is the reason code when the value in use counts as the owner's.
	Owner string
	// PassedOver are the values the rule did not choose.
	PassedOver []SettingPassedOver
	At         time.Time
}

// SettingPassedOver is a value that was not chosen, with a reason code.
type SettingPassedOver struct{ Value, Reason string }

// SettingChoiceState says whether there is a choice to show.
type SettingChoiceState uint8

const (
	// SettingChoiceNone means that nothing was written down for the setting.
	SettingChoiceNone SettingChoiceState = iota
	// SettingChoiceMade means that the rule chose a value.
	SettingChoiceMade
	// SettingChoiceOpen means that the rule had no choice; Why says what is missing.
	SettingChoiceOpen
	// SettingChoiceOutdated means that the setting changed after the last look.
	SettingChoiceOutdated
	// SettingChoiceNewer means that a newer Marshal wrote the log.
	SettingChoiceNewer
	// SettingChoiceUnreadable means that the log could not be read.
	SettingChoiceUnreadable
)

// maxPassedOverShown is how many values that were not chosen the line names.
const maxPassedOverShown = 3

// Text is one line in plain words, or "" when there is nothing to say.
func (c SettingChoice) Text() string {
	var parts []string
	switch c.State {
	case SettingChoiceMade:
		switch {
		case c.Same:
			parts = append(parts, "Marshal would choose the same")
		case c.Value == "":
			parts = append(parts, "Marshal would leave this to the provider")
		default:
			parts = append(parts, "Marshal would choose "+c.Value)
		}
	case SettingChoiceOpen:
		parts = append(parts, "Marshal has no choice of its own")
	case SettingChoiceOutdated:
		return "Marshal's own choice: unknown, it has not looked at this value yet"
	case SettingChoiceNewer:
		return "Marshal's own choice: unknown, a newer version of Marshal wrote it down"
	case SettingChoiceUnreadable:
		return "Marshal's own choice: unknown, its notes could not be read"
	default:
		return ""
	}
	if c.Why != "" {
		parts = append(parts, "why: "+c.Why)
	}
	if len(c.PassedOver) > 0 {
		var names []string
		for _, p := range c.PassedOver[:min(len(c.PassedOver), maxPassedOverShown)] {
			name := p.Value
			if name == "" {
				name = "a value"
			}
			names = append(names, name+" ("+settingPassedOverText(p.Reason)+")")
		}
		text := "not chosen: " + strings.Join(names, ", ")
		if more := len(c.PassedOver) - len(names); more > 0 {
			text += fmt.Sprintf(" and %d more", more)
		}
		parts = append(parts, text)
	}
	if c.Owner != "" {
		parts = append(parts, settingOwnerText(c.Owner))
	}
	if !c.At.IsZero() {
		// The readings are those of this time. An unchanged choice is not
		// written again, so the time itself is shown and not an age.
		parts = append(parts, "noted "+c.At.UTC().Format("2006-01-02 15:04")+" UTC")
	}
	return strings.Join(parts, " · ")
}

var settingPassedOverWords = map[string]string{
	"disabled":         "switched off",
	"install-unknown":  "not known whether it is installed",
	"name-too-long":    "its name is too long to write down",
	"no-room":          "at its limit",
	"not-checked":      "not checked",
	"not-installed":    "not installed",
	"not-offered":      "not offered by the provider",
	"paused":           "paused",
	"sign-in-unknown":  "sign-in not confirmed",
	"signed-out":       "not signed in",
	"strength-unknown": "its strength could not be confirmed",
	"weak-model":       "for advice only",
}

var settingOwnerWords = map[string]string{
	"launch-environment": "this launch sets the value in use",
	"owner-kept":         "you chose to keep the value in use",
	"owner-set":          "you set the value in use",
	"saved-value":        "the project has its own saved value",
	"unreadable-history": "it is not known who set the value in use, so it counts as yours",
}

func settingPassedOverText(code string) string { return codeWords(settingPassedOverWords, code) }

func settingOwnerText(code string) string { return codeWords(settingOwnerWords, code) }

// codeWords is the text of a reason code. A code without one is still readable.
func codeWords(words map[string]string, code string) string {
	if text, ok := words[code]; ok {
		return text
	}
	if text := strings.TrimSpace(strings.ReplaceAll(code, "-", " ")); text != "" {
		return text
	}
	return "no reason given"
}
