package crash

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// body is a crash report as the server takes it: every field is always there,
// and it refuses any other. Fields for which this Marshal has nothing, or that
// would come from the user's environment, are sent empty or as "other".
type body struct {
	Schema        int      `json:"schema"`
	ReportID      string   `json:"report_id"`
	Signature     string   `json:"sig"`
	Kind          string   `json:"kind"`
	ErrorClass    string   `json:"error_class"`
	Version       string   `json:"version"`
	Commit        string   `json:"commit"`
	BuildDate     string   `json:"build_date"`
	Edition       string   `json:"edition"`
	SchemaVersion string   `json:"schema_version"`
	OS            string   `json:"os"`
	Arch          string   `json:"arch"`
	WSL           bool     `json:"wsl"`
	GoVersion     string   `json:"go_version"`
	TermProgram   string   `json:"term_program"`
	Providers     []string `json:"providers"`
	Stack         []string `json:"stack"`
	OccurredAt    string   `json:"occurred_at"`
}

var (
	plainWord = regexp.MustCompile(`^[A-Za-z0-9._+-]*$`)
	commitID  = regexp.MustCompile(`^[0-9a-f]{1,40}$`)
)

// Clean returns the build as a report names it: only what the server takes.
func (b Build) Clean() Build {
	if b.Version == "" || len(b.Version) > 32 || !plainWord.MatchString(b.Version) {
		b.Version = "unknown"
	}
	if !commitID.MatchString(b.Commit) {
		b.Commit = ""
	}
	if built, err := time.Parse(time.RFC3339, b.Date); err != nil {
		b.Date = ""
	} else {
		b.Date = built.Format(time.RFC3339) // without parts of a second, of which there can be many
	}
	if len(b.GoVersion) > 16 || !plainWord.MatchString(b.GoVersion) {
		b.GoVersion = ""
	}
	return b
}

// Platform returns the system and the processor as a report names them: one that the
// server does not know is "other".
func Platform(system, processor string) (string, string) {
	return known(system, "darwin", "linux", "windows"), known(processor, "amd64", "arm64")
}

// Body returns the report of a crash, ready to be sent.
func Body(id string, t Trace) ([]byte, error) {
	system, processor := Platform(runtime.GOOS, runtime.GOARCH)
	return json.Marshal(body{
		Schema: 1, ReportID: id, Signature: t.Signature(), Kind: "panic", ErrorClass: t.Class,
		Version: t.Version, Commit: t.Commit, BuildDate: t.Date, Edition: "default",
		OS: system, Arch: processor,
		GoVersion: t.GoVersion, TermProgram: "other", Providers: []string{}, Stack: t.Stack,
		OccurredAt: t.Time.UTC().Truncate(time.Minute).Format(time.RFC3339),
	})
}

// Signature is the same for two crashes of the same kind in the same place.
func (t Trace) Signature() string {
	top := t.Stack[:min(len(t.Stack), 8)]
	sum := sha256.Sum256([]byte("panic|" + t.Class + "|" + strings.Join(top, "|")))
	return hex.EncodeToString(sum[:])[:16]
}

func known(value string, names ...string) string {
	for _, name := range names {
		if value == name {
			return value
		}
	}
	return "other"
}
