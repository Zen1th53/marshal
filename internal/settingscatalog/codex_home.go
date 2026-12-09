package settingscatalog

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// The Codex home MARSHAL uses: the account its Codex workers, its Codex
// planner and its Codex limit reading belong to. It is a user preference.
const (
	// CodexHomeKey is the preference key.
	CodexHomeKey = "codex-home"
	// CodexHomeStart is the unset state: the CODEX_HOME MARSHAL was started
	// with, else ~/.codex.
	CodexHomeStart = "start"
)

// CodexHomeHelp says what the setting chooses and when it yields.
const CodexHomeHelp = "The Codex home (account) MARSHAL uses for the Codex limit, Codex workers and the Codex planner, " +
	"by the label the Team view lists (for example ~/.codex-2). start is the CODEX_HOME MARSHAL was started with, else ~/.codex. " +
	"A CODEX_HOME given at start wins over a saved choice for that run. Workers and chats already running keep their home. " +
	codexHomeSwitchHelp

// codexHomeChoicePrefix starts the preference key of one home's record:
// "codex-home:~/.codex-5" is on while that home is the owner's choice. The
// choice is kept as on/off records so the preference file is written by the
// one reviewed writer, unchanged.
const codexHomeChoicePrefix = CodexHomeKey + ":"

// CodexHomePreference is the saved choice: a home's label, or
// CodexHomeStart when none is saved. Of several records left on (a write
// that stopped half way) the one changed last wins.
func CodexHomePreference(p Preferences) string {
	for i := len(p.Changes) - 1; i >= 0; i-- {
		c := p.Changes[i]
		if label, ok := strings.CutPrefix(c.Key, codexHomeChoicePrefix); ok && c.New == "on" && p.Values[c.Key] == "on" && label != "" {
			return label
		}
	}
	var on []string
	for key, value := range p.Values {
		if label, ok := strings.CutPrefix(key, codexHomeChoicePrefix); ok && value == "on" && label != "" {
			on = append(on, label)
		}
	}
	if len(on) == 0 {
		return CodexHomeStart
	}
	sort.Strings(on)
	return on[0]
}

// UserCodexHome is the saved choice in the user's preferences,
// CodexHomeStart when there is none or it cannot be read.
func UserCodexHome() string {
	path, err := PreferencesPath()
	if err != nil {
		return CodexHomeStart
	}
	p, err := ReadPreferences(path)
	if err != nil {
		return CodexHomeStart
	}
	return CodexHomePreference(p)
}

// ApplyCodexHome saves the owner's choice of Codex home: value is
// CodexHomeStart or the label of a home MARSHAL lists now. Any other value
// is refused and the saved choice stays as it was.
func ApplyCodexHome(path, value, actor string, expected int64) (Preferences, error) {
	return ApplyListedCodexHome(path, value, actor, expected, CodexHomeLabels())
}

// ApplyListedCodexHome uses the lifecycle owner's current account catalogue.
func ApplyListedCodexHome(path, value, actor string, expected int64, labels []string) (Preferences, error) {
	p, err := ReadPreferences(path)
	if err != nil {
		return p, err
	}
	if err = ValidateCodexHome(value, labels); err != nil {
		return p, err
	}
	chosen := codexHomeChoicePrefix + value
	next, err := applyPreferenceRecord(path, chosen, "on", actor, expected, p)
	if err != nil {
		return p, err
	}
	var others []string
	for key, v := range next.Values {
		if key != chosen && v == "on" && strings.HasPrefix(key, codexHomeChoicePrefix) {
			others = append(others, key)
		}
	}
	sort.Strings(others)
	for _, key := range others {
		// The new choice is already saved and wins as the newest; an old
		// record that cannot be turned off does not undo it.
		cleared, clearErr := applyPreferenceRecord(path, key, "off", actor, next.Revision, next)
		if clearErr != nil {
			break
		}
		next = cleared
	}
	return next, nil
}

var (
	codexHomeListerMu sync.RWMutex
	codexHomeLister   func() []string
)

// SetCodexHomeLister gives the catalogue the labels of the Codex homes
// MARSHAL lists now. The catalogue cannot read the homes itself; without a
// lister only CodexHomeStart is accepted.
func SetCodexHomeLister(list func() []string) {
	codexHomeListerMu.Lock()
	codexHomeLister = list
	codexHomeListerMu.Unlock()
}

// CodexHomeLabels is the labels of the listed Codex homes, nil without a
// lister.
func CodexHomeLabels() []string {
	codexHomeListerMu.RLock()
	list := codexHomeLister
	codexHomeListerMu.RUnlock()
	if list == nil {
		return nil
	}
	return list()
}

// ValidateCodexHome accepts CodexHomeStart or the exact label of a listed
// home. Anything else is refused, a path included: a home is chosen only
// among the ones MARSHAL lists.
func ValidateCodexHome(value string, listed []string) error {
	if value == CodexHomeStart {
		return nil
	}
	if value != "" {
		for _, label := range listed {
			if label == value {
				return nil
			}
		}
	}
	choices := append([]string{CodexHomeStart}, listed...)
	return fmt.Errorf("%s needs one of the listed Codex homes: %s", CodexHomeKey, strings.Join(choices, " | "))
}
