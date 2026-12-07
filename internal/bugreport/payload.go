// Package bugreport builds Marshal problem reports.
//
// Two outputs share one set of named fields:
//
//   - the local report (Collect, Render) a person previews and shares
//     themselves through `marshal report`;
//   - the automatic crash payload (AutoPayload), version 1 of the contract in
//     docs/crash-report-schema.json.
//
// Nothing here talks to the network. Every value is taken from a fixed
// allow-list of fields; free text is never collected and scrubbed afterwards.
package bugreport

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Failure kinds. They are the only values `kind` may carry.
const (
	// KindPanic is a Go panic or fatal runtime error in a Marshal process.
	KindPanic = "panic"
	// KindTUIExit is the in-tmux control centre exiting with a non-zero
	// status without a Go panic.
	KindTUIExit = "tui_exit"
	// KindUpdateFailed is a failed `marshal update install`.
	KindUpdateFailed = "update_failed"
	// KindStartFailed is a failed control-centre startup check
	// (internal/cli/control_center.go).
	KindStartFailed = "start_failed"
	// KindMarshalStartFailed is the TUI's own launch check blocking the
	// Marshal chat from starting (internal/tui/launch_check.go).
	KindMarshalStartFailed = "marshal_start_failed"
)

// Kinds lists every failure kind in the contract.
var Kinds = []string{KindPanic, KindTUIExit, KindUpdateFailed, KindStartFailed, KindMarshalStartFailed}

// PayloadSchema is the automatic crash payload's contract version.
const PayloadSchema = 1

// MaxPayloadBytes is the largest automatic payload the server accepts.
const MaxPayloadBytes = 16 << 10

// Contract limits.
const (
	maxStack     = 40
	maxProviders = 4
	sigFrames    = 8
)

// ModulePrefix starts every stack entry the contract allows.
const ModulePrefix = "github.com/Zen1th53/marshal/"

var (
	reportIDPattern   = regexp.MustCompile(`^MR-[A-Z2-7]{8}$`)
	sigPattern        = regexp.MustCompile(`^[0-9a-f]{16}$`)
	errorClassPattern = regexp.MustCompile(`^[a-z0-9_.-]{1,48}$`)
	commitPattern     = regexp.MustCompile(`^[0-9a-f]{1,40}$`)
	stackPattern      = regexp.MustCompile(`^github\.com/Zen1th53/marshal/[A-Za-z0-9_./*()\[\]-]{1,160}$`)
	tokenPattern      = regexp.MustCompile(`^[A-Za-z0-9._+-]*$`)
)

// reportIDEncoding is RFC 4648 base32 (A-Z, 2-7) without padding.
var reportIDEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// Provider is one coding-agent CLI in the payload.
type Provider struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Login   string `json:"login"`
}

// Payload is version 1 of the automatic crash report. Field order and names
// are the contract; there is no omitempty, because the server rejects
// unknown and missing fields alike.
type Payload struct {
	Schema        int        `json:"schema"`
	ReportID      string     `json:"report_id"`
	Sig           string     `json:"sig"`
	Kind          string     `json:"kind"`
	ErrorClass    string     `json:"error_class"`
	Version       string     `json:"version"`
	Commit        string     `json:"commit"`
	BuildDate     string     `json:"build_date"`
	Edition       string     `json:"edition"`
	SchemaVersion string     `json:"schema_version"`
	OS            string     `json:"os"`
	Arch          string     `json:"arch"`
	WSL           bool       `json:"wsl"`
	GoVersion     string     `json:"go_version"`
	TmuxVersion   string     `json:"tmux_version"`
	TermProgram   string     `json:"term_program"`
	Providers     []Provider `json:"providers"`
	Stack         []string   `json:"stack"`
	OccurredAt    string     `json:"occurred_at"`
}

// NewReportID returns a fresh "MR-" id with 8 base32 characters.
func NewReportID() string {
	var b [5]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on supported platforms; a clock-derived
		// id still keeps the format.
		n := time.Now().UnixNano()
		for i := range b {
			b[i] = byte(n >> (8 * i))
		}
	}
	return "MR-" + reportIDEncoding.EncodeToString(b[:])
}

// ValidReportID reports whether id has the "MR-XXXXXXXX" form.
func ValidReportID(id string) bool { return reportIDPattern.MatchString(id) }

// Sig is the stable failure signature: the first 16 hex characters of
// sha256(kind + "|" + errorClass + "|" + the top 8 stack entries joined by
// "|"). Line numbers, message text, paths and project hashes never enter it.
func Sig(kind, errorClass string, stack []string) string {
	top := stack
	if len(top) > sigFrames {
		top = top[:sigFrames]
	}
	sum := sha256.Sum256([]byte(kind + "|" + errorClass + "|" + strings.Join(top, "|")))
	return hex.EncodeToString(sum[:])[:16]
}

