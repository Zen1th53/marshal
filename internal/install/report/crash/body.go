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

// Body returns the report of a crash, ready to be sent.
func Body(id, version, commit, date string, t Trace) ([]byte, error) {
	if version == "" || len(version) > 32 || !plainWord.MatchString(version) {
		version = "unknown" // the server refuses an empty one
	}
	if !commitID.MatchString(commit) {
		commit = ""
	}
	if _, err := time.Parse(time.RFC3339, date); err != nil {
		date = ""
	}
	goVersion := runtime.Version()
	if len(goVersion) > 16 || !plainWord.MatchString(goVersion) {
		goVersion = ""
	}
	return json.Marshal(body{
		Schema: 1, ReportID: id, Signature: t.Signature(), Kind: "panic", ErrorClass: t.Class,
		Version: version, Commit: commit, BuildDate: date, Edition: "default",
		OS: known(runtime.GOOS, "darwin", "linux", "windows"), Arch: known(runtime.GOARCH, "amd64", "arm64"),
		GoVersion: goVersion, TermProgram: "other", Providers: []string{}, Stack: t.Stack,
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
