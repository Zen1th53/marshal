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

// CrashReportsPayload describes the data shared with the Cloud.
const CrashReportsPayload = "Reports include a report ID and signature, the failure kind and error class, " +
	"the Marshal version, commit, build date, edition and state schema version, OS, CPU type and WSL status, " +
	"Go and tmux versions, the terminal name, installed provider CLIs and their versions and signed-in status when known, " +
	"Marshal function names from the stack, and the time to the minute. Never file paths, error or panic text, code, " +
	"prompts, transcripts, environment variables, command arguments or the telemetry installation ID."

// CrashReportsHelp says exactly what an automatic crash report holds.
const CrashReportsHelp = "Marshal can send anonymous crash reports to the Marshal Community Cloud. " + CrashReportsPayload + " " +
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
