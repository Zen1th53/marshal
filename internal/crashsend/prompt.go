package crashsend

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// WhatIsSent is the automatic payload description shown before consent.
const WhatIsSent = settingscatalog.CrashReportsPayload

// Question is the prompt about records: the newest id, how many there are,
// and what would be sent.
func Question(records []bugreport.FailureRecord) string {
	if len(records) == 0 {
		return ""
	}
	id := records[len(records)-1].ID
	what := "Marshal hit a problem last time (" + id + ")"
	if len(records) > 1 {
		what = "Marshal hit problems recently (" + id + " and earlier)"
	}
	return what + ". Send anonymous crash reports to the Marshal Community Cloud? " + WhatIsSent
}

// TerminalChoices is the answer line the CLI prompt shows.
const TerminalChoices = "[a] always  [t] this time  [n] never  (Enter: not now; marshal report shows the full report) "

// ParseAnswer reads a typed answer: a/always, t/this time/once, n/never.
// Anything else is not now.
func ParseAnswer(answer string) Choice {
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "a", "always", "y", "yes":
		return ChoiceAlways
	case "t", "this time", "once", "o":
		return ChoiceOnce
	case "n", "never", "no":
		return ChoiceNever
	}
	return ChoiceNotNow
}

// Outcome is the one line said after an answer.
func Outcome(choice Choice) string {
	switch choice {
	case ChoiceAlways:
		return "Crash reports will be sent automatically. Change it with /marshal settings crash-reports or on the Web Board."
	case ChoiceOnce:
		return "This crash report will be sent; you will be asked again next time."
	case ChoiceNever:
		return "Crash reports will not be sent. Change it with /marshal settings crash-reports or on the Web Board."
	}
	return "Nothing was sent. marshal report builds a report you can read first."
}
