package settingscatalog

import "strings"

// The automatic crash report choice. It is a user preference, separate from
// the telemetry choice: turning telemetry off does not answer it, and it does
// not answer telemetry.
const (
	// CrashReportsKey is the preference key.
	CrashReportsKey = "crash-reports"
	// CrashReportsAsk is the unset state: Marshal asks once, at the next
	// start after a crash.
	CrashReportsAsk = "ask"
	// CrashReportsAlways sends every crash report without asking.
	CrashReportsAlways = "always"
	// CrashReportsNever sends none and never asks again.
	CrashReportsNever = "never"
)

// CrashReportsValues are the values the setting takes.
var CrashReportsValues = []string{CrashReportsAlways, CrashReportsNever, CrashReportsAsk}

// CrashReportsHelp says exactly what an automatic crash report holds.
const CrashReportsHelp = "When Marshal crashes it can send an anonymous crash report to the Marshal Community Cloud: " +
	"the kind of failure and its error class, the Marshal version, commit, build date and edition, OS, CPU type, " +
	"Go and tmux versions, the terminal's name, the provider CLIs' versions and signed-in state, and the names of " +
	"the Marshal functions on the stack, with the time to the minute. Never file paths, error or panic text, code, " +
	"prompts, transcripts, environment, command arguments or the telemetry installation ID. " +
	"always sends them, never sends none, ask asks once at the next crash. MARSHAL_CLOUD_ENDPOINT=off sends nothing."

// CrashReportsEndpointOff reports whether MARSHAL_CLOUD_ENDPOINT's value
// switches the Cloud client off, as cloud.LoadConfig reads it.
func CrashReportsEndpointOff(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "off", "none", "disabled", "0", "false":
		return true
	}
	return false
}