// ValidKind reports whether kind is one of Kinds.
func ValidKind(kind string) bool {
	for _, k := range Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// ValidErrorClass reports whether class fits ^[a-z0-9_.-]{1,48}$.
func ValidErrorClass(class string) bool { return errorClassPattern.MatchString(class) }

// ValidStackEntry reports whether name is a Marshal function name the
// contract allows.
func ValidStackEntry(name string) bool { return stackPattern.MatchString(name) }

// Validate checks every field of p against the v1 contract, including the
// signature and the encoded size.
func (p Payload) Validate() error {
	var problems []string
	check := func(ok bool, field string) {
		if !ok {
			problems = append(problems, field)
		}
	}
	check(p.Schema == PayloadSchema, "schema")
	check(ValidReportID(p.ReportID), "report_id")
	check(sigPattern.MatchString(p.Sig), "sig")
	check(ValidKind(p.Kind), "kind")
	check(ValidErrorClass(p.ErrorClass), "error_class")
	check(len(p.Version) <= 32 && tokenPattern.MatchString(p.Version), "version")
	check(p.Commit == "" || commitPattern.MatchString(p.Commit), "commit")
	check(p.BuildDate == "" || validRFC3339(p.BuildDate), "build_date")
	check(p.Edition == "default" || p.Edition == "governed", "edition")
	check(len(p.SchemaVersion) <= 16 && tokenPattern.MatchString(p.SchemaVersion), "schema_version")
	check(oneOf(p.OS, "darwin", "linux", "windows", "other"), "os")
	check(oneOf(p.Arch, "amd64", "arm64", "other"), "arch")
	check(len(p.GoVersion) <= 16 && tokenPattern.MatchString(p.GoVersion), "go_version")
	check(len(p.TmuxVersion) <= 16 && tokenPattern.MatchString(p.TmuxVersion), "tmux_version")
	check(oneOf(p.TermProgram, TermPrograms...), "term_program")
	check(p.Providers != nil && len(p.Providers) <= maxProviders, "providers")
	for _, provider := range p.Providers {
		check(oneOf(provider.Name, ProviderNames...), "providers.name")
		check(len(provider.Version) <= 32 && tokenPattern.MatchString(provider.Version), "providers.version")
		check(oneOf(provider.Login, LoginStates...), "providers.login")
	}
	check(p.Stack != nil && len(p.Stack) <= maxStack, "stack")
	for _, frame := range p.Stack {
		check(ValidStackEntry(frame), "stack[]")
	}
	occurred, err := time.Parse(time.RFC3339, p.OccurredAt)
	check(err == nil && occurred.Location() == time.UTC && occurred.Equal(occurred.Truncate(time.Minute)) && occurred.UTC().Format(time.RFC3339) == p.OccurredAt, "occurred_at")
	if len(problems) == 0 && p.Sig != Sig(p.Kind, p.ErrorClass, p.Stack) {
		problems = append(problems, "sig mismatch")
	}
	if len(problems) == 0 {
		data, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if len(data) > MaxPayloadBytes {
			problems = append(problems, "size")
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%w: %s", ErrInvalidPayload, strings.Join(dedupe(problems), ", "))
	}
	return nil
}

// ErrInvalidPayload marks a payload that breaks the v1 contract.
var ErrInvalidPayload = errors.New("invalid crash payload")

// Marshal encodes p after validating it.
func (p Payload) Marshal() ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(p)
}

// DecodePayload parses data strictly: unknown fields, trailing data and
// contract violations are errors. It is what a receiving server does.
func DecodePayload(data []byte) (Payload, error) {
	if len(data) > MaxPayloadBytes {
		return Payload{}, fmt.Errorf("%w: size", ErrInvalidPayload)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var p Payload
	if err := decoder.Decode(&p); err != nil {
		return Payload{}, fmt.Errorf("%w: %v", ErrInvalidPayload, err)
	}
	if decoder.More() {
		return Payload{}, fmt.Errorf("%w: trailing data", ErrInvalidPayload)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return Payload{}, fmt.Errorf("%w: %v", ErrInvalidPayload, err)
	}
	for _, key := range PayloadKeys {
		if _, ok := keys[key]; !ok {
			return Payload{}, fmt.Errorf("%w: missing %s", ErrInvalidPayload, key)
		}
	}
	return p, p.Validate()
}

// PayloadKeys is the exact key set of the v1 payload, in contract order.
var PayloadKeys = []string{"schema", "report_id", "sig", "kind", "error_class", "version", "commit", "build_date", "edition", "schema_version", "os", "arch", "wsl", "go_version", "tmux_version", "term_program", "providers", "stack", "occurred_at"}

// ProviderNames are the provider CLIs the payload may name.
var ProviderNames = []string{"claude", "codex", "agy", "opencode"}

// LoginStates are the provider login states the payload may carry.
var LoginStates = []string{"logged_in", "logged_out", "unknown"}

// TermPrograms is the fixed allow-list for term_program. "none" means the
// variable was unset; anything not listed is "other".
var TermPrograms = []string{"Apple_Terminal", "iTerm.app", "vscode", "WezTerm", "ghostty", "kitty", "Alacritty", "WarpTerminal", "Hyper", "Tabby", "rio", "tmux", "screen", "Konsole", "gnome-terminal", "xterm", "Windows_Terminal", "none", "other"}

func oneOf(value string, allowed ...string) bool {
	for _, a := range allowed {
		if value == a {
			return true
		}
	}
	return false
}

func validRFC3339(value string) bool {
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}

func dedupe(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// minuteUTC formats t as RFC 3339, truncated to the minute, in UTC.
func minuteUTC(t time.Time) string {
	return t.UTC().Truncate(time.Minute).Format(time.RFC3339)
}
